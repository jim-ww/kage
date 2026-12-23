package keyname

import (
	"testing"

	tea "charm.land/bubbletea/v2"
)

// TestKeyNamesMatchBubbleTea checks Key names every key press as Bubble
// Tea did, so bindings in config.toml keep matching: every named key and a
// spread of characters, under every combination of modifiers, with and
// without text and a base code.
func TestKeyNamesMatchBubbleTea(t *testing.T) {
	var codes []rune
	for c := range keyTypeString {
		codes = append(codes, c)
	}
	for c := rune(0); c < 0x80; c++ {
		codes = append(codes, c)
	}
	codes = append(codes, 'й', 'Й', '日', 'é', 'ß', KeyExtended, 0x10ffff)
	mods := []Mod{ModShift, ModAlt, ModCtrl, ModMeta, ModHyper, ModSuper, ModCapsLock, ModNumLock}
	n := 0
	for _, code := range codes {
		for set := 0; set < 1<<len(mods); set++ {
			var mod Mod
			for i, m := range mods {
				if set&(1<<i) != 0 {
					mod |= m
				}
			}
			for _, text := range []string{"", " ", string(code), "ab", "Й"} {
				for _, base := range []rune{0, 'q', '/'} {
					k := Key{Text: text, Mod: mod, Code: code, BaseCode: base, ShiftedCode: code}
					want := tea.Key(toTea(k)).String()
					if got := k.String(); got != want {
						t.Fatalf("%+v: String %q, Bubble Tea %q", k, got, want)
					}
					if got, want := k.Keystroke(), tea.Key(toTea(k)).Keystroke(); got != want {
						t.Fatalf("%+v: Keystroke %q, Bubble Tea %q", k, got, want)
					}
					if back := fromTea(toTea(k)); back != k {
						t.Fatalf("%+v: round trip gave %+v", k, back)
					}
					n++
				}
			}
		}
	}
	if n < 100000 {
		t.Fatalf("only %d cases", n)
	}
}

func TestParse(t *testing.T) {
	for _, name := range []string{"a", "G", "?", "/", "ctrl+e", "ctrl+shift+d", "shift+tab", "alt+enter",
		"ctrl+end", "pgup", "esc", "space", "ctrl+space", "f5", "ctrl+\\", "ctrl+`", "ctrl++", "+", "й"} {
		k, ok := Parse(name)
		if !ok || k.String() != name {
			t.Errorf("Parse(%q) = %+v, %t; String %q", name, k, ok, k.String())
		}
	}
	for _, bad := range []string{"", "ctrl+", "hyperspace", "ctrl+foo", "ab"} {
		if _, ok := Parse(bad); ok {
			t.Errorf("Parse(%q) accepted", bad)
		}
	}
}

func toTea(k Key) tea.KeyPressMsg {
	return tea.KeyPressMsg{Text: k.Text, Mod: tea.KeyMod(k.Mod), Code: k.Code, ShiftedCode: k.ShiftedCode, BaseCode: k.BaseCode, IsRepeat: k.IsRepeat}
}

func fromTea(msg tea.KeyMsg) Key {
	k := msg.Key()
	return Key{Text: k.Text, Mod: Mod(k.Mod), Code: k.Code, ShiftedCode: k.ShiftedCode, BaseCode: k.BaseCode, IsRepeat: k.IsRepeat}
}
