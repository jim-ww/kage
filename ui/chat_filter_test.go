package ui

import (
	"strings"
	"testing"

	"github.com/jim-ww/kage/ui/rowlist"
)

// peopleWorld has two accounts: the first with ann, ben and cid, ben's chat
// open, the second with dan and dot.
func peopleWorld() goldenWorld {
	account := func(name string, people ...string) Account {
		a := Account{Name: name, Status: PresenceOnline, Messages: map[int][]Message{}}
		for i, p := range people {
			a.Chats = append(a.Chats, Chat{Name: p, Address: p + "@x.test", LastMessage: "preview", LastActivity: ts(14, 9, 30-i)})
			a.Messages[i] = []Message{{ID: p, Author: p, Content: "said by " + p, SentAt: ts(14, 9, 30-i)}}
		}
		return a
	}
	w := defaultWorld()
	w.accounts = []Account{account("one@x.test", "ann", "ben", "cid"), account("two@x.test", "dan", "dot")}
	w.openChat, w.inList = "ben@x.test", true
	return w
}

func startPeople(t *testing.T) *driver {
	t.Helper()
	fixClock(t)
	return peopleWorld().start(t, 120, 40)
}

// wantShown checks which chat is selected, and that it's its messages that
// are shown, once the selection has settled.
func wantShown(t *testing.T, d *driver, who string) {
	t.Helper()
	d.wait(2 * chatSwitchDebounce)
	if got := d.m.selectedAddress(); got != who+"@x.test" {
		t.Errorf("%q is selected, want %s", got, who)
	}
	if screen := plainText(d.m.View()); !strings.Contains(screen, "said by "+who) {
		t.Errorf("%s's messages aren't shown:\n%s", who, screen)
	}
}

// TestFilterKeepsChat: the open chat stays while a filter is typed, and when
// it's given up; enter goes to the best match, which clearing the filter
// keeps.
func TestFilterKeepsChat(t *testing.T) {
	for name, tc := range map[string]struct {
		do       func(d *driver)
		selected string
		state    rowlist.FilterState
	}{
		"opened":          {func(d *driver) { d.key("/") }, "ben", rowlist.Filtering},
		"typed":           {func(d *driver) { d.key("/"); d.typ("cid") }, "ben", rowlist.Filtering},
		"none match":      {func(d *driver) { d.key("/"); d.typ("zz") }, "ben", rowlist.Filtering},
		"given up":        {func(d *driver) { d.key("/"); d.typ("cid"); d.key("esc") }, "ben", rowlist.Unfiltered},
		"given up, empty": {func(d *driver) { d.keys("/ esc") }, "ben", rowlist.Unfiltered},
		"enter on none":   {func(d *driver) { d.key("/"); d.typ("zz"); d.key("enter") }, "ben", rowlist.Unfiltered},
		"enter":           {func(d *driver) { d.key("/"); d.typ("cid"); d.key("enter") }, "cid", rowlist.FilterApplied},
		"cleared":         {func(d *driver) { d.key("/"); d.typ("cid"); d.keys("enter esc") }, "cid", rowlist.Unfiltered},
		"typed again, given up": {func(d *driver) {
			d.key("/")
			d.typ("cid")
			d.keys("enter / backspace backspace backspace")
			d.typ("ann")
			d.key("esc")
		}, "cid", rowlist.Unfiltered},
		"re-sorted while typed": {func(d *driver) {
			d.key("/")
			d.typ("ann")
			d.send(IncomingMessageMsg{From: "cid@x.test", Message: Message{ID: "n", Content: "new", SentAt: ts(14, 10, 0)}})
			d.key("esc")
		}, "ben", rowlist.Unfiltered},
	} {
		t.Run(name, func(t *testing.T) {
			d := startPeople(t)
			tc.do(d)
			wantShown(t, d, tc.selected)
			if got := d.m.chats.FilterState(); got != tc.state {
				t.Errorf("the list is %s, want %s", got, tc.state)
			}
		})
	}
}

// TestFilterNeverSwapsChat: a chat a set filter leaves out is opened, or
// stays open, all the same: another in its place would get what's written.
func TestFilterNeverSwapsChat(t *testing.T) {
	for name, tc := range map[string]struct {
		do   func(d *driver)
		want string
	}{
		"opened from elsewhere": {func(d *driver) {
			d.do(func(m *Model) Cmd { return m.openChatByAddress(0, "ann@x.test") })
		}, "ann"},
		"renamed": {func(d *driver) {
			d.key("enter")
			d.send(ChatAddedMsg{Chat: Chat{Name: "xyz", Address: "cid@x.test"}})
		}, "cid"},
	} {
		t.Run(name, func(t *testing.T) {
			d := startPeople(t)
			d.key("/")
			d.typ("cid")
			d.key("enter")
			tc.do(d)
			wantShown(t, d, tc.want)
			if d.m.openChatAddress != tc.want+"@x.test" {
				t.Errorf("writing to %q, want %s", d.m.openChatAddress, tc.want)
			}
		})
	}
}

// TestWheelOverFilteredChats: the wheel goes through the chats shown.
func TestWheelOverFilteredChats(t *testing.T) {
	d := startPeople(t)
	d.send(ChatAddedMsg{Chat: Chat{Name: "bill", Address: "bill@x.test"}, Messages: []Message{{ID: "b", Author: "bill", Content: "said by bill", SentAt: ts(13, 9, 0)}}})
	d.key("/")
	d.typ("b")
	d.key("enter")
	first := d.m.selectedAddress()
	x, y := d.zoneAt(zonePaneSidebar)
	other := map[string]string{"ben@x.test": "bill", "bill@x.test": "ben"}[first]
	d.wheel(true, x+2, y+4)
	wantShown(t, d, other)
	d.wheel(false, x+2, y+4)
	wantShown(t, d, strings.TrimSuffix(first, "@x.test"))
}

// TestFilterLeftWithAccount: another account's chats aren't filtered by what
// was typed for the last one's.
func TestFilterLeftWithAccount(t *testing.T) {
	d := startPeople(t)
	d.key("/")
	d.typ("cid")
	d.key("enter")
	d.do(func(m *Model) Cmd { return m.switchAccount(1) })
	if n := len(d.m.chats.VisibleItems()); n != 2 {
		t.Errorf("%d chats are shown, want both", n)
	}
	wantShown(t, d, "dan")
}

// TestChangeKeepsChatInPlace: a change to a chat's newest message is
// previewed, but doesn't make the chat the most recent.
func TestChangeKeepsChatInPlace(t *testing.T) {
	for name, msg := range map[string]Msg{
		"edited":    MessageCorrectedMsg{From: "cid@x.test", ReplaceID: "cid", NewContent: "edited"},
		"retracted": MessageRetractedMsg{From: "cid@x.test", RetractID: "cid"},
		"reacted":   MessageReactionsMsg{From: "cid@x.test", MessageID: "cid", Reactions: []Reaction{{Emoji: "👍", Count: 1}}},
	} {
		t.Run(name, func(t *testing.T) {
			d := startPeople(t)
			d.send(msg)
			chat := d.m.accounts[0].Chats[2]
			if chat.Address != "cid@x.test" || !chat.LastActivity.Equal(ts(14, 9, 28)) {
				t.Errorf("third is %s, active %v; want cid, as before", chat.Address, chat.LastActivity)
			}
			if chat.LastMessage == "preview" {
				t.Error("the change isn't previewed")
			}
		})
	}
}
