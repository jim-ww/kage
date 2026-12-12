package ui

import (
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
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

// directDaemon records the files sent directly.
type directDaemon struct {
	stubDaemon
	sent []string
}

func (d *directDaemon) SendFileDirect(_ int, to, path string) error {
	d.sent = append(d.sent, to+" "+path)
	return nil
}

// pressYes answers the confirmation on top yes.
func pressYes(t *testing.T, m Model) Model {
	t.Helper()
	next, cmd := m.Update(tea.KeyPressMsg{Code: 'y', Text: "y"})
	runCmd(cmd)
	return next.(Model)
}

// TestSendFileDirectWarns: in a chat that encrypts, a file is sent
// directly only once the user agreed it isn't end-to-end encrypted that
// way; in one that doesn't, right away.
func TestSendFileDirectWarns(t *testing.T) {
	d := &directDaemon{}
	m := newTestModelWithMessages(nil, d)
	runCmd(m.confirmSendFileDirect([]string{"/tmp/a.txt"}, "", nil))
	if len(d.sent) != 0 || !strings.Contains(modalTitle(m), "directly") {
		t.Fatalf("sent %v, modal %q: want a confirmation first", d.sent, modalTitle(m))
	}
	m = pressYes(t, m)
	if len(d.sent) != 1 || d.sent[0] != "bob@example.test /tmp/a.txt" {
		t.Fatalf("sent %v", d.sent)
	}

	chat := m.chats.Items()[0].(Chat)
	chat.EncryptionMode = "none"
	m.chats.SetItem(0, chat)
	runCmd(m.confirmSendFileDirect([]string{"/tmp/b.txt"}, "", nil))
	if len(d.sent) != 2 || m.modals.Open() {
		t.Errorf("sent %v, modal open %v: want sent unasked", d.sent, m.modals.Open())
	}
}

// TestUploadRefusedOffersDirect: a file the server wouldn't take is
// offered to be sent directly, its failed placeholder going once it is.
func TestUploadRefusedOffersDirect(t *testing.T) {
	d := &directDaemon{}
	m := newTestModelWithMessages(nil, d)
	next, cmd := m.Update(ComposedSendResultMsg{
		To: "bob@example.test", Paths: []string{"/tmp/big.iso"}, Err: errors.New("too big"),
		FailedLocalID: "l1", FailedPaths: []string{"/tmp/big.iso"}, DirectPossible: true,
	})
	m = next.(Model)
	_ = cmd
	if len(m.currentMessages()) != 1 || !strings.Contains(modalTitle(m), "instead") {
		t.Fatalf("messages %d, modal %q: want a placeholder and the question", len(m.currentMessages()), modalTitle(m))
	}
	m = pressYes(t, m)
	if len(d.sent) != 1 || len(m.currentMessages()) != 0 {
		t.Errorf("sent %v, %d messages left: want sent, placeholder gone", d.sent, len(m.currentMessages()))
	}
}

// TestChatMenuSendsFilesDirectly: the chat menu opens the picker for a
// file sent directly.
func TestChatMenuSendsFilesDirectly(t *testing.T) {
	m := newTestModelWithMessages(nil, &directDaemon{})
	for _, it := range m.chatItemContextMenuItems(0) {
		if it.label == "Send a file directly" {
			it.run(&m)
			if modalTitle(m) != "Send a file directly" {
				t.Errorf("modal %q", modalTitle(m))
			}
			return
		}
	}
	t.Error("no item sending a file directly")
}
