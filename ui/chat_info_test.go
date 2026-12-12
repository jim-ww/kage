package ui

import (
	"image/color"
	"maps"
	"strings"
	"testing"

	"charm.land/bubbles/v2/list"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/jim-ww/kage/ui/modal"
)

// TestChatInfoFromStatusBarAndMenu: clicking the chat's name in the status
// bar opens its contact info, as does the chat menu's Info item.
func TestChatInfoFromStatusBarAndMenu(t *testing.T) {
	m := newTestModelWithManyMessages(3)
	chat := Chat{
		Name: "Bob", Address: "bob@example.test", Presence: PresenceAway, Subscription: "to",
		Resources: []ResourcePresence{{Resource: "phone1", Presence: PresenceAway, Name: "Conversations"}},
	}
	m.accounts[0].Chats = []list.Item{chat}
	m.chats.SetItems(m.accounts[0].Chats)
	m.chats.Select(0)
	m.width, m.termHeight = 100, 30
	m.updateSizes()

	m, _ = clickZone(t, m, zoneChatStatusBar)
	if !m.modals.Open() {
		t.Fatal("clicking the status bar opened nothing")
	}
	view := ansi.Strip(m.View().Content)
	for _, want := range []string{"Address: bob@example.test", "Conversations (phone1)", "you see them, they don't see you"} {
		if !strings.Contains(view, want) {
			t.Errorf("contact info lacks %q:\n%s", want, view)
		}
	}

	m.modals.Close()
	items := m.chatItemContextMenuItems(0)
	last := items[len(items)-1]
	if last.label != "Info" || last.key != 'i' {
		t.Fatalf("chat menu's last item = %q %q, want Info on i", last.label, last.key)
	}
	last.run(&m)
	if modalTitle(m) != "Bob" {
		t.Fatalf("chat menu Info opened %q, want Bob's info", modalTitle(m))
	}
}

// TestChatInfoShowsAvatar: a contact with an avatar has it drawn left of
// the info lines, one without has the lines alone.
func TestChatInfoShowsAvatar(t *testing.T) {
	ClearAvatarImages()
	t.Cleanup(ClearAvatarImages)
	m := newTestModelWithManyMessages(1)
	m.width, m.termHeight = 100, 30
	m.updateSizes()

	m.actionChatInfo()
	if strings.Contains(m.View().Content, "▀") {
		t.Fatal("info without an avatar draws a picture")
	}
	m.modals.Close()

	SetAvatarImage("bob@example.test", solidImage(64, 64, color.RGBA{40, 120, 200, 255}, 0))
	m.actionChatInfo()
	view := ansi.Strip(m.View().Content)
	var row string
	for _, l := range strings.Split(view, "\n") {
		if strings.Contains(l, "Address: bob@example.test") {
			row = l
		}
	}
	if !strings.Contains(row, "▀") || strings.Index(row, "▀") > strings.Index(row, "Address:") {
		t.Fatalf("avatar not drawn left of the info lines; address row %q", row)
	}
}

// TestChatInfoShowsVCard: a contact's info screen asks for their vCard and
// shows what it says once it arrives; one for another chat changes nothing.
func TestChatInfoShowsVCard(t *testing.T) {
	m := newTestModelWithManyMessages(1)
	chat := Chat{Name: "Bob", Address: "bob@example.test"}
	m.accounts[0].Chats = []list.Item{chat}
	m.chats.SetItems(m.accounts[0].Chats)
	m.chats.Select(0)
	m.width, m.termHeight = 100, 30
	m.updateSizes()

	if cmd := m.actionChatInfo(); cmd == nil {
		t.Fatal("contact info asked for nothing")
	}
	card := VCard{Nickname: "bobby", Emails: []string{"bob@mail.test"}, Description: "line one\nline two"}
	m.applyVCard(VCardMsg{AccountIdx: 0, JID: "carol@example.test", Card: VCard{Nickname: "carol"}})
	m.applyVCard(VCardMsg{AccountIdx: 0, JID: chat.Address, Card: card})
	view := ansi.Strip(m.View().Content)
	for _, want := range []string{"Address: bob@example.test", "Nickname: bobby", "Email: bob@mail.test", "  line two"} {
		if !strings.Contains(view, want) {
			t.Errorf("contact info lacks %q:\n%s", want, view)
		}
	}
	if strings.Contains(view, "carol") {
		t.Errorf("another chat's vCard shown:\n%s", view)
	}
}

// recordingVCardDaemon records the vCard changes saved.
type recordingVCardDaemon struct {
	stubDaemon
	saved map[string]string
}

func (d *recordingVCardDaemon) SaveVCard(_ int, changes map[string]string) tea.Msg {
	d.saved = changes
	return VCardSavedMsg{}
}

// TestProfileSavesChanges: the profile screen is filled with the account's
// vCard and saves only the fields changed.
func TestProfileSavesChanges(t *testing.T) {
	m := newTestModelWithManyMessages(1)
	d := &recordingVCardDaemon{}
	m.daemon = d
	m.width, m.termHeight = 100, 30
	m.updateSizes()
	m.openProfile(0)
	body := m.profileOpen(0)
	if body == nil || !body.Busy() {
		t.Fatal("profile isn't open loading")
	}
	m.applyProfileVCard(VCardMsg{AccountIdx: 0, JID: m.accounts[0].Name, Card: VCard{FullName: "Me", Emails: []string{"a@b.test", "c@d.test"}, Description: "two\nlines"}})
	if body.Busy() || body.Fields[0].Value() != "Me" || body.Fields[2].Value() != "a@b.test" {
		t.Fatalf("profile after load: busy %v, values %q", body.Busy(), body.Values())
	}
	body.Fields[1].(*modal.Input).Model.SetValue(" me ")
	body.Fields[0].(*modal.Input).Model.SetValue("")
	md := m.modals.Find(profileModalID)
	cmd := md.OnAct(&m, body.Values())
	if cmd == nil {
		t.Fatal("saving sent nothing")
	}
	msg := cmd()
	want := map[string]string{"FN": "", "NICKNAME": "me"}
	if !maps.Equal(d.saved, want) {
		t.Errorf("saved %v, want %v", d.saved, want)
	}
	m.profileSaved(msg.(VCardSavedMsg))
	if m.profileOpen(0) != nil {
		t.Error("profile still open once saved")
	}
}
