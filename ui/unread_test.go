package ui

import (
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"charm.land/bubbles/v2/list"
	tea "charm.land/bubbletea/v2"
)

// runCmd executes cmd and, if it produced a tea.BatchMsg, recursively
// executes every sub-command too — mirroring what the real Program loop
// does, since Update() itself only returns commands without running them.
// Needed here so Daemon side effects (which ride inline func()
// tea.Msg closures batched alongside the list-item refresh) actually fire.
func runCmd(cmd tea.Cmd) {
	if cmd == nil || isTimerCmd(cmd) {
		return
	}
	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, c := range batch {
			runCmd(c)
		}
	}
}

// isTimerCmd reports whether cmd waits out a timer: a tea.Tick, such as
// the idle-activity one Model.Update batches onto every keyboard/mouse
// message (see isActivityMsg in update.go), or a text input's cursor blink.
// Running one would block for its real duration, up to notifyIdleTimeout's
// 10 minutes.
func isTimerCmd(cmd tea.Cmd) bool {
	if cmd == nil {
		return false
	}
	name := runtime.FuncForPC(reflect.ValueOf(cmd).Pointer()).Name()
	return strings.Contains(name, "bubbletea/v2.Tick.func1") || strings.Contains(name, "cursor.(*Model).Blink.func1")
}

// nonIdleCmd runs cmd, unwrapping any tea.BatchMsg, and returns the first
// resulting message that isn't the idle-activity timer — or nil if that
// timer was the only thing batched. Sub-commands identified as the idle
// timer are never invoked.
func nonIdleCmd(cmd tea.Cmd) tea.Msg {
	if cmd == nil || isTimerCmd(cmd) {
		return nil
	}
	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, c := range batch {
			if m := nonIdleCmd(c); m != nil {
				return m
			}
		}
		return nil
	}
	return msg
}

// fakeReadTrackerSender combines fakeSuccessSender with Daemon so
// New's sender.(Daemon) type assertion picks it up, and records
// resets so persistence can be asserted alongside in-memory state.
type fakeReadTrackerSender struct {
	fakeSuccessSender
	resets int
}

func (f *fakeReadTrackerSender) ResetChatUnread(accountJID, chatAddress string) error {
	f.resets++
	return nil
}

func (f *fakeReadTrackerSender) ChatUnreadCounts(accountJID string) (map[string]int, error) {
	return nil, nil
}

// newUnreadTestModel is one account (me@example.test) with a single chat
// with bob, shown in view.
func newUnreadTestModel(sender *fakeReadTrackerSender, view selectedView) Model {
	m := newTestModelWithSender(sender, nil)
	chat := Chat{Address: "bob@example.test"}
	m.accounts = []Account{{Name: "me@example.test", Chats: []list.Item{chat}, Messages: map[int][]Message{}}}
	m.currentAccount = 0
	m.chats.SetItems(m.accounts[0].Chats)
	m.chats.Select(0)
	m.selectedView = view
	return m
}

func unreadOf(m Model) int {
	return m.chats.Items()[0].(Chat).Unread
}

// TestChatUnreadMsgSetsCount guards that the chat list shows whatever count
// the daemon pushes, including a zero from another client having read the
// chat, and that an incoming message alone never counts: the daemon does
// that, since only it knows whether any attached TUI is reading the chat.
func TestChatUnreadMsgSetsCount(t *testing.T) {
	sender := &fakeReadTrackerSender{}
	m := newUnreadTestModel(sender, viewChats)

	next, cmd := m.Update(IncomingMessageMsg{AccountIdx: 0, From: "bob@example.test", Message: Message{ID: "m1", Content: "hi"}})
	m = next.(Model)
	runCmd(cmd)
	if got := unreadOf(m); got != 0 {
		t.Fatalf("Unread after an incoming message alone = %d, want 0", got)
	}

	next, cmd = m.Update(ChatUnreadMsg{AccountJID: "me@example.test", ChatAddress: "bob@example.test", Count: 2})
	m = next.(Model)
	runCmd(cmd)
	if got := unreadOf(m); got != 2 {
		t.Fatalf("Unread after ChatUnreadMsg = %d, want 2", got)
	}

	// Another account's chat with the same address is left alone.
	next, cmd = m.Update(ChatUnreadMsg{AccountJID: "other@example.test", ChatAddress: "bob@example.test", Count: 5})
	m = next.(Model)
	runCmd(cmd)
	if got := unreadOf(m); got != 2 {
		t.Fatalf("Unread after another account's ChatUnreadMsg = %d, want 2", got)
	}

	next, cmd = m.Update(ChatUnreadMsg{AccountJID: "me@example.test", ChatAddress: "bob@example.test"})
	m = next.(Model)
	runCmd(cmd)
	if got := unreadOf(m); got != 0 {
		t.Fatalf("Unread after the chat was read elsewhere = %d, want 0", got)
	}
	if sender.resets != 0 {
		t.Fatalf("ResetChatUnread calls = %d, want 0", sender.resets)
	}
}

