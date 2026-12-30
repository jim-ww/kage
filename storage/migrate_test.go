package storage

import (
	"context"
	"database/sql"
	_ "embed" // for go:embed testdata below
	"errors"
	"path/filepath"
	"testing"
)

// TestAddColumnsOnExistingDatabase covers the upgrade path for a database
// created before a column existed. schema.sql's CREATE TABLE IF NOT EXISTS is
// a no-op once the table is there, so without the explicit ALTER in Open
// every already-installed client keeps the old table shape and every query
// naming the new column fails at runtime.
func TestAddColumnsOnExistingDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")

	// Stand up mamSyncCursor exactly as it looked before lastSentAt, with a
	// row in it, the way a client that has been syncing for a while would.
	legacy, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("opening legacy db: %v", err)
	}
	_, err = legacy.ExecContext(context.Background(), `
		CREATE TABLE mamSyncCursor (
			accountJID TEXT NOT NULL,
			rosterJID  TEXT NOT NULL,
			archiveID  TEXT NOT NULL,
			PRIMARY KEY (accountJID, rosterJID)
		) WITHOUT ROWID;
		INSERT INTO mamSyncCursor (accountJID, rosterJID, archiveID)
		VALUES ('me@example.com', 'peer@example.com', '1780827424946394');`)
	if err != nil {
		t.Fatalf("creating legacy schema: %v", err)
	}
	if err := legacy.Close(); err != nil {
		t.Fatalf("closing legacy db: %v", err)
	}

	db, q, err := Open(path)
	if err != nil {
		t.Fatalf("Open on legacy db: %v", err)
	}
	defer db.Close()

	ctx := context.Background()
	cursors, err := q.ListMamSyncCursors(ctx, "me@example.com")
	if err != nil {
		t.Fatalf("ListMamSyncCursors: %v", err)
	}
	if len(cursors) != 1 {
		t.Fatalf("got %d cursors, want 1", len(cursors))
	}
	if cursors[0].Archiveid != "1780827424946394" {
		t.Errorf("archiveID = %q, want the pre-existing row preserved", cursors[0].Archiveid)
	}
	// A cursor persisted before the column existed reads back as "timestamp
	// unknown", which is what sends recoverMAMCursor down its re-walk path
	// rather than letting it think it has a real anchor.
	if cursors[0].Lastsentat != 0 {
		t.Errorf("lastSentAt = %d, want 0 for a pre-existing row", cursors[0].Lastsentat)
	}

	// Reopening must stay a no-op rather than erroring on the duplicate ALTER.
	db.Close()
	db2, _, err := Open(path)
	if err != nil {
		t.Fatalf("reopening an already-migrated db: %v", err)
	}
	db2.Close()
}

