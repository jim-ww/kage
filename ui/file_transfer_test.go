package ui

import (
	"errors"
	"strings"
	"testing"
)

// fileTransferDaemon records the file transfer actions asked for.
type fileTransferDaemon struct {
	stubDaemon
	actions []FileTransferAction
	err     error
}

func (d *fileTransferDaemon) FileTransferAction(_ int, chat, id string, action FileTransferAction) error {
	d.actions = append(d.actions, action)
	return d.err
}

// stuckFileDaemon answers a file transfer action only once released.
type stuckFileDaemon struct {
	stubDaemon
	release chan struct{}
}

func (d stuckFileDaemon) FileTransferAction(int, string, string, FileTransferAction) error {
	<-d.release
	return nil
}

// TestFileTransferActionWaitsForNoDaemon: the key declining a file leaves
// the UI going while the daemon is stuck on it.
func TestFileTransferActionWaitsForNoDaemon(t *testing.T) {
	d := stuckFileDaemon{release: make(chan struct{})}
	defer close(d.release)
	m := newTestModelWithMessages([]Message{offeredFile()}, d)
	m.selectedMsg = 0
	_, cmd := updateAtOnce(t, m, parseKey(t, "ctrl+shift+d"))
	if cmd == nil {
		t.Fatal("the key did nothing")
	}
}

// TestFileTransferActionFailureShown: why the daemon refused is shown.
func TestFileTransferActionFailureShown(t *testing.T) {
	d := &fileTransferDaemon{err: errors.New("that file isn't on offer")}
	m := newTestModelWithMessages([]Message{offeredFile()}, d)
	m.selectedMsg = 0
	msgs := runCmds(m.actionOpenMessage())
	if len(msgs) != 1 || msgs[0] != (NoticeMsg{Text: "that file isn't on offer"}) {
		t.Errorf("got %v, want the daemon's reason", msgs)
	}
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

// TestFileTransferSaysHowItWent: a file's line says whether it's
// encrypted, and its route once known.
func TestFileTransferSaysHowItWent(t *testing.T) {
	for _, tc := range []struct {
		file FileTransferInfo
		want string
	}{
		{FileTransferInfo{Name: "a.jpg", State: "offered", Encrypted: true}, "encrypted"},
		{FileTransferInfo{Name: "a.jpg", State: "sent", Encrypted: true, Route: RouteDirect}, "encrypted, direct"},
		{FileTransferInfo{Name: "a.jpg", State: "received", Encrypted: true, Route: RouteRelayed}, "encrypted, relayed"},
		{FileTransferInfo{Name: "a.jpg", State: "received", Route: RouteInBand}, "not encrypted, in-band"},
	} {
		file := tc.file
		m := newTestModelWithMessages([]Message{{ID: "jingle-ft:s1", Author: "bob", File: &file}}, &fileTransferDaemon{})
		if view := renderedChat(&m); !strings.Contains(view, tc.want) || tc.want == "encrypted" && strings.Contains(view, "not encrypted") {
			t.Errorf("%+v: view lacks %q:\n%s", tc.file, tc.want, view)
		}
	}
}

// TestFileOfferAcceptedAndDeclined: open accepts a file offered, delete
// declines it, and the menu has both.
func TestFileOfferAcceptedAndDeclined(t *testing.T) {
	d := &fileTransferDaemon{}
	m := newTestModelWithMessages([]Message{offeredFile()}, d)
	m.selectedMsg = 0
	runCmds(m.actionOpenMessage())
	runCmds(m.actionDeleteMessage())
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
	runCmds(m.actionDeleteMessage())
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
	return plainText(content)
}

// directDaemon records the files sent directly; with noEncrypt set, as
// why they can't be encrypted, only those sent plain.
type directDaemon struct {
	stubDaemon
	sent      []string
	noEncrypt string
}

func (d *directDaemon) SendFileDirect(_ int, to, path string, plain bool) (string, error) {
	if d.noEncrypt != "" && !plain {
		return d.noEncrypt, nil
	}
	sent := to + " " + path
	if plain {
		sent += " plain"
	}
	d.sent = append(d.sent, sent)
	return "", nil
}

// pressYes answers the confirmation on top yes.
func pressYes(t *testing.T, m Model) Model {
	t.Helper()
	next, cmd := m.Update(evText("y"))
	runCmd(cmd)
	return next.(Model)
}

// TestSendFileDirectEncrypted: a file is sent directly encrypted, unasked;
// one that can't be is sent unencrypted only once the user agreed, in a
// chat that doesn't encrypt too.
func TestSendFileDirectEncrypted(t *testing.T) {
	d := &directDaemon{}
	m := newTestModelWithMessages(nil, d)
	runCmd(m.confirmSendFileDirect([]string{"/tmp/a.txt"}, "", nil))
	if len(d.sent) != 1 || d.sent[0] != "bob@example.test /tmp/a.txt" || m.modals.Open() {
		t.Fatalf("sent %v, modal open %v: want sent encrypted, unasked", d.sent, m.modals.Open())
	}

	d.noEncrypt = "None of their devices online takes files encrypted."
	chat := m.chats.Items()[0].(Chat)
	chat.EncryptionMode = "none"
	m.chats.SetItem(0, chat)
	ask := func() Model {
		t.Helper()
		msg, ok := findMsg[directUnencryptedMsg](m.confirmSendFileDirect([]string{"/tmp/b.txt"}, "", nil))
		if !ok {
			t.Fatal("not asked to send it unencrypted")
		}
		next, _ := m.Update(msg)
		m := next.(Model)
		if modalTitle(m) != "Send unencrypted?" || !strings.Contains(strings.Join(strings.Fields(plainText(m.modals.Top().Body.View())), " "), "servers can read it") {
			t.Fatalf("modal %q", modalTitle(m))
		}
		return m
	}
	m = ask()
	next, _ := m.Update(evText("n"))
	if m = next.(Model); len(d.sent) != 1 || m.modals.Open() {
		t.Fatalf("no: sent %v, modal open %v", d.sent, m.modals.Open())
	}
	m = pressYes(t, ask())
	if len(d.sent) != 2 || d.sent[1] != "bob@example.test /tmp/b.txt plain" {
		t.Fatalf("yes: sent %v, want b.txt plain", d.sent)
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
	if got := previewedChat(t, m).LastMessage; got != "" {
		t.Errorf("the chat list still previews %q", got)
	}
}

// TestChatSettingsSendFilesDirectly: the chat settings open the picker
// for a file sent directly.
func TestChatSettingsSendFilesDirectly(t *testing.T) {
	m := newTestModelWithMessages(nil, &directDaemon{})
	run := chatSettingsRow(t, &m, "Send a file directly, device to device")
	run(&m)
	if modalTitle(m) != "Send a file directly" {
		t.Errorf("modal %q", modalTitle(m))
	}
}
