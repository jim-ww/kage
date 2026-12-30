package ui

import (
	"errors"
	"maps"
	"strings"
	"testing"
)

// failingDrafts stores drafts by address, or fails with err.
type failingDrafts struct {
	goldenDaemon
	saved map[string]string
	err   error
}

func (f *failingDrafts) SaveDraft(_, address, text string) error {
	if f.err == nil {
		f.saved[address] = text
	}
	return f.err
}

// startDrafts is ben's chat open in peopleWorld, on a daemon that fails to
// store drafts.
func startDrafts(t *testing.T) (*driver, *failingDrafts) {
	t.Helper()
	fixClock(t)
	f := &failingDrafts{saved: map[string]string{}, err: errors.New("disk full")}
	w := peopleWorld()
	w.daemon, w.inList = f, false
	return w.start(t, 120, 40), f
}

// pause is typing left alone long enough for the draft to be saved.
func pause(d *driver) {
	d.send(draftSaveMsg{accountIdx: d.m.openChatAccountIdx, addr: d.m.openChatAddress, gen: d.m.draftSaveGen})
}

// TestUnsavedDraftSaid: a draft that isn't saved is said once, not at every
// pause, and again if it happens after one was.
func TestUnsavedDraftSaid(t *testing.T) {
	d, f := startDrafts(t)
	typeOn := func() int {
		d.typ("x")
		pause(d)
		return d.m.noticeID
	}
	before := d.m.noticeID
	first := typeOn()
	if first != before+1 || !strings.Contains(d.m.noticeText, "ben@x.test") || !strings.Contains(d.m.noticeText, "disk full") {
		t.Fatalf("%d notices, the last %q; want one saying why", first-before, d.m.noticeText)
	}
	if typeOn() != first {
		t.Error("said again at the next pause")
	}
	f.err = nil
	if typeOn() != first || f.saved["ben@x.test"] != "xxx" {
		t.Errorf("saved %q, notice %q", f.saved, d.m.noticeText)
	}
	f.err = errors.New("disk full")
	if typeOn() != first+1 {
		t.Error("not said once it fails again")
	}
}

// TestUnsavedDraftsSavedOnExit: drafts that couldn't be saved are on the way
// out, the open chat's and the others', and one that still can't is told.
func TestUnsavedDraftsSavedOnExit(t *testing.T) {
	d, f := startDrafts(t)
	d.typ("to ben")
	pause(d)
	d.do(func(m *Model) Cmd { return m.openChatByAddress(0, "cid@x.test") })
	d.typ("to cid")
	pause(d)

	if err := d.m.FlushDraft(); err == nil || !strings.Contains(err.Error(), "ben@x.test") || !strings.Contains(err.Error(), "cid@x.test") {
		t.Errorf("still failing, the exit says %v", err)
	}
	f.err = nil
	if err := d.m.FlushDraft(); err != nil {
		t.Error(err)
	}
	if want := map[string]string{"ben@x.test": "to ben", "cid@x.test": "to cid"}; !maps.Equal(f.saved, want) {
		t.Errorf("saved %q, want %q", f.saved, want)
	}
}

// TestDraftBeingSavedOnExit: a draft whose save has no answer yet is saved
// on the way out: that save ends with kage.
func TestDraftBeingSavedOnExit(t *testing.T) {
	d, f := startDrafts(t)
	f.err = nil
	d.typ("to ben")
	d.m.saveChatDraft(0, d.m.chatIndexByAddress(0, "ben@x.test"), "to ben") // its command never ran
	if err := d.m.FlushDraft(); err != nil || f.saved["ben@x.test"] != "to ben" {
		t.Errorf("saved %q, %v", f.saved, err)
	}
}

// TestLateDraftAnswer: an answer about an earlier text of a draft that comes
// after the later one's changes nothing: a failure doesn't bring the earlier
// text back on exit, a success doesn't have the later one forgotten.
func TestLateDraftAnswer(t *testing.T) {
	ben := chatKey{0, "ben@x.test"}
	for name, c := range map[string]struct{ later, earlier error }{
		"earlier failed": {earlier: errors.New("disk full")},
		"later failed":   {later: errors.New("disk full")},
	} {
		t.Run(name, func(t *testing.T) {
			d, f := startDrafts(t)
			f.err = c.later
			d.typ("new")
			pause(d)
			d.do(func(m *Model) Cmd { return m.openChatByAddress(0, "cid@x.test") })
			notice := d.m.noticeID
			d.send(draftSavedMsg{key: ben, text: "ne", err: c.earlier})
			if d.m.noticeID != notice {
				t.Errorf("said %q", d.m.noticeText)
			}
			f.err = nil
			if err := d.m.FlushDraft(); err != nil || f.saved[ben.address] != "new" {
				t.Errorf("saved %q (%v), want the later text", f.saved, err)
			}
		})
	}
}

// TestDraftFromElsewhereStands: a draft another TUI stored since isn't
// overwritten on exit by one that couldn't be saved here.
func TestDraftFromElsewhereStands(t *testing.T) {
	d, f := startDrafts(t)
	d.typ("old")
	pause(d)
	d.do(func(m *Model) Cmd { return m.openChatByAddress(0, "cid@x.test") })
	d.do(func(m *Model) Cmd { return m.applyChatDraft(0, m.chatIndexByAddress(0, "ben@x.test"), "newer") })
	f.err = nil
	if err := d.m.FlushDraft(); err != nil || len(f.saved) != 0 {
		t.Errorf("saved %q (%v), want nothing", f.saved, err)
	}
}

// TestEditIsNoDraft: a message being edited isn't saved as the chat's draft,
// neither at a pause nor on exit; the draft put aside for it is.
func TestEditIsNoDraft(t *testing.T) {
	for name, save := range map[string]func(d *driver){
		"pause": pause,
		"exit":  func(d *driver) { _ = d.m.FlushDraft() },
	} {
		t.Run(name, func(t *testing.T) {
			d, f := startDrafts(t)
			f.err = nil
			d.m.accounts[0].Messages[1][0].IsMe = true
			d.typ("draft")
			d.key("ctrl+e")
			if d.m.editingMsg.empty() || d.m.composeValue() != "said by ben" {
				t.Fatalf("test setup: not editing, %q is in the box", d.m.composeValue())
			}
			save(d)
			if got := f.saved["ben@x.test"]; got != "draft" {
				t.Errorf("the draft saved is %q, want the one put aside", got)
			}
		})
	}
}
