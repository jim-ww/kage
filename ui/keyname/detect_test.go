package keyname

import (
	"slices"
	"testing"
)

func TestZip(t *testing.T) {
	for _, tc := range []struct {
		layouts, variants string
		want              []string
	}{
		{"", "", nil},
		{"us", "", []string{"us"}},
		{"us,ru", ",phonetic", []string{"us", "ru(phonetic)"}},
		{"us, ua", "", []string{"us", "ua"}},
	} {
		if got := zip(tc.layouts, tc.variants); !slices.Equal(got, tc.want) {
			t.Errorf("zip(%q, %q) = %q, want %q", tc.layouts, tc.variants, got, tc.want)
		}
	}
}

func TestParsers(t *testing.T) {
	if got := gnomeSources("[('xkb', 'us'), ('xkb', 'ru+phonetic'), ('ibus', 'mozc-jp')]"); !slices.Equal(got, []string{"us", "ru(phonetic)"}) {
		t.Errorf("gnome = %q", got)
	}
	out := "   System Locale: LANG=en_US.UTF-8\n       VC Keymap: us\n      X11 Layout: us,ru\n     X11 Variant: ,phonetic\n"
	if got := zip(field(out, "X11 Layout"), field(out, "X11 Variant")); !slices.Equal(got, []string{"us", "ru(phonetic)"}) {
		t.Errorf("localectl = %q", got)
	}
}
