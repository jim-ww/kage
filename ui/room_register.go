package ui

import (
	"cmp"

	tea "charm.land/bubbletea/v2"

	"github.com/jim-ww/kage/ui/modal"
)

const roomRegisterModalID = "room-register"

// actionRegisterWithRoom asks the selected room what registering with it
// takes, to fill it in.
func (m *Model) actionRegisterWithRoom() tea.Cmd {
	chat, ok := m.currentChat()
	if !ok || !chat.Room {
		return nil
	}
	accountIdx, daemon := m.currentAccount, m.daemon
	return tea.Batch(
		m.showNotification("asking the room…"),
		func() tea.Msg { return daemon.RoomRegistration(accountIdx, chat.Address) },
	)
}

// openRoomRegistration opens room's registration form, every field the
// room asks for, under its labels.
func (m *Model) openRoomRegistration(accountIdx int, room string, reg RoomRegistration) tea.Cmd {
	if reg.Registered {
		return m.showNotification("already registered with " + room)
	}
	var shown []RoomSetting
	var fields []modal.Field
	for _, s := range reg.Settings {
		if field := m.settingField(s, cmp.Or(s.Label, s.Var)); field != nil {
			shown = append(shown, s)
			fields = append(fields, field)
		}
	}
	if len(fields) == 0 {
		return m.showNotification("the room asks nothing kage can fill in")
	}
	name := room
	if chat, ok := m.chatByAddress(accountIdx, room); ok && chat.Name != "" {
		name = chat.Name
	}
	form := m.newForm(cmp.Or(reg.Instructions, "Registering makes you a member, once the room takes it."), "register", fields...)
	daemon := m.daemon
	return m.openModal(&modal.Modal[*Model]{
		ID:    roomRegisterModalID,
		Title: name + " · Register",
		Body:  form,
		OnAct: func(m *Model, v any) tea.Cmd {
			values := map[string]string{}
			for i, s := range shown {
				value := v.([]string)[i]
				if s.Kind == "bool" {
					value = boolSetting(value == "true")
				}
				values[s.Var] = value
			}
			form.SetBusy("registering…")
			return func() tea.Msg { return daemon.RegisterWithRoom(accountIdx, room, values) }
		},
	})
}

// roomRegistered closes the registration form, or shows why the room
// refused.
func (m *Model) roomRegistered(msg RoomRegisteredMsg) tea.Cmd {
	md := m.modals.Find(roomRegisterModalID)
	if md == nil {
		if msg.Err != nil {
			return m.showNotification("registering with " + msg.Room + ": " + msg.Err.Error())
		}
		return nil
	}
	form := md.Body.(*modal.Form)
	form.SetBusy("")
	if msg.Err != nil {
		form.SetError(msg.Err.Error())
		return nil
	}
	m.modals.Remove(roomRegisterModalID)
	return m.showNotification("registered with " + msg.Room)
}
