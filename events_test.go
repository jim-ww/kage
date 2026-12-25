package main

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/jim-ww/kage/config"
	"github.com/jim-ww/kage/storage"
	"github.com/jim-ww/kage/ui"
	"github.com/jim-ww/kage/xmpp"
	omemolib "github.com/jim-ww/omemo-go"
)

// TestNotifyPreviewCutsOnRune: a long non-ASCII body is cut between
// characters, never inside one (notify-send refuses invalid UTF-8).
func TestNotifyPreviewCutsOnRune(t *testing.T) {
	body := "a" + strings.Repeat("я", 100) // byte 120 falls inside a letter
	got := notifyPreview(body, nil, false)
	if !utf8.ValidString(got) {
		t.Fatalf("notifyPreview cut a character: %q", got)
	}
	if want := "a" + strings.Repeat("я", 59) + "…"; got != want {
		t.Fatalf("notifyPreview = %q, want %q", got, want)
	}
}

// TestStripReplyQuote checks a leading quote block is dropped only from a
// reply, where it's the quote of what it replies to; anyone else's is their
// own text (XEP-0393 §6.1.3).
func TestStripReplyQuote(t *testing.T) {
	for _, tc := range []struct {
		name, body, replyTo, want string
	}{
		{"reply", "> Bob\n> photo.jpg\naesgcm://host/photo.jpg#key", "m1", "aesgcm://host/photo.jpg#key"},
		{"reply without a quote", "aesgcm://host/photo.jpg#key", "m1", "aesgcm://host/photo.jpg#key"},
		{"not a reply", "> That that is, is.\nSaid the old hermit.", "", "> That that is, is.\nSaid the old hermit."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := stripReplyQuote(tc.body, tc.replyTo); got != tc.want {
				t.Errorf("stripReplyQuote(%q, %q) = %q, want %q", tc.body, tc.replyTo, got, tc.want)
			}
		})
	}
}

func TestAesgcmURLsInBodyMatchesTrailingAesgcmLines(t *testing.T) {
	body := "qweqweqwewqewq\naesgcm://host/a.jpg#key1\naesgcm://host/b.png#key2"
	got := aesgcmURLsInBody(body)
	want := []string{"aesgcm://host/a.jpg#key1", "aesgcm://host/b.png#key2"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("aesgcmURLsInBody(%q) = %v, want %v", body, got, want)
	}
}

func TestAesgcmURLsInBodyIgnoresPlainLinks(t *testing.T) {
	// A plain https:// link is ambiguous (could be a real upload or just a
	// shared link) - unlike aesgcm://, which nothing but a file share ever
	// produces, so this must never treat it as an attachment.
	body := "check this out\nhttps://example.com/not-a-file"
	if got := aesgcmURLsInBody(body); got != nil {
		t.Fatalf("aesgcmURLsInBody(%q) = %v, want nil", body, got)
	}
}

func TestNotifyPreviewShowsNormalizedFilenameForAttachment(t *testing.T) {
	iv := strings.Repeat("aa", 12)  // IVSize=12 bytes
	key := strings.Repeat("bb", 32) // KeySize=32 bytes
	body := "aesgcm://host/photo%20booth.jpg#" + iv + key
	got := notifyPreview(body, []string{body}, false)
	want := "📎 photo booth.jpg"
	if got != want {
		t.Fatalf("notifyPreview(%q, attachments) = %q, want %q", body, got, want)
	}
}

func TestNotifyPreviewFallsBackToBodyWhenNotAttachmentOnly(t *testing.T) {
	body := "check this out: aesgcm://host/a.jpg#key"
	got := notifyPreview(body, []string{"aesgcm://host/a.jpg#key"}, false)
	if got != body {
		t.Fatalf("notifyPreview(%q, attachments) = %q, want unchanged body", body, got)
	}
}

