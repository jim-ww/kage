package gpg

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// genTestKey generates a throwaway EdDSA/Curve25519 keypair in homeDir
// (a fresh keyring), returning its fingerprint.
func genTestKey(t *testing.T, homeDir string) string {
	t.Helper()
	script := filepath.Join(homeDir, "keygen")
	if err := os.WriteFile(script, []byte(`%no-protection
Key-Type: EDDSA
Key-Curve: ed25519
Subkey-Type: ECDH
Subkey-Curve: cv25519
Name-Real: Test User
Name-Email: test@example.com
Expire-Date: 0
%commit
`), 0o600); err != nil {
		t.Fatalf("writing keygen script: %v", err)
	}

	cmd := exec.Command("gpg", "--batch", "--gen-key", script)
	cmd.Env = append(os.Environ(), "GNUPGHOME="+homeDir)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("gpg --gen-key: %v\n%s", err, out)
	}

	listCmd := exec.Command("gpg", "--batch", "--list-keys", "--with-colons")
	listCmd.Env = append(os.Environ(), "GNUPGHOME="+homeDir)
	out, err := listCmd.Output()
	if err != nil {
		t.Fatalf("gpg --list-keys: %v", err)
	}
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Split(line, ":")
		if len(fields) > 9 && fields[0] == "fpr" {
			return fields[9]
		}
	}
	t.Fatal("couldn't find generated key's fingerprint")
	return ""
}

func withGNUPGHOME(t *testing.T, dir string) {
	t.Helper()
	orig := os.Getenv("GNUPGHOME")
	os.Setenv("GNUPGHOME", dir)
	t.Cleanup(func() { os.Setenv("GNUPGHOME", orig) })
}

func TestExportImportRoundTrip(t *testing.T) {
	srcHome := t.TempDir()
	withGNUPGHOME(t, srcHome)
	fpr := genTestKey(t, srcHome)

	e := Encrypter{}
	data, err := e.Export(fpr)
	if err != nil {
		t.Fatalf("export: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("exported no data")
	}

	// Import into a second, empty keyring — simulating a peer receiving it.
	dstHome := t.TempDir()
	withGNUPGHOME(t, dstHome)
	if err := e.Import(data, fpr); err != nil {
		t.Fatalf("import: %v", err)
	}
	if out, err := exec.Command("gpg", "--batch", "--list-keys", fpr).CombinedOutput(); err != nil {
		t.Fatalf("key not found after import: %v\n%s", err, out)
	}

	// A mismatched expected fingerprint must be rejected.
	if err := e.Import(data, "0000000000000000000000000000000000000A"); err == nil {
		t.Fatal("expected fingerprint mismatch to be rejected")
	}
}

// TestImportMismatchLeavesKeyringAlone: a key announced under another
// fingerprint is refused before it's imported.
func TestImportMismatchLeavesKeyringAlone(t *testing.T) {
	srcHome := t.TempDir()
	withGNUPGHOME(t, srcHome)
	fpr := genTestKey(t, srcHome)
	e := Encrypter{}
	data, err := e.Export(fpr)
	if err != nil {
		t.Fatalf("export: %v", err)
	}

	withGNUPGHOME(t, t.TempDir())
	if err := e.Import(data, "0000000000000000000000000000000000000A"); err == nil {
		t.Fatal("mismatched key imported")
	}
	if out, err := exec.Command("gpg", "--batch", "--list-keys", fpr).CombinedOutput(); err == nil {
		t.Fatalf("mismatched key landed in the keyring:\n%s", out)
	}
}

// TestImportedKeysKeptApart checks imported keys stay out of the user's
// keyring, readable by them only, and are used as those in it are, also
// when a key is in both.
func TestImportedKeysKeptApart(t *testing.T) {
	aliceHome, bobHome := t.TempDir(), t.TempDir()
	aliceFpr := genTestKeyUID(t, aliceHome, "xmpp:alice@example.org")
	bobFpr := genTestKeyUID(t, bobHome, "xmpp:bob@example.org")
	alice := Encrypter{Imported: filepath.Join(t.TempDir(), "contacts.kbx")}
	bob := Encrypter{Imported: filepath.Join(t.TempDir(), "contacts.kbx")}

	withGNUPGHOME(t, aliceHome)
	aliceKey, err := alice.Export(aliceFpr)
	if err != nil {
		t.Fatalf("with nothing imported yet: %v", err)
	}
	withGNUPGHOME(t, bobHome)
	bobKey, err := bob.Export(bobFpr)
	if err != nil {
		t.Fatal(err)
	}
	if err := bob.Import(aliceKey, aliceFpr); err != nil {
		t.Fatal(err)
	}
	fromBob, err := bob.SignEncrypt([]byte("hello"), bobFpr, []string{aliceFpr})
	if err != nil {
		t.Fatalf("encrypting to an imported key: %v", err)
	}

	withGNUPGHOME(t, aliceHome)
	if alice.Has(bobFpr) {
		t.Error("bob's key is there before it's imported")
	}
	var unknown *UnknownSignerError
	if _, err := alice.DecryptVerify(fromBob); !errors.As(err, &unknown) {
		t.Fatalf("without bob's key: %v, want an UnknownSignerError", err)
	}
	if err := alice.Import(bobKey, bobFpr); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(alice.Imported)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Errorf("the imported keys have mode %o, want 600", got)
	}
	if (Encrypter{}).Has(bobFpr) {
		t.Error("bob's key landed in the user's own keyring")
	}
	check := func(when string) {
		t.Helper()
		if v, err := alice.DecryptVerify(fromBob); err != nil || v.Signer != bobFpr {
			t.Errorf("%s: reading bob's message: %+v, %v", when, v, err)
		}
		if uids, err := alice.UserIDs(bobFpr); err != nil || len(uids) == 0 || uids[0] != "xmpp:bob@example.org" {
			t.Errorf("%s: bob's User IDs = %q, %v", when, uids, err)
		}
		if _, err := alice.SignEncrypt([]byte("hi"), aliceFpr, []string{bobFpr}); err != nil {
			t.Errorf("%s: writing to bob: %v", when, err)
		}
	}
	check("imported")
	if err := (Encrypter{}).Import(bobKey, bobFpr); err != nil {
		t.Fatal(err)
	}
	check("in the user's keyring too")
}

