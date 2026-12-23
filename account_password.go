package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"mellium.im/xmpp/stanza"

	"github.com/jim-ww/kage/config"
	"github.com/jim-ww/kage/xmpp"
)

// ChangeAccountPassword changes the account's password on the server
// (XEP-0077 §3.3), then where kage keeps it: config.toml if it's there,
// else the OS keyring, else config.toml. A password_cmd is removed, as it
// would still print the old one.
func (a *adapter) ChangeAccountPassword(accountIdx int, password string) error {
	if password == "" {
		return errors.New("the password can't be empty")
	}
	s, err := a.session(accountIdx)
	if err != nil {
		return err
	}
	inConfig := s.account.Password != "" || !a.useKeyring
	if inConfig || s.account.PasswordCmd != "" {
		// Before the server is asked: it would have a password kage can't keep.
		if err := config.CheckWritable(a.cfgPath); err != nil {
			return err
		}
	}
	client, err := s.liveClient()
	if err != nil {
		return err
	}
	old := func() (string, error) { return s.account.ResolvePassword(a.useKeyring) }
	if err := client.ChangePassword(context.Background(), password, old); err != nil {
		return passwordChangeError(err)
	}
	stored := password
	if !inConfig {
		if err := config.SetKeyringPassword(s.account.JID, password); err != nil {
			slog.Warn("storing the changed password in the keyring; falling back to plain text in config", "jid", s.account.JID, "err", err)
		} else if s.account.PasswordCmd == "" {
			return nil
		} else {
			stored = ""
		}
	}
	if err := config.SetAccountPassword(a.cfgPath, s.account.JID, stored); err != nil {
		return fmt.Errorf("the server has the new password, but saving it failed (put it in config.toml): %w", err)
	}
	s.account.Password, s.account.PasswordCmd = stored, ""
	return nil
}

// passwordChangeError says why the server refused the change (XEP-0077
// §3.3).
func passwordChangeError(err error) error {
	if errors.Is(err, xmpp.ErrPasswordFormNeedsMore) {
		return xmpp.ErrPasswordFormNeedsMore
	}
	var se stanza.Error
	if !errors.As(err, &se) {
		return err
	}
	switch se.Condition {
	case stanza.NotAllowed, stanza.Forbidden, stanza.ServiceUnavailable, stanza.FeatureNotImplemented:
		return errors.New("the server doesn't let its accounts change their password here")
	case stanza.NotAuthorized:
		return errors.New("the server didn't authorize the change")
	case stanza.NotAcceptable, stanza.BadRequest:
		for _, text := range se.Text {
			if text != "" {
				return fmt.Errorf("the server refused the password: %s", text)
			}
		}
		return errors.New("the server refused the password")
	}
	return err
}

// DeleteAccount deletes the account from its server (XEP-0077 §3.2), then
// removes it here as RemoveAccount does. Local history is kept.
func (a *adapter) DeleteAccount(accountIdx int) error {
	s, err := a.session(accountIdx)
	if err != nil {
		return err
	}
	// Before the server is asked: an account gone there but still here
	// would only fail to log in.
	if err := config.CheckWritable(a.cfgPath); err != nil {
		return err
	}
	client, err := s.liveClient()
	if err != nil {
		return err
	}
	if err := client.CancelRegistration(context.Background()); err != nil {
		return accountDeletionError(err)
	}
	return a.dropAccount(s, client, accountIdx)
}

// accountDeletionError says why the server refused (XEP-0077 §3.2).
func accountDeletionError(err error) error {
	var se stanza.Error
	if !errors.As(err, &se) {
		return err
	}
	switch se.Condition {
	case stanza.NotAllowed, stanza.Forbidden, stanza.ServiceUnavailable, stanza.FeatureNotImplemented, stanza.NotAuthorized:
		return errors.New("the server doesn't let its accounts be deleted here")
	case stanza.RegistrationRequired:
		return errors.New("the server has no such account")
	}
	return err
}
