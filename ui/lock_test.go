package ui

import (
	"errors"
	"strings"
	"testing"

	"github.com/jim-ww/kage/ui/event"
)

// lockingDaemon records what the lock screen asks of the daemon.
type lockingDaemon struct {
	stubDaemon
	locks   int
	tried   []string
	wrong   bool
	drafts  []string
	focused []bool
	inputs  int
	sent    int
}

func (d *lockingDaemon) Lock() error { d.locks++; return nil }

func (d *lockingDaemon) Unlock(password string) error {
	d.tried = append(d.tried, password)
	if d.wrong {
		return errors.New("wrong password")
	}
	return nil
}

func (d *lockingDaemon) SaveDraft(_, _, text string) error {
	d.drafts = append(d.drafts, text)
	return nil
}

func (d *lockingDaemon) SetFocusState(_, _ string, focused bool) error {
	d.focused = append(d.focused, focused)
	return nil
}

func (d *lockingDaemon) ReportInput() { d.inputs++ }

func (d *lockingDaemon) Send(int, string, string, SendOptions) (string, error) {
	d.sent++
	return "", nil
}

// lockTestModel has a chat open with a message in it.
func lockTestModel(d Daemon) Model {
	m := newTestModelWithMessages([]Message{{ID: "1", Content: "meet at noon"}}, d)
	m.width, m.termHeight = 80, 24
	m.updateSizes()
	m.openChatAccountIdx, m.openChatAddress = 0, "bob@example.test"
	m.input.Focus()
	return m
}

// runAll runs cmd and the commands it batches, timers aside.
func runAll(cmd Cmd) (msgs []Msg) {
	if cmd == nil || isTimerCmd(cmd) {
		return nil
	}
	msg := cmd()
	if batch, ok := msg.(BatchMsg); ok {
		for _, c := range batch {
			msgs = append(msgs, runAll(c)...)
		}
		return msgs
	}
	return append(msgs, msg)
}

func TestLockHidesEverything(t *testing.T) {
	d := &lockingDaemon{}
	m := lockTestModel(d)
	if !strings.Contains(m.View(), "meet at noon") {
		t.Fatal("the message doesn't show to begin with")
	}
	m = updated(t, m, keyText("h"))
	next, cmd := m.Update(evKey("ctrl+l"))
	runAll(cmd)
	if m = next.(Model); d.locks != 1 || m.lock != nil {
		t.Fatalf("locked %d times, lock screen %v: want the daemon asked, and its word waited for", d.locks, m.lock)
	}

	next, cmd = m.Update(LockedMsg{Locked: true})
	m = next.(Model)
	runAll(cmd)
	if len(d.drafts) != 1 || d.drafts[0] != "h" {
		t.Errorf("drafts saved on locking: %q", d.drafts)
	}
	if len(d.focused) != 1 || d.focused[0] {
		t.Errorf("focus reported %v, want the chat no longer read", d.focused)
	}
	m = updated(t, m, IncomingMessageMsg{From: "bob@example.test", Message: Message{ID: "2", Content: "bring cash"}})
	m = updated(t, m, NoticeMsg{Text: "a notice"})
	for _, s := range []string{"meet", "cash", "bob", "notice"} {
		if strings.Contains(m.View(), s) {
			t.Errorf("%q shows while locked:\n%s", s, m.View())
		}
	}
	if !strings.Contains(m.View(), "Password:") {
		t.Errorf("no password asked for:\n%s", m.View())
	}

	// Typing goes to the password, wherever it would have gone.
	for _, k := range []Msg{keyText("p"), keyText("q"), evClick(3, 3), event.Paste{Content: "w"}} {
		m = updated(t, m, k)
	}
	if strings.Contains(m.View(), "pqw") {
		t.Error("the password shows")
	}
	d.wrong = true
	next, cmd = m.Update(evKey("enter"))
	m = next.(Model)
	msgs := runAll(cmd)
	if len(d.tried) != 1 || d.tried[0] != "pqw" || d.sent != 0 {
		t.Fatalf("tried %q, sent %d messages", d.tried, d.sent)
	}
	for _, msg := range msgs {
		if msg != nil {
			m = updated(t, m, msg)
		}
	}
	if m.lock == nil || !strings.Contains(m.View(), "wrong password") {
		t.Errorf("after a wrong password:\n%s", m.View())
	}
	if m.composeValue() != "h" {
		t.Errorf("compose box %q, want what was there", m.composeValue())
	}
	if err := m.FlushDraft(); err != nil || len(d.drafts) != 1 {
		t.Errorf("quitting locked saved drafts %q, %v", d.drafts, err)
	}

	m = updated(t, m, LockedMsg{})
	if m.lock != nil || !strings.Contains(m.View(), "bring cash") {
		t.Errorf("after unlocking:\n%s", m.View())
	}
}

// TestLockClicks: the lock screen's hints are buttons.
func TestLockClicks(t *testing.T) {
	d := &lockingDaemon{}
	m := lockTestModel(d)
	m = updated(t, m, LockedMsg{Locked: true})
	m = updated(t, m, keyText("x"))
	m.View()
	z := m.zone.Get(zoneUnlock)
	if z.IsZero() {
		t.Fatal("nothing to click to unlock")
	}
	next, cmd := m.Update(evClick(z.StartX, z.StartY))
	m = next.(Model)
	runAll(cmd)
	if len(d.tried) != 1 || d.tried[0] != "x" {
		t.Errorf("clicking unlock tried %q", d.tried)
	}
	z = m.zone.Get(zoneLockQuit)
	_, cmd = m.Update(evClick(z.StartX, z.StartY))
	if _, ok := findMsg[QuitMsg](cmd); !ok {
		t.Error("clicking quit doesn't")
	}
}

func TestLockFromTheSettings(t *testing.T) {
	d := &lockingDaemon{}
	m := lockTestModel(d)
	m = updated(t, m, evKey("ctrl+a"))
	m = updated(t, m, evKey("tab"))
	for range settingsRowIndex(&m, settingsTabApp, "Lock kage") {
		m = updated(t, m, evKey("down"))
	}
	_, cmd := m.Update(evKey("enter"))
	runAll(cmd)
	if d.locks != 1 {
		t.Errorf("locked %d times", d.locks)
	}
}

func TestInputReportedForIdleLock(t *testing.T) {
	d := &lockingDaemon{}
	m := lockTestModel(d)
	for _, on := range []bool{false, true} {
		m.reportInput = on
		for range 3 {
			next, cmd := m.Update(keyText("a"))
			m = next.(Model)
			runAll(cmd)
		}
		if want := map[bool]int{true: 1}[on]; d.inputs != want {
			t.Errorf("reporting %v: %d reports for three keys at once, want %d", on, d.inputs, want)
		}
	}
}