// TestMamSyncCursorRoundTrip checks the cursor carries its timestamp, which
// is the whole point of lastSentAt: syncArchiveForContact parks the cursor on
// archive items that never get a messages row, so the timestamp cannot be
// recovered by looking the archive id up in that table later.
func TestMamSyncCursorRoundTrip(t *testing.T) {
	db, q, err := Open(filepath.Join(t.TempDir(), "kage.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer db.Close()

	ctx := context.Background()
	upsert := func(archiveID string, sentAt int64) {
		t.Helper()
		if err := q.UpsertMamSyncCursor(ctx, UpsertMamSyncCursorParams{
			AccountJid: "me@example.com",
			RosterJid:  "peer@example.com",
			ArchiveID:  archiveID,
			LastSentAt: sentAt,
		}); err != nil {
			t.Fatalf("UpsertMamSyncCursor(%s): %v", archiveID, err)
		}
	}
	read := func() ListMamSyncCursorsRow {
		t.Helper()
		rows, err := q.ListMamSyncCursors(ctx, "me@example.com")
		if err != nil {
			t.Fatalf("ListMamSyncCursors: %v", err)
		}
		if len(rows) != 1 {
			t.Fatalf("got %d cursors, want 1", len(rows))
		}
		return rows[0]
	}

	upsert("archive-1", 1754651899)
	if got := read(); got.Archiveid != "archive-1" || got.Lastsentat != 1754651899 {
		t.Fatalf("after insert: archiveID=%q lastSentAt=%d", got.Archiveid, got.Lastsentat)
	}

	// The upsert has to move both fields together - a stale timestamp left
	// behind next to a fresh archive id would anchor recovery at the wrong
	// point in the archive.
	upsert("archive-2", 1754738299)
	if got := read(); got.Archiveid != "archive-2" || got.Lastsentat != 1754738299 {
		t.Fatalf("after update: archiveID=%q lastSentAt=%d", got.Archiveid, got.Lastsentat)
	}
}

func TestRosterAskKept(t *testing.T) {
	_, q, err := Open(filepath.Join(t.TempDir(), "kage.db"))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := q.UpsertRoster(ctx, UpsertRosterParams{AccountJid: "me@x", Jid: "bob@x", Subs: "none", Ask: true}); err != nil {
		t.Fatal(err)
	}
	rows, err := q.ListRoster(ctx, "me@x")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || !rows[0].Ask {
		t.Errorf("roster %+v, want bob with ask", rows)
	}
}

//go:embed testdata/schema-before-keygen.sql
var schemaBeforeKeyGen string

// A database from the release whose messages, outbox and chatDraft had a
// boolean encrypted column: it becomes keyGen in place, an encrypted row
// under generation 1, one in the clear under 0, and nothing else changes.
func TestEncryptedColumnBecomesKeyGen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "kage.db")
	legacy, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := legacy.Exec(schemaBeforeKeyGen); err != nil {
		t.Fatalf("creating the older schema: %v", err)
	}
	if _, err := legacy.Exec(`
		INSERT INTO messages (id, accountJID, sent, idAttr, rosterJID, body, encrypted, oobURLs)
		VALUES (1, 'me@example.com', 0, 'm1', 'bob@example.com', 'sealed', TRUE, 'sealed-urls'),
		       (2, 'me@example.com', 0, 'm2', 'bob@example.com', 'clear', FALSE, NULL);
		INSERT INTO outbox (id, accountJID, localID, toAttr, body, encrypted)
		VALUES (1, 'me@example.com', 'l1', 'bob@example.com', 'sealed', TRUE);
		INSERT INTO chatDraft (accountJID, rosterJID, body, encrypted)
		VALUES ('me@example.com', 'bob@example.com', 'sealed', TRUE),
		       ('me@example.com', 'carol@example.com', 'clear', FALSE);`); err != nil {
		t.Fatalf("filling the older schema: %v", err)
	}
	legacy.Close()

	for open := range 2 { // a second Open finds it renamed already
		db, q, err := Open(path)
		if err != nil {
			t.Fatalf("Open %d: %v", open, err)
		}
		ctx := context.Background()

		for _, table := range []string{"messages", "outbox", "chatDraft"} {
			var old int
			if err := db.QueryRow("SELECT count(*) FROM pragma_table_info(?) WHERE name = 'encrypted'", table).Scan(&old); err != nil || old != 0 {
				t.Fatalf("%s still has encrypted (count %d, err %v)", table, old, err)
			}
		}

		msgs, err := q.ListMessageTextsUnderGenAfter(ctx, ListMessageTextsUnderGenAfterParams{KeyGen: 1, BatchSize: 10})
		if err != nil {
			t.Fatalf("ListMessageTextsUnderGenAfter: %v", err)
		}
		if len(msgs) != 1 || msgs[0].ID != 1 || msgs[0].Body.String != "sealed" || msgs[0].Ooburls.String != "sealed-urls" {
			t.Fatalf("encrypted messages = %+v", msgs)
		}
		plain, err := q.ListMessageTextsUnderGenAfter(ctx, ListMessageTextsUnderGenAfterParams{KeyGen: 0, BatchSize: 10})
		if err != nil {
			t.Fatalf("ListMessageTextsUnderGenAfter: %v", err)
		}
		if len(plain) != 1 || plain[0].ID != 2 || plain[0].Body.String != "clear" {
			t.Fatalf("plaintext messages = %+v", plain)
		}
		queued, err := q.ListEncryptedOutboxTexts(ctx)
		if err != nil || len(queued) != 1 || queued[0].Keygen != 1 || queued[0].Body != "sealed" {
			t.Fatalf("ListEncryptedOutboxTexts = %+v, %v", queued, err)
		}
		drafts, err := q.ListChatDrafts(ctx, "me@example.com")
		if err != nil || len(drafts) != 2 {
			t.Fatalf("ListChatDrafts = %+v, %v", drafts, err)
		}
		for _, d := range drafts {
			want := map[string]int64{"bob@example.com": 1, "carol@example.com": 0}[d.Rosterjid]
			if d.Keygen != want {
				t.Fatalf("draft for %s: keyGen %d, want %d", d.Rosterjid, d.Keygen, want)
			}
		}
		db.Close()
	}
}

