// Package gpg shells out to the system gpg binary for OpenPGP for XMPP
// (XEP-0373), reusing the user's existing keyring and gpg-agent for
// passphrases.
package gpg

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Encrypter shells out to gpg for signing, encryption and decryption.
type Encrypter struct {
	// Timeout bounds each gpg invocation. Defaults to 10s if zero.
	Timeout time.Duration

	// Imported is the absolute path of the keyring Import puts keys in and
	// the rest looks in too, next to the user's own; "" for the user's own.
	// A gpg set to use-keyboxd ignores it, and keeps them with the user's.
	Imported string
}

// keyrings are the options naming e.Imported, once there is one, and the
// user's own keyring. gpg takes a key from the first that has it, and either
// copy may be the older: e.Imported goes first, with the user's merged in.
func (e Encrypter) keyrings() []string {
	if e.Imported == "" || !exists(e.Imported) {
		return nil
	}
	own := ownKeyrings()
	if err := e.mergeOwn(own); err != nil {
		slog.Warn("updating contacts' keys from the user's keyring", "err", err)
	}
	args := []string{"--no-default-keyring", "--keyring", e.Imported}
	for _, path := range own {
		args = append(args, "--keyring", path)
	}
	return args
}

// ownKeyrings are the files of the user's own keyring that exist.
func ownKeyrings() []string {
	var own []string
	for _, name := range []string{"pubring.kbx", "pubring.gpg"} {
		if path := filepath.Join(gnupgHome(), name); exists(path) {
			own = append(own, path)
		}
	}
	return own
}

// merged is, by Encrypter.Imported, the version of the user's own keyring
// whose keys were merged into it. Its lock is held while adding to one.
var merged = struct {
	sync.Mutex
	from map[string]string
}{from: map[string]string{}}

// mergeOwn updates the keys in e.Imported with the user's copies of them, a
// revocation or a later expiry, say, if the user's keyring changed since.
func (e Encrypter) mergeOwn(own []string) error {
	merged.Lock()
	defer merged.Unlock()
	version := keyringVersion(own)
	if merged.from[e.Imported] == version {
		return nil
	}
	listing, err := e.run(nil, "--no-default-keyring", "--keyring", e.Imported, "--batch", "--list-keys", "--with-colons")
	if err != nil {
		return fmt.Errorf("listing imported keys: %w", err)
	}
	if fprs := primaryFingerprints(listing); len(fprs) > 0 {
		copies, err := e.run(nil, append([]string{"--batch", "--export"}, fprs...)...)
		if err != nil {
			return fmt.Errorf("exporting the user's copies: %w", err)
		}
		if len(copies) > 0 {
			if err := e.add(copies); err != nil {
				return err
			}
		}
	}
	merged.from[e.Imported] = version
	return nil
}

// keyringVersion changes whenever one of the files at paths does.
func keyringVersion(paths []string) string {
	var b strings.Builder
	for _, path := range paths {
		if info, err := os.Stat(path); err == nil {
			fmt.Fprintln(&b, path, info.Size(), info.ModTime().UnixNano())
		}
	}
	return b.String()
}

// add imports the keys in data into e.Imported, or the user's own keyring.
// gpg merges a key that's there already.
func (e Encrypter) add(data []byte) error {
	args := []string{"--batch", "--yes", "--import"}
	if e.Imported == "" {
		_, err := e.run(data, args...)
		return err
	}
	if _, err := e.run(data, append([]string{"--no-default-keyring", "--keyring", e.Imported}, args...)...); err != nil {
		return err
	}
	// gpg has everyone read it: it says who the user talks to.
	if err := os.Chmod(e.Imported, 0o600); err != nil && !errors.Is(err, fs.ErrNotExist) {
		slog.Warn("keeping other users off the imported keys", "path", e.Imported, "err", err)
	}
	return nil
}

