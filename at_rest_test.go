package main

import (
	"context"
	"database/sql"
	"fmt"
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
	return openTestDBAt(t, filepath.Join(t.TempDir(), "kage.db"))
}

// openTestDBAt opens the database at path, closed when the test ends.
func openTestDBAt(t *testing.T, path string) (*sql.DB, *storage.Queries) {
	t.Helper()
	db, q, err := storage.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db, q
}

func keyedSession(t *testing.T, q *storage.Queries) *accountSession {
	t.Helper()
	keys, err := loadLocalKey(config.StorageConfig{Password: "hunter2"}, false, q)
	if err != nil {
		t.Fatal(err)
	}
	return &accountSession{account: config.Account{JID: "me@example.com"}, db: q, gpg: gpg.Encrypter{}, keys: keys}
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

// quoteOfFile is the quote a reply to sealedFileURL's message is stored
// with: the file's name.
var quoteOfFile = ui.MessagePreviewContent(ui.Message{Content: sealedFileURL, Attachments: []string{sealedFileURL}, Author: "bob@example.com"})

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

	keys, err := loadLocalKey(config.StorageConfig{Password: "hunter2"}, false, q)
	if err != nil {
		t.Fatalf("loadLocalKey = %v, want the key though sealing could not write", err)
	}
	if keys.targetGen() == 0 {
		t.Fatal("loadLocalKey returned no key")
	}
	var gen int64
	if err := db.QueryRow("SELECT keyGen FROM messages").Scan(&gen); err != nil {
		t.Fatal(err)
	}
	if gen != 0 {
		t.Error("the refused write went through: the trigger guards nothing")
	}
}

