package ui

import "github.com/jim-ww/kage/ui/modal"

// wipePasswordModalID finds the open wipe password form, to show how setting
// it went.
const wipePasswordModalID = "wipe-password"

// wipePasswordSetMsg is the daemon's answer to setting the wipe password, or
// to removing it.
type wipePasswordSetMsg struct {
	removed bool
	err     error
}

// openWipePassword opens the form to set the wipe password.
func (m *Model) openWipePassword() Cmd {
	form := m.newForm(m.styles.popupDanger.Render("Typed at the lock screen, it erases your accounts, history, keys and settings here, without asking. There's no undo.")+
		"\nLeave both fields blank to have none.", "save", m.newPasswordInput("Wipe password:    "), m.newPasswordInput("Confirm password: "))
	return m.openModal(&modal.Modal[*Model]{
		ID:    wipePasswordModalID,
		Title: "Wipe password",
		Body:  form,
		OnAct: func(m *Model, v any) Cmd {
			values := v.([]string)
			if values[0] != values[1] {
				form.SetError("passwords don't match")
				return nil
			}
			form.SetBusy("saving the wipe password…")
			d, password := m.daemon, values[0]
			return func() Msg {
				return wipePasswordSetMsg{removed: password == "", err: d.SetWipePassword(password)}
			}
		},
	})
}

func (m *Model) onWipePasswordSet(msg wipePasswordSetMsg) Cmd {
	if msg.err != nil {
		if md := m.modals.Find(wipePasswordModalID); md != nil {
			form := md.Body.(*modal.Form)
			form.SetBusy("")
			form.SetError(msg.err.Error())
			return nil
		}
		return m.showNotification("wipe password not saved: " + msg.err.Error())
	}
	m.modals.Remove(wipePasswordModalID)
	if msg.removed {
		return m.showNotification("no wipe password any more")
	}
	return m.showNotification("wipe password saved")
}
