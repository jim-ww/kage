//go:build integration

package main

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/jim-ww/kage/config"
	"github.com/jim-ww/kage/xmpp"
)

// TestChangeAccountPasswordLive checks the password is changed on the
// server and, without a keyring, in config.toml, replacing password_cmd.
func TestChangeAccountPasswordLive(t *testing.T) {
	ctx := context.Background()
	tlsConfig := devtestTLSConfig(t)
	jid, password := newThrowawayAccount(ctx, t, tlsConfig)
	client, err := xmpp.Dial(ctx, jid, password, tlsConfig)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer client.Close()

	cfgPath := filepath.Join(t.TempDir(), "config.toml")
	if err := config.WriteAccount(cfgPath, config.Account{JID: jid, PasswordCmd: "echo " + password}); err != nil {
		t.Fatal(err)
	}
	s := &accountSession{account: config.Account{JID: jid, PasswordCmd: "echo " + password}}
	s.client.Store(client)
	a := &adapter{sessions: []*accountSession{s}, cfgPath: cfgPath}
	if err := a.ChangeAccountPassword(0, "new"); err != nil {
		t.Fatalf("changing: %v", err)
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Accounts[0]; got.Password != "new" || got.PasswordCmd != "" || s.account.Password != "new" || s.account.PasswordCmd != "" {
		t.Errorf("account in config %+v, in the session %+v", got, s.account)
	}
	c, err := xmpp.Dial(ctx, jid, "new", tlsConfig)
	if err != nil {
		t.Fatalf("logging in with the new password: %v", err)
	}
	c.Close()
}

// TestDeleteAccountLive checks the account is gone from the server and
// from config.toml.
func TestDeleteAccountLive(t *testing.T) {
	ctx := context.Background()
	tlsConfig := devtestTLSConfig(t)
	jid, password := newThrowawayAccount(ctx, t, tlsConfig)
	client, err := xmpp.Dial(ctx, jid, password, tlsConfig)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer client.Close()
	cfgPath := filepath.Join(t.TempDir(), "config.toml")
	acct := config.Account{JID: jid, Password: password}
	if err := config.WriteAccount(cfgPath, acct); err != nil {
		t.Fatal(err)
	}
	s := &accountSession{account: acct}
	s.client.Store(client)
	a := &adapter{sessions: []*accountSession{s}, cfgPath: cfgPath}
	if err := a.DeleteAccount(0); err != nil {
		t.Fatalf("deleting: %v", err)
	}
	if exists, err := config.AccountExists(cfgPath, jid); err != nil || exists {
		t.Errorf("still in config: %v, %v", exists, err)
	}
	if c, err := xmpp.Dial(ctx, jid, password, tlsConfig); err == nil {
		c.Close()
		t.Error("the deleted account still logs in")
	}
}
