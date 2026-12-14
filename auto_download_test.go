package main

import (
	"context"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jim-ww/kage/config"
	"github.com/jim-ww/kage/storage"
	"github.com/jim-ww/kage/ui"
	"github.com/jim-ww/kage/xmpp"
)

// autoDownloadSite serves a PNG at any path, counting requests.
func autoDownloadSite(t *testing.T) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		png.Encode(rw, image.NewRGBA(image.Rect(0, 0, 4, 4)))
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

func withAutoDownload(t *testing.T, on bool) {
	t.Helper()
	old := ui.AttachmentsDir
	ui.AttachmentsDir = t.TempDir()
	autoDownloadEnabled.Store(on)
	autoDownloadMaxBytes.Store(1 << 20)
	t.Cleanup(func() { ui.AttachmentsDir = old; autoDownloadEnabled.Store(false) })
}

// waitAutoDownloads waits for every auto-download in flight to finish.
func waitAutoDownloads(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		busy := false
		autoDownloading.Range(func(any, any) bool { busy = true; return false })
		if !busy {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("auto-download still running")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestAutoDownloadOnlyFromContacts: an image from someone not on the roster
// isn't fetched until asked, one from a contact is, and our own (a sent
// carbon) always is.
func TestAutoDownloadOnlyFromContacts(t *testing.T) {
	for _, tc := range []struct {
		name      string
		subs      string // "" leaves bob off the roster
		outgoing  bool
		wantFetch bool
	}{
		{name: "stranger", wantFetch: false},
		{name: "contact", subs: "both", wantFetch: true},
		{name: "contact without subscription", subs: "none", wantFetch: true},
		{name: "ours to a stranger", outgoing: true, wantFetch: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			withAutoDownload(t, true)
			site, hits := autoDownloadSite(t)
			_, q, err := storage.Open(filepath.Join(t.TempDir(), "kage.db"))
			if err != nil {
				t.Fatalf("open storage: %v", err)
			}
			s := &accountSession{account: config.Account{JID: "me@example.com"}, db: q}
			if tc.subs != "" {
				s.mutateRoster(func(entries map[string]rosterEntry) {
					entries["bob@example.com"] = rosterEntry{Subs: tc.subs}
				})
			}
			img := site.URL + "/cat.png"
			ev := xmpp.MessageEvent{ID: "m1", From: "bob@example.com/phone", To: "me@example.com", Body: img, OOBURLs: []string{img}, SentAt: time.Now()}
			if tc.outgoing {
				ev.From, ev.To, ev.Outgoing = "me@example.com/laptop", "bob@example.com", true
			}

			handleIncomingMessage(context.Background(), nil, 0, s, ev)
			waitAutoDownloads(t)

			if got := hits.Load() > 0; got != tc.wantFetch {
				t.Fatalf("fetched = %v, want %v", got, tc.wantFetch)
			}
		})
	}
}

// TestFromContactsKeepsOursFromARoomOccupant: a private message through a
// room comes from room@service/nick, never a roster item.
func TestFromContactsKeepsOursFromARoomOccupant(t *testing.T) {
	s := &accountSession{account: config.Account{JID: "me@example.com"}}
	s.mutateRoster(func(entries map[string]rosterEntry) {
		entries["room@muc.example.com"] = rosterEntry{}
	})
	msgs := []ui.Message{{ID: "theirs"}, {ID: "ours", IsMe: true}}
	got := fromContacts(s, "room@muc.example.com/alice", msgs)
	if len(got) != 1 || got[0].ID != "ours" {
		t.Fatalf("fromContacts = %+v, want only ours", got)
	}
	if len(msgs) != 2 {
		t.Fatal("fromContacts changed the caller's messages")
	}
}

// TestAutoDownloadAttachments: an arriving message's image is cached, its
// other files aren't touched, and nothing is fetched with it disabled or
// for a message that didn't decrypt.
func TestAutoDownloadAttachments(t *testing.T) {
	const peer = "bob@example.test"
	t.Run("on", func(t *testing.T) {
		withAutoDownload(t, true)
		srv, hits := autoDownloadSite(t)
		img, doc := srv.URL+"/cat.png", srv.URL+"/report.pdf"
		autoDownloadAttachments(nil, 0, peer, []ui.Message{{Attachments: []string{img, doc}}})
		waitAutoDownloads(t)
		if _, err := os.Stat(ui.AttachmentLocalPath(img, peer)); err != nil {
			t.Fatalf("image not cached: %v", err)
		}
		if hits.Load() != 1 {
			t.Fatalf("%d fetches, want just the image", hits.Load())
		}
	})
	t.Run("off", func(t *testing.T) {
		withAutoDownload(t, false)
		srv, hits := autoDownloadSite(t)
		autoDownloadAttachments(nil, 0, peer, []ui.Message{{Attachments: []string{srv.URL + "/cat.png"}}})
		waitAutoDownloads(t)
		if hits.Load() != 0 {
			t.Fatal("fetched with auto-download disabled")
		}
	})
	t.Run("undecrypted", func(t *testing.T) {
		withAutoDownload(t, true)
		srv, hits := autoDownloadSite(t)
		autoDownloadAttachments(nil, 0, peer, []ui.Message{{DecryptFailed: true, Attachments: []string{srv.URL + "/cat.png"}}})
		waitAutoDownloads(t)
		if hits.Load() != 0 {
			t.Fatal("fetched for a message that didn't decrypt")
		}
	})
}
