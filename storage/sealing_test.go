package storage

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func openTestDB(t *testing.T) (*sql.DB, *Queries) {
	t.Helper()
	db, q, err := Open(filepath.Join(t.TempDir(), "kage.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return db, q
}

func str(s string) sql.NullString { return sql.NullString{String: s, Valid: true} }

func insertTestMessage(t *testing.T, q *Queries, id string, body, urls, quote sql.NullString, keyGen int64) int64 {
	t.Helper()
	rowID, err := q.InsertMessage(context.Background(), InsertMessageParams{
		AccountJid:        "me@example.com",
		IDAttr:            str(id),
		RosterJid:         str("peer@example.com"),
		StanzaType:        "chat",
		Body:              body,
		OobUrls:           urls,
		ReplyQuotePreview: quote,
		KeyGen:            keyGen,
	})
	if err != nil {
		t.Fatalf("InsertMessage: %v", err)
	}
	return rowID
}

type storedRow struct {
	body, urls, quote sql.NullString
	keyGen            int64
}

func readTestMessage(t *testing.T, db *sql.DB, rowID int64) storedRow {
	t.Helper()
	var r storedRow
	err := db.QueryRow("SELECT body, oobURLs, replyQuotePreview, keyGen FROM messages WHERE id = ?", rowID).
		Scan(&r.body, &r.urls, &r.quote, &r.keyGen)
	if err != nil {
		t.Fatalf("reading message %d: %v", rowID, err)
	}
	return r
}

func TestInTxCommitsAndRollsBack(t *testing.T) {
	db, q := openTestDB(t)
	ctx := context.Background()

	if err := q.InTx(ctx, func(tx *Queries) error {
		return tx.MarkDataMigrationApplied(ctx, "kept")
	}); err != nil {
		t.Fatalf("InTx: %v", err)
	}
	boom := errors.New("boom")
	if err := q.InTx(ctx, func(tx *Queries) error {
		if err := tx.MarkDataMigrationApplied(ctx, "dropped"); err != nil {
			return err
		}
		return boom
	}); !errors.Is(err, boom) {
		t.Fatalf("InTx = %v, want fn's error", err)
	}

	var names []string
	rows, err := db.Query("SELECT name FROM dataMigrations ORDER BY name")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			t.Fatal(err)
		}
		names = append(names, n)
	}
	if strings.Join(names, ",") != "kept" {
		t.Fatalf("dataMigrations = %v, want [kept]", names)
	}
}

func TestDataMigrationMarker(t *testing.T) {
	_, q := openTestDB(t)
	ctx := context.Background()

	if done, err := q.DataMigrationApplied(ctx, "m"); err != nil || done {
		t.Fatalf("DataMigrationApplied before marking = %v, %v; want false", done, err)
	}
	for range 2 { // marking twice is no error
		if err := q.MarkDataMigrationApplied(ctx, "m"); err != nil {
			t.Fatalf("MarkDataMigrationApplied: %v", err)
		}
	}
	if done, err := q.DataMigrationApplied(ctx, "m"); err != nil || !done {
		t.Fatalf("DataMigrationApplied after marking = %v, %v; want true", done, err)
	}
	if done, _ := q.DataMigrationApplied(ctx, "other"); done {
		t.Fatal("another migration counts as applied")
	}
}

func TestListPlaintextMessageTextsAfterPages(t *testing.T) {
	_, q := openTestDB(t)
	ctx := context.Background()

	var plain []int64
	for i, gen := range []int64{0, 1, 0, 0, 2, 0} {
		id := insertTestMessage(t, q, string(rune('a'+i)), str("text"), sql.NullString{}, sql.NullString{}, gen)
		if gen == 0 {
			plain = append(plain, id)
		}
	}
	// A row without a body (a call log, a file transfer) has nothing to seal.
	insertTestMessage(t, q, "nobody", sql.NullString{}, sql.NullString{}, sql.NullString{}, 0)

	var got []int64
	after := int64(0)
	for {
		rows, err := q.ListPlaintextMessageTextsAfter(ctx, ListPlaintextMessageTextsAfterParams{AfterID: after, BatchSize: 3})
		if err != nil {
			t.Fatalf("ListPlaintextMessageTextsAfter: %v", err)
		}
		if len(rows) == 0 {
			break
		}
		if len(rows) > 3 {
			t.Fatalf("batch of %d, want at most 3", len(rows))
		}
		for _, r := range rows {
			got = append(got, r.ID)
		}
		after = rows[len(rows)-1].ID
	}
	if len(got) != len(plain) {
		t.Fatalf("listed %v, want %v", got, plain)
	}
	for i := range got {
		if got[i] != plain[i] {
			t.Fatalf("listed %v, want %v", got, plain)
		}
	}
}

