package main

import (
	"context"
	"testing"

	"github.com/jim-ww/kage/storage"
)

// TestAttachKeepsTransfersUnderWay: a TUI attaching (listAccounts builds the
// account again with connectAccountLocal) leaves a transfer under way alone;
// only a starting daemon marks those left unfinished as interrupted.
func TestAttachKeepsTransfersUnderWay(t *testing.T) {
	ctx := context.Background()
	const me, peer = "me@example.com", "peer-000@example.com"
	sess, q := seedAccountHistory(t, me, 1, 0)
	if _, err := q.InsertFileTransfer(ctx, storage.InsertFileTransferParams{
		AccountJid: me, RosterJid: nullString(peer), IDAttr: nullString("sid-1"),
		FileName: nullString("photo.jpg"), FileState: nullString("receiving"),
	}); err != nil {
		t.Fatalf("InsertFileTransfer: %v", err)
	}
	state := func() string {
		t.Helper()
		rows, err := q.ListMessagesByRoster(ctx, storage.ListMessagesByRosterParams{AccountJid: me, RosterJid: nullString(peer)})
		if err != nil || len(rows) != 1 {
			t.Fatalf("ListMessagesByRoster: %d rows, %v", len(rows), err)
		}
		return rows[0].Filestate.String + "/" + rows[0].Filereason.String
	}

	if _, _, err := connectAccountLocal(ctx, sess.account, q, sess.keys); err != nil {
		t.Fatalf("connectAccountLocal: %v", err)
	}
	if got := state(); got != "receiving/" {
		t.Fatalf("after an attach: %s, want receiving", got)
	}
	interruptFileTransfers(ctx, q, me)
	if got := state(); got != "failed/interrupted" {
		t.Fatalf("after a daemon start: %s, want failed/interrupted", got)
	}
}
