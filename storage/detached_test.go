package storage

import (
	"context"
	"path/filepath"
	"testing"
)

func TestOpenEnforcesForeignKeysOnEveryConnection(t *testing.T) {
	db, _, err := Open(filepath.Join(t.TempDir(), "kage.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer db.Close()
	// No idle connection is kept: each query below runs on a new one.
	db.SetMaxIdleConns(0)

	for i := range 3 {
		var on int
		if err := db.QueryRowContext(context.Background(), "PRAGMA foreign_keys").Scan(&on); err != nil {
			t.Fatalf("reading foreign_keys: %v", err)
		}
		if on != 1 {
			t.Fatalf("connection %d: foreign_keys = %d, want 1", i, on)
		}
	}
}

func TestQueriesFinishWithACancelledContext(t *testing.T) {
	db, q, err := Open(filepath.Join(t.TempDir(), "kage.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer db.Close()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := q.SetLocalKeySalt(ctx, []byte("0123456789abcdef")); err != nil {
		t.Fatalf("SetLocalKeySalt with a cancelled context: %v", err)
	}
	salt, err := q.GetLocalKeySalt(ctx)
	if err != nil {
		t.Fatalf("GetLocalKeySalt with a cancelled context: %v", err)
	}
	if string(salt) != "0123456789abcdef" {
		t.Fatalf("salt = %q", salt)
	}
}
