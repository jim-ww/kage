package storage

import (
	"context"
	"database/sql"
	_ "embed" // for go:embed schema.sql below
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"strings"

	_ "modernc.org/sqlite" // registers the sqlite database/sql driver
)

//go:embed schema.sql
var schema string

// Open opens (creating if necessary) the sqlite database at path and applies
// schema.sql, returning ready-to-use Queries.
func Open(path string) (*sql.DB, *Queries, error) {
	if err := keepPrivate(path); err != nil {
		return nil, nil, fmt.Errorf("opening %s: %w", path, err)
	}
	// Every account connects and syncs concurrently (see
	// connectAndSuperviseAccount), all writing to this one shared database.
	// _pragma query params (rather than a plain ExecContext) apply to every
	// pooled connection database/sql opens, not just the first — WAL lets
	// readers proceed alongside a writer instead of erroring immediately, and
	// busy_timeout makes a genuine writer/writer conflict retry for a while
	// instead of failing fast with SQLITE_BUSY. synchronous NORMAL, what WAL
	// is meant to run with, syncs to disk at checkpoints rather than every
	// commit: never corrupting, at worst losing the last commits to a power
	// cut, which the server's archive has anyway. SetMaxOpenConns(1) on top
	// serializes all access through one connection, which for a small local
	// desktop database is simpler and cheaper than tuning around real
	// concurrent writers.
	db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(1)")
	if err != nil {
		return nil, nil, fmt.Errorf("opening %s: %w", path, err)
	}
	db.SetMaxOpenConns(1)
	if err := migrate(context.Background(), db); err != nil {
		db.Close()
		return nil, nil, err
	}
	return db, New(detached{db}), nil
}

// keepPrivate has only the user read the database at path, whatever its
// folder's permissions, creating it if need be: SQLite would let everyone.
// The files SQLite adds next to it get its mode, but may be there already.
func keepPrivate(path string) error {
	// Never opens one that exists: closing it would drop the locks a
	// connection of this process has on it.
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err == nil {
		return f.Close()
	}
	if !errors.Is(err, fs.ErrExist) {
		return err
	}
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		if err := os.Chmod(path+suffix, 0o600); err != nil && !errors.Is(err, fs.ErrNotExist) {
			slog.Warn("keeping other users off the database", "path", path+suffix, "err", err)
		}
	}
	return nil
}

// renamedColumns are columns renamed since a table was created. They're
// renamed before schema.sql runs, as its indexes name them as they are now.
// SQLite renames a column in place, rows and indexes included.
var renamedColumns = []struct{ table, from, to string }{
	// A boolean, now the key generation the row is sealed under: TRUE is
	// stored as 1, and an encrypted row is under generation 1.
	{"messages", "encrypted", "keyGen"},
	{"outbox", "encrypted", "keyGen"},
	{"chatDraft", "encrypted", "keyGen"},
}

// migrate brings the database up to schema.sql in one transaction: on a
// new database, one write to disk rather than one per table and index.
func migrate(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("migrating: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // no-op once Commit has succeeded
	if err := renameColumns(ctx, tx); err != nil {
		return err
	}
	trustByKey, err := setAsideTrustByKey(ctx, tx)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, schema); err != nil {
		return fmt.Errorf("applying schema: %w", err)
	}
	if trustByKey {
		if _, err := tx.ExecContext(ctx, trustByPeer); err != nil {
			return fmt.Errorf("giving omemo trust decisions their peers: %w", err)
		}
	}
	if err := addColumns(ctx, tx); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, addedIndexes); err != nil {
		return fmt.Errorf("adding indexes: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("migrating: %w", err)
	}
	return nil
}

// renameColumns renames each column of renamedColumns that its table still
// has under the old name.
func renameColumns(ctx context.Context, tx *sql.Tx) error {
	for _, c := range renamedColumns {
		var old int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM pragma_table_info(?) WHERE name = ?", c.table, c.from).Scan(&old); err != nil {
			return fmt.Errorf("looking up %s.%s: %w", c.table, c.from, err)
		}
		if old == 0 {
			continue // a new database, or renamed already
		}
		if _, err := tx.ExecContext(ctx, fmt.Sprintf("ALTER TABLE %s RENAME COLUMN %s TO %s", c.table, c.from, c.to)); err != nil {
			return fmt.Errorf("renaming %s.%s to %s: %w", c.table, c.from, c.to, err)
		}
	}
	return nil
}