func TestLoadingTheKeySealsWhatAnEarlierVersionLeftInTheClear(t *testing.T) {
	db, q := openTestDB(t)
	ctx := context.Background()
	key := keyedSession(t, q).keys.key(1)
	// An earlier version recorded no migrations.
	if _, err := db.Exec("DELETE FROM dataMigrations"); err != nil {
		t.Fatal(err)
	}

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
		AccountJid: "me@example.com", IDAttr: nullString("m2"), Body: nullString(sealed), KeyGen: 1,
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
		AccountJid: "me@example.com", LocalID: "l1", ToAttr: "bob@example.com", Body: queuedBody, KeyGen: 1,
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

func TestChangingThePasswordKeepsFilesAndQuotes(t *testing.T) {
	for _, tc := range []struct {
		name        string
		newPassword string
	}{
		{"new password", "new-password"},
		{"no password", ""},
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

			change := setStoragePassword
			if tc.newPassword == "" {
				change = func(ctx context.Context, q *storage.Queries, keys *storeKeys, _ string, save func(string) error) error {
					return turnOffStorageEncryption(ctx, q, keys, save)
				}
			}
			if err := change(context.Background(), q, s.keys, tc.newPassword, noSave); err != nil {
				t.Fatalf("changing the password: %v", err)
			}

			if tc.newPassword != "" {
				assertNothingInTheClear(t, db)
			}
			keys, err := loadLocalKey(config.StorageConfig{Password: tc.newPassword}, false, q)
			if err != nil {
				t.Fatalf("loading the keys with the new password: %v", err)
			}
			s.keys = keys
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

	out, skipped, err := buildExport(context.Background(), q, s.keys, nil, nil)
	if err != nil || skipped != 0 {
		t.Fatalf("buildExport: skipped %d, %v", skipped, err)
	}
	if len(out.Messages) != 1 || !slices.Equal(out.Messages[0].OOBURLs, []string{sealedFileURL}) {
		t.Errorf("exported = %+v", out.Messages)
	}
}

// insertClearExtras stores a message as releases before attachment URLs and
// quotes were sealed did: its body sealed under key, its URL and quote not.
func insertClearExtras(t *testing.T, q *storage.Queries, key []byte, id string) {
	t.Helper()
	body, err := localstore.Seal(key, "nice")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := q.InsertMessage(context.Background(), storage.InsertMessageParams{
		AccountJid: "me@example.com", IDAttr: nullString(id), Body: nullString(body), KeyGen: 1,
		ReplyQuotePreview: nullString(sealedFileURL), OobUrls: nullString(sealedFileURL),
		StanzaType: "chat", RosterJid: nullString("bob@example.com"),
	}); err != nil {
		t.Fatal(err)
	}
}

func migrationApplied(t *testing.T, q *storage.Queries) bool {
	t.Helper()
	done, err := q.DataMigrationApplied(context.Background(), sealExtrasMigration)
	if err != nil {
		t.Fatal(err)
	}
	return done
}

// Once recorded, the attachment URLs and quotes of encrypted messages aren't
// read again at the next start: the migration is not a startup scan.
func TestSealingTheExtrasRunsOnce(t *testing.T) {
	db, q := openTestDB(t)
	key := keyedSession(t, q).keys.key(1)
	if !migrationApplied(t, q) {
		t.Fatal("the migration isn't recorded after loading the key")
	}

	// Not something kage writes any more; here only to show nothing looks.
	insertClearExtras(t, q, key, "m1")
	keyedSession(t, q)
	var urls string
	if err := db.QueryRow("SELECT oobURLs FROM messages").Scan(&urls); err != nil {
		t.Fatal(err)
	}
	if urls != sealedFileURL {
		t.Fatalf("a recorded migration ran again: oobURLs = %q", urls)
	}
}

// A migration that couldn't write isn't recorded, so the next start runs it.
func TestSealingTheExtrasIsRecordedOnlyOnceDone(t *testing.T) {
	db, q := openTestDB(t)
	key := keyedSession(t, q).keys.key(1)
	if _, err := db.Exec("DELETE FROM dataMigrations"); err != nil {
		t.Fatal(err)
	}
	insertClearExtras(t, q, key, "m1")
	if _, err := db.Exec(`CREATE TRIGGER refuse_writes BEFORE UPDATE ON messages
		BEGIN SELECT RAISE(ABORT, 'database or disk is full'); END`); err != nil {
		t.Fatal(err)
	}

	keyedSession(t, q)
	if migrationApplied(t, q) {
		t.Fatal("a migration that couldn't write was recorded")
	}

	if _, err := db.Exec("DROP TRIGGER refuse_writes"); err != nil {
		t.Fatal(err)
	}
	keyedSession(t, q)
	if !migrationApplied(t, q) {
		t.Fatal("the migration isn't recorded after it could write")
	}
	assertNothingInTheClear(t, db)
}

// Without a key nothing can be sealed, so nothing is recorded either.
func TestSealingTheExtrasWaitsForAKey(t *testing.T) {
	_, q := openTestDB(t)
	if _, err := loadLocalKey(config.StorageConfig{}, false, q); err != nil {
		t.Fatal(err)
	}
	if migrationApplied(t, q) {
		t.Fatal("the migration was recorded without a key")
	}
}

// More messages in the clear than one batch holds are all sealed, each still
// reading back as it was stored.
func TestLoadingTheKeySealsEveryBatch(t *testing.T) {
	db, q := openTestDB(t)
	ctx := context.Background()
	total := 2*sealBatchSize + 1
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	for i := range total {
		if _, err := q.WithTx(tx).InsertMessage(ctx, storage.InsertMessageParams{
			AccountJid: "me@example.com", IDAttr: nullString(fmt.Sprint("m", i)), Body: nullString(fmt.Sprint("message ", i)),
			StanzaType: "chat", RosterJid: nullString("bob@example.com"),
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	key := keyedSession(t, q).keys.key(1)

	rows, err := db.Query("SELECT idAttr, body, keyGen FROM messages")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var id, body string
		var gen int64
		if err := rows.Scan(&id, &body, &gen); err != nil {
			t.Fatal(err)
		}
		if gen != 1 {
			t.Fatalf("%s under key generation %d, want 1", id, gen)
		}
		pt, err := localstore.Open(key, body)
		if err != nil || pt != "message "+strings.TrimPrefix(id, "m") {
			t.Fatalf("%s reads back as %q, %v", id, pt, err)
		}
		n++
	}
	if n != total {
		t.Fatalf("%d messages, want %d", n, total)
	}
}
