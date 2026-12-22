//go:build integration

package xmpp

import (
	"context"
	"testing"
	"time"
)

// TestFetchArchiveAfterUnknownID checks a page asked for after an archive
// ID the server doesn't know comes back as ArchiveIDUnknown, not as an
// empty page (XEP-0313 §5.1.2), and a page from the start still works.
func TestFetchArchiveAfterUnknownID(t *testing.T) {
	aliceAcc, bobAcc := newAccount(t), newAccount(t)
	alice, _ := dialAliceBob(t, aliceAcc, bobAcc)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if _, err := alice.FetchArchive(ctx, bobAcc.jid, "", 10); err != nil {
		t.Fatalf("from the start: %v", err)
	}
	_, err := alice.FetchArchive(ctx, bobAcc.jid, "no-such-archive-id", 10)
	if !ArchiveIDUnknown(err) {
		t.Fatalf("after an unknown id: %v, want item-not-found", err)
	}
}
