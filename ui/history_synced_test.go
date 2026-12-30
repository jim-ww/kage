package ui

import (
	"testing"
	"time"
)

// TestSyncedMessageLoadedAlready: a message synced from the archive after a
// history window brought it, or one of ours after we showed it, is shown
// once, the new ones beside it too.
func TestSyncedMessageLoadedAlready(t *testing.T) {
	ours := Message{ID: "x", LocalID: "lx", IsMe: true, Content: "x", SentAt: time.Unix(9, 0)}
	for name, tc := range map[string]struct {
		own    []Message
		synced []Message
		want   string
	}{
		"all of them":        {nil, []Message{stored("d", 4), stored("e", 5)}, "de"},
		"with a newer one":   {nil, []Message{stored("e", 5), stored("f", 6)}, "def"},
		"with one before":    {nil, []Message{stored("c", 4), stored("e", 5)}, "dce"},
		"newer one, then it": {nil, []Message{stored("f", 6), stored("e", 5)}, "def"},
		"ours, sent earlier": {[]Message{ours, stored("y", 9)}, []Message{stored("x", 6)}, "dexy"},
		"ours, now older":    {[]Message{ours}, []Message{stored("x", 4)}, "dxe"},
	} {
		t.Run(name, func(t *testing.T) {
			m := unsentModel(t, tc.own...)
			m = run(t, m, HistorySyncedMsg{From: previewed, Messages: tc.synced})
			wantLoaded(t, m, tc.want)
			if got := previewedChat(t, m).LastMessage; got != tc.want[len(tc.want)-1:] {
				t.Errorf("previewed %q, want the last of %q", got, tc.want)
			}
			for _, msg := range m.currentMessages() {
				if msg.StoreID == 0 {
					t.Errorf("%q has no row to page from", msg.Content)
				}
			}
		})
	}
}

// TestSyncedWhileReadingOlder: syncing a message loaded leaves the preview
// of the newest, which isn't.
func TestSyncedWhileReadingOlder(t *testing.T) {
	m := page(t, unsentModel(t), oldest)
	m = run(t, m, HistorySyncedMsg{From: previewed, Messages: []Message{stored("a", 1)}})
	wantLoaded(t, m, "ab")
	if got := previewedChat(t, m).LastMessage; got != "e" {
		t.Errorf("previewed %q, want the newest", got)
	}
}