// TestRevocationInOwnKeyring: a contact's key the user's own keyring has as
// revoked is neither accepted nor written to, whichever copy came first.
func TestRevocationInOwnKeyring(t *testing.T) {
	aliceHome, bobHome := t.TempDir(), t.TempDir()
	aliceFpr := genTestKeyUID(t, aliceHome, "xmpp:alice@example.org")
	bobFpr := genTestKeyUID(t, bobHome, "xmpp:bob@example.org")
	own := Encrypter{}
	must := func(data []byte, err error) []byte {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return data
	}

	withGNUPGHOME(t, aliceHome)
	aliceKey := must(own.Export(aliceFpr))
	withGNUPGHOME(t, bobHome)
	bobKey := must(own.Export(bobFpr))
	if err := own.Import(aliceKey, aliceFpr); err != nil {
		t.Fatal(err)
	}
	fromBob := must(own.SignEncrypt([]byte("hello"), bobFpr, []string{aliceFpr}))
	revokeTestKey(t, bobHome, bobFpr)
	revoked := must(own.Export(bobFpr))
	withGNUPGHOME(t, aliceHome)

	refused := func(when string, e Encrypter) {
		t.Helper()
		if v, err := e.DecryptVerify(fromBob); err == nil || !strings.Contains(err.Error(), "REVKEYSIG") {
			t.Errorf("%s: reading bob's message: %+v, %v, want it refused as by a revoked key", when, v, err)
		}
		if _, err := e.SignEncrypt([]byte("hi"), aliceFpr, []string{bobFpr}); err == nil || !strings.Contains(err.Error(), "Unusable public key") {
			t.Errorf("%s: writing to bob: %v, want his key refused", when, err)
		}
	}

	before := Encrypter{Imported: filepath.Join(t.TempDir(), "contacts.kbx")}
	if err := before.Import(bobKey, bobFpr); err != nil {
		t.Fatal(err)
	}
	if v, err := before.DecryptVerify(fromBob); err != nil || v.Signer != bobFpr {
		t.Fatalf("before it's revoked: %+v, %v", v, err)
	}
	if err := own.Import(revoked, bobFpr); err != nil {
		t.Fatal(err)
	}
	refused("revoked after kage has it", before)

	after := Encrypter{Imported: filepath.Join(t.TempDir(), "contacts.kbx")}
	carolHome := t.TempDir()
	carolFpr := genTestKeyUID(t, carolHome, "xmpp:carol@example.org")
	withGNUPGHOME(t, carolHome)
	carolKey := must(own.Export(carolFpr))
	withGNUPGHOME(t, aliceHome)
	if err := after.Import(carolKey, carolFpr); err != nil {
		t.Fatalf("a key the user's keyring doesn't have: %v", err)
	}
	if err := after.Import(bobKey, bobFpr); err != nil {
		t.Fatal(err)
	}
	refused("revoked before kage has it", after)

	for _, e := range []Encrypter{before, after} {
		info, err := os.Stat(e.Imported)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != 0o600 {
			t.Errorf("the imported keys have mode %o, want 600", got)
		}
	}
	if own.Has(carolFpr) {
		t.Error("carol's key landed in the user's own keyring")
	}
}

