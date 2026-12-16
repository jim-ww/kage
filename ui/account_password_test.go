package ui

import (
	"errors"
	"testing"

	tea "charm.land/bubbletea/v2"
)

type fakePasswordChanger struct {
	stubDaemon
	calls []string
	err   error
}

func (f *fakePasswordChanger) ChangeAccountPassword(_ int, password string) error {
	f.calls = append(f.calls, password)
	return f.err
}

// TestAccountPassword checks the form from the account menu refuses an
// empty or mismatched password, sends a matching one, keeps the error of a
// refused change and closes on success.
func TestAccountPassword(t *testing.T) {
	changer := &fakePasswordChanger{err: errors.New("the server refused the password")}
	m := newTestModelWithSender(changer, &fakeAccountAdder{})
	m.accounts = []Account{{Name: "me@example.org"}}
	m.currentAccount = 0
	m.openAccountMenu()
	idx := -1
	for i, item := range menuOf(m).items {
		if item.label == "Account password" {
			idx = i
		}
	}
	if idx < 0 {
		t.Fatal("the account menu has no account password item")
	}
	menuOf(m).SetCursor(idx)
	m = press(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if formOf(m, accountPasswordModalID) == nil {
		t.Fatal("the form didn't open")
	}
	typeText := func(s string) {
		for _, r := range s {
			m = press(t, m, tea.KeyPressMsg{Text: string(r), Code: r})
		}
	}

	m = press(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if formOf(m, accountPasswordModalID).Err() == "" || len(changer.calls) != 0 {
		t.Fatalf("empty password: error %q, calls %v", formOf(m, accountPasswordModalID).Err(), changer.calls)
	}
	typeText("secret")
	m = press(t, m, tea.KeyPressMsg{Code: tea.KeyTab})
	typeText("other")
	m = press(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if formOf(m, accountPasswordModalID).Err() == "" || len(changer.calls) != 0 {
		t.Fatalf("mismatch: error %q, calls %v", formOf(m, accountPasswordModalID).Err(), changer.calls)
	}
	for range "other" {
		m = press(t, m, tea.KeyPressMsg{Code: tea.KeyBackspace})
	}
	typeText("secret")
	next, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = next.(Model)
	result, ok := findMsg[AccountPasswordChangedMsg](cmd)
	if !ok || len(changer.calls) != 1 || changer.calls[0] != "secret" {
		t.Fatalf("submitting: started %v, calls %v", ok, changer.calls)
	}
	m, _, _ = m.handleEventMsg(result)
	if form := formOf(m, accountPasswordModalID); form == nil || form.Busy() || form.Err() != "the server refused the password" {
		t.Fatal("a refused change should leave the form open with its error")
	}
	m, _, _ = m.handleEventMsg(AccountPasswordChangedMsg{})
	if formOf(m, accountPasswordModalID) != nil {
		t.Error("the form should close on success")
	}
}
