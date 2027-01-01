package config

import (
	"errors"
	"fmt"
	"os/exec"
	"strings"

	"github.com/zalando/go-keyring"
)

// keyringService is the Secret Service / OS keyring entry name under which
// account passwords may be stored (key: JID).
const keyringService = "kage"

// storageKeyringAccount is the keyring key ResolveStoragePassword checks
// under keyringService, distinct from any account JID.
const storageKeyringAccount = "local-storage"

// Account is an XMPP account; one table per account.
type Account struct {
	// JID is the account's address, like user@example.com.
	JID string `toml:"jid"`
	// Alias is a name shown in place of the JID.
	Alias string `toml:"alias,omitempty"`
	// PasswordCmd is a shell command printing the password.
	PasswordCmd string `toml:"password_cmd,omitempty"`
	// Password is the password itself, in plain text: prefer password_cmd
	// or the keyring.
	Password string `toml:"password,omitempty"`
	// Proxy is the SOCKS5 proxy this account goes through instead of the
	// one for all accounts, if there is one. Set for one account alone, the
	// others connect without.
	Proxy string `toml:"proxy,omitempty"`
	// GPGKeyID is your own GPG key: messages in GPG chats are signed with
	// it and encrypted to it too. Its fingerprint, or a key id or address
	// that only one of your keys has. It needs a User ID xmpp: and your
	// address.
	GPGKeyID string `toml:"gpg_key_id,omitempty"`
	// GPGPeers maps contacts' JIDs to the one GPG key fingerprint to
	// encrypt to, instead of the keys they announce. The primary
	// key's id of 16 digits will do; with a shorter one, a subkey's or an
	// address, their messages are still marked until you trust the key.
	GPGPeers map[string]string `toml:"gpg_peers,omitempty"`
	// OmemoPeers maps contacts' JIDs to the OMEMO version ("v1" or "v2")
	// to use with them when a chat's version isn't picked.
	OmemoPeers map[string]string `toml:"omemo_peers,omitempty"`
	// Status is the presence the account comes online with: "" (online),
	// "chat", "away", "xa" (extended away), "dnd" or "offline" (not
	// connected at all). One picked in kage is kept in state.toml, and
	// overrides this one.
	Status string `toml:"status,omitempty"`
}

// ResolvePassword returns the account's password, trying PasswordCmd first,
// then the plaintext Password field, and only then the OS keyring (unless
// useKeyring is false). PasswordCmd/Password are checked first because
// they're synchronous local reads with no failure mode worth waiting out;
// the keyring goes last since a missing Secret Service (headless boxes,
// sandboxes) can make keyring.Get block for many seconds over D-Bus before
// it gives up — not worth paying that cost when a faster method is already
// configured. Any keyring error (not found, no Secret Service running,
// etc.) just means no password was available.
func (a Account) ResolvePassword(useKeyring bool) (string, error) {
	if a.PasswordCmd != "" {
		out, err := exec.Command("sh", "-c", a.PasswordCmd).Output()
		if err != nil {
			return "", fmt.Errorf("running password_cmd for %s: %w", a.JID, err)
		}
		return strings.TrimSpace(string(out)), nil
	}

	if a.Password != "" {
		return a.Password, nil
	}

	if useKeyring {
		if pass, err := keyring.Get(keyringService, a.JID); err == nil {
			return pass, nil
		}
	}

	return "", fmt.Errorf("no password available for %s (keyring, password_cmd, and password are all unset)", a.JID)
}

// ResolveStoragePassword returns the password local message history is
// encrypted under at rest, trying StorageConfig.PasswordCmd, then the
// plaintext StorageConfig.Password, then the OS keyring (unless useKeyring is
// false) — same precedence as Account.ResolvePassword.
// configured is false (password always "", err always nil) when none of the
// three are set at all — that's a valid choice (local storage falls back to
// plaintext), not an error. configured true with a non-nil err means a
// password_cmd was set but actually failed to run.
func ResolveStoragePassword(cfg StorageConfig, useKeyring bool) (password string, configured bool, err error) {
	if cfg.PasswordCmd != "" {
		out, err := exec.Command("sh", "-c", cfg.PasswordCmd).Output()
		if err != nil {
			return "", true, fmt.Errorf("running storage password_cmd: %w", err)
		}
		return strings.TrimSpace(string(out)), true, nil
	}

	if cfg.Password != "" {
		return cfg.Password, true, nil
	}

	if useKeyring {
		if pass, err := keyring.Get(keyringService, storageKeyringAccount); err == nil {
			return pass, true, nil
		}
	}

	return "", false, nil
}

// SetStorageKeyringPassword stores password in the OS keyring for local
// storage encryption, under the same service/key ResolveStoragePassword
// looks it up from.
func SetStorageKeyringPassword(password string) error {
	return keyring.Set(keyringService, storageKeyringAccount, password)
}

// StorageKeyringPassword is the local-storage password in the OS keyring;
// found is false when there is none.
func StorageKeyringPassword() (password string, found bool, err error) {
	password, err = keyring.Get(keyringService, storageKeyringAccount)
	if errors.Is(err, keyring.ErrNotFound) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return password, true, nil
}

// ClearStorageKeyringPassword removes the local-storage password from the OS
// keyring, if it's there.
func ClearStorageKeyringPassword() error {
	return clearKeyring(storageKeyringAccount)
}

func clearKeyring(key string) error {
	if err := keyring.Delete(keyringService, key); err != nil && !errors.Is(err, keyring.ErrNotFound) {
		return err
	}
	return nil
}