// TestChatUnreadMsgOnReadChatResets covers a count the daemon made before it
// heard this client had opened the chat (focus is reported asynchronously):
// the chat is being read, so it's cleared rather than shown.
func TestChatUnreadMsgOnReadChatResets(t *testing.T) {
	sender := &fakeReadTrackerSender{}
	m := newUnreadTestModel(sender, viewChat)

	next, cmd := m.Update(ChatUnreadMsg{AccountJID: "me@example.test", ChatAddress: "bob@example.test", Count: 1})
	m = next.(Model)
	runCmd(cmd)
	if got := unreadOf(m); got != 0 {
		t.Fatalf("Unread on the chat being read = %d, want 0", got)
	}
	if sender.resets != 1 {
		t.Fatalf("ResetChatUnread calls = %d, want 1", sender.resets)
	}
}

// TestUnreadSkipsFocusedChatBelowTopOfList is the regression for "notification
// appears and the tray badge lights while I”'m actively in the chat".
//
// The incoming message bumps its chat”'s activity, which re-sorts the list
// (setChatLastMessage -> sortChatsByActivity) and moves it to the top from
// wherever it was. Everything after that in the handler used the index taken
// *before* the sort, so a chat open and focused anywhere but the top was
// asked about under a stale index: it looked unfocused (counted unread, and
// the count landed on whichever chat had taken that index) and off-screen (no
// repaint).
func TestUnreadSkipsFocusedChatBelowTopOfList(t *testing.T) {
	sender := &fakeReadTrackerSender{}
	m := newTestModelWithSender(sender, nil)
	now := time.Now()
	// alice sorts first, so the focused chat (bob) sits below the top.
	alice := Chat{Name: "alice", Address: "alice@example.test", LastActivity: now}
	bob := Chat{Name: "bob", Address: "bob@example.test", LastActivity: now.Add(-time.Hour)}
	m.accounts = []Account{{Chats: []list.Item{alice, bob}, Messages: map[int][]Message{}}}
	m.currentAccount = 0
	m.chats.SetItems(m.accounts[0].Chats)
	m.chats.Select(1)
	m.selectedView = viewChat // bob is open and being read

	next, cmd := m.Update(IncomingMessageMsg{AccountIdx: 0, From: bob.Address, Message: Message{ID: "m1", Content: "hi"}})
	m = next.(Model)
	runCmd(cmd)

	// bob has just become the most recent, so it is now the top row - and
	// the selection followed it there.
	if got := m.chats.Items()[0].(Chat).Address; got != bob.Address {
		t.Fatalf("top chat after the message = %q, want %q", got, bob.Address)
	}
	if got := m.chats.GlobalIndex(); got != 0 {
		t.Fatalf("selected index after the sort = %d, want 0", got)
	}
	for _, item := range m.chats.Items() {
		if chat := item.(Chat); chat.Unread != 0 {
			t.Fatalf("Unread on %s = %d, want 0 - the chat was open and focused", chat.Address, chat.Unread)
		}
	}
}

// TestUnreadResetsOnOpenChat guards that opening a chat (openCurrentChat,
// the funnel used by Enter/click/etc.) zeroes its unread count, in memory
// and via Daemon.
func TestUnreadResetsOnOpenChat(t *testing.T) {
	sender := &fakeReadTrackerSender{}
	m := newTestModelWithSender(sender, nil)
	chat := Chat{Address: "bob@example.test", Unread: 3}
	m.accounts = []Account{{Chats: []list.Item{chat}, Messages: map[int][]Message{}}}
	m.currentAccount = 0
	m.chats.SetItems(m.accounts[0].Chats)
	m.chats.Select(0)
	m.selectedView = viewChats

	next, cmd := m.openCurrentChat()
	m = next.(Model)
	runCmd(cmd)
	if got := m.chats.Items()[0].(Chat).Unread; got != 0 {
		t.Fatalf("Unread after opening chat = %d, want 0", got)
	}
	if sender.resets != 1 {
		t.Fatalf("ResetChatUnread calls = %d, want 1", sender.resets)
	}
}

