package main

import (
	"context"
	"database/sql"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jim-ww/kage/config"
	"github.com/jim-ww/kage/crypto/gpg"
	"github.com/jim-ww/kage/crypto/localstore"
	"github.com/jim-ww/kage/storage"
	"github.com/jim-ww/kage/ui"
	"github.com/jim-ww/kage/xmpp"
)

// A file sent over OMEMO: the URL's fragment is the file's key.
var (
	sealedFileKey = strings.Repeat("ab", 44)
	sealedFileURL = "aesgcm://upload.example.com/f/cat.jpg#" + sealedFileKey
)

func openTestDB(t *testing.T) (*sql.DB, *storage.Queries) {
	t.Helper()
	db, q, err := storage.Open(filepath.Join(t.TempDir(), "kage.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db, q
}

func keyedSession(t *testing.T, q *storage.Queries) *accountSession {
	t.Helper()
	key, err := loadLocalKey(config.StorageConfig{Password: "hunter2"}, false, q)
	if err != nil {
		t.Fatal(err)
	}
	return &accountSession{account: config.Account{JID: "me@example.com"}, db: q, gpg: gpg.Encrypter{}, localKey: key}
}

// assertNothingInTheClear fails for any text column of messages or outbox
// holding the file's URL or key as it is.
func assertNothingInTheClear(t *testing.T, db *sql.DB) {
	t.Helper()
	for _, query := range []string{
		"SELECT 'messages', id, coalesce(body,''), coalesce(oobURLs,''), coalesce(replyQuotePreview,'') FROM messages",
		"SELECT 'outbox', id, body, coalesce(oobURLs,''), coalesce(quotedBody,'') FROM outbox",
	} {
		rows, err := db.Query(query)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var table string
			var id int64
			var cols [3]string
			if err := rows.Scan(&table, &id, &cols[0], &cols[1], &cols[2]); err != nil {
				t.Fatal(err)
			}
			for _, v := range cols {
				if strings.Contains(v, sealedFileKey) || strings.Contains(v, "cat.jpg") {
					t.Errorf("%s %d stores %q in the clear", table, id, v)
				}
			}
		}
		rows.Close()
	}
}

func TestAReceivedFileAndItsQuoteAreStoredSealed(t *testing.T) {
	withAutoDownload(t, false)
	db, q := openTestDB(t)
	s := keyedSession(t, q)

	handleIncomingMessage(context.Background(), nil, 0, s, xmpp.MessageEvent{
		ID: "m1", From: "bob@example.com/phone", To: "me@example.com", Body: sealedFileURL, SentAt: time.Now(),
	})
	handleIncomingMessage(context.Background(), nil, 0, s, xmpp.MessageEvent{
		ID: "m2", From: "bob@example.com/phone", To: "me@example.com", Body: "nice", ReplyToID: "m1", SentAt: time.Now(),
	})

	assertNothingInTheClear(t, db)
	msgs := loadHistory(context.Background(), s, "bob@example.com", "bob@example.com")
	if len(msgs) != 2 {
		t.Fatalf("history has %d messages, want 2", len(msgs))
	}
	if !slices.Equal(msgs[0].Attachments, []string{sealedFileURL}) {
		t.Errorf("attachments read back = %q", msgs[0].Attachments)
	}
	if msgs[1].QuotedPreview != quoteOfFile {
		t.Errorf("quote read back = %q, want %q", msgs[1].QuotedPreview, quoteOfFile)
	}
}

// quoteOfFile is the quote a reply to sealedFileURL's message is stored with.
var quoteOfFile = ui.MessagePreviewContent(ui.Message{Content: sealedFileURL, Author: "bob@example.com"})

func TestAQueuedSendsFileAndQuoteAreStoredSealed(t *testing.T) {
	db, q := openTestDB(t)
	s := keyedSession(t, q)
	a := &adapter{sessions: []*accountSession{s}}

	opts := ui.SendOptions{LocalID: "l1", OOBURLs: []string{sealedFileURL}, ReplyToID: "m1", QuotedAuthor: "bob", QuotedBody: sealedFileURL}
	if _, err := a.send(context.Background(), 0, "bob@example.com", sealedFileURL, opts); err == nil {
		t.Fatal("send while offline went through")
	}

	assertNothingInTheClear(t, db)
	queued, err := s.loadOutbox(context.Background())
	if err != nil || len(queued) != 1 {
		t.Fatalf("loadOutbox: %d queued, %v", len(queued), err)
	}
	if got := queued[0]; got.body != sealedFileURL || got.opts.QuotedBody != sealedFileURL || !slices.Equal(got.opts.OOBURLs, []string{sealedFileURL}) {
		t.Errorf("queued send read back = %q, quote %q, files %q", got.body, got.opts.QuotedBody, got.opts.OOBURLs)
	}
}

// A database refusing writes (a full disk, a read-only file) still yields the
// key: what is in the clear stays so until a later start can seal it.
func TestLoadingTheKeySurvivesSealingThatCannotWrite(t *testing.T) {
	db, q := openTestDB(t)
	ctx := context.Background()
	if _, err := q.InsertMessage(ctx, storage.InsertMessageParams{
		AccountJid: "me@example.com", IDAttr: nullString("m1"), Body: nullString("stored before the password"),
		StanzaType: "chat", RosterJid: nullString("bob@example.com"),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TRIGGER refuse_writes BEFORE UPDATE ON messages
		BEGIN SELECT RAISE(ABORT, 'database or disk is full'); END`); err != nil {
		t.Fatal(err)
	}

	key, err := loadLocalKey(config.StorageConfig{Password: "hunter2"}, false, q)
	if err != nil {
		t.Fatalf("loadLocalKey = %v, want the key though sealing could not write", err)
	}
	if key == nil {
		t.Fatal("loadLocalKey returned no key")
	}
	var encrypted bool
	if err := db.QueryRow("SELECT encrypted FROM messages").Scan(&encrypted); err != nil {
		t.Fatal(err)
	}
	if encrypted {
		t.Error("the refused write went through: the trigger guards nothing")
	}
}

func TestLoadingTheKeySealsWhatAnEarlierVersionLeftInTheClear(t *testing.T) {
	db, q := openTestDB(t)
	ctx := context.Background()
	key := keyedSession(t, q).localKey

	// Stored before there was a password.
	if _, err := q.InsertMessage(ctx, storage.InsertMessageParams{
		AccountJid: "me@example.com", IDAttr: nullString("m1"), Body: nullString(sealedFileURL), OobUrls: nullString(sealedFileURL),
		StanzaType: "chat", RosterJid: nullString("bob@example.com"), Delay: 1,
	}); err != nil {
		t.Fatal(err)
	}
	// Stored with its body alone sealed.
	sealed, err := localstore.Seal(key, "nice")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := q.InsertMessage(ctx, storage.InsertMessageParams{
		AccountJid: "me@example.com", IDAttr: nullString("m2"), Body: nullString(sealed), Encrypted: true,
		ReplyToIDAttr: nullString("m1"), ReplyQuotePreview: nullString(sealedFileURL), OobUrls: nullString(sealedFileURL),
		StanzaType: "chat", RosterJid: nullString("bob@example.com"), Delay: 2,
	}); err != nil {
		t.Fatal(err)
	}
	queuedBody, err := localstore.Seal(key, "queued")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := q.InsertOutboxEntry(ctx, storage.InsertOutboxEntryParams{
		AccountJid: "me@example.com", LocalID: "l1", ToAttr: "bob@example.com", Body: queuedBody, Encrypted: true,
		QuotedBody: nullString(sealedFileURL), OobUrls: nullString(sealedFileURL),
	}); err != nil {
		t.Fatal(err)
	}

	s := keyedSession(t, q)
	assertNothingInTheClear(t, db)
	before := dumpTexts(t, db)
	keyedSession(t, q)
	if after := dumpTexts(t, db); !slices.Equal(before, after) {
		t.Errorf("loading the key again resealed what was sealed:\n%q\n%q", before, after)
	}

	msgs := loadHistory(ctx, s, "bob@example.com", "bob@example.com")
	if len(msgs) != 2 {
		t.Fatalf("history has %d messages, want 2", len(msgs))
	}
	if msgs[0].Content != sealedFileURL || !slices.Equal(msgs[1].Attachments, []string{sealedFileURL}) || msgs[1].QuotedPreview != sealedFileURL {
		t.Errorf("read back: %q; %q, quote %q", msgs[0].Content, msgs[1].Attachments, msgs[1].QuotedPreview)
	}
	queued, err := s.loadOutbox(ctx)
	if err != nil || len(queued) != 1 || queued[0].opts.QuotedBody != sealedFileURL || !slices.Equal(queued[0].opts.OOBURLs, []string{sealedFileURL}) {
		t.Fatalf("queued send read back: %+v, %v", queued, err)
	}
}

func dumpTexts(t *testing.T, db *sql.DB) []string {
	t.Helper()
	rows, err := db.Query("SELECT coalesce(body,'') || '|' || coalesce(oobURLs,'') || '|' || coalesce(replyQuotePreview,'') FROM messages UNION ALL SELECT body || '|' || coalesce(oobURLs,'') || '|' || coalesce(quotedBody,'') FROM outbox")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			t.Fatal(err)
		}
		out = append(out, v)
	}
	return out
}

func TestChangingThePasswordResealsFilesAndQuotes(t *testing.T) {
	for _, tc := range []struct {
		name   string
		newKey []byte
	}{
		{"new password", newTestKey(99)},
		{"no password", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			withAutoDownload(t, false)
			db, q := openTestDB(t)
			s := keyedSession(t, q)
			handleIncomingMessage(context.Background(), nil, 0, s, xmpp.MessageEvent{
				ID: "m1", From: "bob@example.com/phone", To: "me@example.com", Body: sealedFileURL, SentAt: time.Now(),
			})
			handleIncomingMessage(context.Background(), nil, 0, s, xmpp.MessageEvent{
				ID: "m2", From: "bob@example.com/phone", To: "me@example.com", Body: "nice", ReplyToID: "m1", SentAt: time.Now(),
			})
			a := &adapter{sessions: []*accountSession{s}}
			if _, err := a.send(context.Background(), 0, "bob@example.com", "later", ui.SendOptions{LocalID: "l1", OOBURLs: []string{sealedFileURL}, QuotedBody: sealedFileURL}); err == nil {
				t.Fatal("send while offline went through")
			}

			if err := rotateStorageKey(context.Background(), db, q, s.localKey, tc.newKey, []byte("0123456789abcdef"), noSave); err != nil {
				t.Fatalf("rotateStorageKey: %v", err)
			}

			if tc.newKey != nil {
				assertNothingInTheClear(t, db)
			}
			s.localKey = tc.newKey
			msgs := loadHistory(context.Background(), s, "bob@example.com", "bob@example.com")
			if len(msgs) != 2 || !slices.Equal(msgs[0].Attachments, []string{sealedFileURL}) || msgs[1].QuotedPreview != quoteOfFile {
				t.Fatalf("history after the change: %+v", msgs)
			}
			queued, err := s.loadOutbox(context.Background())
			if err != nil || len(queued) != 1 || queued[0].opts.QuotedBody != sealedFileURL || !slices.Equal(queued[0].opts.OOBURLs, []string{sealedFileURL}) {
				t.Fatalf("queued send after the change: %+v, %v", queued, err)
			}
		})
	}
}

func TestChatFilesAndExportOpenSealedFiles(t *testing.T) {
	withAutoDownload(t, false)
	_, q := openTestDB(t)
	s := keyedSession(t, q)
	handleIncomingMessage(context.Background(), nil, 0, s, xmpp.MessageEvent{
		ID: "m1", From: "bob@example.com/phone", To: "me@example.com", Body: sealedFileURL, SentAt: time.Now(),
	})

	a := &adapter{sessions: []*accountSession{s}}
	files, err := a.ChatFiles(0, "bob@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if len(files.Messages) != 1 || !slices.Equal(files.Messages[0].Attachments, []string{sealedFileURL}) {
		t.Errorf("chat files = %+v", files.Messages)
	}

	out, skipped, err := buildExport(context.Background(), q, s.localKey, nil, nil)
	if err != nil || skipped != 0 {
		t.Fatalf("buildExport: skipped %d, %v", skipped, err)
	}
	if len(out.Messages) != 1 || !slices.Equal(out.Messages[0].OOBURLs, []string{sealedFileURL}) {
		t.Errorf("exported = %+v", out.Messages)
	}
}
