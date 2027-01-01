package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/pelletier/go-toml/v2"
	"github.com/zalando/go-keyring"

	"github.com/jim-ww/kage/ui"
)

// defaultConfigPath is config.toml in kage's own directory, or the one in
// ~/.config/kage if only that is there: versions up to 0.24 read it whatever
// $XDG_CONFIG_HOME is.
func defaultConfigPath() (string, error) {
	path, err := File("config.toml")
	if err != nil {
		return "", fmt.Errorf("finding kage's directory: %w", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		return path, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return path, nil
	}
	old := filepath.Join(home, ".config", "kage", "config.toml")
	if _, err := os.Stat(old); err != nil {
		return path, nil
	}
	return old, nil
}

// SetKeyringPassword stores password in the OS keyring for jid, under the
// same service/key ResolvePassword looks it up from.
func SetKeyringPassword(jid, password string) error {
	return keyring.Set(keyringService, jid, password)
}

// ClearKeyringPassword removes jid's password from the OS keyring, if it's
// there.
func ClearKeyringPassword(jid string) error {
	return clearKeyring(jid)
}

// ErrAccountExists is WriteAccount's error for a JID that's already
// configured.
var ErrAccountExists = errors.New("account is already added")

// WriteAccount appends acct to the [[accounts]] list in the config file at
// path, preserving any existing keybinds/theme/accounts already there.
// Creates the file if it doesn't exist. Refuses (ErrAccountExists) a JID
// that's already in the list - two accounts with one JID would fight over
// the same session and storage rows.
func WriteAccount(path string, acct Account) error {
	return updateConfigFile(path, func(cfg *Config) error {
		if hasAccount(cfg.Accounts, acct.JID) {
			return ErrAccountExists
		}
		cfg.Accounts = append(cfg.Accounts, acct)
		return nil
	})
}

// AccountExists reports whether jid is already configured in the config
// file at path - for refusing a duplicate before doing anything else about
// it (like registering it on the server).
func AccountExists(path, jid string) (bool, error) {
	cfg, err := loadOrEmpty(path)
	if err != nil {
		return false, err
	}
	return hasAccount(cfg.Accounts, jid), nil
}

// hasAccount compares bare JIDs case-insensitively, the way the server does
// (domains are case-insensitive, and localparts are case-folded by
// nodeprep/PRECIS for practically every account).
func hasAccount(accounts []Account, jid string) bool {
	bare := func(j string) string {
		j, _, _ = strings.Cut(strings.TrimSpace(j), "/")
		return j
	}
	for _, a := range accounts {
		if strings.EqualFold(bare(a.JID), bare(jid)) {
			return true
		}
	}
	return false
}

// RemoveAccount deletes the account matching jid from the [[accounts]] list
// in the config file at path, and the status chosen for it: added again, it
// starts online. Its chats stay pinned, muted, hidden or blocked, as its
// history is kept too. An error if the account isn't there.
func RemoveAccount(path, jid string) error {
	if err := forgetAccountStatus(path, jid); err != nil {
		return err
	}
	return updateConfigFile(path, func(cfg *Config) error {
		idx := -1
		for i, acct := range cfg.Accounts {
			if acct.JID == jid {
				idx = i
				break
			}
		}
		if idx == -1 {
			return fmt.Errorf("account %s not found in %s", jid, path)
		}
		cfg.Accounts = append(cfg.Accounts[:idx], cfg.Accounts[idx+1:]...)
		return nil
	})
}

// SetAccountGPGKeyID sets (or updates) the gpg_key_id field for the account
// matching jid in the config file at path, preserving everything else. A
// no-op if the account isn't found there.
func SetAccountGPGKeyID(path, jid, keyID string) error {
	return updateConfigFile(path, func(cfg *Config) error {
		for i, acct := range cfg.Accounts {
			if acct.JID == jid {
				cfg.Accounts[i].GPGKeyID = keyID
				return nil
			}
		}
		return fmt.Errorf("account %s not found in %s", jid, path)
	})
}

// SetAccountStatus sets (or updates) the status ("", "chat", "away", "xa",
// "dnd", or "offline") for jid in the state file next to path, preserving
// everything else - see State.AccountStatuses.
func SetAccountStatus(path, jid, status string) error {
	return updateStateFile(path, func(st *State) error {
		if st.AccountStatuses == nil {
			st.AccountStatuses = make(map[string]string)
		}
		// "" too: without an entry, config.toml's status applies.
		st.AccountStatuses[jid] = status
		return nil
	})
}

func forgetAccountStatus(path, jid string) error {
	return updateStateFile(path, func(st *State) error {
		delete(st.AccountStatuses, jid)
		return nil
	})
}

// DefaultProxy is the proxy the config file at path has for accounts without
// one of their own.
func DefaultProxy(path string) (string, error) {
	cfg, _, err := loadConfigFile(path)
	return cfg.Proxy, err
}

// StorageSettings is the [storage] table of the config file at path, as
// written there.
func StorageSettings(path string) (StorageConfig, error) {
	cfg, err := loadOrEmpty(path)
	return cfg.Storage, err
}

// SetStorageSettings writes s as the [storage] table of the config file at
// path.
func SetStorageSettings(path string, s StorageConfig) error {
	return updateConfigFile(path, func(cfg *Config) error {
		cfg.Storage = s
		return nil
	})
}

func loadOrEmpty(path string) (Config, error) {
	cfg, _, err := loadConfigFile(path)
	return cfg, err
}

// writeFileConfig strips any field equal to its default (see stripDefaults)
// before encoding, so config.toml only ever contains settings that differ
// from default.
func writeFileConfig(path string, cfg Config) error {
	stripDefaults(&cfg, defaultConfig())
	data, err := toml.Marshal(cfg)
	if err != nil {
		return fmt.Errorf("encoding config: %w", err)
	}
	return writeFileAtomic(path, data, 0o600)
}

// SetChatFlag adds or removes one chat from an account's list of chats with
// flag in the state file next to path. Each list is sorted and
// case-insensitively deduped.
func SetChatFlag(path, accountJID, chatAddress string, flag ui.ChatSetting, on bool) error {
	if accountJID == "" || chatAddress == "" {
		return fmt.Errorf("flagging a chat %s needs both an account and a chat address", flag)
	}
	return updateStateFile(path, func(st *State) error {
		lists := map[ui.ChatSetting]*map[string][]string{ui.ChatHidden: &st.HiddenChats, ui.ChatPinned: &st.PinnedChats, ui.ChatMuted: &st.MutedChats, ui.ChatBlockedLocally: &st.LocallyBlockedChats}
		list, ok := lists[flag]
		if !ok {
			return fmt.Errorf("unknown chat flag %q", flag)
		}
		existing := *list
		kept := make([]string, 0, len(existing[accountJID])+1)
		for _, addr := range existing[accountJID] {
			if !strings.EqualFold(addr, chatAddress) {
				kept = append(kept, addr)
			}
		}
		if on {
			kept = append(kept, chatAddress)
			sort.Strings(kept)
		}

		if existing == nil {
			existing = map[string][]string{}
			*list = existing
		}
		if len(kept) == 0 {
			// Left as an empty entry, the account would keep a dangling key in
			// state.toml for a chat that no longer carries the flag.
			delete(existing, accountJID)
		} else {
			existing[accountJID] = kept
		}
		return nil
	})
}

// SetAccountPassword sets the plain text password of the account matching
// jid in the config file at path ("" for none), preserving everything else.
// Its password_cmd is removed, as it would still print the old one.
func SetAccountPassword(path, jid, password string) error {
	return updateConfigFile(path, func(cfg *Config) error {
		for i, acct := range cfg.Accounts {
			if acct.JID == jid {
				cfg.Accounts[i].Password = password
				cfg.Accounts[i].PasswordCmd = ""
				return nil
			}
		}
		return fmt.Errorf("account %s not found in %s", jid, path)
	})
}