// addNew is add for a key the user's keyring may have a copy of, not merged
// into e.Imported yet.
func (e Encrypter) addNew(data []byte) error {
	merged.Lock()
	defer merged.Unlock()
	delete(merged.from, e.Imported)
	return e.add(data)
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// gnupgHome is the folder gpg keeps its files in, "" if unknown.
func gnupgHome() string {
	if home := os.Getenv("GNUPGHOME"); home != "" {
		return home
	}
	h, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(h, ".gnupg")
}

func (e Encrypter) timeout() time.Duration {
	if e.Timeout > 0 {
		return e.Timeout
	}
	return 10 * time.Second
}

// ErrNotSigned is a message that isn't signed, or isn't encrypted, where
// XEP-0373 §3.1 has both.
var ErrNotSigned = errors.New("not signed and encrypted")

// ErrSignerExpired is a signature by a key that has expired, going by the
// copy in the keyrings.
var ErrSignerExpired = errors.New("signed by an expired key")

// UnknownSignerError is a signature by a key not in the keyring.
type UnknownSignerError struct {
	// KeyID is the signing key's id or fingerprint, as gpg reports it.
	KeyID string
}

func (e *UnknownSignerError) Error() string {
	return "signed by unknown key " + e.KeyID
}

// Verified is a decrypted message and who signed it.
type Verified struct {
	Plaintext []byte
	// Signer is the fingerprint of the primary key whose (sub)key made
	// the signature.
	Signer string
}

// SignEncrypt signs plaintext with signer's key and encrypts it to
// recipients and to signer itself, as raw OpenPGP bytes (XEP-0373 §3.1).
func (e Encrypter) SignEncrypt(plaintext []byte, signer string, recipients []string) ([]byte, error) {
	if signer == "" {
		return nil, fmt.Errorf("gpg: no key of our own configured to sign with")
	}
	args := append(e.keyrings(), "--batch", "--yes", "--trust-model", "always", "--local-user", signer, "--sign", "--encrypt", "-r", signer)
	for _, r := range recipients {
		args = append(args, "-r", r)
	}
	out, err := e.run(plaintext, args...)
	if err != nil {
		return nil, fmt.Errorf("gpg sign and encrypt: %w", err)
	}
	return out, nil
}

// DecryptVerify decrypts ciphertext, which has to be encrypted and signed
// with a version 4 (or later) signature (XEP-0373 §3.1, §6.1), and says
// who signed it. A signature by a key not in the keyring is an
// UnknownSignerError, one by an expired key ErrSignerExpired.
func (e Encrypter) DecryptVerify(ciphertext []byte) (Verified, error) {
	out, status, err := e.runStatus(ciphertext, append(e.keyrings(), "--batch", "--yes", "--trust-model", "always", "--status-fd", "2", "--decrypt")...)
	decrypted, signer := false, ""
	for _, line := range status {
		f := strings.Fields(line)
		switch f[0] {
		case "DECRYPTION_OKAY":
			decrypted = true
		case "ERRSIG":
			if len(f) > 6 && f[6] == "9" {
				id := f[1]
				if len(f) > 7 {
					id = f[7] // its fingerprint
				}
				return Verified{}, &UnknownSignerError{KeyID: id}
			}
		case "NO_PUBKEY":
			if len(f) > 1 {
				return Verified{}, &UnknownSignerError{KeyID: f[1]}
			}
		case "EXPKEYSIG":
			return Verified{}, ErrSignerExpired
		case "BADSIG", "EXPSIG", "REVKEYSIG":
			return Verified{}, fmt.Errorf("gpg: bad signature (%s)", f[0])
		case "VALIDSIG":
			if len(f) < 11 {
				continue
			}
			if v, convErr := strconv.Atoi(f[5]); convErr != nil || v < 4 {
				return Verified{}, fmt.Errorf("gpg: version %s signature", f[5])
			}
			signer = f[10]
		}
	}
	if err != nil {
		return Verified{}, fmt.Errorf("gpg decrypt: %w", err)
	}
	if !decrypted || signer == "" {
		return Verified{}, ErrNotSigned
	}
	return Verified{Plaintext: out, Signer: signer}, nil
}

// UserIDs are the User IDs of fingerprint's key in the keyrings that
// aren't revoked.
func (e Encrypter) UserIDs(fingerprint string) ([]string, error) {
	out, err := command(context.Background(), append(e.keyrings(), "--batch", "--list-keys", "--with-colons", fingerprint)...).Output()
	if err != nil {
		return nil, fmt.Errorf("listing key %s: %w", fingerprint, err)
	}
	var uids []string
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Split(line, ":")
		if len(fields) > 9 && fields[0] == "uid" && fields[1] != "r" {
			uids = append(uids, unescapeColons(fields[9]))
		}
	}
	return uids, nil
}

