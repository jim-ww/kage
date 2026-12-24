package ui

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/jim-ww/kage/crypto/aesgcm"
	"github.com/jim-ww/kage/ui/rowlist"
)

// stubClipboardWrite records what's put on the clipboard for the rest of
// the test.
func stubClipboardWrite(t *testing.T) (data *[]byte, mimeType *string) {
	t.Helper()
	data, mimeType = new([]byte), new(string)
	prev := writeClipboardImageFn
	t.Cleanup(func() { writeClipboardImageFn = prev })
	writeClipboardImageFn = func(d []byte, mt string) error {
		*data, *mimeType = d, mt
		return nil
	}
	return data, mimeType
}

// yankModel is a chat with Bob whose one message has attachments, selected.
func yankModel(t *testing.T, attachments ...string) Model {
	t.Helper()
	m := newTestModel(nil)
	m.selectedView = viewChat
	chat := Chat{Name: "Bob", Address: "bob@example.test"}
	msg := Message{ID: "m1", Content: attachments[0], Attachments: attachments}
	m.accounts = []Account{{Chats: []Chat{chat}, Messages: map[int][]Message{0: {msg}}}}
	if cmd := m.chats.SetItems([]rowlist.Item{chat}); cmd != nil {
		_ = cmd()
	}
	m.selectedMsg = 0
	return m
}

// runTransfer runs cmd, and the listens it chains, to its result.
func runTransfer(t *testing.T, m Model, cmd Cmd) Model {
	t.Helper()
	for cmd != nil {
		msg := cmd()
		next, _ := m.Update(msg)
		m = next.(Model)
		p, ok := msg.(transferProgressChanMsg)
		if !ok {
			break
		}
		cmd = listenForTransferChan(p.ch)
	}
	return m
}

var pngBytes = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")

func TestYankCachedImageCopiesItsBytes(t *testing.T) {
	data, mimeType := stubClipboardWrite(t)
	target := "https://upload.example.test/abc/cat.png"
	m := yankModel(t, target)
	path, err := attachmentCachePath(target, "bob@example.test")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, pngBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Remove(path) })

	m = runTransfer(t, m, m.actionYankMessage())
	if string(*data) != string(pngBytes) || *mimeType != "image/png" {
		t.Fatalf("copied %q as %q, want the PNG as image/png", *data, *mimeType)
	}
	if m.noticeText != "image copied" {
		t.Fatalf("notice = %q", m.noticeText)
	}
}

func TestYankUncachedEncryptedImageDownloadsAndCopiesIt(t *testing.T) {
	data, mimeType := stubClipboardWrite(t)
	ct, iv, key, err := aesgcm.Encrypt(pngBytes)
	if err != nil {
		t.Fatal(err)
	}
	srv := serveTLS(t, func(w http.ResponseWriter, _ *http.Request) { w.Write(ct) })
	target, err := aesgcm.BuildAESGCMURL(srv.URL+"/cat.png", iv, key)
	if err != nil {
		t.Fatal(err)
	}
	m := yankModel(t, target)

	m = runTransfer(t, m, m.actionYankMessage())
	if string(*data) != string(pngBytes) || *mimeType != "image/png" {
		t.Fatalf("copied %q as %q, want the decrypted PNG as image/png", *data, *mimeType)
	}
	if !isAttachmentDownloaded(target, "bob@example.test") {
		t.Fatal("the downloaded image wasn't cached")
	}
	if len(m.transfers) != 0 || m.downloadsInFlight[target] {
		t.Fatalf("download left behind: transfers %v, in flight %v", m.transfers, m.downloadsInFlight)
	}
}

func TestImageAttachment(t *testing.T) {
	for _, tc := range []struct {
		msg  Message
		want string
	}{
		{Message{Attachments: []string{"https://x.test/a.txt", "https://x.test/b.jpg"}}, "https://x.test/b.jpg"},
		{Message{Attachments: []string{"https://x.test/a.mp4"}}, ""},
		{Message{Attachments: []string{"https://x.test/a.png"}, Retracted: true}, ""},
		{Message{Content: "https://x.test/a.png"}, ""},
	} {
		if got := imageAttachment(tc.msg); got != tc.want {
			t.Errorf("imageAttachment(%v) = %q, want %q", tc.msg.Attachments, got, tc.want)
		}
	}
}

func TestImageMIMEType(t *testing.T) {
	if got := imageMIMEType("x.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`)); got != "image/svg+xml" {
		t.Errorf("svg: %q", got)
	}
	if got := imageMIMEType(filepath.Join("d", "x.bin"), pngBytes); got != "image/png" {
		t.Errorf("png by content: %q", got)
	}
}
