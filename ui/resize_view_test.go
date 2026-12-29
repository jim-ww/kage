package ui

import (
	"strconv"
	"strings"
	"testing"
	"time"
)

// longChatModel is a chat of 60 messages, each of several lines, the
// newest at the bottom.
func longChatModel(t *testing.T) Model {
	t.Helper()
	m := newChatPaneModel(t, viewChat)
	msgs := make([]Message, 60)
	for i := range msgs {
		msgs[i] = Message{ID: "m" + strconv.Itoa(i), StoreID: int64(i + 1), Content: "message " + strconv.Itoa(i) + strings.Repeat(" word", 60),
			Author: "bob", SentAt: time.Unix(int64(1000+i), 0)}
	}
	m.accounts[0].Messages[0] = msgs
	m.selectedMsg = 59
	m.refreshViewport()
	m.viewport.GotoBottom()
	return m
}

// topMessage is the message at the top of the view.
func topMessage(m Model) int { return m.msgIndexAtOffset(m.viewport.YOffset()) }

// widthChanges are what makes the chat wider or narrower.
var widthChanges = map[string][]Msg{
	"window narrower":            {evResize(80, 40)},
	"window wider":               {evResize(160, 40)},
	"window lower":               {evResize(100, 20)},
	"window there and back":      {evResize(70, 30), evResize(100, 40)},
	"too small for list or chat": {evResize(40, 20), evResize(100, 40)},
	"chat list hidden":           {evKey("ctrl+shift+\\")},
	"chat list hidden and shown": {evKey("ctrl+shift+\\"), evKey("ctrl+shift+\\")},
}

// TestWidthChangeKeepsPlace: whatever changes the chat's width, a chat
// scrolled up shows the same message at the top, one at the bottom the
// newest, and every line fits.
func TestWidthChangeKeepsPlace(t *testing.T) {
	for name, msgs := range widthChanges {
		for _, scrolled := range []bool{true, false} {
			t.Run(name+", scrolled up "+strconv.FormatBool(scrolled), func(t *testing.T) {
				m := longChatModel(t)
				if scrolled {
					m.viewport.SetYOffset(m.msgOffsets[20] + 2)
				}
				for _, msg := range msgs {
					m = run(t, m, msg)
				}
				if m.rowCache().cw != m.messageAreaWidth() {
					t.Errorf("messages are wrapped to %d, the chat is %d wide", m.rowCache().cw, m.messageAreaWidth())
				}
				if got := topMessage(m); scrolled && got != 20 {
					t.Errorf("message %d is at the top, want 20", got)
				}
				if !scrolled && !m.viewport.AtBottom() {
					t.Error("the chat isn't at the bottom")
				}
			})
		}
	}
}

// TestSidebarDragKeepsPlace is TestWidthChangeKeepsPlace for dragging the
// chat list's border, at each step of the way there and back.
func TestSidebarDragKeepsPlace(t *testing.T) {
	m := longChatModel(t)
	m.viewport.SetYOffset(m.msgOffsets[20])
	_ = m.View()
	border := m.zone.Get(zonePaneSidebar).EndX
	before := m.messageAreaWidth()
	m = run(t, m, evClick(border, 10))
	for _, x := range []int{border + 8, border + 20, border + 3} {
		m = run(t, m, evDrag(x, 10))
		if got := topMessage(m); got != 20 || m.rowCache().cw != m.messageAreaWidth() {
			t.Errorf("border at %d: message %d is at the top, want 20; wrapped to %d of %d", x, got, m.rowCache().cw, m.messageAreaWidth())
		}
	}
	m = run(t, m, evRelease(border+3, 10))
	if got := topMessage(m); got != 20 || m.messageAreaWidth() >= before {
		t.Errorf("let go: message %d is at the top, want 20; the chat is %d wide, want less than %d", got, m.messageAreaWidth(), before)
	}
}

// TestHiddenChatKeepsPlace: in a window too narrow for both, the chat comes
// back from behind the list as it was left.
func TestHiddenChatKeepsPlace(t *testing.T) {
	m := longChatModel(t)
	m = run(t, m, evResize(50, 30))
	m.viewport.SetYOffset(m.msgOffsets[20] + 2)
	before := plainText(m.viewport.View())
	m.setSelectedView(viewChats)
	if m.chatAreaWidth() != 0 {
		t.Fatal("the chat is still shown")
	}
	m.setSelectedView(viewChat)
	if after := plainText(m.viewport.View()); after != before {
		t.Errorf("the chat moved:\nbefore:\n%s\nafter:\n%s", before, after)
	}
}