// TestUnreadResetPersistsWhenAlreadyZeroLocally guards the self-heal: this
// client showing a chat as read says nothing about the stored count, which
// another attached TUI (or the daemon, while none was attached) may have
// written. Skipping the reset left a count nothing could clear, keeping the
// tray's unread dot lit on a read chat.
func TestUnreadResetPersistsWhenAlreadyZeroLocally(t *testing.T) {
	sender := &fakeReadTrackerSender{}
	m := newTestModelWithSender(sender, nil)
	chat := Chat{Address: "bob@example.test"} // Unread already 0 here
	m.accounts = []Account{{Chats: []list.Item{chat}, Messages: map[int][]Message{}}}
	m.currentAccount = 0
	m.chats.SetItems(m.accounts[0].Chats)
	m.chats.Select(0)
	m.selectedView = viewChats

	next, cmd := m.openCurrentChat()
	m = next.(Model)
	runCmd(cmd)
	if sender.resets != 1 {
		t.Fatalf("ResetChatUnread calls = %d, want 1", sender.resets)
	}
}

// TestChatDescriptionShowsUnreadCount guards the chat-list description
// prefix used to surface the unread badge.
func TestChatDescriptionShowsUnreadCount(t *testing.T) {
	c := Chat{Name: "bob", Address: "bob@example.test", LastMessage: "hi", Unread: 3}
	if got, want := c.Description(), "(3) hi"; got != want {
		t.Fatalf("Description() = %q, want %q", got, want)
	}
	c2 := Chat{Name: "bob", Unread: 2}
	if got, want := c2.Description(), "(2)"; got != want {
		t.Fatalf("Description() with no LastMessage/Address = %q, want %q", got, want)
	}
	c3 := Chat{Name: "bob", Address: "bob@example.test", LastMessage: "hi"}
	if got, want := c3.Description(), "hi"; got != want {
		t.Fatalf("Description() with zero Unread = %q, want %q", got, want)
	}
}

// TestUnreadWhileTerminalUnfocusedAndClearedOnReturn pins the UI's "read"
// rule against the daemon's: the daemon counts a message whenever no client
// reports itself focused on that chat (Daemon, gated on focused &&
// !idle), so a chat left open in a terminal the user has switched away from
// shows the count. Returning to the terminal marks it read.
func TestUnreadWhileTerminalUnfocusedAndClearedOnReturn(t *testing.T) {
	sender := &fakeReadTrackerSender{}
	m := newUnreadTestModel(sender, viewChat) // open and on screen the whole time

	// The user switches away from the terminal.
	next, cmd := m.Update(tea.BlurMsg{})
	m = next.(Model)
	runCmd(cmd)

	next, cmd = m.Update(ChatUnreadMsg{AccountJID: "me@example.test", ChatAddress: "bob@example.test", Count: 1})
	m = next.(Model)
	runCmd(cmd)
	if got := unreadOf(m); got != 1 {
		t.Fatalf("Unread while the terminal was unfocused = %d, want 1", got)
	}
	if sender.resets != 0 {
		t.Fatalf("ResetChatUnread calls while unfocused = %d, want 0", sender.resets)
	}

	// And back: the chat is being read again.
	next, cmd = m.Update(tea.FocusMsg{})
	m = next.(Model)
	runCmd(cmd)
	if got := unreadOf(m); got != 0 {
		t.Fatalf("Unread after returning to the terminal = %d, want 0", got)
	}
	if sender.resets == 0 {
		t.Fatal("no ResetChatUnread after returning to the terminal; the tray dot would stay lit")
	}
}

