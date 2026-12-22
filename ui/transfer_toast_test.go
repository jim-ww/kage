package ui

import (
	"strings"
	"testing"

	"charm.land/bubbles/v2/list"
	"github.com/charmbracelet/x/ansi"
)

// TestTransferToastAboveComposeBox checks a running transfer's toast is
// laid over the messages, not over the compose box it would hide for as
// long as it runs.
func TestTransferToastAboveComposeBox(t *testing.T) {
	m := updated(t, newTestModel(nil), AccountsSnapshotMsg{Accounts: []Account{{
		Name:  "me@example.com",
		Chats: []list.Item{Chat{Address: "bob@example.com", Name: "Bob"}},
	}}})
	m.termHeight = 24
	m.inputHeightOverride = 4
	m.updateSizes()
	m = updated(t, m, FileTransferProgressMsg{ID: "t1", Label: "photo.jpg", Sent: 50, Total: 100})
	rows := strings.Split(ansi.Strip(m.render().Content), "\n")
	input := m.zone.Get(zonePaneInput)
	if input.IsZero() {
		t.Fatal("no compose box drawn")
	}
	toast := -1
	for i, r := range rows {
		if strings.Contains(r, "photo.jpg") {
			toast = i
		}
	}
	if toast < 0 {
		t.Fatal("no transfer toast drawn")
	}
	if toast >= input.StartY-1 {
		t.Errorf("transfer toast row %d reaches the compose box at rows %d-%d", toast, input.StartY, input.EndY)
	}
}
