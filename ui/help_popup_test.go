package ui

import (
	"strings"
	"testing"

	"github.com/jim-ww/kage/ui/rowlist"
)

// TestHelpPopupOpensAndCloses guards the ctrl+h full-keybindings modal.
func TestHelpPopupOpensAndCloses(t *testing.T) {
	open := keyText("ctrl+h")
	m := newTestModel(nil)
	m.selectedView = viewChat

	next, cmd := m.Update(open)
	nm := next.(Model)
	if modalTitle(nm) != "Help" {
		t.Fatalf("%q opened %q, want help", open.String(), modalTitle(nm))
	}
	if msg := nonIdleCmd(cmd); msg != nil {
		t.Fatalf("%q: expected no cmd while opening help, got %T", open.String(), msg)
	}
	if !nm.modals.Open() {
		t.Fatalf("%q: popupActive() = false while help is open, want true", open.String())
	}

	next, _ = nm.Update(keyText("esc"))
	nm = next.(Model)
	if nm.modals.Open() {
		t.Fatalf("%q: help stayed open after esc", open.String())
	}
}

// TestSearchChatOpensOnAllCtrlSlashVariants guards KeyMap.SearchChat, which
// covers several real key encodings (see its comment) since no terminal
// actually reports the literal string "ctrl+?" — this exercises the ones an
// actual ctrl+/ (with or without shift) keypress produces.
func TestSearchChatOpensOnAllCtrlSlashVariants(t *testing.T) {
	variants := []keyEvent{
		evKey("ctrl+/"),
		evKey("ctrl+shift+/"),
		evKey("ctrl+_"),
	}
	for _, open := range variants {
		m := newTestModel(nil)
		m.selectedView = viewChat
		chat := Chat{Address: "bob@example.test"}
		m.accounts = []Account{{Chats: []Chat{chat}, Messages: map[int][]Message{}}}
		if cmd := m.chats.SetItems([]rowlist.Item{chat}); cmd != nil {
			_ = cmd()
		}
		m.chats.Select(0)

		next, _ := m.Update(open)
		nm := next.(Model)
		if modalTitle(nm) != "Search" {
			t.Fatalf("%q opened %q, want the search", open.String(), modalTitle(nm))
		}

		next, _ = nm.Update(keyText("esc"))
		nm = next.(Model)
		if nm.modals.Open() {
			t.Fatalf("%q: the search stayed open after esc", open.String())
		}
	}
}

// TestHelpPopupSectionsAreLabeledByTab guards against the help popup dumping
// every binding into one undifferentiated list — each section must be
// titled with the tab it applies to, so it's clear e.g. "c" only means
// "manage contacts" while the accounts tab is focused.
func TestHelpPopupSectionsAreLabeledByTab(t *testing.T) {
	sections := DefaultKeyMap.helpSections()
	wantTitles := []string{"Account switcher", "Chat list", "Chat", "Everywhere"}
	if len(sections) != len(wantTitles) {
		t.Fatalf("helpSections() returned %d sections, want %d", len(sections), len(wantTitles))
	}
	for i, want := range wantTitles {
		if sections[i].Title != want {
			t.Fatalf("section %d title = %q, want %q", i, sections[i].Title, want)
		}
		if len(sections[i].Entries) == 0 {
			t.Fatalf("section %q has no entries", want)
		}
	}
}

// TestFooterHints: the footer is one row; however narrow, the settings
// and help keys stay at its right end, and a key that's a letter of its
// label is shown in it, not before it.
func TestFooterHints(t *testing.T) {
	for _, width := range []int{40, 80, 120} {
		m := settingsModel(t)
		m.selectedView = viewChats
		m.width, m.termHeight = width, 30
		m.updateSizes()
		lines := strings.Split(plainText(m.View()), "\n")
		footer := lines[len(lines)-1]
		if !strings.HasSuffix(strings.TrimRight(footer, " "), "^A settings  ^H help") {
			t.Errorf("width %d: footer %q doesn't end with the settings and help keys", width, footer)
		}
		if width >= 80 && (!strings.Contains(footer, "rename") || strings.Contains(footer, "r rename")) {
			t.Errorf("width %d: footer %q should show rename with its r in it", width, footer)
		}
	}
	if !strings.Contains(DefaultKeyMap.helpHint(viewChat, false), "help") {
		t.Fatal(`viewChat footer hint should mention "help" (ctrl+h)`)
	}
}
