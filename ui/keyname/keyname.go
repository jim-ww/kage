// Package keyname matches key presses by the physical key on non-Latin
// keyboard layouts, so a binding like "ctrl+e" or "j" works the same
// whatever layout is active.
//
// Under the Kitty keyboard protocol a key press carries both the key the
// active layout produced (Key.Code) and the PC-101 key at the same position
// (Key.BaseCode). Latin layouts (QWERTY, Dvorak, AZERTY...) keep matching by
// what the key types, as the user sees it on the keycap; keys that type a
// non-ASCII character (Cyrillic, Greek, Hebrew...) and ctrl/alt with
// punctuation that moved (ctrl+/ on a Russian layout types ctrl+.) match by
// position. Terminals without the protocol (xterm, VTE, Konsole, tmux)
// send no BaseCode, only what was typed: for those, the common non-Latin
// layouts' letters are mapped to their position by table (pc101).
package keyname

import (
	"unicode"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
)

// usShifted is the character shift gives on each PC-101 punctuation key.
var usShifted = map[rune]rune{
	'`': '~', '1': '!', '2': '@', '3': '#', '4': '$', '5': '%', '6': '^',
	'7': '&', '8': '*', '9': '(', '0': ')', '-': '_', '=': '+', '[': '{',
	']': '}', '\\': '|', ';': ':', '\'': '"', ',': '<', '.': '>', '/': '?',
}

// pc101 is the PC-101 key each letter of the common non-Latin layouts
// (Russian, Ukrainian, Belarusian, Greek, Hebrew) sits on, for terminals
// that don't report BaseCode.
var pc101 = func() map[rune]rune {
	m := map[rune]rune{}
	add := func(latin, local string) {
		l, r := []rune(latin), []rune(local)
		for i := range l {
			m[r[i]] = l[i]
		}
	}
	add("qwertyuiop[]asdfghjkl;'zxcvbnm,.`", "йцукенгшщзхъфывапролджэячсмитьбюё")
	add("s]'\\o", "іїєґў")
	add("wertyuiopasdfghjklzxcvbnm", "ςερτυθιοπασδφγηξκλζχψωβνμ")
	add("ertyuiopasdfghjkl;zxcvbnm,.", "קראטוןםפשדגכעיחלךףזסבהנמצתץ")
	return m
}()

func isPunct(r rune) bool {
	_, ok := usShifted[r]
	return ok && !unicode.IsDigit(r)
}

// Physical is msg as the PC-101 key at the same position would have sent
// it, and whether that differs from msg.
func Physical(msg tea.KeyMsg) (tea.KeyPressMsg, bool) {
	k := msg.Key()
	base := k.BaseCode
	if base == 0 {
		lower := unicode.ToLower(k.Code)
		if base = pc101[lower]; base != 0 && lower != k.Code {
			// A legacy terminal reports shift+й as Й, with no shift.
			k.Mod |= tea.ModShift
		}
	}
	if base == 0 || base == k.Code || base > unicode.MaxASCII || !unicode.IsPrint(base) {
		return tea.KeyPressMsg(k), false
	}
	modified := k.Mod&^(tea.ModShift|tea.ModCapsLock|tea.ModNumLock) != 0
	switch {
	case k.Code > unicode.MaxASCII && k.Code <= unicode.MaxRune && unicode.IsPrint(k.Code):
	case modified && isPunct(k.Code) && isPunct(base):
	default:
		return tea.KeyPressMsg(k), false
	}
	p := tea.Key{Code: base, BaseCode: base, Mod: k.Mod, IsRepeat: k.IsRepeat}
	if k.Mod.Contains(tea.ModShift) {
		if s, ok := usShifted[base]; ok {
			p.ShiftedCode = s
		} else {
			p.ShiftedCode = unicode.ToUpper(base)
		}
	}
	if k.Text != "" {
		if p.ShiftedCode != 0 {
			p.Text = string(p.ShiftedCode)
		} else {
			p.Text = string(base)
		}
	}
	return tea.KeyPressMsg(p), true
}

// Of is msg's name as key bindings spell it ("ctrl+e", "j", "G"), by
// physical key where Physical applies.
func Of(msg tea.KeyMsg) string {
	if p, ok := Physical(msg); ok {
		return p.String()
	}
	return msg.String()
}

// Matches is key.Matches, also matching by physical key where Physical
// applies.
func Matches(msg tea.KeyMsg, b ...key.Binding) bool {
	if key.Matches(msg, b...) {
		return true
	}
	p, ok := Physical(msg)
	return ok && key.Matches(p, b...)
}