// TestOmemoSecretsFromBeforeTheyWereSealedAreInTheClear: a database whose
// OMEMO tables predate keyGen gets the column, its rows under generation 0.
func TestOmemoSecretsFromBeforeTheyWereSealedAreInTheClear(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")
	legacy, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = legacy.ExecContext(context.Background(), `
		CREATE TABLE omemoIdentity (
			accountJID TEXT    NOT NULL,
			protocol   TEXT    NOT NULL,
			privateKey BLOB    NOT NULL,
			deviceID   INTEGER NOT NULL,
			PRIMARY KEY (accountJID, protocol)
		) WITHOUT ROWID;
		CREATE TABLE omemoSession (
			accountJID TEXT    NOT NULL,
			protocol   TEXT    NOT NULL,
			peerJID    TEXT    NOT NULL,
			deviceID   INTEGER NOT NULL,
			data       BLOB    NOT NULL,
			PRIMARY KEY (accountJID, protocol, peerJID, deviceID)
		);
		INSERT INTO omemoIdentity VALUES ('me@example.com', 'v2', x'0102', 7);
		INSERT INTO omemoSession VALUES ('me@example.com', 'v2', 'bob@example.com', 9, x'0304');`)
	if err != nil {
		t.Fatal(err)
	}
	legacy.Close()

	db, q, err := Open(path)
	if err != nil {
		t.Fatalf("Open on legacy db: %v", err)
	}
	defer db.Close()
	ctx := context.Background()
	id, err := q.GetOmemoIdentity(ctx, GetOmemoIdentityParams{AccountJid: "me@example.com", Protocol: "v2"})
	if err != nil || string(id.Privatekey) != "\x01\x02" || id.Deviceid != 7 || id.Keygen != 0 {
		t.Fatalf("identity = %+v, %v", id, err)
	}
	s, err := q.GetOmemoSession(ctx, GetOmemoSessionParams{AccountJid: "me@example.com", Protocol: "v2", PeerJid: "bob@example.com", DeviceID: 9})
	if err != nil || string(s.Data) != "\x03\x04" || s.Keygen != 0 {
		t.Fatalf("session = %+v, %v", s, err)
	}
	if n, err := q.CountStoredNotUnderGen(ctx, 1); err != nil || n != 2 {
		t.Fatalf("%d left to seal, %v; want 2", n, err)
	}
}

