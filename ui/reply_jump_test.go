package ui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// replyJumpModel is a chat whose loaded window ends with a reply to m5,
// which isn't loaded, and a loader answering with the window around m5.
func replyJumpModel(t *testing.T) (Model, *fakeHistoryLoader) {
	t.Helper()
	around := make([]Message, 10)
	for i := range around {
		around[i] = Message{ID: fmt.Sprintf("m%d", i), StoreID: int64(i + 1), Author: "bob", Content: "old"}
	}
	loaded := []Message{
		{ID: "n1", StoreID: 100, Author: "bob", Content: "later"},
		{ID: "n2", StoreID: 101, Author: "me", IsMe: true, Content: "my reply", ReplyToID: "m5", QuotedAuthor: "bob", QuotedPreview: "old"},
	}
	loader := &fakeHistoryLoader{
		fakeSuccessSender: &fakeSuccessSender{},
		response:          HistoryWindowMsg{Messages: around, HasOlder: true, HasNewer: true},
	}
	m := newTestModelWithMessages(loaded, loader)
	m.width, m.termHeight = 80, 24
	m.updateSizes()
	m.refreshViewport()
	return m, loader
}

func assertLandedOnM5(t *testing.T, m Model, loader *fakeHistoryLoader, run func() tea.Msg) {
	t.Helper()
	if loader.lastAnchor == nil || loader.lastAnchor.ID != "m5" {
		t.Fatalf("LoadHistoryWindow anchor = %+v, want the replied-to message's ID", loader.lastAnchor)
	}
	next, cmd, handled := m.handleEventMsg(run())
	if !handled {
		t.Fatal("HistoryWindowMsg was not handled")
	}
	msgs := next.accounts[0].Messages[0]
	if next.selectedMsg < 0 || msgs[next.selectedMsg].ID != "m5" {
		t.Fatalf("selected %d, want m5", next.selectedMsg)
	}
	if next.flashMsgIdx != next.selectedMsg || cmd == nil {
		t.Fatalf("flash on %d (cmd %v), want m5 flashed", next.flashMsgIdx, cmd != nil)
	}
}

// TestClickingAReplyLoadsItsTarget: the quote above a reply whose target
// isn't loaded is clickable, and loads the window around the target.
func TestClickingAReplyLoadsItsTarget(t *testing.T) {
	m, loader := replyJumpModel(t)
	m, cmd := clickZone(t, m, zoneMessageReply(1))
	if cmd == nil {
		t.Fatal("click loaded nothing")
	}
	assertLandedOnM5(t, m, loader, func() tea.Msg { return cmd() })
}

// TestGoToRepliedFromTheMenu is the same from the message menu, the
// keyboard's way there.
func TestGoToRepliedFromTheMenu(t *testing.T) {
	m, loader := replyJumpModel(t)
	m.selectedMsg = 1
	found := false
	for _, it := range m.messageContextMenuItems(1) {
		found = found || it.label == "Go to replied message"
	}
	if !found {
		t.Fatal("no Go to replied message in the reply's menu")
	}
	cmd := m.actionGoToReplied()
	if cmd == nil {
		t.Fatal("loaded nothing")
	}
	assertLandedOnM5(t, m, loader, func() tea.Msg { return cmd() })
}

// TestAStoredQuoteShowsNoFileKey: a quote stored with an aesgcm:// URL
// in it (XEP-0454: its fragment is the file's key) shows the file's name.
func TestAStoredQuoteShowsNoFileKey(t *testing.T) {
	const url = "aesgcm://upload.example.com/x/pic.jpg#8c3d050e9386ec173861778f68e9af38a97aaf82faa4063b4d0878a61261534410c8a84331eaac851759f587"
	m, _ := replyJumpModel(t)
	m.accounts[0].Messages[0][1].QuotedPreview = url
	m.refreshViewport()
	view := ansi.Strip(m.View().Content)
	if strings.Contains(view, "aesgcm://") || !strings.Contains(view, "pic.jpg") {
		t.Fatalf("quote shows the URL, or not the name:\n%s", view)
	}
}