// Finding the plaintext rows at every start must not read the whole table.
func TestListPlaintextMessageTextsAfterUsesIndex(t *testing.T) {
	db, _ := openTestDB(t)
	rows, err := db.Query(`EXPLAIN QUERY PLAN SELECT id, body, oobURLs, replyQuotePreview FROM messages
		WHERE keyGen = 0 AND body IS NOT NULL AND id > 0 ORDER BY id LIMIT 500`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var plan []string
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, detail)
	}
	if !strings.Contains(strings.Join(plan, "\n"), "messagesPlaintext") {
		t.Fatalf("query plan doesn't use messagesPlaintext:\n%s", strings.Join(plan, "\n"))
	}
}

func TestSealMessageTextIfUnchanged(t *testing.T) {
	db, q := openTestDB(t)
	ctx := context.Background()
	seal := func(rowID int64, old storedRow) int64 {
		t.Helper()
		n, err := q.SealMessageTextIfUnchanged(ctx, SealMessageTextIfUnchangedParams{
			ID: rowID, KeyGen: 1,
			Body: str("sealed-body"), OobUrls: str("sealed-urls"), ReplyQuotePreview: str("sealed-quote"),
			OldBody: old.body, OldOobUrls: old.urls, OldReplyQuotePreview: old.quote,
		})
		if err != nil {
			t.Fatalf("SealMessageTextIfUnchanged: %v", err)
		}
		return n
	}

	t.Run("unchanged, NULL extras included", func(t *testing.T) {
		rowID := insertTestMessage(t, q, "1", str("hi"), sql.NullString{}, sql.NullString{}, 0)
		if n := seal(rowID, storedRow{body: str("hi")}); n != 1 {
			t.Fatalf("updated %d rows, want 1", n)
		}
		got := readTestMessage(t, db, rowID)
		if got.keyGen != 1 || got.body.String != "sealed-body" || got.urls.String != "sealed-urls" || got.quote.String != "sealed-quote" {
			t.Fatalf("row = %+v", got)
		}
	})
	t.Run("edited since it was read", func(t *testing.T) {
		rowID := insertTestMessage(t, q, "2", str("edited"), str("u"), str("q"), 0)
		if n := seal(rowID, storedRow{body: str("original"), urls: str("u"), quote: str("q")}); n != 0 {
			t.Fatalf("updated %d rows, want 0", n)
		}
		if got := readTestMessage(t, db, rowID); got.keyGen != 0 || got.body.String != "edited" {
			t.Fatalf("row changed: %+v", got)
		}
	})
	t.Run("sealed since it was read", func(t *testing.T) {
		rowID := insertTestMessage(t, q, "3", str("hi"), sql.NullString{}, sql.NullString{}, 1)
		if n := seal(rowID, storedRow{body: str("hi")}); n != 0 {
			t.Fatalf("updated %d rows, want 0", n)
		}
		if got := readTestMessage(t, db, rowID); got.body.String != "hi" {
			t.Fatalf("row changed: %+v", got)
		}
	})
}

func TestSetMessageExtrasIfUnchanged(t *testing.T) {
	db, q := openTestDB(t)
	ctx := context.Background()
	set := func(rowID int64, oldURLs, oldQuote sql.NullString) int64 {
		t.Helper()
		n, err := q.SetMessageExtrasIfUnchanged(ctx, SetMessageExtrasIfUnchangedParams{
			ID: rowID, KeyGen: 1, OobUrls: str("sealed-urls"), ReplyQuotePreview: str("sealed-quote"),
			OldOobUrls: oldURLs, OldReplyQuotePreview: oldQuote,
		})
		if err != nil {
			t.Fatalf("SetMessageExtrasIfUnchanged: %v", err)
		}
		return n
	}

	rowID := insertTestMessage(t, q, "1", str("sealed"), str("https://x/f"), sql.NullString{}, 1)
	if n := set(rowID, str("https://x/other"), sql.NullString{}); n != 0 {
		t.Fatalf("changed URLs: updated %d rows, want 0", n)
	}
	if n := set(rowID, str("https://x/f"), sql.NullString{}); n != 1 {
		t.Fatalf("unchanged: updated %d rows, want 1", n)
	}
	if got := readTestMessage(t, db, rowID); got.body.String != "sealed" || got.urls.String != "sealed-urls" || got.quote.String != "sealed-quote" {
		t.Fatalf("row = %+v", got)
	}

	plain := insertTestMessage(t, q, "2", str("hi"), str("https://x/f"), sql.NullString{}, 0)
	if n := set(plain, str("https://x/f"), sql.NullString{}); n != 0 {
		t.Fatalf("row in the clear: updated %d rows, want 0", n)
	}
	rotated := insertTestMessage(t, q, "3", str("sealed"), str("https://x/f"), sql.NullString{}, 2)
	if n := set(rotated, str("https://x/f"), sql.NullString{}); n != 0 {
		t.Fatalf("row under another key generation: updated %d rows, want 0", n)
	}
}

