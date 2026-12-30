package config

import (
	"path/filepath"
	"testing"

	"github.com/jim-ww/kage/ui"
)

// The default account opens first even when another one's chat was opened
// last, and with the chat last opened in it.
func TestStartChatIsInTheDefaultAccount(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	for _, c := range []ui.StateChange{
		ui.LastChat{AccountJID: "main@localhost", ChatAddress: "bob@localhost"},
		ui.LastChat{AccountJID: "backup@localhost", ChatAddress: "carol@localhost"},
	} {
		if err := SaveState(path, c); err != nil {
			t.Fatal(err)
		}
	}
	st, err := loadState(path)
	if err != nil {
		t.Fatal(err)
	}
	cfg := Config{Accounts: []Account{{JID: "main@localhost"}, {JID: "backup@localhost"}}, State: st}

	check := func(what string, wantAccount int, wantChat string) {
		t.Helper()
		if account, chat := cfg.StartChat(); account != wantAccount || chat != wantChat {
			t.Errorf("%s: StartChat() = %d, %q, want %d, %q", what, account, chat, wantAccount, wantChat)
		}
	}
	check("nothing set", 0, "bob@localhost")
	cfg.State.DefaultAccount = "backup@localhost"
	check("default set", 1, "carol@localhost")
	cfg.State.LastAccount = "main@localhost"
	check("default set, another used last", 1, "carol@localhost")
	cfg.OpenLastChatDisabled = true
	check("reopening disabled", 1, "")
	cfg.Accounts = nil
	check("no accounts", 0, "")
}

// Without a default account the one last in use opens, or the first if that
// one is gone.
func TestStartChatIsInTheLastAccount(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	start := func(changes ...ui.StateChange) int {
		t.Helper()
		for _, c := range changes {
			if err := SaveState(path, c); err != nil {
				t.Fatal(err)
			}
		}
		st, err := loadState(path)
		if err != nil {
			t.Fatal(err)
		}
		account, _ := Config{Accounts: []Account{{JID: "main@localhost"}, {JID: "backup@localhost"}}, State: st}.StartChat()
		return account
	}
	if got := start(ui.LastAccount("backup@localhost")); got != 1 {
		t.Errorf("last used: account %d, want 1", got)
	}
	if got := start(ui.DefaultAccount("main@localhost")); got != 0 {
		t.Errorf("default set: account %d, want 0", got)
	}
	if got := start(ui.DefaultAccount("")); got != 1 {
		t.Errorf("default unset: account %d, want 1", got)
	}
	if got := start(ui.DefaultAccount("gone@localhost")); got != 1 {
		t.Errorf("default gone: account %d, want 1", got)
	}
	if got := start(ui.LastAccount("gone@localhost")); got != 0 {
		t.Errorf("both gone: account %d, want 0", got)
	}
}