// unescapeColons undoes the \xNN escaping of --with-colons fields.
func unescapeColons(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) && s[i+1] == 'x' {
			if v, err := strconv.ParseUint(s[i+2:i+4], 16, 8); err == nil {
				b.WriteByte(byte(v))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// DefaultSecretKeyID picks a key ID to use when none is configured: the
// keyring's configured default-key (gpg.conf) if set, otherwise the sole
// secret key if there's exactly one. Returns an error (never guesses) if
// there are zero or multiple candidates and no default-key is configured —
// callers should treat that as "couldn't auto-detect", not a hard failure.
func DefaultSecretKeyID() (string, error) {
	if key := defaultKeyFromConf(); key != "" {
		return SecretKeyFingerprint(key)
	}

	fprs, err := listSecretKeyFingerprints("")
	if err != nil {
		return "", err
	}
	switch len(fprs) {
	case 0:
		return "", fmt.Errorf("no secret keys found in the local gpg keyring")
	case 1:
		return fprs[0], nil
	default:
		return "", fmt.Errorf("%d secret keys found; set gpg_key_id explicitly to pick one", len(fprs))
	}
}

// IsFingerprint reports whether key is a whole fingerprint (v5's is the
// longer one), the only name contacts can fetch a key by (XEP-0373 §4.1).
func IsFingerprint(key string) bool {
	raw, err := hex.DecodeString(key)
	return err == nil && (len(raw) == 20 || len(raw) == 32)
}

// SecretKeyFingerprint is the primary fingerprint of the one secret key that
// key names in any way gpg takes: a key id, an address, a subkey, a spaced
// fingerprint.
func SecretKeyFingerprint(key string) (string, error) {
	fprs, err := listSecretKeyFingerprints(key)
	if len(fprs) > 1 && strings.Contains(key, "@") && !strings.ContainsAny(key, "<> ") {
		// gpg takes an address for any part of one: alice@ is in malice@ too.
		for _, uid := range []string{"<" + key + ">", "=" + key} {
			if exact, _ := listSecretKeyFingerprints(uid); len(exact) > 0 {
				fprs = exact
				break
			}
		}
	}
	var exit *exec.ExitError
	switch {
	case err != nil && !errors.As(err, &exit):
		return "", err
	case len(fprs) == 0:
		return "", fmt.Errorf("no usable secret key found for %q", key)
	case len(fprs) > 1:
		return "", fmt.Errorf("%d secret keys found for %q: give the fingerprint of one", len(fprs), key)
	}
	return fprs[0], nil
}

// defaultKeyFromConf reads gpg.conf's "default-key" directive, if set.
// Returns "" if there's no gpg.conf or no such directive — not an error,
// since most keyrings don't set one.
func defaultKeyFromConf() string {
	data, err := os.ReadFile(filepath.Join(gnupgHome(), "gpg.conf"))
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		// The rest of the line: a User ID or a fingerprint may have spaces.
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[0] == "default-key" {
			return strings.Trim(strings.Join(fields[1:], " "), `"`)
		}
	}
	return ""
}

// listSecretKeyFingerprints returns the primary-key fingerprint of every
// usable secret key in the keyring that query names, "" for all. A "sec"
// record is followed by its "fpr" one; subkeys ("ssb") have their own, which
// are skipped: contacts know a key by its primary fingerprint.
func listSecretKeyFingerprints(query string) ([]string, error) {
	args := []string{"--batch", "--list-secret-keys", "--with-colons"}
	if query != "" {
		args = append(args, "--", query)
	}
	out, err := command(context.Background(), args...).Output()
	if err != nil {
		return nil, fmt.Errorf("listing secret keys: %w", err)
	}

	var fprs []string
	expectFpr := false
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Split(line, ":")
		switch fields[0] {
		case "sec":
			// Not one that can't sign: invalid, disabled, revoked, expired.
			expectFpr = len(fields) > 1 && !slices.Contains([]string{"i", "d", "r", "e"}, fields[1])
		case "fpr":
			if expectFpr && len(fields) > 9 {
				fprs = append(fprs, fields[9])
			}
			expectFpr = false
		default:
			expectFpr = false
		}
	}
	return fprs, nil
}

