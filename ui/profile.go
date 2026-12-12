package ui

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/jim-ww/kage/ui/modal"
)

const profileModalID = "profile"

// profileFields are the vCard elements the profile screen edits, by
// label; an email, phone or link edits the vCard's first.
var profileFields = []struct {
	Label, Element string
	value          func(VCard) string
}{
	{"Name", "FN", func(c VCard) string { return c.FullName }},
	{"Nickname", "NICKNAME", func(c VCard) string { return c.Nickname }},
	{"Email", "EMAIL", func(c VCard) string { return first(c.Emails) }},
	{"Phone", "TEL", func(c VCard) string { return first(c.Phones) }},
	{"Link", "URL", func(c VCard) string { return first(c.URLs) }},
	{"Title", "TITLE", func(c VCard) string { return c.Title }},
	{"Birthday", "BDAY", func(c VCard) string { return c.Birthday }},
	{"About", "DESC", func(c VCard) string { return c.Description }},
}

func first(s []string) string {
	if len(s) == 0 {
		return ""
	}
	return s[0]
}

// profileBody is the profile screen of account accountIdx: its vCard's
// fields, as loaded in loaded.
type profileBody struct {
	*modal.Form
	accountIdx int
	address    string
	loaded     []string // the fields' values once the vCard is in, nil until
}

// openProfile shows account idx's vCard (XEP-0054) to edit, once it's read.
func (m *Model) openProfile(idx int) tea.Cmd {
	if idx < 0 || idx >= len(m.accounts) {
		return nil
	}
	fields := make([]modal.Field, len(profileFields))
	for i, f := range profileFields {
		fields[i] = m.newInput("", "", f.Label+": ", "")
	}
	address := m.accounts[idx].Name
	body := &profileBody{Form: m.newForm("Anyone can read this.", "save", fields...), accountIdx: idx, address: address}
	body.SetBusy("loading…")
	daemon := m.daemon
	open := m.openModal(&modal.Modal[*Model]{
		ID:    profileModalID,
		Title: m.accounts[idx].DisplayName() + " · Profile",
		Body:  body,
		OnAct: func(m *Model, v any) tea.Cmd {
			changes := body.changes(v.([]string))
			if len(changes) == 0 {
				m.modals.Remove(profileModalID)
				return nil
			}
			body.SetBusy("saving…")
			return func() tea.Msg { return daemon.SaveVCard(idx, changes) }
		},
	})
	return tea.Batch(open, func() tea.Msg { return daemon.ContactVCard(idx, address) })
}

// changes is what values change of the loaded vCard, by element.
func (b *profileBody) changes(values []string) map[string]string {
	changes := map[string]string{}
	for i, f := range profileFields {
		if v := strings.TrimSpace(values[i]); b.loaded != nil && v != b.loaded[i] {
			changes[f.Element] = v
		}
	}
	return changes
}

// profileOpen is the open profile screen of accountIdx, nil if none is.
func (m *Model) profileOpen(accountIdx int) *profileBody {
	md := m.modals.Find(profileModalID)
	if md == nil {
		return nil
	}
	body, ok := md.Body.(*profileBody)
	if !ok || body.accountIdx != accountIdx {
		return nil
	}
	return body
}

// applyProfileVCard fills the open profile screen with the account's
// vCard; one that couldn't be read leaves nothing to save over.
func (m *Model) applyProfileVCard(msg VCardMsg) {
	body := m.profileOpen(msg.AccountIdx)
	if body == nil || body.address != msg.JID || body.loaded != nil {
		return
	}
	body.SetBusy("")
	if msg.Err != nil {
		body.SetError(msg.Err.Error())
		return
	}
	for i, f := range profileFields {
		in := body.Fields[i].(*modal.Input)
		in.Model.SetValue(strings.ReplaceAll(f.value(msg.Card), "\n", " "))
		in.Model.CursorEnd()
	}
	body.loaded = body.Values()
}

// profileSaved closes the profile screen once its vCard is saved, or shows
// why it isn't.
func (m *Model) profileSaved(msg VCardSavedMsg) tea.Cmd {
	body := m.profileOpen(msg.AccountIdx)
	if body == nil {
		if msg.Err != nil {
			return m.showNotification("saving the profile: " + msg.Err.Error())
		}
		return nil
	}
	body.SetBusy("")
	if msg.Err != nil {
		body.SetError(msg.Err.Error())
		return nil
	}
	m.modals.Remove(profileModalID)
	return m.showNotification("profile saved")
}
