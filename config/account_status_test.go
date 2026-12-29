package config

import (
	"path/filepath"
	"testing"
)

// TestChosenStatusOverConfigs: the status chosen last in kage is the one an
// account starts with, whatever config.toml has, online included.
func TestChosenStatusOverConfigs(t *testing.T) {
	const jid = "me@localhost"
	for _, configured := range []string{"", "away", "offline"} {
		t.Run("config has "+configured, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.toml")
			if err := WriteAccount(path, Account{JID: jid, Status: configured}); err != nil {
				t.Fatal(err)
			}
			starts := func(want string) {
				t.Helper()
				cfg, err := Load(path)
				if err != nil {
					t.Fatal(err)
				}
				if got := cfg.Accounts[0].Status; got != want {
					t.Errorf("starts as %q, want %q", got, want)
				}
			}
			starts(configured)
			for _, chosen := range []string{"", "dnd", ""} {
				if err := SetAccountStatus(path, jid, chosen); err != nil {
					t.Fatal(err)
				}
				starts(chosen)
			}
		})
	}
}

// TestReaddedAccountStartsAnew: an account removed while offline and added
// again starts online; the other accounts' statuses, and what was chosen for
// its chats, stay.
func TestReaddedAccountStartsAnew(t *testing.T) {
	const jid, other = "me@localhost", "other@localhost"
	path := filepath.Join(t.TempDir(), "config.toml")
	for _, j := range []string{other, jid} {
		if err := WriteAccount(path, Account{JID: j}); err != nil {
			t.Fatal(err)
		}
		if err := SetAccountStatus(path, j, "offline"); err != nil {
			t.Fatal(err)
		}
	}
	if err := updateStateFile(path, func(st *State) error {
		st.LocallyBlockedChats = map[string][]string{jid: {"spam@localhost"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	if err := RemoveAccount(path, jid); err != nil {
		t.Fatal(err)
	}
	if err := WriteAccount(path, Account{JID: jid}); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []Account{{JID: other, Status: "offline"}, {JID: jid}} {
		if got := cfg.Accounts[i]; got.JID != want.JID || got.Status != want.Status {
			t.Errorf("%s starts as %q, want %s as %q", got.JID, got.Status, want.JID, want.Status)
		}
	}
	if got := cfg.State.LocallyBlockedChats[jid]; len(got) != 1 {
		t.Errorf("blocked chats: %q, want them kept", got)
	}
}