// TestStripMediaThumbnail checks the JPEG thumbnail on the line after an
// aesgcm:// URL is dropped, so the URL reads as the file it is, and nothing
// else is (XEP-0454 §4).
func TestStripMediaThumbnail(t *testing.T) {
	const url = "aesgcm://host/a.jpg#key"
	for body, want := range map[string]string{
		url + "\ndata:image/jpeg;base64,/9j/4AAQ":     url,
		url + "\ndata:image/jpeg;base64,/9j/\n":       url,
		"look\n" + url + "\ndata:image/jpeg;base64,x": "look\n" + url,
		url:                               url,
		"data:image/jpeg;base64,x":        "data:image/jpeg;base64,x",
		"hi\ndata:image/jpeg;base64,x":    "hi\ndata:image/jpeg;base64,x",
		url + "\ndata:image/png;base64,x": url + "\ndata:image/png;base64,x",
	} {
		if got := stripMediaThumbnail(body); got != want {
			t.Errorf("stripMediaThumbnail(%q) = %q, want %q", body, got, want)
		}
	}
	if got := aesgcmURLsInBody(stripMediaThumbnail(url + "\ndata:image/jpeg;base64,x")); len(got) != 1 || got[0] != url {
		t.Errorf("attachments = %v, want the URL", got)
	}
}

// TestNotifyPreviewMeCommand checks a /me message's notification reads as
// an action (XEP-0245), the title naming who did it.
func TestNotifyPreviewMeCommand(t *testing.T) {
	if got := notifyPreview("/me waves", nil, false); got != "* waves" {
		t.Errorf("notifyPreview(/me waves) = %q, want \"* waves\"", got)
	}
	if got := notifyPreview("/meh", nil, false); got != "/meh" {
		t.Errorf("notifyPreview(/meh) = %q", got)
	}
}

// TestNotifyPreviewUnstyled: a message its sender marked unstyled keeps
// its markup in the preview (XEP-0393 §5.2).
func TestNotifyPreviewUnstyled(t *testing.T) {
	if got := notifyPreview("*not bold*", nil, false); got != "not bold" {
		t.Errorf("styled = %q", got)
	}
	if got := notifyPreview("*not bold*", nil, true); got != "*not bold*" {
		t.Errorf("unstyled = %q", got)
	}
}

// TestReplyKeepsItsOwnLeadingQuote checks a reply whose quote of what it
// answers was marked as fallback (XEP-0461), and so already cut, keeps a
// quote its own text starts with (XEP-0393 §6.1.3), live and from the
// archive.
func TestReplyKeepsItsOwnLeadingQuote(t *testing.T) {
	const body = "> the plan was Friday\nit moved to Monday"
	srv, events := attachedClient(t)
	_, q, err := storage.Open(filepath.Join(t.TempDir(), "kage.db"))
	if err != nil {
		t.Fatal(err)
	}
	s := &accountSession{account: config.Account{JID: "me@example.com"}, db: q}

	handleIncomingMessage(context.Background(), srv, 0, s, xmpp.MessageEvent{
		ID: "m1", From: "bob@example.com/pc", Body: body, ReplyToID: "m0", SentAt: time.Now(),
	})
	var added ui.ChatAddedMsg
	awaitEvent(t, events, &added, 5*time.Second)
	var incoming ui.IncomingMessageMsg
	awaitEvent(t, events, &incoming, 5*time.Second)
	if incoming.Message.Content != body {
		t.Errorf("live reply content = %q, want %q", incoming.Message.Content, body)
	}

	walk := &mamWalk{healed: map[omemolib.Device]bool{}}
	out := s.processMAMItem(context.Background(), nil, 0, "bob@example.com", "me@example.com", "bob",
		xmpp.ArchivedMessage{ArchiveID: "a2", ID: "m2", From: "bob@example.com/pc", To: "me@example.com", Body: body, ReplyToID: "m0", SentAt: time.Now()}, walk)
	if out.msg == nil || out.msg.Content != body {
		t.Errorf("archived reply = %+v, want content %q", out.msg, body)
	}
}
