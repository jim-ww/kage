package ui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
)

// openXMPPLink acts on an xmpp: link opened from a message (RFC 5122,
// XEP-0147), on the current account: join asks to join the room, unless
// it's joined already; roster and subscribe ask to add the contact;
// anything else opens the chat with the address, a message's body put in
// its compose box if that's empty. Nothing is sent without the user.
func (m *Model) openXMPPLink(link string) tea.Cmd {
	u := parseAddress(link)
	addr, _, _ := strings.Cut(u.addr, "/")
	if addr == "" || strings.ContainsAny(addr, " \t\n") {
		return m.showNotification("no address in " + link)
	}
	accountIdx := m.currentAccount
	if accountIdx < 0 || accountIdx >= len(m.accounts) {
		return nil
	}
	switch u.action {
	case "join":
		if chat, ok := m.chatByAddress(accountIdx, addr); ok && chat.Room {
			return m.openChatByAddress(accountIdx, addr)
		}
		return m.openJoinRoom(addr, u.params["password"])
	case "roster", "subscribe":
		cmd := m.openContactManager()
		if m.contactsOpen() == nil {
			return cmd
		}
		return tea.Batch(cmd, m.openAddContact(addr))
	}
	cmd := m.openChatByAddress(accountIdx, addr)
	if body := u.params["body"]; u.action == "message" && body != "" && m.openChatAddress == addr && m.composeValue() == "" {
		m.setComposeValue(body)
	}
	return cmd
}
