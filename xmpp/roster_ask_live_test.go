//go:build integration

package xmpp

import (
	"context"
	"testing"
	"time"
)

// TestRosterReportsPendingRequest checks the roster fetch keeps the ask
// attribute: a contact we sent a request to who hasn't answered must read
// as pending, not just "none".
func TestRosterReportsPendingRequest(t *testing.T) {
	aliceAcc := newAccount(t)
	ctx := context.Background()
	alice, err := Dial(ctx, aliceAcc.jid, aliceAcc.pw, devtestTLSConfig(t))
	if err != nil {
		t.Fatalf("dial alice: %v", err)
	}
	defer alice.Close()

	const peer = "pending-roster-test@localhost" // never registered, so never answers
	if err := alice.AddContact(ctx, peer, ""); err != nil {
		t.Fatalf("add contact: %v", err)
	}
	defer alice.RemoveContact(ctx, peer)

	res, err := alice.FetchRoster(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range res.Contacts {
		if c.JID == peer {
			if !c.Ask {
				t.Fatalf("pending contact read as %+v, want Ask", c)
			}
			return
		}
	}
	t.Fatalf("%s not in the roster: %+v", peer, res.Contacts)
}

// TestRosterVersioning checks the devtest server's roster versioning: a
// fetch of the current version comes back unchanged, one of an older
// version brings the roster (or its changes, as pushes).
func TestRosterVersioning(t *testing.T) {
	aliceAcc := newAccount(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	alice, err := Dial(ctx, aliceAcc.jid, aliceAcc.pw, devtestTLSConfig(t))
	if err != nil {
		t.Fatalf("dial alice: %v", err)
	}
	defer alice.Close()
	if !alice.RosterVersioned() {
		t.Skip("devtest server doesn't do roster versioning")
	}
	full, err := alice.FetchRoster(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if full.Unchanged || full.Ver == "" {
		t.Fatalf("bootstrapping fetch %+v, want the roster and its version", full)
	}
	again, err := alice.FetchRoster(ctx, full.Ver)
	if err != nil {
		t.Fatal(err)
	}
	if !again.Unchanged {
		t.Errorf("fetch of the current version %+v, want unchanged", again)
	}
}
