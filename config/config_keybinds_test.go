package config

import (
	"testing"

	"github.com/jim-ww/kage/ui"
)

func TestApplyKeybindsRebinds(t *testing.T) {
	keys, err := applyKeybinds(ui.DefaultKeyMap, map[string]any{"search": "ctrl+f", "quit": []any{"Q"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := keys.SearchChat.Keys(); len(got) != 1 || got[0] != "ctrl+f" {
		t.Errorf("search keys = %v", got)
	}
	if got := keys.SearchChat.Help().Desc; got != "search" {
		t.Errorf("search desc = %q, want the default's", got)
	}
	if got := ui.DefaultKeyMap.Quit.Keys(); got[0] != "q" {
		t.Errorf("DefaultKeyMap changed: %v", got)
	}
}

func TestApplyKeybindsRejectsUnknown(t *testing.T) {
	if _, err := applyKeybinds(ui.DefaultKeyMap, map[string]any{"qiut": "x"}); err == nil {
		t.Error("unknown keybind name accepted")
	}
}
