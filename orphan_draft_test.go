package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jim-ww/kage/config"
	"github.com/jim-ww/kage/daemon"
	"github.com/jim-ww/kage/ipc"
	"github.com/jim-ww/kage/storage"
)

const (
	draftAccount = "me@example.com"
	draftChat    = "you@example.com"
)

// servingDrafts is a daemon at kage's socket storing drafts in q, and stop,
// which has it gone.
func servingDrafts(t *testing.T, q *storage.Queries) (stop func()) {
	t.Helper()
	sockPath, err := config.File("kage.sock")
	if err != nil {
		t.Fatal(err)
	}
	ln, err := ipc.Listen(sockPath)
	if err != nil {
		t.Fatal(err)
	}
	srv := ipc.NewServer()
	go srv.Accept(ln, (&daemonServer{a: &adapter{queries: q, srv: srv}, srv: srv}).serve)
	stop = func() {
		ln.Close()
		srv.Close()
	}
	t.Cleanup(stop)
	return stop
}

// attachedTUI is a TUI's client attached to the daemon at kage's socket.
func attachedTUI(t *testing.T, cfgPath string) *ipcClient {
	t.Helper()
	sockPath, err := config.File("kage.sock")
	if err != nil {
		t.Fatal(err)
	}
	c := newIPCClient()
	c.cfgPath = cfgPath
	if c.conn, err = ipc.Dial(sockPath, c.handleEvent); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.conn.Close() })
	if err := c.SaveDraft(draftAccount, draftChat, "hel"); err != nil {
		t.Fatalf("with the daemon there: %v", err)
	}
	return c
}

func storedDraft(t *testing.T, q *storage.Queries) storage.ListChatDraftsRow {
	t.Helper()
	rows, err := q.ListChatDrafts(context.Background(), draftAccount)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("%d drafts stored, want 1", len(rows))
	}
	return rows[0]
}

// TestDraftSavedWithoutDaemon: a draft outlives the daemon, sealed as it
// would have it, also when it's still stopping as the draft is saved.
func TestDraftSavedWithoutDaemon(t *testing.T) {
	for _, stopping := range []bool{false, true} {
		cfgPath, _, q := exportSetup(t)
		stop := servingDrafts(t, q)
		c := attachedTUI(t, cfgPath)
		release := func() {}
		if stopping {
			var err error
			if release, err = daemon.KeepStopped(); err != nil {
				t.Fatal(err)
			}
		}
		stop()

		saved := make(chan error, 1)
		go func() { saved <- c.SaveDraft(draftAccount, draftChat, "hello") }()
		if stopping {
			select {
			case err := <-saved:
				t.Fatalf("done while the daemon has the database: %v", err)
			case <-time.After(3 * orphanDraftRetry):
			}
			release()
		}
		if err := <-saved; err != nil {
			t.Fatalf("stopping %v: %v", stopping, err)
		}
		row := storedDraft(t, q)
		keys, err := readLocalKey(config.StorageConfig{Password: "hunter2"}, false, q)
		if err != nil {
			t.Fatal(err)
		}
		if row.Keygen == 0 || strings.Contains(row.Body, "hello") {
			t.Errorf("stopping %v: stored in the clear: %q", stopping, row.Body)
		}
		if got, err := keys.open(row.Keygen, row.Body); err != nil || got != "hello" {
			t.Errorf("stopping %v: draft is %q, %v", stopping, got, err)
		}
	}
}

// TestDraftSavedByNextDaemon: with another daemon running already, it's the
// one to save the draft.
func TestDraftSavedByNextDaemon(t *testing.T) {
	cfgPath, _, q := exportSetup(t)
	stop := servingDrafts(t, q)
	c := attachedTUI(t, cfgPath)
	stop()
	release, err := daemon.KeepStopped() // as the next one holds it
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	_, next := openTestDBAt(t, filepath.Join(t.TempDir(), "next.db"))
	servingDrafts(t, next)

	if err := c.SaveDraft(draftAccount, draftChat, "hello"); err != nil {
		t.Fatal(err)
	}
	if got := storedDraft(t, next).Body; got != "hello" {
		t.Errorf("the next daemon has %q", got)
	}
	if got := storedDraft(t, q).Body; got != "hel" {
		t.Errorf("written past the next daemon: %q", got)
	}
}

// TestDraftNotSavedInTheClear: with the storage password out of reach, as a
// keyring gone on logging out, the draft isn't stored unencrypted.
func TestDraftNotSavedInTheClear(t *testing.T) {
	cfgPath, _, q := exportSetup(t)
	if _, err := loadLocalKey(config.StorageConfig{Password: "hunter2"}, false, q); err != nil {
		t.Fatal(err)
	}
	stop := servingDrafts(t, q)
	c := attachedTUI(t, cfgPath)
	stop()
	if err := os.WriteFile(cfgPath, []byte("keyring_disabled = true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := c.SaveDraft(draftAccount, draftChat, "hello"); err == nil || !strings.Contains(err.Error(), "storage password") {
		t.Errorf("saving: %v, want it refused for the storage password", err)
	}
	if got := storedDraft(t, q).Body; got != "hel" {
		t.Errorf("stored %q", got)
	}
}

// TestDaemonsRefusalStands: a draft the daemon is there to refuse isn't
// written past it.
func TestDaemonsRefusalStands(t *testing.T) {
	cfgPath, _, q := exportSetup(t)
	db, broken := openTestDBAt(t, filepath.Join(t.TempDir(), "broken.db"))
	servingDrafts(t, broken)
	c := attachedTUI(t, cfgPath)
	db.Close()
	if err := c.SaveDraft(draftAccount, draftChat, "hello"); err == nil {
		t.Error("the daemon's error is lost")
	}
	if rows, err := q.ListChatDrafts(context.Background(), draftAccount); err != nil || len(rows) != 0 {
		t.Errorf("written past the daemon: %v, %v", rows, err)
	}
}
