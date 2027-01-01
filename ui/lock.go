package ui

import (
	"strings"
	"time"

	"github.com/jim-ww/kage/ui/draw"
	"github.com/jim-ww/kage/ui/event"
	"github.com/jim-ww/kage/ui/key"
	"github.com/jim-ww/kage/ui/keyname"
	"github.com/jim-ww/kage/ui/modal"
	"github.com/jim-ww/kage/ui/rowlist"
	"github.com/jim-ww/kage/ui/sty"
)

// lockScreen is what shows, and takes all input, while kage is locked.
type lockScreen struct {
	password *modal.Input
	// checking is set while the daemon checks the password.
	checking bool
	err      string
}

const (
	zoneUnlock   = "lock-unlock"
	zoneLockQuit = "lock-quit"
)

// LockedMsg reports kage locked or unlocked, by any TUI or for want of input
// (Daemon.Lock, Daemon.Unlock).
type LockedMsg struct{ Locked bool }

// lockFailedMsg is a Daemon.Lock that failed; unlockFailedMsg, a
// Daemon.Unlock. What succeeds arrives as LockedMsg.
type (
	lockFailedMsg   struct{ err error }
	unlockFailedMsg struct{ err error }
)

// looking is whether the user has kage in front of them: the terminal has
// focus, there was input lately, and it isn't locked.
func (m Model) looking() bool { return m.focused && !m.idle && m.lock == nil }

// SetLocked shows the lock screen, or what's under it again.
func (m *Model) SetLocked(locked bool) Cmd {
	if locked == (m.lock != nil) {
		return nil
	}
	if !locked {
		m.lock = nil
		return nil
	}
	in := m.newPasswordInput("Password: ")
	m.lock = &lockScreen{password: in}
	cmds := []Cmd{in.Focus(), m.pointerGone()}
	// Nothing is saved once locked (see FlushDraft).
	if chatIdx := m.chatIndexByAddress(m.openChatAccountIdx, m.openChatAddress); m.openChatAddress != "" && chatIdx >= 0 {
		cmds = append(cmds, m.saveChatDraft(m.openChatAccountIdx, chatIdx, m.draftText()))
	}
	m.notifyTypingStopped()
	return Batch(cmds...)
}

// lockNow has the daemon lock every TUI.
func (m *Model) lockNow() Cmd {
	d := m.daemon
	return func() Msg {
		if err := d.Lock(); err != nil {
			return lockFailedMsg{err}
		}
		return nil
	}
}

// isLockKey is whether msg locks kage: from anywhere, unless it types text
// where text is typed.
func (m Model) isLockKey(msg Msg) bool {
	k, ok := msg.(keyname.Key)
	if !ok || !matchesKey(k, m.keys.Lock) {
		return false
	}
	return k.Text == "" || !m.modals.Open() && m.selectedView != viewChat && m.chats.FilterState() != rowlist.Filtering
}

// updateLock gives the lock screen msg; handled is whether it's kept from
// everything under it, as all input is.
func (m *Model) updateLock(msg Msg) (cmd Cmd, handled bool) {
	l := m.lock
	switch msg := msg.(type) {
	case unlockFailedMsg:
		l.checking, l.err = false, msg.err.Error()
		return nil, true
	case keyname.Key:
		switch {
		case msg.String() == "ctrl+c", msg.Text == "" && matchesKey(msg, m.keys.Quit):
			return Quit, true
		case msg.String() == "enter":
			return m.unlock(), true
		}
		if l.checking {
			return nil, true
		}
		l.err = ""
		return l.password.UpdateField(msg), true
	case event.Paste:
		if l.checking {
			return nil, true
		}
		return l.password.UpdateField(msg), true
	case event.MouseClick:
		switch {
		case !m.mouseEnabled || msg.Button != event.MouseLeft:
		case m.zone.Get(zoneUnlock).InBounds(msg):
			return m.unlock(), true
		case m.zone.Get(zoneLockQuit).InBounds(msg):
			return Quit, true
		}
		return nil, true
	case event.MouseMsg:
		return nil, true
	}
	// The cursor's blink, say; for the rest of kage too.
	return l.password.UpdateField(msg), false
}

// unlock has the daemon check the password typed.
func (m *Model) unlock() Cmd {
	l := m.lock
	password := l.password.Value()
	if l.checking || password == "" {
		return nil
	}
	l.checking, l.err = true, ""
	l.password.Model.SetValue("")
	d := m.daemon
	return func() Msg {
		if err := d.Unlock(password); err != nil {
			return unlockFailedMsg{err}
		}
		return nil
	}
}

// drawLock draws the lock screen into g: nothing of what's under it.
func (m Model) drawLock(g *draw.Grid) *draw.Grid {
	if g == nil {
		g = &draw.Grid{}
	}
	width, height := max(1, m.width), max(1, m.termHeight, m.height)
	g.Reset(width, height)
	colors, l := m.styles.colors, m.lock
	l.password.SetSize(width-2, 1)
	muted := sty.NewStyle().Foreground(colors.textMuted)

	rows := make([]string, height)
	put := func(y int, s string) {
		if y < height {
			rows[y] = " " + s
		}
	}
	put(0, sty.NewStyle().Foreground(colors.accentCyan).Bold(true).Render("kage")+muted.Render(" · locked"))
	put(1, l.password.View())
	switch {
	case l.checking:
		put(2, muted.Render("checking…"))
	case l.err != "":
		put(2, m.styles.popupDanger.Render(l.err))
	}
	if height > 3 {
		keySt, labelSt := sty.NewStyle().Foreground(colors.accentCyan).Bold(true), sty.NewStyle().Foreground(colors.time)
		hint := func(zone, k, desc string) string {
			text, _ := hintText(helpEntry{binding: key.NewBinding(key.WithKeys(k)), desc: desc}, keySt, labelSt)
			return m.zone.Mark(zone, text)
		}
		put(height-1, hint(zoneUnlock, "enter", "unlock")+hintSep+hint(zoneLockQuit, "ctrl+c", "quit"))
	}
	draw.BlitOnBlank(g.Region(), m.zone.Scan(m.styles.rootView(strings.Join(rows, "\n"))))
	return g
}

// inputReportEvery is how often input is reported to the daemon, at most,
// for it to lock kage once there's none (config's lock.after_minutes).
const inputReportEvery = 10 * time.Second