// Export returns fingerprint's raw (not armored) OpenPGP transferable public
// key, suitable for base64-encoding into a XEP-0373 <pubkey/> PEP item.
func (e Encrypter) Export(fingerprint string) ([]byte, error) {
	out, err := e.run(nil, "--batch", "--export", fingerprint)
	if err != nil {
		return nil, fmt.Errorf("gpg export: %w", err)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("gpg export: no key found for %s", fingerprint)
	}
	return out, nil
}

// Import imports a raw (not armored) OpenPGP transferable public key — as
// fetched from a peer's PEP node — into e.Imported, then verifies
// expectedFingerprint actually landed there. The fingerprint check matters:
// gpg will happily import whatever key is in the data regardless of what
// node it came from, so without it a key published under the wrong
// fingerprint would silently get used instead of detected as a mismatch.
// The data is read without touching the keyring first, and imported only
// if it's exactly that one key: a mismatch never lands in the keyring.
// A key the user has the secret of isn't imported: theirs is the original.
func (e Encrypter) Import(data []byte, expectedFingerprint string) error {
	shown, err := e.run(data, "--batch", "--with-colons", "--show-keys")
	if err != nil {
		return fmt.Errorf("gpg import: reading key: %w", err)
	}
	primaries := primaryFingerprints(shown)
	if len(primaries) != 1 || !strings.EqualFold(primaries[0], expectedFingerprint) {
		return fmt.Errorf("gpg import: key data holds %v, not %s alone", primaries, expectedFingerprint)
	}
	if _, err := e.run(nil, "--batch", "--list-secret-keys", expectedFingerprint); err == nil {
		return nil
	}
	if err := e.addNew(data); err != nil {
		return fmt.Errorf("gpg import: %w", err)
	}
	fprs, err := e.listKeyFingerprints(expectedFingerprint)
	if err != nil {
		return fmt.Errorf("gpg import: verifying: %w", err)
	}
	for _, fpr := range fprs {
		if fpr == expectedFingerprint {
			return nil
		}
	}
	return fmt.Errorf("gpg import: imported key's fingerprint doesn't match expected %s", expectedFingerprint)
}

// Has reports whether fingerprint's public key is in the keyrings.
func (e Encrypter) Has(fingerprint string) bool {
	fprs, err := e.listKeyFingerprints(fingerprint)
	return err == nil && len(fprs) > 0
}

// CanEncryptTo are those of fingerprints, in upper case, whose keys in the
// keyrings can be encrypted to now: not revoked, expired or disabled, and
// with an encryption key that isn't either.
func (e Encrypter) CanEncryptTo(fingerprints []string) ([]string, error) {
	out, err := command(context.Background(), append(append(e.keyrings(), "--batch", "--list-keys", "--with-colons", "--"), fingerprints...)...).Output()
	// It fails if one isn't there, listing the others.
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		return nil, fmt.Errorf("listing keys: %w", err)
	}
	var usable []string
	can := false
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Split(line, ":")
		switch {
		case fields[0] == "pub" && len(fields) > 11:
			// In capitals is what the key as a whole can do now, D for disabled.
			can = strings.Contains(fields[11], "E") && !strings.Contains(fields[11], "D")
		case fields[0] == "fpr" && can && len(fields) > 9:
			usable = append(usable, strings.ToUpper(fields[9]))
			can = false // the next ones are its subkeys'
		}
	}
	return usable, nil
}

// primaryFingerprints is the primary keys' fingerprints in gpg's
// --with-colons key listing: an fpr record right after a pub one (one
// after a sub is a subkey's).
func primaryFingerprints(listing []byte) []string {
	var fprs []string
	prev := ""
	for _, line := range strings.Split(string(listing), "\n") {
		fields := strings.Split(line, ":")
		if fields[0] == "fpr" && prev == "pub" && len(fields) > 9 {
			fprs = append(fprs, fields[9])
		}
		if fields[0] != "" {
			prev = fields[0]
		}
	}
	return fprs
}

// listKeyFingerprints returns the fingerprint(s) of public keys matching
// query (a key ID, fingerprint, or email — anything gpg --list-keys accepts).
func (e Encrypter) listKeyFingerprints(query string) ([]string, error) {
	out, err := command(context.Background(), append(e.keyrings(), "--batch", "--list-keys", "--with-colons", query)...).Output()
	if err != nil {
		return nil, fmt.Errorf("listing keys: %w", err)
	}
	var fprs []string
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Split(line, ":")
		if len(fields) > 9 && fields[0] == "fpr" {
			fprs = append(fprs, fields[9])
		}
	}
	return fprs, nil
}

