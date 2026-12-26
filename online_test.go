package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jim-ww/kage/config"
	"github.com/jim-ww/kage/ui"
	"github.com/jim-ww/kage/xmpp"
)

// TestOneConnectionWanted: asked for twice, an account isn't connected
// twice, a wait to retry is cut short, and going offline ends it all until
// it's asked for again.
func TestOneConnectionWanted(t *testing.T) {
	s := newTestAccountSession(t)
	ctx := context.Background()
	want, ok := s.wantOnline(ctx)
	if !ok {
		t.Fatal("the first to want it online doesn't connect it")
	}
	if _, ok := s.wantOnline(ctx); ok {
		t.Fatal("connected twice")
	}
	start := time.Now()
	if !s.waitToRetry(want, time.Minute) || time.Since(start) > 10*time.Second {
		t.Error("asking again didn't cut the wait short")
	}
	time.AfterFunc(20*time.Millisecond, func() { s.wantOffline() })
	if s.waitToRetry(want, time.Minute) || time.Since(start) > 10*time.Second {
		t.Error("going offline didn't end the wait")
	}
	if s.useClient(want, &xmpp.Client{}) || s.client.Load() != nil {
		t.Error("a connection made for an account since taken offline was kept")
	}
	if again, ok := s.wantOnline(ctx); !ok || again.Err() != nil {
		t.Error("can't be brought online again")
	}
}

// TestRemoveNeverConnectedAccount: an account that never connected can be
// removed, which stops trying to.
func TestRemoveNeverConnectedAccount(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("[[accounts]]\njid = 'alice@example.com'\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := newTestAccountSession(t)
	want, _ := s.wantOnline(context.Background())
	a := &adapter{sessions: []*accountSession{s}, cfgPath: path, cfgAccounts: []config.Account{s.account}}
	if err := a.RemoveAccount(0); err != nil {
		t.Fatal(err)
	}
	if want.Err() == nil {
		t.Error("still being connected")
	}
	if b, _ := os.ReadFile(path); strings.Contains(string(b), "alice@example.com") {
		t.Errorf("still in the config: %s", b)
	}
}

// TestQueuedForRoomWaitsToEnter: what's sent to a room we aren't in yet is
// queued, and is an error once the room refused us.
func TestQueuedForRoomWaitsToEnter(t *testing.T) {
	s := newTestAccountSession(t)
	s.client.Store(&xmpp.Client{})
	const room = "room@muc.example.com"
	s.putRoom(room, "", "alice", "", false)
	a := &adapter{sessions: []*accountSession{s}}
	ctx := context.Background()
	if _, err := a.send(ctx, 0, room, "hi", ui.SendOptions{}); err != ui.ErrQueued {
		t.Fatalf("sending before we're in: %v, want it queued", err)
	}
	a.flushOutbox(ctx, s)
	if q, _ := s.loadOutbox(ctx); len(q) != 1 {
		t.Fatalf("queued = %d after a flush, want it to wait", len(q))
	}
	s.updateRoom(room, func(st *roomState) { st.joinErr = "banned" })
	if _, err := a.send(ctx, 0, room, "hi", ui.SendOptions{}); err == nil || err == ui.ErrQueued {
		t.Errorf("sending to a room that refused us: %v", err)
	}
}