// TestOmemoTrustGetsItsPeers: decisions from before they had a peer go to
// every peer with that key; of the rest only blocks are kept, for everyone.
func TestOmemoTrustGetsItsPeers(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")
	legacy, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = legacy.ExecContext(context.Background(), `
		CREATE TABLE omemoTrust (
			accountJID  TEXT    NOT NULL,
			protocol    TEXT    NOT NULL,
			identityKey BLOB    NOT NULL,
			state       INTEGER NOT NULL,
			PRIMARY KEY (accountJID, protocol, identityKey)
		);
		CREATE TABLE omemoRemoteIdentity (
			accountJID  TEXT    NOT NULL,
			protocol    TEXT    NOT NULL,
			peerJID     TEXT    NOT NULL,
			deviceID    INTEGER NOT NULL,
			identityKey BLOB    NOT NULL,
			PRIMARY KEY (accountJID, protocol, peerJID, deviceID)
		);
		INSERT INTO omemoRemoteIdentity VALUES
			('me', 'v2', 'bob', 1, x'01'), ('me', 'v2', 'bob', 2, x'01'),
			('me', 'v2', 'carol', 1, x'02'), ('me', 'v2', 'dave', 1, x'02'),
			('me', 'v1', 'bob', 1, x'04');
		INSERT INTO omemoTrust VALUES
			('me', 'v2', x'01', 3), ('me', 'v2', x'02', 2),
			('me', 'v2', x'03', 2), ('me', 'v2', x'04', 1);`)
	if err != nil {
		t.Fatal(err)
	}
	legacy.Close()

	ctx := context.Background()
	for range 2 { // the second time, there's nothing left to migrate
		db, q, err := Open(path)
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		for _, c := range []struct {
			peer string
			key  byte
			want int64 // -1: no decision
		}{
			{"bob", 1, 3},
			{"carol", 1, -1},
			{"carol", 2, 2},
			{"dave", 2, 2},
			{"bob", 2, -1},
			{"bob", 3, 2}, // blocked, its owner unknown
			{"bob", 4, -1},
		} {
			got, err := q.GetOmemoTrust(ctx, GetOmemoTrustParams{AccountJid: "me", Protocol: "v2", PeerJid: c.peer, IdentityKey: []byte{c.key}})
			if errors.Is(err, sql.ErrNoRows) {
				got, err = -1, nil
			}
			if err != nil || got != c.want {
				t.Errorf("trust of key %d at %s = %d, %v; want %d", c.key, c.peer, got, err, c.want)
			}
		}
		db.Close()
	}

	// A peer's own decision outweighs a block for everyone.
	db, q, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := q.SetOmemoTrust(ctx, SetOmemoTrustParams{AccountJid: "me", Protocol: "v2", PeerJid: "bob", IdentityKey: []byte{3}, State: 1}); err != nil {
		t.Fatal(err)
	}
	if got, err := q.GetOmemoTrust(ctx, GetOmemoTrustParams{AccountJid: "me", Protocol: "v2", PeerJid: "bob", IdentityKey: []byte{3}}); err != nil || got != 1 {
		t.Errorf("bob's own decision = %d, %v; want 1", got, err)
	}
}

// TestOldRosterVersionsForgotten: a roster version from before contacts
// deleted elsewhere were removed isn't used again, one stored since is.
func TestOldRosterVersionsForgotten(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")
	legacy, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := legacy.Exec(`
		CREATE TABLE rosterVer (accountJID TEXT NOT NULL PRIMARY KEY, ver TEXT NOT NULL) WITHOUT ROWID;
		INSERT INTO rosterVer VALUES ('me@example.com', '7');`); err != nil {
		t.Fatal(err)
	}
	legacy.Close()

	ctx := t.Context()
	db, q, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if ver, err := q.GetRosterVersion(ctx, "me@example.com"); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("version %q, %v; want none", ver, err)
	}
	if err := q.UpsertRosterVersion(ctx, UpsertRosterVersionParams{AccountJid: "me@example.com", Ver: "8"}); err != nil {
		t.Fatal(err)
	}
	db.Close()

	db, q, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if ver, err := q.GetRosterVersion(ctx, "me@example.com"); err != nil || ver != "8" {
		t.Errorf("version %q, %v; want 8 kept", ver, err)
	}
}
