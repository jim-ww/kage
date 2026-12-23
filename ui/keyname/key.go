package keyname

import (
	"strings"
	"unicode"
)

// Mod is a key press's modifiers.
type Mod int

// Modifiers, and the lock keys' states.
const (
	ModShift Mod = 1 << iota
	ModAlt
	ModCtrl
	ModMeta
	ModHyper
	ModSuper
	ModCapsLock
	ModNumLock
	ModScrollLock
)

// Contains reports whether m has every modifier in mods.
func (m Mod) Contains(mods Mod) bool { return m&mods == mods }

// Key is a key press.
type Key struct {
	// Text is what the press types, "" for a key that types nothing.
	Text string
	Mod  Mod
	// Code is the key: a character, or one of the Key* codes.
	Code rune
	// ShiftedCode is the character shift (or caps lock) made of Code;
	// BaseCode the PC-101 key at the same position. Both only under the
	// Kitty protocol.
	ShiftedCode rune
	BaseCode    rune
	IsRepeat    bool
}

// String is k's name as bindings spell it: what it types if it types
// anything but a space ("?" rather than "shift+/"), else its keystroke.
func (k Key) String() string {
	if k.Text != "" && k.Text != " " {
		return k.Text
	}
	return k.Keystroke()
}

// Keystroke is k as modifiers and key ("ctrl+shift+a"), modifiers always in
// the order ctrl, alt, shift, meta, hyper, super.
func (k Key) Keystroke() string {
	var sb strings.Builder
	mods := []struct {
		mod         Mod
		name        string
		left, right rune
	}{
		{ModCtrl, "ctrl+", KeyLeftCtrl, KeyRightCtrl},
		{ModAlt, "alt+", KeyLeftAlt, KeyRightAlt},
		{ModShift, "shift+", KeyLeftShift, KeyRightShift},
		{ModMeta, "meta+", KeyLeftMeta, KeyRightMeta},
		{ModHyper, "hyper+", KeyLeftHyper, KeyRightHyper},
		{ModSuper, "super+", KeyLeftSuper, KeyRightSuper},
	}
	for _, m := range mods {
		if k.Mod.Contains(m.mod) && k.Code != m.left && k.Code != m.right {
			sb.WriteString(m.name)
		}
	}
	if name, ok := keyTypeString[k.Code]; ok {
		sb.WriteString(name)
		return sb.String()
	}
	code := k.Code
	if k.BaseCode != 0 && (code > unicode.MaxASCII || !unicode.IsPrint(code)) {
		// A remapped Latin layout (Dvorak) binds by its own label; only a
		// non-Latin one (Cyrillic) by the PC-101 key, so ctrl+c works.
		code = k.BaseCode
	}
	switch code {
	case KeySpace:
		sb.WriteString("space")
	case KeyExtended:
		sb.WriteString(k.Text)
	default:
		sb.WriteRune(code)
	}
	return sb.String()
}

// stringKeyType is keyTypeString inverted, for Parse: the first name of
// each key wins ("enter" over the keypad's).
var stringKeyType = func() map[string]rune {
	m := map[string]rune{}
	for _, code := range []rune{KeyEnter, KeyTab, KeyBackspace, KeyEscape, KeySpace, KeyUp, KeyDown, KeyLeft, KeyRight,
		KeyBegin, KeyFind, KeyInsert, KeyDelete, KeySelect, KeyPgUp, KeyPgDown, KeyHome, KeyEnd} {
		m[keyTypeString[code]] = code
	}
	for code, name := range keyTypeString {
		if _, ok := m[name]; !ok {
			m[name] = code
		}
	}
	return m
}()

// Parse is the key press name spells ("ctrl+e", "shift+tab", "G", "?"): its
// modifiers and key, and its text when it types one. The press's String is
// name again.
func Parse(name string) (Key, bool) {
	parts := strings.Split(name, "+")
	base := parts[len(parts)-1]
	if base == "" && len(parts) > 1 && parts[len(parts)-2] == "" { // "+", "ctrl++"
		base, parts = "+", parts[:len(parts)-1]
	}
	var k Key
	for _, p := range parts[:len(parts)-1] {
		switch p {
		case "ctrl":
			k.Mod |= ModCtrl
		case "alt":
			k.Mod |= ModAlt
		case "shift":
			k.Mod |= ModShift
		case "meta":
			k.Mod |= ModMeta
		case "hyper":
			k.Mod |= ModHyper
		case "super":
			k.Mod |= ModSuper
		default:
			return Key{}, false
		}
	}
	if code, ok := stringKeyType[base]; ok && len([]rune(base)) > 1 {
		k.Code = code
		return k, true
	}
	r := []rune(base)
	if len(r) != 1 {
		return Key{}, false
	}
	k.Code = r[0]
	if k.Mod&^ModShift == 0 && r[0] != ' ' && unicode.IsPrint(r[0]) {
		k.Text = base
	}
	return k, true
}
