package ui

import (
	tea "charm.land/bubbletea/v2"

	"github.com/jim-ww/kage/ui/modal"
)

// accountPasswordModalID finds the open account password form, to show how
// the change it started went.
const accountPasswordModalID = "account-password"

// openAccountPassword opens the form changing the password the account at
// idx logs in to its server with.
func (m *Model) openAccountPassword(idx int) tea.Cmd {
	if idx < 0 || idx >= len(m.accounts) {
		return nil
	}
	password := m.newPasswordInput("New password: ")
	confirm := m.newPasswordInput("Confirm:      ")
	form := m.newForm("Changes it on the server and where kage keeps it. Other devices of the account will need it to log in.", "change", password, confirm)
	return m.openModal(&modal.Modal[*Model]{
		ID:    accountPasswordModalID,
		Title: m.accounts[idx].DisplayName() + " · Password",
		Body:  form,
		OnAct: func(m *Model, v any) tea.Cmd {
			values := v.([]string)
			switch {
			case values[0] == "":
				form.SetError("enter a password")
				return nil
			case values[0] != values[1]:
				form.SetError("passwords don't match")
				return nil
			}
			form.SetError("")
			form.SetBusy("changing the password…")
			changer, password := m.daemon, values[0]
			return func() tea.Msg {
				return AccountPasswordChangedMsg{AccountIdx: idx, Err: changer.ChangeAccountPassword(idx, password)}
			}
		},
	})
}
