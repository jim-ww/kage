package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/jim-ww/kage/config"
	"github.com/jim-ww/kage/crypto/localstore"
	"github.com/jim-ww/kage/storage"
	"github.com/jim-ww/kage/ui"
)

var (
	errWipeIsStorage = errors.New("that's the storage password: pick another one")
	errStorageIsWipe = errors.New("that's the wipe password: pick another one")
)

// SetWipePassword sets the password that, typed at the lock screen instead of
// the storage password, erases what kage keeps here (localData.wipe); ""
// removes it.
func (a *adapter) SetWipePassword(password string) error {
	lockMu.Lock()
	defer lockMu.Unlock()
	ctx := context.Background()
	if err := a.canLock(ctx); err != nil {
		return err
	}
	if password == "" {
		return a.queries.DeleteWipePassword(ctx)
	}
	switch err := a.checkStoragePassword(ctx, password); {
	case err == nil:
		return errWipeIsStorage
	case !errors.Is(err, errWrongPassword):
		return err
	}
	salt, err := localstore.NewSalt()
	if err != nil {
		return err
	}
	return a.queries.SetWipePassword(ctx, storage.SetWipePasswordParams{Salt: salt, Hash: localstore.DeriveKey(password, salt)})
}

// isWipePassword is whether password is the wipe password.
func (a *adapter) isWipePassword(ctx context.Context, password string) (bool, error) {
	w, err := a.queries.GetWipePassword(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("reading the wipe password: %w", err)
	}
	return subtle.ConstantTimeCompare(localstore.DeriveKey(password, w.Salt), w.Hash) == 1, nil
}

// localData is what kage keeps on this computer, for wipe.
type localData struct {
	// dir is kage's directory (config.File); cfgPath, the config in use,
	// with state.toml next to it.
	dir, cfgPath string
	// cacheDir is kage's cache; attachmentsDir, where attachments are kept,
	// maybe a directory with the user's own files too.
	cacheDir, attachmentsDir string
	// tempDir is where pasted files are written.
	tempDir string
	// accounts are the JIDs with a password in the keyring, if useKeyring.
	accounts   []string
	useKeyring bool
}

