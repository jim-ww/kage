package main

import (
	"context"
	"strings"
	"testing"

	"github.com/jim-ww/kage/config"
	"github.com/jim-ww/kage/storage"
)

// TestAReplyQuotesAFileByName: the quote of a file is its name, never its
// URL - an aesgcm:// one (XEP-0454) holds the file's key.
func TestAReplyQuotesAFileByName(t *testing.T) {
	ctx := context.Background()
	_, q := openTestDBAt(t, t.TempDir()+"/kage.db")
	s := &accountSession{account: config.Account{JID: "me@example.com"}, db: q}
	const peer = "bob@example.com"
	const key = "8c3d050e9386ec173861778f68e9af38a97aaf82faa4063b4d0878a61261534410c8a84331eaac851759f587"
	for _, m := range []struct{ id, body, oob string }{
		{"enc", "aesgcm://upload.example.com/x/holiday%20pic.jpg#" + key, ""},
		{"plain", "https://upload.example.com/y/report.pdf", "https://upload.example.com/y/report.pdf"},
	} {
		if _, err := q.InsertMessage(ctx, storage.InsertMessageParams{
			AccountJid: s.account.JID, IDAttr: nullString(m.id), Body: nullString(m.body),
			OobUrls: nullString(m.oob), StanzaType: "chat", RosterJid: nullString(peer),
		}); err != nil {
			t.Fatal(err)
		}
	}
	for id, want := range map[string]string{"enc": "holiday pic.jpg", "plain": "report.pdf"} {
		if _, got := resolveReplyQuote(ctx, s, peer, "Bob", id); got != want || strings.Contains(got, key) {
			t.Errorf("quote of %s = %q, want %q", id, got, want)
		}
	}
}
