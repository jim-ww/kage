package keyname

import (
	"testing"

	"github.com/jim-ww/kage/ui/key"
)

func TestOf(t *testing.T) {
	for _, tc := range []struct {
		name string
		k    Key
		want string
	}{
		{"latin letter", Key{Code: 'j', Text: "j"}, "j"},
		{"kitty cyrillic letter", Key{Code: 'о', BaseCode: 'j', Text: "о"}, "j"},
		{"kitty cyrillic shift", Key{Code: 'п', ShiftedCode: 'П', BaseCode: 'g', Mod: ModShift, Text: "П"}, "G"},
		{"kitty cyrillic ctrl", Key{Code: 'у', BaseCode: 'e', Mod: ModCtrl}, "ctrl+e"},
		{"kitty cyrillic ctrl+shift", Key{Code: 'в', BaseCode: 'd', Mod: ModCtrl | ModShift}, "ctrl+shift+d"},
		{"kitty moved punctuation with ctrl", Key{Code: '.', BaseCode: '/', Mod: ModCtrl}, "ctrl+/"},
		{"kitty moved punctuation typed", Key{Code: '.', BaseCode: '/', Text: "."}, "."},
		{"dvorak keeps label", Key{Code: 'e', BaseCode: 'd', Mod: ModCtrl}, "ctrl+e"},
		{"legacy cyrillic letter", Key{Code: 'о', Text: "о"}, "j"},
		{"legacy cyrillic upper", Key{Code: 'П', Text: "П"}, "G"},
		{"legacy cyrillic ctrl", Key{Code: 'у', Mod: ModCtrl}, "ctrl+e"},
		{"legacy ukrainian", Key{Code: 'і', Text: "і"}, "s"},
		{"legacy greek", Key{Code: 'κ', Text: "κ"}, "k"},
		{"legacy hebrew", Key{Code: 'ח', Text: "ח"}, "j"},
		{"kitty caps lock letter", Key{Code: 'y', Mod: ModCapsLock, Text: "Y"}, "y"},
		{"kitty caps lock shift letter", Key{Code: 'g', Mod: ModCapsLock | ModShift, Text: "g"}, "G"},
		{"kitty caps lock cyrillic", Key{Code: 'н', BaseCode: 'y', Mod: ModCapsLock, Text: "Н"}, "y"},
		{"special key", Key{Code: KeyEnter}, "enter"},
	} {
		if got := Of(tc.k); got != tc.want {
			t.Errorf("%s: Of = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestMatches(t *testing.T) {
	edit := key.NewBinding(key.WithKeys("ctrl+e"))
	if !Matches(Key{Code: 'у', BaseCode: 'e', Mod: ModCtrl}, edit) {
		t.Error("ctrl+у on a Cyrillic layout doesn't match ctrl+e")
	}
	if Matches(Key{Code: 'e', BaseCode: 'd', Mod: ModCtrl}, key.NewBinding(key.WithKeys("ctrl+d"))) {
		t.Error("ctrl+e on Dvorak matches ctrl+d")
	}
	if Matches(Key{Code: 'о', Text: "о"}, key.NewBinding(key.WithKeys("j"), key.WithDisabled())) {
		t.Error("disabled binding matches")
	}
}

func TestSetLayouts(t *testing.T) {
	defer SetLayouts(nil)
	legacy := func(r rune) string { return Of(Key{Code: r, Text: string(r)}) }

	// я is on z in ЙЦУКЕН, on q in the phonetic layout.
	if got := legacy('я'); got != "z" {
		t.Errorf("every layout: я = %q, want z", got)
	}
	if unknown := SetLayouts([]string{"us", "ru(phonetic)", "nope"}); len(unknown) != 1 || unknown[0] != "nope" {
		t.Errorf("unknown = %q, want [nope]", unknown)
	}
	if got := legacy('я'); got != "q" {
		t.Errorf("ru(phonetic): я = %q, want q", got)
	}
	for _, tc := range []struct {
		layout string
		r      rune
		want   string
	}{
		{"ge", 'ქ', "q"},
		{"th", 'ๆ', "q"},
		{"ara", 'ض', "q"},
		{"ir", 'ض', "q"},
		{"am", 'ճ', "q"},
	} {
		SetLayouts([]string{tc.layout})
		if got := legacy(tc.r); got != tc.want {
			t.Errorf("%s: %c = %q, want %q", tc.layout, tc.r, got, tc.want)
		}
	}
	SetLayouts([]string{"us"})
	if got := legacy('я'); got != "z" {
		t.Errorf("only ASCII layouts: я = %q, want every layout's z", got)
	}
}

func TestLayoutName(t *testing.T) {
	for desc, want := range map[string]string{"Russian": "ru", "Russian (phonetic)": "ru(phonetic)", "English (US)": "us"} {
		if got, ok := LayoutName(desc); !ok || got != want {
			t.Errorf("LayoutName(%q) = %q, %v; want %q", desc, got, ok, want)
		}
	}
}
