package ui

import (
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/jim-ww/kage/ui/modal"
)

const roomAffiliationsModalID = "room-affiliations"

// roomAffiliationsBody is a room's members screen: its first row adds
// someone, the rest are its affiliates.
type roomAffiliationsBody struct {
	*modal.Menu
	accountIdx int
	room       string
	affiliates []RoomAffiliate
}

func (b *roomAffiliationsBody) Hints() []modal.Hint {
	return []modal.Hint{modal.KeyHint(tea.KeyPressMsg{Code: tea.KeyEnter}, "options")}
}

// affiliationNames is how each affiliation reads on the members screen.
var affiliationNames = map[string]string{
	"owner": "owner", "admin": "admin", "member": "member", "outcast": "banned",
}

// actionRoomMembers asks the selected room for its owners, admins, members
// and bans.
func (m *Model) actionRoomMembers() tea.Cmd {
	chat, ok := m.currentChat()
	if !ok || !chat.Room {
		return nil
	}
	accountIdx, daemon := m.currentAccount, m.daemon
	return tea.Batch(
		m.showNotification("asking the room…"),
		func() tea.Msg { return daemon.RoomAffiliations(accountIdx, chat.Address) },
	)
}

// showRoomAffiliations lists msg's affiliates on the members screen,
// opening it unless it's open.
func (m *Model) showRoomAffiliations(msg RoomAffiliationsMsg) tea.Cmd {
	md := m.modals.Find(roomAffiliationsModalID)
	if msg.Err != nil {
		return m.showNotification("reading " + msg.Room + "'s members: " + msg.Err.Error())
	}
	var cmd tea.Cmd
	var body *roomAffiliationsBody
	if md != nil {
		body = md.Body.(*roomAffiliationsBody)
		if body.accountIdx != msg.AccountIdx || body.room != msg.Room {
			return nil
		}
	} else {
		menu := modal.NewMenu()
		menu.MatchKey = matchesLetter
		menu.ActOnPick = true
		menu.Styles.Cursor = onAccent(m.styles.colors.accentCyan)
		menu.Styles.Hover = lipgloss.NewStyle().Foreground(m.styles.colors.accentCyan)
		body = &roomAffiliationsBody{Menu: menu, accountIdx: msg.AccountIdx, room: msg.Room}
		name := msg.Room
		if chat, ok := m.chatByAddress(msg.AccountIdx, msg.Room); ok && chat.Name != "" {
			name = chat.Name
		}
		cmd = m.openModal(&modal.Modal[*Model]{
			ID:    roomAffiliationsModalID,
			Title: name + " · Members",
			Body:  body,
			OnAct: func(m *Model, v any) tea.Cmd {
				i, ok := v.(int)
				switch {
				case !ok:
					return nil
				case i == 0:
					return m.addRoomAffiliate(body.accountIdx, body.room)
				case i <= len(body.affiliates):
					a := body.affiliates[i-1]
					return m.openAffiliationMenu(body.accountIdx, body.room, a.Address, a.Affiliation)
				}
				return nil
			},
		})
	}
	body.affiliates = msg.Affiliates
	items := []modal.MenuItem{{Label: "+ Add someone", Key: 'a'}}
	for _, a := range msg.Affiliates {
		label := a.Address + " · " + affiliationNames[a.Affiliation]
		if a.Nick != "" {
			label += " (" + a.Nick + ")"
		}
		if a.Reason != "" {
			label += ": " + a.Reason
		}
		items = append(items, modal.MenuItem{Label: label})
	}
	body.SetItems(items...)
	return cmd
}

// addRoomAffiliate asks whom to add to room's lists, then as what.
func (m *Model) addRoomAffiliate(accountIdx int, room string) tea.Cmd {
	return m.openModal(&modal.Modal[*Model]{
		Title: "Add to " + room,
		Body:  m.newInput("", "someone@server", "Add: ", "choose"),
		OnSubmit: func(m *Model, v any) tea.Cmd {
			who := parseAddress(v.(string)).addr
			if who == "" {
				return nil
			}
			return m.openAffiliationMenu(accountIdx, room, who, "none")
		},
	})
}

// openAffiliationMenu offers what who, now current in room, can be made:
// by an admin only a member, banned or neither, and only if they're no
// owner or admin.
func (m *Model) openAffiliationMenu(accountIdx int, room, who, current string) tea.Cmd {
	own := ""
	if chat, ok := m.chatByAddress(accountIdx, room); ok {
		own = ownOccupant(chat).Affiliation
	}
	if own != "owner" && (current == "owner" || current == "admin") {
		return m.showNotification("only an owner can change an owner or admin")
	}
	daemon := m.daemon
	set := func(affiliation string) func(*Model) tea.Cmd {
		return func(m *Model) tea.Cmd {
			return func() tea.Msg { return daemon.SetRoomAffiliation(accountIdx, room, who, affiliation) }
		}
	}
	var items []contextMenuItem
	add := func(affiliation, label string, key rune, run func(*Model) tea.Cmd) {
		if affiliation != current {
			items = append(items, contextMenuItem{label: label, key: key, run: run})
		}
	}
	if own == "owner" {
		add("owner", "Make owner", 'o', set("owner"))
		add("admin", "Make admin", 'a', set("admin"))
	}
	add("member", "Make member", 'm', set("member"))
	add("outcast", "Ban", 'b', func(m *Model) tea.Cmd {
		return m.confirm("Ban "+who+"?", "They can't come back into the room until unbanned.", set("outcast"))
	})
	if current != "none" {
		add("none", "Remove from the list", 'r', set("none"))
	}
	m.openContextMenu(who, items)
	return nil
}

// roomAffiliationSet reports a change to a room's lists, and relists the
// open members screen.
func (m *Model) roomAffiliationSet(msg RoomAffiliationSetMsg) tea.Cmd {
	if msg.Err != nil {
		return m.showNotification(msg.Address + ": " + msg.Err.Error())
	}
	done := msg.Address + " is now " + affiliationNames[msg.Affiliation]
	switch msg.Affiliation {
	case "outcast":
		done = "banned " + msg.Address
	case "none":
		done = "took " + msg.Address + " off the lists"
	}
	cmds := []tea.Cmd{m.showNotification(done)}
	if md := m.modals.Find(roomAffiliationsModalID); md != nil {
		if body := md.Body.(*roomAffiliationsBody); body.accountIdx == msg.AccountIdx && body.room == msg.Room {
			daemon := m.daemon
			cmds = append(cmds, func() tea.Msg { return daemon.RoomAffiliations(msg.AccountIdx, msg.Room) })
		}
	}
	return tea.Batch(cmds...)
}
