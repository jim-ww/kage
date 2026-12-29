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