func TestSetOutboxExtrasIfUnchanged(t *testing.T) {
	_, q := openTestDB(t)
	ctx := context.Background()
	entry, err := q.InsertOutboxEntry(ctx, InsertOutboxEntryParams{
		AccountJid: "me@example.com", LocalID: "l1", ToAttr: "peer@example.com",
		Body: "sealed", KeyGen: 1, OobUrls: str("https://x/f"), QuotedBody: str("quote"),
	})
	if err != nil {
		t.Fatalf("InsertOutboxEntry: %v", err)
	}
	set := func(oldURLs, oldQuote sql.NullString) int64 {
		t.Helper()
		n, err := q.SetOutboxExtrasIfUnchanged(ctx, SetOutboxExtrasIfUnchangedParams{
			ID: entry.ID, KeyGen: 1, OobUrls: str("sealed-urls"), QuotedBody: str("sealed-quote"),
			OldOobUrls: oldURLs, OldQuotedBody: oldQuote,
		})
		if err != nil {
			t.Fatalf("SetOutboxExtrasIfUnchanged: %v", err)
		}
		return n
	}
	if n := set(str("https://x/f"), str("other")); n != 0 {
		t.Fatalf("changed quote: updated %d rows, want 0", n)
	}
	if n := set(str("https://x/f"), str("quote")); n != 1 {
		t.Fatalf("unchanged: updated %d rows, want 1", n)
	}
	rows, err := q.ListEncryptedOutboxTexts(ctx)
	if err != nil || len(rows) != 1 {
		t.Fatalf("ListEncryptedOutboxTexts = %v, %v", rows, err)
	}
	if r := rows[0]; r.Body != "sealed" || r.Ooburls.String != "sealed-urls" || r.Quotedbody.String != "sealed-quote" {
		t.Fatalf("row = %+v", r)
	}
}

// A database from before dataMigrations and messagesPlaintext gets both on
// its next Open, its messages untouched.
func TestOpenAddsSealingSchemaToExistingDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "kage.db")
	db, q, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	rowID := insertTestMessage(t, q, "1", str("hi"), str("https://x/f"), str("quote"), 0)
	if _, err := db.Exec("DROP TABLE dataMigrations; DROP INDEX messagesPlaintext"); err != nil {
		t.Fatalf("making the database look older: %v", err)
	}
	db.Close()

	db, _, err = Open(path)
	if err != nil {
		t.Fatalf("Open on the older database: %v", err)
	}
	defer db.Close()
	for _, name := range []string{"dataMigrations", "messagesPlaintext"} {
		var n int
		if err := db.QueryRow("SELECT count(*) FROM sqlite_master WHERE name = ?", name).Scan(&n); err != nil || n != 1 {
			t.Fatalf("%s after reopening: count %d, err %v", name, n, err)
		}
	}
	got := readTestMessage(t, db, rowID)
	if got.keyGen != 0 || got.body.String != "hi" || got.urls.String != "https://x/f" || got.quote.String != "quote" {
		t.Fatalf("message changed: %+v", got)
	}
}

// A correction is written under the key generation the row is under, and
// not at all to a row under another one.
func TestUpdateMessageBodyByIDKeepsTheKeyGen(t *testing.T) {
	db, q := openTestDB(t)
	ctx := context.Background()
	rowID := insertTestMessage(t, q, "1", str("old"), str("urls"), sql.NullString{}, 2)
	correct := func(gen int64) int64 {
		t.Helper()
		n, err := q.UpdateMessageBodyByID(ctx, UpdateMessageBodyByIDParams{
			AccountJid: "me@example.com", IDAttr: str("1"), RosterJid: str("peer@example.com"),
			Body: str("new"), Edited: true, KeyGen: gen,
		})
		if err != nil {
			t.Fatalf("UpdateMessageBodyByID: %v", err)
		}
		return n
	}
	gen, err := q.MessageKeyGenByID(ctx, MessageKeyGenByIDParams{AccountJid: "me@example.com", IDAttr: str("1"), RosterJid: str("peer@example.com")})
	if err != nil || gen != 2 {
		t.Fatalf("MessageKeyGenByID = %d, %v; want 2", gen, err)
	}
	if n := correct(1); n != 0 {
		t.Fatalf("under another generation: updated %d rows, want 0", n)
	}
	if n := correct(2); n != 1 {
		t.Fatalf("under its own generation: updated %d rows, want 1", n)
	}
	if got := readTestMessage(t, db, rowID); got.keyGen != 2 || got.body.String != "new" || got.urls.String != "urls" {
		t.Fatalf("row = %+v", got)
	}
}
