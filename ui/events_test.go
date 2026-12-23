package ui

import (
	"github.com/jim-ww/kage/ui/event"
	"github.com/jim-ww/kage/ui/uitest/grid"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// The events tests send, all made here, so what the UI runs on can change
// under them: key presses by name, mouse, paste, focus and size.

// keyEvent is a key press.
type keyEvent = tea.KeyPressMsg

// mousePoint is a cell the pointer is on, for evMotion.
type mousePoint struct{ X, Y int }

// keyMod is a key press's modifiers, for evRawKey.
type keyMod = tea.KeyMod

const (
	modShift = tea.ModShift
	modAlt   = tea.ModAlt
	modCtrl  = tea.ModCtrl
	modSuper = tea.ModSuper
)

// keyNames are the named keys, as config.toml names them.
var keyNames = map[string]rune{
	"enter": tea.KeyEnter, "esc": tea.KeyEscape, "tab": tea.KeyTab,
	"backspace": tea.KeyBackspace, "delete": tea.KeyDelete, "space": tea.KeySpace,
	"up": tea.KeyUp, "down": tea.KeyDown, "left": tea.KeyLeft, "right": tea.KeyRight,
	"home": tea.KeyHome, "end": tea.KeyEnd, "pgup": tea.KeyPgUp, "pgdown": tea.KeyPgDown,
	"insert": tea.KeyInsert,
	"f1":     tea.KeyF1, "f2": tea.KeyF2, "f3": tea.KeyF3, "f4": tea.KeyF4, "f5": tea.KeyF5,
	"f6": tea.KeyF6, "f7": tea.KeyF7, "f8": tea.KeyF8, "f9": tea.KeyF9, "f10": tea.KeyF10,
	"f11": tea.KeyF11, "f12": tea.KeyF12,
}

// evKey is the key press name says ("enter", "ctrl+e", "j"): the key and
// its modifiers, no text, as a binding is matched against.
func evKey(name string) tea.KeyPressMsg {
	parts := strings.Split(name, "+")
	base := parts[len(parts)-1]
	if base == "" && len(parts) > 1 { // "ctrl++"
		base, parts = "+", parts[:len(parts)-1]
	}
	var mod keyMod
	for _, p := range parts[:len(parts)-1] {
		switch p {
		case "ctrl":
			mod |= modCtrl
		case "alt":
			mod |= modAlt
		case "shift":
			mod |= modShift
		case "super":
			mod |= modSuper
		default:
			panic("evKey " + name + ": unknown modifier " + p)
		}
	}
	if code, ok := keyNames[base]; ok {
		return tea.KeyPressMsg{Code: code, Mod: mod}
	}
	r := []rune(base)
	if len(r) != 1 {
		panic("evKey " + name + ": unknown key " + base)
	}
	return tea.KeyPressMsg{Code: r[0], Mod: mod}
}

// evText is typing s, one character: the key and its text.
func evText(s string) tea.KeyPressMsg {
	r := []rune(s)
	return tea.KeyPressMsg{Code: r[0], Text: s}
}

// evRawKey is a key press spelled out: its key, the text it types, its
// modifiers and, for a non-Latin layout under the Kitty protocol, the
// physical key's base code.
func evRawKey(code rune, text string, mod keyMod, base rune) tea.KeyPressMsg {
	return tea.KeyPressMsg{Code: code, Text: text, Mod: mod, BaseCode: base}
}

// keyText is a key press whose text is s and whose key is s's first byte:
// with a key name for s ("enter"), what the press reports as its string.
func keyText(s string) tea.KeyPressMsg { return tea.KeyPressMsg{Text: s, Code: rune(s[0])} }

// keyCode is a key press of code alone.
func keyCode(code rune) tea.KeyPressMsg { return tea.KeyPressMsg{Code: code} }

func evClick(x, y int) event.MouseClick {
	return event.MouseClick{X: x, Y: y, Button: event.MouseLeft}
}

// evMousePress is a press reporting no button.
func evMousePress(x, y int) event.MouseClick { return event.MouseClick{X: x, Y: y} }

func evRightClick(x, y int) event.MouseClick {
	return event.MouseClick{X: x, Y: y, Button: event.MouseRight}
}

func evRelease(x, y int) event.MouseRelease {
	return event.MouseRelease{X: x, Y: y, Button: event.MouseLeft}
}

// evMotion is the pointer moving with no button held.
func evMotion(x, y int) event.MouseMotion { return event.MouseMotion{X: x, Y: y} }

// evDrag is the pointer moving with the left button held.
func evDrag(x, y int) event.MouseMotion {
	return event.MouseMotion{X: x, Y: y, Button: event.MouseLeft}
}

func evWheelUp(x, y int) event.MouseWheel {
	return event.MouseWheel{X: x, Y: y, Button: event.MouseWheelUp}
}

func evWheelDown(x, y int) event.MouseWheel {
	return event.MouseWheel{X: x, Y: y, Button: event.MouseWheelDown}
}

func evPaste(s string) event.Paste { return event.Paste{Content: s} }

func evResize(w, h int) tea.WindowSizeMsg { return tea.WindowSizeMsg{Width: w, Height: h} }

func evFocus() tea.FocusMsg { return tea.FocusMsg{} }

func evBlur() tea.BlurMsg { return tea.BlurMsg{} }

// screenText is m's frame as plain text.
func screenText(m Model) string { return ansi.Strip(m.View().Content) }

// screenCell is what m's frame shows at (x, y).
func screenCell(m Model, x, y int) string {
	frame := m.View().Content
	g := grid.FromANSI(frame, m.width, strings.Count(frame, "\n")+1)
	if x < 0 || y < 0 || x >= g.W || y >= g.H {
		return ""
	}
	return g.At(x, y).Text
}

// plainText is a rendered piece of the UI with its styling dropped.
func plainText(s string) string { return ansi.Strip(s) }

// textWidth is how many columns rendered s takes: its widest line's.
func textWidth(s string) int {
	w := 0
	for _, line := range strings.Split(s, "\n") {
		w = max(w, ansi.StringWidth(line))
	}
	return w
}