// localData is the running kage's.
func (a *adapter) localData() (localData, error) {
	dbPath, err := config.File("kage.db")
	if err != nil {
		return localData{}, err
	}
	d := localData{dir: filepath.Dir(dbPath), cfgPath: a.cfgPath, attachmentsDir: ui.AttachmentsDir, tempDir: os.TempDir(), useKeyring: a.useKeyring}
	if base, err := os.UserCacheDir(); err == nil {
		d.cacheDir = filepath.Join(base, "kage")
		if d.attachmentsDir == "" {
			d.attachmentsDir = filepath.Join(d.cacheDir, "attachments")
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, acct := range a.cfgAccounts {
		d.accounts = append(d.accounts, acct.JID)
	}
	for _, s := range a.sessions { // those added since the start
		if s != nil {
			d.accounts = append(d.accounts, s.account.JID)
		}
	}
	return d, nil
}

// wipeKeyringTimeout bounds removing passwords from a keyring that doesn't
// answer.
const wipeKeyringTimeout = 10 * time.Second

// wipe erases it all, going on past what fails, the passwords and the
// database first. Files saved elsewhere, exports and the user's gpg keyring
// aren't kage's to erase.
func (d localData) wipe() error {
	keyring := make(chan error, 1)
	go func() { keyring <- d.wipeKeyring() }()
	err := d.wipeFiles()
	select {
	case kerr := <-keyring:
		return errors.Join(err, kerr)
	case <-time.After(wipeKeyringTimeout):
		return errors.Join(err, errors.New("the keyring didn't answer"))
	}
}

func (d localData) wipeKeyring() error {
	if !d.useKeyring {
		return nil
	}
	errs := []error{config.ClearStorageKeyringPassword()}
	for _, jid := range d.accounts {
		errs = append(errs, config.ClearKeyringPassword(jid))
	}
	return errors.Join(errs...)
}

// wipeFiles erases the files, and can run again for those written meanwhile.
func (d localData) wipeFiles() error {
	var errs []error
	cfgDir := filepath.Dir(d.cfgPath)
	errs = append(errs,
		shred(d.cfgPath),
		shredMatching(cfgDir, "state.toml", ".state.toml.tmp*", "."+filepath.Base(d.cfgPath)+".tmp*"),
		shredMatching(d.dir, "kage.db*", "contacts.kbx*", "debug.log*", "xml.log*"),
		shredAttachments(d.attachmentsDir),
		shredTree(d.cacheDir),
		shredMatching(d.tempDir, "kage-paste-*", "kage-clipboard-*", "kage-captcha-*"),
	)
	return errors.Join(errs...)
}

// shredMatching shreds dir's files whose names match one of patterns.
func shredMatching(dir string, patterns ...string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ignoreMissing(err)
	}
	var errs []error
	for _, e := range entries {
		for _, p := range patterns {
			if ok, _ := filepath.Match(p, e.Name()); ok && !e.IsDir() {
				errs = append(errs, shred(filepath.Join(dir, e.Name())))
				break
			}
		}
	}
	return errors.Join(errs...)
}

// cachedAttachment is the name kage keeps an attachment under, in a directory
// per chat (ui.AttachmentLocalPath).
var cachedAttachment = regexp.MustCompile(`^[0-9a-f]{16}-`)

// shredAttachments shreds the attachments kept in root, and nothing else
// there.
func shredAttachments(root string) error {
	chats, err := os.ReadDir(root)
	if err != nil {
		return ignoreMissing(err)
	}
	var errs []error
	for _, chat := range chats {
		if !chat.IsDir() {
			continue
		}
		dir := filepath.Join(root, chat.Name())
		files, err := os.ReadDir(dir)
		errs = append(errs, err)
		for _, f := range files {
			if f.Type().IsRegular() && (cachedAttachment.MatchString(f.Name()) || strings.HasPrefix(f.Name(), ".download-")) {
				errs = append(errs, shred(filepath.Join(dir, f.Name())))
			}
		}
		os.Remove(dir) //nolint:errcheck // stays if the user keeps files in it
	}
	return errors.Join(errs...)
}

// shredTree shreds every file under dir, then removes it.
func shredTree(dir string) error {
	if dir == "" {
		return nil
	}
	var errs []error
	err := filepath.WalkDir(dir, func(path string, e fs.DirEntry, err error) error {
		if err != nil {
			errs = append(errs, ignoreMissing(err))
			return nil
		}
		if !e.IsDir() {
			errs = append(errs, shred(path))
		}
		return nil
	})
	return errors.Join(append(errs, err, os.RemoveAll(dir))...)
}

// shred overwrites the file at path with random bytes, then removes it. Of a
// link, the link alone is removed: what it points at, in a dotfiles
// repository or the Nix store, isn't kage's. An SSD, or a file system that
// copies on write, may keep the old blocks for a while still.
func shred(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return ignoreMissing(err)
	}
	// SQLite has -shm mapped, and there's only an index in it.
	if info.Mode().IsRegular() && !strings.HasSuffix(path, "-shm") {
		err = overwrite(path, info.Size())
	}
	return errors.Join(err, ignoreMissing(os.Remove(path)))
}

func overwrite(path string, size int64) error {
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	if errors.Is(err, fs.ErrPermission) && os.Chmod(path, 0o600) == nil {
		f, err = os.OpenFile(path, os.O_WRONLY, 0)
	}
	if err != nil {
		return err
	}
	_, err = io.CopyBuffer(f, io.LimitReader(rand.Reader, size), make([]byte, 1<<20))
	return errors.Join(err, f.Sync(), f.Close())
}

func ignoreMissing(err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// wipeAndExit erases what kage keeps here and ends the daemon, and with it
// every TUI: the next start is a first one.
func (a *adapter) wipeAndExit() {
	d, err := a.localData()
	if err != nil {
		slog.Error("finding what to wipe", "err", err)
		return
	}
	err = d.wipe()
	a.hangupAllCalls(shutdownHangupTimeout)
	// Again, for what was written by what still runs.
	if err = errors.Join(err, d.wipeFiles()); err != nil {
		fmt.Fprintln(os.Stderr, "wiping:", err)
	}
	// One that isn't the default has to be there for the next start.
	if def, err := config.File("config.toml"); err == nil && d.cfgPath != def {
		os.WriteFile(d.cfgPath, nil, 0o600) //nolint:errcheck // nothing to tell
	}
	os.Exit(0)
}
