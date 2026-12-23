// Package cursor is a text field's virtual cursor: a cell drawn reversed,
// blinking while its field has focus.
package cursor

import (
	"sync/atomic"
	"time"

	"github.com/jim-ww/kage/ui/draw"
	"github.com/jim-ww/kage/ui/runtime"
)

// BlinkSpeed is how long the cursor stays shown, or hidden, per blink.
const BlinkSpeed = 530 * time.Millisecond

var lastID atomic.Int64

// Mode is how the cursor shows.
type Mode int

const (
	// Blink shows the cursor blinking.
	Blink Mode = iota
	// Static shows it steadily.
	Static
	// Hide never shows it.
	Hide
)

// BlinkMsg turns a cursor's blink phase over.
type BlinkMsg struct {
	id, tag int
}

// initialBlinkMsg starts the focused cursors' blinking.
type initialBlinkMsg struct{}

// StartBlink is a command starting focused cursors' blinking.
func StartBlink() runtime.Msg { return initialBlinkMsg{} }

// Model is one cursor.
type Model struct {
	// Style is the cursor cell's when shown (drawn reversed).
	Style draw.Style
	// TextStyle is the cell's when the cursor is hidden: the text's own.
	TextStyle draw.Style
	// Hidden is the blink phase: true while the cursor isn't shown.
	Hidden bool

	char  string
	id    int
	focus bool
	tag   int
	mode  Mode
}

// New is a blinking cursor, unfocused.
func New() Model {
	return Model{id: int(lastID.Add(1)), Hidden: true, mode: Blink}
}

// Update turns the blink over on the cursor's own BlinkMsg; the next
// blink is the command it returns.
func (m Model) Update(msg runtime.Msg) (Model, runtime.Cmd) {
	switch msg := msg.(type) {
	case initialBlinkMsg:
		if m.mode != Blink || !m.focus {
			return m, nil
		}
		return m, m.BlinkCmd()
	case BlinkMsg:
		if m.mode != Blink || !m.focus || msg.id != m.id || msg.tag != m.tag {
			return m, nil
		}
		m.Hidden = !m.Hidden
		return m, m.BlinkCmd()
	}
	return m, nil
}

// Mode is how the cursor shows.
func (m Model) Mode() Mode { return m.mode }

// SetMode sets how the cursor shows.
func (m *Model) SetMode(mode Mode) runtime.Cmd {
	if mode < Blink || mode > Hide {
		return nil
	}
	m.mode = mode
	m.Hidden = m.mode == Hide || !m.focus
	if mode == Blink {
		return StartBlink
	}
	return nil
}

// BlinkCmd is the timer for the next blink. A later one supersedes it.
// Never inlined: its command keeps one name, by which tests tell timers
// apart.
//
//go:noinline
func (m *Model) BlinkCmd() runtime.Cmd {
	if m.mode != Blink {
		return nil
	}
	m.tag++
	msg := BlinkMsg{id: m.id, tag: m.tag}
	return func() runtime.Msg {
		t := time.NewTimer(BlinkSpeed)
		<-t.C
		return msg
	}
}

// Focus shows the cursor (unless hidden for good) and starts it blinking.
func (m *Model) Focus() runtime.Cmd {
	m.focus = true
	m.Hidden = m.mode == Hide
	if m.mode == Blink {
		return m.BlinkCmd()
	}
	return nil
}

// Blur hides the cursor.
func (m *Model) Blur() {
	m.focus = false
	m.Hidden = true
}

// SetChar sets the text under the cursor.
func (m *Model) SetChar(char string) { m.char = char }

// Char is the text under the cursor.
func (m Model) Char() string { return m.char }

// CellStyle is the style the cursor's cell is drawn in now.
func (m Model) CellStyle() draw.Style {
	if m.Hidden {
		return m.TextStyle
	}
	return m.Style.With(draw.Reverse)
}