// TestOwnKeyNotImported: a copy of a key the user has the secret of isn't
// kept, so that it never stands in for theirs once they change it.
func TestOwnKeyNotImported(t *testing.T) {
	home := t.TempDir()
	fpr := genTestKeyUID(t, home, "xmpp:alice@example.org")
	withGNUPGHOME(t, home)
	e := Encrypter{Imported: filepath.Join(t.TempDir(), "contacts.kbx")}
	key, err := e.Export(fpr)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Import(key, fpr); err != nil {
		t.Fatal(err)
	}
	if exists(e.Imported) {
		t.Error("the user's own key was imported")
	}
}

func TestDefaultSecretKeyID(t *testing.T) {
	withGNUPGHOME(t, t.TempDir())

	if _, err := DefaultSecretKeyID(); err == nil {
		t.Fatal("expected an error with zero secret keys")
	}

	fpr := genTestKey(t, os.Getenv("GNUPGHOME"))
	got, err := DefaultSecretKeyID()
	if err != nil {
		t.Fatalf("DefaultSecretKeyID with exactly one key: %v", err)
	}
	if got != fpr {
		t.Fatalf("got %q, want %q", got, fpr)
	}

	genTestKey(t, os.Getenv("GNUPGHOME")) // second key -> now ambiguous
	if _, err := DefaultSecretKeyID(); err == nil {
		t.Fatal("expected an error with multiple secret keys and no default-key configured")
	}
}

// revokeTestKey revokes the key fpr in homeDir, which GNUPGHOME must be.
func revokeTestKey(t *testing.T, homeDir, fpr string) {
	t.Helper()
	cert, err := os.ReadFile(filepath.Join(homeDir, "openpgp-revocs.d", fpr+".rev"))
	if err != nil {
		t.Fatal(err)
	}
	// gpg puts a colon there against importing it by accident.
	cert = []byte(strings.Replace(string(cert), ":-----BEGIN", "-----BEGIN", 1))
	if _, err := (Encrypter{}).run(cert, "--batch", "--import"); err != nil {
		t.Fatal(err)
	}
}

// TestSecretKeyFingerprint: a key named in any way gpg takes, in gpg.conf's
// default-key too, is known by its whole fingerprint, and one that several
// or none have isn't guessed.
func TestSecretKeyFingerprint(t *testing.T) {
	home := t.TempDir()
	withGNUPGHOME(t, home)
	alice := genTestKeyUID(t, home, "Alice Smith <alice@example.org>")
	genTestKeyUID(t, home, "Alice Jones <jones@example.org>")
	genTestKeyUID(t, home, "Mallory <malice@example.org>")
	bare := genTestKeyUID(t, home, "xmpp:kim@example.org")
	genTestKeyUID(t, home, "xmpp:kim@example.org.uk")
	old := genTestKeyUID(t, home, "Old <old@example.org>")
	if out, err := exec.Command("gpg", "--batch", "--passphrase", "", "--quick-add-uid", old, "Alice Smith <alice@example.org>").CombinedOutput(); err != nil {
		t.Fatalf("gpg --quick-add-uid: %v\n%s", err, out)
	}
	revokeTestKey(t, home, old)
	listed, err := exec.Command("gpg", "--batch", "--list-keys", "--with-colons", alice).Output()
	if err != nil {
		t.Fatal(err)
	}
	_, sub, _ := strings.Cut(string(listed), "\nsub:")
	subkey := strings.Split(sub, ":")[3] // its key id
	var spaced []string
	for i := 0; i < len(alice); i += 4 {
		spaced = append(spaced, alice[i:i+4])
	}

	for _, tc := range []struct{ name, key, want string }{
		{"fingerprint", alice, alice},
		{"lower case", strings.ToLower(alice), alice},
		{"spaced", strings.Join(spaced, " "), alice},
		{"long id", alice[24:], alice},
		{"short id", "0x" + alice[32:], alice},
		{"subkey", subkey, alice},
		{"address", "alice@example.org", alice},
		{"address within an address", "xmpp:kim@example.org", bare},
		{"several addresses", "example.org", ""},
		{"name", "Alice Smith", alice},
		{"several", "Alice", ""},
		{"unknown", "bob@example.org", ""},
		{"revoked", old, ""},
		{"an option", "--version", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := SecretKeyFingerprint(tc.key)
			if got != tc.want || (err == nil) != (tc.want != "") {
				t.Errorf("%q is %q, %v; want %q", tc.key, got, err, tc.want)
			}
			if err := os.WriteFile(filepath.Join(home, "gpg.conf"), []byte("default-key \""+tc.key+"\"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			defer os.Remove(filepath.Join(home, "gpg.conf"))
			got, err = DefaultSecretKeyID()
			if got != tc.want || (err == nil) != (tc.want != "") {
				t.Errorf("default-key %q is %q, %v; want %q", tc.key, got, err, tc.want)
			}
		})
	}
}

// genTestKeyUID generates a key with User ID uid in homeDir, returning its
// fingerprint.
func genTestKeyUID(t *testing.T, homeDir, uid string) string {
	t.Helper()
	cmd := exec.Command("gpg", "--batch", "--passphrase", "", "--quick-gen-key", uid, "future-default", "default", "never")
	cmd.Env = append(os.Environ(), "GNUPGHOME="+homeDir)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("gpg --quick-gen-key: %v\n%s", err, out)
	}
	cmd = exec.Command("gpg", "--batch", "--list-keys", "--with-colons", uid)
	cmd.Env = append(os.Environ(), "GNUPGHOME="+homeDir)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("gpg --list-keys: %v", err)
	}
	for _, line := range strings.Split(string(out), "\n") {
		if fields := strings.Split(line, ":"); len(fields) > 9 && fields[0] == "fpr" {
			return fields[9]
		}
	}
	t.Fatal("couldn't find generated key's fingerprint")
	return ""
}

