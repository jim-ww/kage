package keyname

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"
)

// keyNamesDigest is the digest of every name keyNames gives, recorded
// while they matched Bubble Tea's, which config.toml bindings were written
// against.
const keyNamesDigest = "d89209a48b70ab90b333a87a68f3beba67726e80b723abb4ed557e046810872e"

// keyNames is String and Keystroke of every named key and a spread of
// characters, under every combination of modifiers, with and without text
// and a base code.
func keyNames(yield func(k Key, name, keystroke string)) int {
	var codes []rune
	for c := range keyTypeString {
		codes = append(codes, c)
	}
	sortRunes(codes)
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
					yield(k, k.String(), k.Keystroke())
					n++
				}
			}
		}
	}
	return n
}

func sortRunes(r []rune) {
	for i := 1; i < len(r); i++ {
		for j := i; j > 0 && r[j] < r[j-1]; j-- {
			r[j], r[j-1] = r[j-1], r[j]
		}
	}
}

func namesDigest() (string, int) {
	h := sha256.New()
	n := keyNames(func(_ Key, name, keystroke string) {
		h.Write([]byte(name + "\x00" + keystroke + "\x00"))
	})
	return hex.EncodeToString(h.Sum(nil)), n
}

// TestKeyNamesUnchanged checks keys are named as they were, so bindings in
// config.toml keep matching.
func TestKeyNamesUnchanged(t *testing.T) {
	got, n := namesDigest()
	if n < 100000 {
		t.Fatalf("only %d cases", n)
	}
	if got != keyNamesDigest {
		t.Fatalf("key names changed: digest %s, want %s", got, keyNamesDigest)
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
