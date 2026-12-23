// Package event is the UI's mouse and paste events: what the terminal
// reports, in the UI's own types, whatever reads the terminal.
package event

import (
	tea "charm.land/bubbletea/v2"
	"github.com/jim-ww/kage/ui/runtime"

	"github.com/jim-ww/kage/ui/keyname"
)

// MouseButton is the button a mouse event is about.
type MouseButton int

// Mouse buttons; the wheel's directions are buttons too.
const (
	MouseNone MouseButton = iota
	MouseLeft
	MouseMiddle
	MouseRight
	MouseWheelUp
	MouseWheelDown
	MouseWheelLeft
	MouseWheelRight
	MouseBackward
	MouseForward
	MouseButton10
	MouseButton11
)

var buttonNames = [...]string{"none", "left", "middle", "right", "wheelup", "wheeldown",
	"wheelleft", "wheelright", "backward", "forward", "button10", "button11"}

func (b MouseButton) String() string {
	if b >= 0 && int(b) < len(buttonNames) {
		return buttonNames[b]
	}
	return "unknown"
}

// Mouse is where the pointer is (0-based cell), the button and the
// modifiers held.
type Mouse struct {
	X, Y   int
	Button MouseButton
	Mod    keyname.Mod
}

// MouseMsg is any mouse event.
type MouseMsg interface{ Mouse() Mouse }

// MouseClick is a button pressed.
type MouseClick Mouse

// MouseRelease is a button released.
type MouseRelease Mouse

// MouseMotion is the pointer moving; Button is the one held, if any.
type MouseMotion Mouse

// MouseWheel is the wheel turned; Button says which way.
type MouseWheel Mouse

func (m MouseClick) Mouse() Mouse   { return Mouse(m) }
func (m MouseRelease) Mouse() Mouse { return Mouse(m) }
func (m MouseMotion) Mouse() Mouse  { return Mouse(m) }
func (m MouseWheel) Mouse() Mouse   { return Mouse(m) }

// Paste is text pasted (bracketed paste), or files dropped on the
// terminal, which most terminals paste as their paths.
type Paste struct{ Content string }

func fromTeaMouse(m tea.Mouse) Mouse {
	return Mouse{X: m.X, Y: m.Y, Button: MouseButton(m.Button), Mod: keyname.Mod(m.Mod)}
}

func (m Mouse) tea() tea.Mouse {
	return tea.Mouse{X: m.X, Y: m.Y, Button: tea.MouseButton(m.Button), Mod: tea.KeyMod(m.Mod)}
}

// FromTea is a Bubble Tea mouse or paste message as an event; anything
// else as it is.
func FromTea(msg runtime.Msg) runtime.Msg {
	switch m := msg.(type) {
	case tea.MouseClickMsg:
		return MouseClick(fromTeaMouse(tea.Mouse(m)))
	case tea.MouseReleaseMsg:
		return MouseRelease(fromTeaMouse(tea.Mouse(m)))
	case tea.MouseMotionMsg:
		return MouseMotion(fromTeaMouse(tea.Mouse(m)))
	case tea.MouseWheelMsg:
		return MouseWheel(fromTeaMouse(tea.Mouse(m)))
	case tea.PasteMsg:
		return Paste{Content: m.Content}
	}
	return msg
}

// ToTea is FromTea undone, for the Bubbles widgets still in use.
func ToTea(msg runtime.Msg) runtime.Msg {
	switch m := msg.(type) {
	case MouseClick:
		return tea.MouseClickMsg(Mouse(m).tea())
	case MouseRelease:
		return tea.MouseReleaseMsg(Mouse(m).tea())
	case MouseMotion:
		return tea.MouseMotionMsg(Mouse(m).tea())
	case MouseWheel:
		return tea.MouseWheelMsg(Mouse(m).tea())
	case Paste:
		return tea.PasteMsg{Content: m.Content}
	}
	return msg
}