// setAsideTrustByKey renames an omemoTrust from before decisions had a peer
// to omemoTrustByKey, for schema.sql to make the new one and trustByPeer to
// fill it. It reports whether there was one.
func setAsideTrustByKey(ctx context.Context, tx *sql.Tx) (bool, error) {
	var columns, peer int
	if err := tx.QueryRowContext(ctx, "SELECT count(*), count(*) FILTER (WHERE name = 'peerJID') FROM pragma_table_info('omemoTrust')").Scan(&columns, &peer); err != nil {
		return false, fmt.Errorf("looking up omemoTrust.peerJID: %w", err)
	}
	if columns == 0 || peer > 0 {
		return false, nil // a new database, or migrated already
	}
	if _, err := tx.ExecContext(ctx, "ALTER TABLE omemoTrust RENAME TO omemoTrustByKey"); err != nil {
		return false, fmt.Errorf("setting omemoTrust aside: %w", err)
	}
	return true, nil
}

// trustByPeer moves omemoTrustByKey's decisions to every peer with a device
// of that key. Of the keys no peer has, the blocked ones (state 2) stay so
// for everyone; the rest are dropped, to be decided on again if they return.
const trustByPeer = `
INSERT INTO omemoTrust (accountJID, protocol, peerJID, identityKey, state)
SELECT DISTINCT t.accountJID, t.protocol, r.peerJID, t.identityKey, t.state
FROM omemoTrustByKey t
JOIN omemoRemoteIdentity r ON r.accountJID = t.accountJID AND r.protocol = t.protocol AND r.identityKey = t.identityKey;

INSERT INTO omemoTrust (accountJID, protocol, peerJID, identityKey, state)
SELECT t.accountJID, t.protocol, '', t.identityKey, t.state
FROM omemoTrustByKey t
WHERE t.state = 2 AND NOT EXISTS (
	SELECT 1 FROM omemoRemoteIdentity r
	WHERE r.accountJID = t.accountJID AND r.protocol = t.protocol AND r.identityKey = t.identityKey
);

DROP TABLE omemoTrustByKey;
`

// addedColumns are columns added to a table that predates them. schema.sql's
// CREATE TABLE IF NOT EXISTS is a no-op on a database that already has the
// table, so a new column only reaches existing installs through an explicit
// ALTER - which sqlite has no "IF NOT EXISTS" form of, hence the
// already-applied error being tolerated below rather than tracked with a
// version number.
var addedColumns = []struct{ table, column, decl string }{
	{"mamSyncCursor", "lastSentAt", "INTEGER NOT NULL DEFAULT 0"},
	{"messages", "replyQuoteAuthor", "TEXT"},
	{"messages", "replyQuotePreview", "TEXT"},
	{"messages", "roomStanzaID", "TEXT"},
	{"messages", "occupantID", "TEXT"},
	{"rosterJIDs", "ask", "BOOLEAN NOT NULL DEFAULT FALSE"},
	{"appliedCorrections", "replaceID", "TEXT"},
	{"messages", "unstyled", "BOOLEAN NOT NULL DEFAULT FALSE"},
	{"messages", "fileName", "TEXT"},
	{"messages", "fileSize", "INTEGER"},
	{"messages", "fileState", "TEXT"},
	{"messages", "filePath", "TEXT"},
	{"messages", "fileReason", "TEXT"},
	{"messages", "fileEncrypted", "BOOLEAN NOT NULL DEFAULT FALSE"},
	{"messages", "fileRoute", "TEXT"},
	{"messages", "untrustedKey", "TEXT"},
	{"omemoIdentity", "keyGen", "INTEGER NOT NULL DEFAULT 0"},
	{"omemoSignedPreKey", "keyGen", "INTEGER NOT NULL DEFAULT 0"},
	{"omemoPreKey", "keyGen", "INTEGER NOT NULL DEFAULT 0"},
	{"omemoSession", "keyGen", "INTEGER NOT NULL DEFAULT 0"},
	{"callPeerFingerprints", "calls", "INTEGER NOT NULL DEFAULT 1"},
	{"rooms", "archiveFrom", "TEXT"},
	{"rooms", "archiveFromAt", "INTEGER NOT NULL DEFAULT 0"},
	{"openpgpKeys", "publishedAt", "INTEGER NOT NULL DEFAULT 0"},
}

// addedIndexes are indexes on addedColumns, which schema.sql can't make on a
// database that doesn't have them yet: for finding a room's message by the
// id the room gave it, and the messages of a device key now trusted.
const addedIndexes = `
CREATE INDEX IF NOT EXISTS messagesRoomStanzaID
	ON messages (accountJID, rosterJID, roomStanzaID)
	WHERE roomStanzaID IS NOT NULL;
CREATE INDEX IF NOT EXISTS messagesUntrustedKey
	ON messages (accountJID, untrustedKey)
	WHERE untrustedKey IS NOT NULL;
`

func addColumns(ctx context.Context, tx *sql.Tx) error {
	for _, c := range addedColumns {
		_, err := tx.ExecContext(ctx, fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s %s", c.table, c.column, c.decl))
		if err != nil && !strings.Contains(err.Error(), "duplicate column name") {
			return fmt.Errorf("adding %s.%s: %w", c.table, c.column, err)
		}
	}
	return nil
}