func TestSignEncryptDecryptVerify(t *testing.T) {
	aliceHome, bobHome := t.TempDir(), t.TempDir()
	aliceFpr := genTestKeyUID(t, aliceHome, "xmpp:alice@example.org")
	bobFpr := genTestKeyUID(t, bobHome, "xmpp:bob@example.org")
	e := Encrypter{}

	withGNUPGHOME(t, bobHome)
	bobKey, err := e.Export(bobFpr)
	if err != nil {
		t.Fatal(err)
	}
	withGNUPGHOME(t, aliceHome)
	if err := e.Import(bobKey, bobFpr); err != nil {
		t.Fatal(err)
	}
	aliceKey, err := e.Export(aliceFpr)
	if err != nil {
		t.Fatal(err)
	}
	ct, err := e.SignEncrypt([]byte("hello"), aliceFpr, []string{bobFpr})
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(ct, []byte("-----BEGIN")) {
		t.Fatal("ciphertext is armored, want raw bytes")
	}
	// Encrypted to self too.
	if v, err := e.DecryptVerify(ct); err != nil || string(v.Plaintext) != "hello" || v.Signer != aliceFpr {
		t.Fatalf("alice reading her own: %+v, %v", v, err)
	}

	withGNUPGHOME(t, bobHome)
	var unknown *UnknownSignerError
	if _, err := e.DecryptVerify(ct); !errors.As(err, &unknown) {
		t.Fatalf("without alice's key: %v, want an UnknownSignerError", err)
	}
	if err := e.Import(aliceKey, aliceFpr); err != nil {
		t.Fatal(err)
	}
	v, err := e.DecryptVerify(ct)
	if err != nil || string(v.Plaintext) != "hello" || v.Signer != aliceFpr {
		t.Fatalf("bob reading it: %+v, %v", v, err)
	}
	if uids, err := e.UserIDs(aliceFpr); err != nil || len(uids) != 1 || uids[0] != "xmpp:alice@example.org" {
		t.Fatalf("alice's User IDs = %q, %v", uids, err)
	}

	// Compressed, a small message can hold any amount.
	bomb, err := e.SignEncrypt(make([]byte, 4*maxDecrypted), bobFpr, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.DecryptVerify(bomb); !errors.Is(err, errTooLong) {
		t.Fatalf("a %d byte message of %d bytes: %v, want errTooLong", len(bomb), 4*maxDecrypted, err)
	}

	// Encrypted, unsigned.
	unsigned, err := e.run([]byte("hello"), "--batch", "--trust-model", "always", "--encrypt", "-r", bobFpr)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.DecryptVerify(unsigned); !errors.Is(err, ErrNotSigned) {
		t.Fatalf("unsigned: %v, want ErrNotSigned", err)
	}
	// Signed, unencrypted.
	signed, err := e.run([]byte("hello"), "--batch", "--local-user", bobFpr, "--sign")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.DecryptVerify(signed); !errors.Is(err, ErrNotSigned) {
		t.Fatalf("unencrypted: %v, want ErrNotSigned", err)
	}
	// Tampered with.
	bad := bytes.Clone(ct)
	bad[len(bad)-10] ^= 0xff
	if _, err := e.DecryptVerify(bad); err == nil {
		t.Fatal("tampered message read")
	}
}
