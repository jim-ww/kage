package ui

import (
	"slices"
	"strings"
	"testing"

	"charm.land/bubbles/v2/list"

	"github.com/jim-ww/kage/ui/modal"
)

// TestXMPPLinksInMessages checks an xmpp: link in a message is shown and
// opened as a link, never saved, and opening it acts in kage (XEP-0147):
// join asks to join the room, message opens the chat with its body as the
// draft, roster asks to add the contact.
func TestXMPPLinksInMessages(t *testing.T) {
	const (
		join    = "xmpp:room@conference.example.test?join;password=pw"
		message = "xmpp:carol@example.test/phone?message;body=see%20you%20at%205"
		roster  = "xmpp:dave@example.test?roster;name=Dave"
	)
	msg := Message{Content: "come to " + join + " or ask " + message + " or add " + roster}
	if got := openableItems(msg); !slices.Equal(got, []string{join, message, roster}) {
		t.Errorf("openable = %q", got)
	}
	if got := savableItems(msg); len(got) != 0 {
		t.Errorf("savable = %q, want none", got)
	}
	if out := FormatMessageBody("ask " + message); !strings.Contains(out, urlStyle.Render(message)) {
		t.Errorf("link not styled as one: %q", out)
	}

	setup := func() Model {
		m := newTestModelWithMessages([]Message{msg}, stubDaemon{})
		m.accounts[0].Name = "me@example.test"
		return m
	}

	t.Run("join", func(t *testing.T) {
		m := setup()
		m.startOpen(join, false)
		md := m.modals.Find(joinRoomModalID)
		if md == nil {
			t.Fatal("join form not opened")
		}
		if view := md.Body.(*modal.Form).View(); !strings.Contains(view, "room@conference.example.test") {
			t.Errorf("join form = %q", view)
		}
	})
	t.Run("join a joined room", func(t *testing.T) {
		m := setup()
		room := Chat{Address: "room@conference.example.test", Room: true}
		m.accounts[0].Chats = append(m.accounts[0].Chats, room)
		m.chats.SetItems(m.accounts[0].Chats)
		m.startOpen(join, false)
		if m.modals.Find(joinRoomModalID) != nil {
			t.Error("join form opened for a room already joined")
		}
		if chat, ok := m.currentChat(); !ok || chat.Address != room.Address {
			t.Errorf("current chat = %+v", chat)
		}
	})
	t.Run("message", func(t *testing.T) {
		m := setup()
		m.startOpen(message, false)
		if chat, ok := m.currentChat(); !ok || chat.Address != "carol@example.test" {
			t.Fatalf("current chat = %+v", chat)
		}
		if got := m.composeValue(); got != "see you at 5" {
			t.Errorf("draft = %q", got)
		}
	})
	t.Run("message keeps a draft", func(t *testing.T) {
		m := setup()
		carol := Chat{Address: "carol@example.test", Draft: "mine"}
		m.accounts[0].Chats = []list.Item{m.accounts[0].Chats[0], carol}
		m.chats.SetItems(m.accounts[0].Chats)
		m.startOpen(message, false)
		if got := m.composeValue(); got != "mine" {
			t.Errorf("draft = %q, want the chat's own", got)
		}
	})
	t.Run("roster", func(t *testing.T) {
		m := setup()
		m.startOpen(roster, false)
		md := m.modals.Find(addContactModalID)
		if md == nil {
			t.Fatal("add contact form not opened")
		}
		if view := md.Body.(*modal.Form).View(); !strings.Contains(view, "dave@example.test") {
			t.Errorf("add contact form = %q", view)
		}
	})
}