// command is gpg run with args. It never goes online: gpg.conf may have it
// fetch keys by itself, which would tell a key server, or a signature's
// writer, who's reading, and go around an account's proxy.
func command(ctx context.Context, args ...string) *exec.Cmd {
	return exec.CommandContext(ctx, "gpg", append([]string{"--disable-dirmngr"}, args...)...)
}

// run runs gpg with args, stdin as its input, returning its output.
func (e Encrypter) run(stdin []byte, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), e.timeout())
	defer cancel()

	slog.Debug("gpg: running", "args", args, "stdin_bytes", len(stdin), "timeout", e.timeout())
	start := time.Now()

	cmd := command(ctx, args...)
	cmd.Stdin = bytes.NewReader(stdin)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	slog.Debug("gpg: finished", "args", args, "elapsed", time.Since(start), "err", err)
	if err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return nil, fmt.Errorf("%w: %s", err, msg)
		}
		return nil, err
	}
	return stdout.Bytes(), nil
}

// maxDecrypted is the most a message may decrypt to: OpenPGP compresses, so
// a small one can hold any amount.
const maxDecrypted = 4 << 20

var errTooLong = errors.New("message too long")

// limitedBuffer keeps what's written until left runs out, then fails, which
// ends the command writing to it.
type limitedBuffer struct {
	buf  bytes.Buffer // not embedded: io.Copy would use its ReadFrom
	left int
	full bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if len(p) > b.left {
		b.full = true
		return 0, errTooLong
	}
	b.left -= len(p)
	return b.buf.Write(p)
}

// runStatus runs gpg with args like run, also returning its status lines
// (--status-fd 2 among args), without their "[GNUPG:] " prefix. Its output
// comes back even when gpg fails.
func (e Encrypter) runStatus(stdin []byte, args ...string) ([]byte, []string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), e.timeout())
	defer cancel()

	cmd := command(ctx, args...)
	cmd.Stdin = bytes.NewReader(stdin)
	stdout, stderr := limitedBuffer{left: maxDecrypted}, limitedBuffer{left: maxDecrypted}
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if stdout.full || stderr.full {
		return nil, nil, errTooLong
	}

	var status, messages []string
	for _, line := range strings.Split(stderr.buf.String(), "\n") {
		if rest, ok := strings.CutPrefix(line, "[GNUPG:] "); ok {
			if strings.TrimSpace(rest) != "" {
				status = append(status, rest)
			}
		} else if strings.TrimSpace(line) != "" {
			messages = append(messages, line)
		}
	}
	if err != nil && len(messages) > 0 {
		err = fmt.Errorf("%w: %s", err, strings.Join(messages, "\n"))
	}
	return stdout.buf.Bytes(), status, err
}

// IsLocked reports whether err, from Decrypt, is gpg-agent failing to unlock
// a secret key we have, rather than the message not being for us: gpg
// reports both as "No secret key", only the first after a "public key
// decryption failed" (no pinentry it could show, a cancelled one, ...).
func IsLocked(err error) bool {
	return err != nil && strings.Contains(err.Error(), "public key decryption failed")
}

// IsSignLocked reports whether err, from SignEncrypt, is gpg-agent failing
// to unlock our secret key (no pinentry it could show, a cancelled one,
// ...) rather than the key missing or unusable.
func IsSignLocked(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "signing failed: ") &&
		!strings.Contains(msg, "signing failed: No secret key") &&
		!strings.Contains(msg, "signing failed: Unusable secret key")
}

// UnlockCommand signs a probe with keyID, for gpg-agent to ask for its
// passphrase and cache it: run on a terminal, a tty pinentry prompts there
// (GPG_TTY tells gpg-agent which one).
func UnlockCommand(keyID string) *exec.Cmd {
	cmd := command(context.Background(), "--yes", "--armor", "--local-user", keyID, "--output", os.DevNull, "--sign")
	cmd.Stdin = strings.NewReader("kage unlock probe")
	cmd.Env = os.Environ()
	if tty, err := os.Readlink("/proc/self/fd/0"); err == nil && strings.HasPrefix(tty, "/dev/") {
		cmd.Env = append(cmd.Env, "GPG_TTY="+tty)
	}
	return cmd
}
