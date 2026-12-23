package keyname

import (
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/jim-ww/kage/ui/key"
)

func TestOf(t *testing.T) {
	for _, tc := range []struct {
		name string
		k    tea.KeyPressMsg
		want string
	}{
		{"latin letter", tea.KeyPressMsg{Code: 'j', Text: "j"}, "j"},
		{"kitty cyrillic letter", tea.KeyPressMsg{Code: 'о', BaseCode: 'j', Text: "о"}, "j"},
		{"kitty cyrillic shift", tea.KeyPressMsg{Code: 'п', ShiftedCode: 'П', BaseCode: 'g', Mod: tea.ModShift, Text: "П"}, "G"},
		{"kitty cyrillic ctrl", tea.KeyPressMsg{Code: 'у', BaseCode: 'e', Mod: tea.ModCtrl}, "ctrl+e"},
		{"kitty cyrillic ctrl+shift", tea.KeyPressMsg{Code: 'в', BaseCode: 'd', Mod: tea.ModCtrl | tea.ModShift}, "ctrl+shift+d"},
		{"kitty moved punctuation with ctrl", tea.KeyPressMsg{Code: '.', BaseCode: '/', Mod: tea.ModCtrl}, "ctrl+/"},
		{"kitty moved punctuation typed", tea.KeyPressMsg{Code: '.', BaseCode: '/', Text: "."}, "."},
		{"dvorak keeps label", tea.KeyPressMsg{Code: 'e', BaseCode: 'd', Mod: tea.ModCtrl}, "ctrl+e"},
		{"legacy cyrillic letter", tea.KeyPressMsg{Code: 'о', Text: "о"}, "j"},
		{"legacy cyrillic upper", tea.KeyPressMsg{Code: 'П', Text: "П"}, "G"},
		{"legacy cyrillic ctrl", tea.KeyPressMsg{Code: 'у', Mod: tea.ModCtrl}, "ctrl+e"},
		{"legacy ukrainian", tea.KeyPressMsg{Code: 'і', Text: "і"}, "s"},
		{"legacy greek", tea.KeyPressMsg{Code: 'κ', Text: "κ"}, "k"},
		{"legacy hebrew", tea.KeyPressMsg{Code: 'ח', Text: "ח"}, "j"},
		{"kitty caps lock letter", tea.KeyPressMsg{Code: 'y', Mod: tea.ModCapsLock, Text: "Y"}, "y"},
		{"kitty caps lock shift letter", tea.KeyPressMsg{Code: 'g', Mod: tea.ModCapsLock | tea.ModShift, Text: "g"}, "G"},
		{"kitty caps lock cyrillic", tea.KeyPressMsg{Code: 'н', BaseCode: 'y', Mod: tea.ModCapsLock, Text: "Н"}, "y"},
		{"special key", tea.KeyPressMsg{Code: tea.KeyEnter}, "enter"},
	} {
		if got := Of(tc.k); got != tc.want {
			t.Errorf("%s: Of = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestMatches(t *testing.T) {
	edit := key.NewBinding(key.WithKeys("ctrl+e"))
	if !Matches(tea.KeyPressMsg{Code: 'у', BaseCode: 'e', Mod: tea.ModCtrl}, edit) {
		t.Error("ctrl+у on a Cyrillic layout doesn't match ctrl+e")
	}
	if Matches(tea.KeyPressMsg{Code: 'e', BaseCode: 'd', Mod: tea.ModCtrl}, key.NewBinding(key.WithKeys("ctrl+d"))) {
		t.Error("ctrl+e on Dvorak matches ctrl+d")
	}
	if Matches(tea.KeyPressMsg{Code: 'о', Text: "о"}, key.NewBinding(key.WithKeys("j"), key.WithDisabled())) {
		t.Error("disabled binding matches")
	}
}

func TestSetLayouts(t *testing.T) {
	defer SetLayouts(nil)
	legacy := func(r rune) string { return Of(tea.KeyPressMsg{Code: r, Text: string(r)}) }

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
