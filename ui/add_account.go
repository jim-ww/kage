package ui

import (
	"strings"

	"github.com/jim-ww/kage/ui/keyname"
	"github.com/jim-ww/kage/ui/modal"
)

// addAccountModalID finds the open add-account form, to show how the
// account it started adding is doing.
const addAccountModalID = "add-account"

// Notes heading the add-account form in each of its modes.
const (
	addAccountLoginNote    = "Log in to an existing account."
	addAccountRegisterNote = "Register a new account on the server."
)

// addAccountBody is the add-account form: JID, password, confirm password
// (shown only when registering) and own GPG key. ctrl+r switches between
// logging in and registering.
type addAccountBody struct {
	*modal.Form
	register bool
}

var ctrlR = keyname.Key{Code: 'r', Mod: keyname.ModCtrl}

func (b *addAccountBody) Update(msg Msg) (Cmd, modal.Outcome) {
	if k, ok := msg.(keyname.Key); ok && k.String() == ctrlR.String() && !b.Busy() {
		return b.setRegister(!b.register), modal.Continue
	}
	return b.Form.Update(msg)
}

// setRegister has the form register an account, or log in to one.
func (b *addAccountBody) setRegister(register bool) Cmd {
	b.register = register
	b.SetError("")
	b.Note = addAccountLoginNote
	if register {
		b.Note = addAccountRegisterNote
	}
	return b.SetHidden(2, !register)
}

func (b *addAccountBody) Hints() []modal.Hint {
	label := "register instead"
	if b.register {
		label = "log in instead"
	}
	hints := b.Form.Hints()
	if b.Busy() {
		return hints
	}
	return append(hints, modal.KeyHint(ctrlR, label))
}

// openAddAccount opens the add-account form, logging in by default.
func (m *Model) openAddAccount() Cmd {
	jid := m.newInput("", "user@server", "JID:      ", "")
	password := m.newPasswordInput("Password: ")
	password.Model.Placeholder = "(leave blank to use password_cmd/keyring)"
	confirm := m.newPasswordInput("Confirm:  ")
	confirm.Model.Placeholder = "confirm password"
	gpg := m.newInput("", "(optional) own gpg key fingerprint", "GPG key:  ", "")
	body := &addAccountBody{Form: m.newForm(addAccountLoginNote, "add", jid, password, confirm, gpg)}
	body.SetHidden(2, true)
	return m.openModal(&modal.Modal[*Model]{
		ID:    addAccountModalID,
		Title: "Add account",
		Body:  body,
		OnAct: func(m *Model, v any) Cmd { return m.submitAddAccount(body, v.([]string)) },
	})
}

// submitAddAccount checks the form's values and starts adding the account;
// AccountAddedMsg, AccountAddErrorMsg or SignupFormMsg says how it went.
func (m *Model) submitAddAccount(body *addAccountBody, values []string) Cmd {
	jid := strings.TrimSpace(values[0])
	password, confirm, gpgKeyID := values[1], values[2], strings.TrimSpace(values[3])
	switch {
	case jid == "":
		body.SetError("JID is required")
		return nil
	case body.register && password == "":
		body.SetError("password is required to register")
		return nil
	case body.register && password != confirm:
		body.SetError("passwords don't match")
		return nil
	}
	if body.register {
		body.SetBusy("registering…")
	} else {
		body.SetBusy("logging in…")
	}
	adder, register := m.daemon, body.register
	return func() Msg { return adder.AddAccount(jid, password, gpgKeyID, register) }
}

// OpenAddAccountForm switches to the accounts panel and opens the
// add-account form, same as pressing "a" there — used by main.go to land
// directly in it on a fresh install with zero accounts configured, since an
// empty sidebar with no visible way to add one would otherwise be a dead end.
func (m Model) OpenAddAccountForm() Model {
	m.accountsPending = false
	m.setSelectedView(viewAccounts)
	m.openAddAccount()
	return m
}