// Same for the idle fallback, which is what covers terminals that never
// report focus at all: while idle the count shows, and the next keystroke
// marks the open chat read again.
func TestUnreadWhileIdleAndClearedOnActivity(t *testing.T) {
	sender := &fakeReadTrackerSender{}
	m := newUnreadTestModel(sender, viewChat)

	next, cmd := m.Update(idleMsg{at: m.lastActivity.Add(notifyIdleTimeout)})
	m = next.(Model)
	runCmd(cmd)
	if !m.idle {
		t.Fatal("test setup: model did not go idle")
	}

	next, cmd = m.Update(ChatUnreadMsg{AccountJID: "me@example.test", ChatAddress: "bob@example.test", Count: 1})
	m = next.(Model)
	runCmd(cmd)
	if got := unreadOf(m); got != 1 {
		t.Fatalf("Unread while idle = %d, want 1", got)
	}

	next, _ = m.Update(keyText("x"))
	m = next.(Model)
	if got := unreadOf(m); got != 0 {
		t.Fatalf("Unread after the next keystroke = %d, want 0", got)
	}
}

// Returning to the terminal after going idle is activity too: a message
// arriving right after, before any keystroke, is being read.
func TestFocusAfterIdleCountsAsActivity(t *testing.T) {
	sender := &fakeReadTrackerSender{}
	m := newUnreadTestModel(sender, viewChat)

	next, cmd := m.Update(tea.BlurMsg{})
	m = next.(Model)
	runCmd(cmd)
	next, cmd = m.Update(idleMsg{at: m.lastActivity.Add(notifyIdleTimeout)})
	m = next.(Model)
	runCmd(cmd)
	next, cmd = m.Update(tea.FocusMsg{})
	m = next.(Model)
	runCmd(cmd)
	if m.idle {
		t.Fatal("still idle after the terminal regained focus")
	}

	next, cmd = m.Update(ChatUnreadMsg{AccountJID: "me@example.test", ChatAddress: "bob@example.test", Count: 1})
	m = next.(Model)
	runCmd(cmd)
	if got := unreadOf(m); got != 0 {
		t.Fatalf("Unread right after regaining focus = %d, want 0", got)
	}
}

// A keystroke means the terminal has focus even if the focus-in event never
// came: a message arriving mid-conversation isn't counted unread.
func TestKeystrokeAfterLostFocusInCountsAsFocused(t *testing.T) {
	sender := &fakeReadTrackerSender{}
	m := newUnreadTestModel(sender, viewChat)

	next, cmd := m.Update(tea.BlurMsg{})
	m = next.(Model)
	runCmd(cmd)
	next, cmd = m.Update(keyText("x"))
	m = next.(Model)
	runCmd(cmd)
	if !m.focused {
		t.Fatal("not focused after typing in the terminal")
	}

	next, cmd = m.Update(ChatUnreadMsg{AccountJID: "me@example.test", ChatAddress: "bob@example.test", Count: 1})
	m = next.(Model)
	runCmd(cmd)
	if got := unreadOf(m); got != 0 {
		t.Fatalf("Unread while typing in the chat = %d, want 0", got)
	}
}

// Pointing into the chat pane from the chat list focuses it without opening
// the chat: the count that piled up while the list had focus must go as the
// chat is now being read, not linger until the chat is reopened.
func TestUnreadClearedOnPointerEnteringChatPane(t *testing.T) {
	sender := &fakeReadTrackerSender{}
	m := newUnreadTestModel(sender, viewChats)
	next, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m = next.(Model)

	next, cmd := m.Update(ChatUnreadMsg{AccountJID: "me@example.test", ChatAddress: "bob@example.test", Count: 1})
	m = next.(Model)
	runCmd(cmd)
	if got := unreadOf(m); got != 1 {
		t.Fatalf("Unread with the chat list focused = %d, want 1", got)
	}

	_ = m.View()
	z := m.zone.Get(zonePaneViewport)
	if z.IsZero() {
		t.Fatal("zonePaneViewport has no bounds after View()")
	}
	next, cmd = m.Update(tea.MouseMotionMsg{X: z.StartX, Y: z.StartY})
	m = next.(Model)
	runCmd(cmd)
	if m.selectedView != viewChat {
		t.Fatalf("selectedView after pointing into the chat pane = %v, want viewChat", m.selectedView)
	}
	if got := unreadOf(m); got != 0 {
		t.Fatalf("Unread after pointing into the chat pane = %d, want 0", got)
	}
	if sender.resets == 0 {
		t.Fatal("no ResetChatUnread after pointing into the chat pane")
	}
}
