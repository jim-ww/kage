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
// send no BaseCode, only what was typed: for those, the character is looked
// up in the user's keyboard layouts (SetLayouts), generated from
// xkeyboard-config, to find the key that types it.
package keyname

//go:generate go run ./gen -xkb $XKB_CONFIG_ROOT -keysyms $KEYSYMDEF -o layouts.go

import (
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"github.com/jim-ww/kage/ui/key"
)

// usShifted is the character shift gives on each PC-101 punctuation key.
var usShifted = map[rune]rune{
	'`': '~', '1': '!', '2': '@', '3': '#', '4': '$', '5': '%', '6': '^',
	'7': '&', '8': '*', '9': '(', '0': ')', '-': '_', '=': '+', '[': '{',
	']': '}', '\\': '|', ';': ':', '\'': '"', ',': '<', '.': '>', '/': '?',
}

func isPunct(r rune) bool {
	_, ok := usShifted[r]
	return ok && !unicode.IsDigit(r)
}

// FromTea is a Bubble Tea key press as a Key.
func FromTea(msg tea.KeyMsg) Key {
	k := msg.Key()
	return Key{Text: k.Text, Mod: Mod(k.Mod), Code: k.Code, ShiftedCode: k.ShiftedCode, BaseCode: k.BaseCode, IsRepeat: k.IsRepeat}
}

// Tea is k as a Bubble Tea key press.
func (k Key) Tea() tea.KeyPressMsg {
	return tea.KeyPressMsg{Text: k.Text, Mod: tea.KeyMod(k.Mod), Code: k.Code, ShiftedCode: k.ShiftedCode, BaseCode: k.BaseCode, IsRepeat: k.IsRepeat}
}

// PhysicalKey is k as the PC-101 key at the same position would have sent
// it, and whether that differs from k.
func PhysicalKey(k Key) (Key, bool) {
	k, uncapped := uncap(k)
	base := k.BaseCode
	if base == 0 && k.Code > unicode.MaxASCII {
		if p, ok := lookup(k.Code); ok {
			base = p.key
			if p.shift {
				// A legacy terminal reports shift+й as Й, with no shift.
				k.Mod |= ModShift
			}
		}
	}
	if base == 0 || base == k.Code || base > unicode.MaxASCII || !unicode.IsPrint(base) {
		return k, uncapped
	}
	modified := k.Mod&^(ModShift|ModCapsLock|ModNumLock) != 0
	switch {
	case k.Code > unicode.MaxASCII && k.Code <= unicode.MaxRune && unicode.IsPrint(k.Code):
	case modified && isPunct(k.Code) && isPunct(base):
	default:
		return k, uncapped
	}
	p := Key{Code: base, BaseCode: base, Mod: k.Mod, IsRepeat: k.IsRepeat}
	if k.Mod.Contains(ModShift) {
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
	return p, true
}

// Physical is PhysicalKey for a Bubble Tea key press.
func Physical(msg tea.KeyMsg) (tea.KeyPressMsg, bool) {
	p, ok := PhysicalKey(FromTea(msg))
	return p.Tea(), ok
}

// uncap is k as typed without caps lock, and whether that differs: a
// terminal that reports caps lock (the Kitty protocol) sends caps+y as
// Text "Y", which would otherwise read as shift+y.
func uncap(k Key) (Key, bool) {
	if !k.Mod.Contains(ModCapsLock) || k.Text == "" || !unicode.IsLower(k.Code) {
		return k, false
	}
	text := string(k.Code)
	if k.Mod.Contains(ModShift) {
		text = string(unicode.ToUpper(k.Code))
	}
	if text == k.Text {
		return k, false
	}
	k.Text = text
	return k, true
}

// Name is k's name as key bindings spell it ("ctrl+e", "j", "G"), by
// physical key where PhysicalKey applies.
func Name(k Key) string {
	if p, ok := PhysicalKey(k); ok {
		return p.String()
	}
	return k.String()
}

// MatchesKey is key.Matches, also matching by physical key where
// PhysicalKey applies.
func MatchesKey(k Key, b ...key.Binding) bool {
	if key.Matches(k, b...) {
		return true
	}
	p, ok := PhysicalKey(k)
	return ok && key.Matches(p, b...)
}

// Of is Name for a Bubble Tea key press.
func Of(msg tea.KeyMsg) string { return Name(FromTea(msg)) }

// Matches is MatchesKey for a Bubble Tea key press.
func Matches(msg tea.KeyMsg, b ...key.Binding) bool { return MatchesKey(FromTea(msg), b...) }

// pc101Keys are the PC-101 alphanumeric keys, in keymaps' order.
var pc101Keys = []rune("`1234567890-=qwertyuiop[]asdfghjkl;'\\zxcvbnm,./")

// position is where a character is typed: the PC-101 key, and with shift.
type position struct {
	key   rune
	shift bool
}

// table maps each non-ASCII character to where it's typed.
type table map[rune]position

// add adds keymap's characters, keeping what t has.
func (t table) add(keymap string) {
	for i, r := range []rune(keymap) {
		if _, ok := t[r]; r > unicode.MaxASCII && !ok {
			t[r] = position{pc101Keys[i/2], i%2 == 1}
		}
	}
}

// addLayout adds the named layout's characters, reporting whether it's
// known.
func (t table) addLayout(name string) bool {
	i, ok := layouts[name]
	if ok && i >= 0 {
		t.add(keymaps[i])
	}
	return ok
}

var (
	active atomic.Pointer[table]

	// everyLayout is every layout's table, for when the user's are
	// unknown: base layouts before their variants, popular ones first,
	// so a character typed on different keys in two layouts goes to the
	// likelier.
	everyLayout = sync.OnceValue(func() *table {
		t := table{}
		popular := []string{"ru", "ua", "by", "bg", "rs", "mk", "kz", "gr", "il", "ara", "ir", "ge", "am", "th", "de", "fr", "es", "it", "pl", "cz", "tr"}
		var bases, variants []string
		for name := range layouts {
			if strings.Contains(name, "(") {
				variants = append(variants, name)
			} else {
				bases = append(bases, name)
			}
		}
		slices.Sort(bases)
		slices.Sort(variants)
		for _, name := range slices.Concat(popular, bases, variants) {
			t.addLayout(name)
		}
		return &t
	})
)

// SetLayouts sets the user's keyboard layouts, as setxkbmap names them
// ("us", "ru", "ru(phonetic)"), first one winning where they disagree. With
// none it knows, every layout is used. It reports which names are unknown.
func SetLayouts(names []string) (unknown []string) {
	t := table{}
	for _, name := range names {
		if !t.addLayout(name) {
			unknown = append(unknown, name)
		}
	}
	if len(t) == 0 {
		active.Store(nil)
	} else {
		active.Store(&t)
	}
	return unknown
}

// LayoutName is the layout a description ("Russian (phonetic)") names.
func LayoutName(desc string) (string, bool) {
	name, ok := layoutNames[desc]
	return name, ok
}

// lookup is where r is typed in the user's layouts.
func lookup(r rune) (position, bool) {
	t := active.Load()
	if t == nil {
		t = everyLayout()
	}
	p, ok := (*t)[r]
	return p, ok
}
