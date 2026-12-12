package ui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// fileTransferDaemon records the file transfer actions asked for.
type fileTransferDaemon struct {
	stubDaemon
	actions []FileTransferAction
}

func (d *fileTransferDaemon) FileTransferAction(_ int, chat, id string, action FileTransferAction) error {
	d.actions = append(d.actions, action)
	return nil
}

func offeredFile() Message {
	return Message{ID: "jingle-ft:s1", Author: "bob", File: &FileTransferInfo{Name: "photo.jpg", Size: 2048, State: "offered"}}
}

// TestFileOfferShownWithItsKeys: an offer names the file, its size, and
// the keys accepting and declining it.
func TestFileOfferShownWithItsKeys(t *testing.T) {
	d := &fileTransferDaemon{}
	m := newTestModelWithMessages([]Message{offeredFile()}, d)
	view := renderedChat(&m)
	for _, want := range []string{"photo.jpg", "2.0 KB", "wants to send you this", "accept", "decline"} {
		if !strings.Contains(view, want) {
			t.Errorf("view lacks %q:\n%s", want, view)
		}
	}
}

// TestFileOfferAcceptedAndDeclined: open accepts a file offered, delete
// declines it, and the menu has both.
func TestFileOfferAcceptedAndDeclined(t *testing.T) {
	d := &fileTransferDaemon{}
	m := newTestModelWithMessages([]Message{offeredFile()}, d)
	m.selectedMsg = 0
	m.actionOpenMessage()
	m.actionDeleteMessage()
	if len(d.actions) != 2 || d.actions[0] != FileTransferAccept || d.actions[1] != FileTransferDecline {
		t.Errorf("actions = %v, want accept then decline", d.actions)
	}
	var labels []string
	for _, it := range m.messageContextMenuItems(0) {
		labels = append(labels, it.label)
	}
	if labels[0] != "Accept file" || labels[1] != "Decline file" {
		t.Errorf("menu = %v", labels)
	}
}

// TestFileTransferCancelled: delete cancels a transfer going on.
func TestFileTransferCancelled(t *testing.T) {
	d := &fileTransferDaemon{}
	msg := offeredFile()
	msg.File.State = "receiving"
	m := newTestModelWithMessages([]Message{msg}, d)
	m.selectedMsg = 0
	m.actionDeleteMessage()
	if len(d.actions) != 1 || d.actions[0] != FileTransferCancel {
		t.Errorf("actions = %v, want cancel", d.actions)
	}
}

// TestFileTransferUpdated: a transfer's new state replaces the old, and
// the file received becomes its attachment.
func TestFileTransferUpdated(t *testing.T) {
	m := newTestModelWithMessages([]Message{offeredFile()}, &fileTransferDaemon{})
	m.applyFileTransferUpdate(FileTransferUpdatedMsg{
		Chat: "bob@example.test", ID: "jingle-ft:s1",
		File:        FileTransferInfo{Name: "photo.jpg", Size: 2048, State: "received"},
		Attachments: []string{"/home/me/Downloads/photo.jpg"},
	})
	got := m.currentMessages()[0]
	if got.File.State != "received" || len(got.Attachments) != 1 {
		t.Errorf("message = %+v", got)
	}
	if view := renderedChat(&m); !strings.Contains(view, "received") || strings.Contains(view, "accept") {
		t.Errorf("view:\n%s", view)
	}
}

func renderedChat(m *Model) string {
	content, _ := m.renderMessagesWithOffsets()
	return ansi.Strip(content)
}
