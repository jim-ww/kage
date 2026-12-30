package main

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jim-ww/kage/config"
	"github.com/jim-ww/kage/ui"
	"github.com/zalando/go-keyring"
)

// inKeyring is the password kage would find in the keyring for jid.
func inKeyring(jid string) string {
	password, _ := config.Account{JID: jid}.ResolvePassword(true)
	return password
}

// TestRemovedAccountsPasswordForgotten: an account removed takes its password
// out of the keyring, whether it's connected or not, and no other's.
func TestRemovedAccountsPasswordForgotten(t *testing.T) {
	for _, status := range []ui.Presence{ui.PresenceOnline, ui.PresenceOffline} {
		t.Run(presenceNames[status], func(t *testing.T) {
			keyring.MockInit()
			o := newOnlineAccount(t)
			o.a.useKeyring, o.account.Password = true, ""
			for _, jid := range []string{fakeUser, carol} {
				if err := config.SetKeyringPassword(jid, "pw"); err != nil {
					t.Fatal(err)
				}
			}
			if err := config.WriteAccount(o.a.cfgPath, o.account); err != nil {
				t.Fatal(err)
			}
			o.startAs(t, ui.PresenceOnline)
			o.choose(t, status)

			if err := o.a.RemoveAccount(0); err != nil {
				t.Fatal(err)
			}
			if got := inKeyring(fakeUser); got != "" {
				t.Errorf("the keyring still has %q", got)
			}
			if inKeyring(carol) != "pw" {
				t.Error("another account's password is gone too")
			}
		})
	}
}

// TestRemovedWithoutKeyring: a keyring that fails doesn't keep the account
// from being removed; the user is told only if it has the password.
func TestRemovedWithoutKeyring(t *testing.T) {
	for _, tc := range []struct {
		name     string
		disabled bool
		acct     config.Account
		told     bool
	}{
		{name: "password in the keyring", told: true},
		{name: "password in the config", acct: config.Account{Password: "pw"}},
		{name: "password from a command", acct: config.Account{PasswordCmd: "true"}},
		{name: "keyring disabled", disabled: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			keyring.MockInitWithError(errors.New("no keyring here"))
			t.Cleanup(keyring.MockInit)
			o := newOnlineAccount(t)
			tuis, events := attachedClient(t)
			o.a.srv, o.a.useKeyring = tuis, !tc.disabled
			s := o.accountSession
			s.account = tc.acct
			s.account.JID = fakeUser
			o.a.sessions[0] = s
			if err := config.WriteAccount(o.a.cfgPath, s.account); err != nil {
				t.Fatal(err)
			}

			if err := o.a.RemoveAccount(0); err != nil {
				t.Fatal(err)
			}
			if there, err := config.AccountExists(o.a.cfgPath, fakeUser); err != nil || there {
				t.Errorf("still in the config: %v, %v", there, err)
			}
			broadcast(tuis, ui.NoticeMsg{Text: "the end"})
			told, timeout := false, time.After(comeOnlineWait)
			for ended := false; !ended; {
				select {
				case ev := <-events:
					n, _ := ev.(ui.NoticeMsg)
					told = told || strings.Contains(n.Text, "still in your keyring")
					ended = n.Text == "the end"
				case <-timeout:
					t.Fatal("the last notice didn't come")
				}
			}
			if told != tc.told {
				t.Errorf("told the password is still there: %v, want %v", told, tc.told)
			}
		})
	}
}

// TestFailedAddForgetsPassword: the password of an account that couldn't be
// added isn't kept, except one the user had put in the keyring themselves.
func TestFailedAddForgetsPassword(t *testing.T) {
	for typed, want := range map[string]string{"wrong": "", "": "by hand"} {
		t.Run("typed "+typed, func(t *testing.T) {
			keyring.MockInit()
			o := newOnlineAccount(t)
			o.a.useKeyring, o.a.queries = true, o.db
			if err := config.SetKeyringPassword(fakeUser, "by hand"); err != nil {
				t.Fatal(err)
			}
			o.srv.refuseNext(1)

			if _, err := o.a.AddAccount(fakeUser, typed, "", false); err == nil {
				t.Fatal("added without a connection")
			}
			if got := inKeyring(fakeUser); got != want {
				t.Errorf("the keyring has %q, want %q", got, want)
			}
		})
	}
}
