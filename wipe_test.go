package main

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/zalando/go-keyring"

	"github.com/jim-ww/kage/config"
)

func TestWipePassword(t *testing.T) {
	a := newLockAdapter(t, "secret")
	wiped := 0
	a.wipe = func() { wiped++ }
	if err := a.SetWipePassword("secret"); !errors.Is(err, errWipeIsStorage) {
		t.Errorf("the storage password as wipe password: %v", err)
	}
	if err := a.SetWipePassword("burn"); err != nil {
		t.Fatal(err)
	}
	if err := a.ChangeStoragePassword("burn"); !errors.Is(err, errStorageIsWipe) {
		t.Errorf("the wipe password as storage password: %v", err)
	}
	// Only at the lock screen.
	if err := a.Unlock("burn"); err != nil || wiped != 0 {
		t.Errorf("unlocked, the wipe password wiped %d times, %v", wiped, err)
	}
	if err := a.Lock(); err != nil {
		t.Fatal(err)
	}
	if err := a.Unlock("wrong"); !errors.Is(err, errWrongPassword) || wiped != 0 {
		t.Fatalf("a wrong password wiped %d times, %v", wiped, err)
	}
	if err := a.Unlock("burn"); !errors.Is(err, errWrongPassword) || wiped != 1 || !screenLocked.Load() {
		t.Errorf("the wipe password wiped %d times, %v; locked %v", wiped, err, screenLocked.Load())
	}
	if err := a.Unlock("secret"); err != nil || wiped != 1 {
		t.Errorf("the storage password wiped %d times, %v", wiped, err)
	}

	if err := a.SetWipePassword(""); err != nil {
		t.Fatal(err)
	}
	if is, err := a.isWipePassword(context.Background(), "burn"); is || err != nil {
		t.Errorf("removed, it's still the wipe password: %v, %v", is, err)
	}
}

func TestWipeErasesKagesData(t *testing.T) {
	keyring.MockInit()
	for _, err := range []error{
		config.SetStorageKeyringPassword("secret"), config.SetKeyringPassword("me@example.com", "pw"),
		keyring.Set("another app", "me@example.com", "theirs"),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	root := t.TempDir()
	d := localData{
		dir: filepath.Join(root, "config"), cfgPath: filepath.Join(root, "config", "config.toml"),
		cacheDir: filepath.Join(root, "cache", "kage"), attachmentsDir: filepath.Join(root, "Pictures"),
		tempDir: filepath.Join(root, "tmp"), accounts: []string{"me@example.com"}, useKeyring: true,
	}
	write := func(path string) {
		t.Helper()
		path = filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("private"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	erased := []string{
		"config/kage.db", "config/kage.db-wal", "config/kage.db-shm", "config/state.toml", "config/contacts.kbx",
		"config/debug.log", "config/xml.log", "config/.state.toml.tmp123", "cache/kage/caps.json", "cache/kage/avatars/x.png",
		"Pictures/bob@example.com/0123456789abcdef-cat.jpg", "tmp/kage-paste-1.txt", "tmp/kage-clipboard-1.png", "tmp/kage-captcha-1.png",
	}
	kept := []string{"dotfiles/config.toml", "config/notes.txt", "cache/other/file", "Pictures/holiday.jpg", "Pictures/2024/beach.jpg", "tmp/other"}
	for _, f := range append(erased, kept...) {
		write(f)
	}
	// Its content is overwritten, not only its name removed.
	hard := filepath.Join(root, "db-blocks")
	if err := os.Link(filepath.Join(d.dir, "kage.db"), hard); err != nil {
		t.Skip("no hard links here:", err)
	}
	if err := os.Symlink(filepath.Join(root, "dotfiles", "config.toml"), d.cfgPath); err != nil {
		t.Fatal(err)
	}

	if err := d.wipe(); err != nil {
		t.Fatal(err)
	}
	for _, f := range append(erased, "config/config.toml", "cache/kage") {
		if _, err := os.Lstat(filepath.Join(root, f)); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s is left: %v", f, err)
		}
	}
	for _, f := range kept {
		if got, err := os.ReadFile(filepath.Join(root, f)); err != nil || string(got) != "private" {
			t.Errorf("%s, not kage's: %q, %v", f, got, err)
		}
	}
	if got, err := os.ReadFile(hard); err != nil || string(got) == "private" {
		t.Errorf("the database's content is still on disk: %q, %v", got, err)
	}
	if _, found, err := config.StorageKeyringPassword(); found || err != nil {
		t.Errorf("the storage password is still in the keyring: %v", err)
	}
	if _, err := keyring.Get("kage", "me@example.com"); !errors.Is(err, keyring.ErrNotFound) {
		t.Errorf("the account's password is still in the keyring: %v", err)
	}
	if got, _ := keyring.Get("another app", "me@example.com"); got != "theirs" {
		t.Error("another app's password is gone")
	}
	// Again, with nothing there.
	if err := d.wipe(); err != nil {
		t.Errorf("wiping nothing: %v", err)
	}
}
