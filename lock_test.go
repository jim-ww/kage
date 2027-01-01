package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jim-ww/kage/config"
	"github.com/jim-ww/kage/ipc"
)

// newLockAdapter is an adapter with a storage password, "" for none.
func newLockAdapter(t *testing.T, password string) *adapter {
	t.Helper()
	_, q := openTestDB(t)
	keys := newStoreKeys(nil)
	if password != "" {
		var err error
		if keys, err = openStorageKeys(context.Background(), q, password, true); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { screenLocked.Store(false); lockAfter.Store(0) })
	cfgPath := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(cfgPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	return &adapter{queries: q, keys: keys, cfgPath: cfgPath}
}

func TestLockAndUnlock(t *testing.T) {
	a := newLockAdapter(t, "secret")
	savedLocked := func() bool {
		cfg, err := config.Load(a.cfgPath)
		if err != nil {
			t.Fatal(err)
		}
		return cfg.State.Locked
	}
	if err := a.Lock(); err != nil || !screenLocked.Load() || !savedLocked() {
		t.Fatalf("Lock: %v; locked %v, saved %v", err, screenLocked.Load(), savedLocked())
	}
	// Restarting doesn't unlock it.
	screenLocked.Store(false)
	a.restoreLock(context.Background(), savedLocked())
	if !screenLocked.Load() {
		t.Fatal("a restart unlocked it")
	}
	for _, wrong := range []string{"", "Secret"} {
		if err := a.Unlock(wrong); !errors.Is(err, errWrongPassword) || !screenLocked.Load() {
			t.Errorf("Unlock(%q): %v; locked %v", wrong, err, screenLocked.Load())
		}
	}
	if err := a.Unlock("secret"); err != nil || screenLocked.Load() || savedLocked() {
		t.Fatalf("Unlock: %v; locked %v, saved %v", err, screenLocked.Load(), savedLocked())
	}
}

func TestLockNeedsAPassword(t *testing.T) {
	a := newLockAdapter(t, "")
	if err := a.Lock(); !errors.Is(err, errNoLockPassword) || screenLocked.Load() {
		t.Errorf("Lock with nothing to unlock it: %v; locked %v", err, screenLocked.Load())
	}
	a.restoreLock(context.Background(), true)
	if screenLocked.Load() {
		t.Error("still locked after the password is gone")
	}
}

func TestLockWhenIdle(t *testing.T) {
	a := newLockAdapter(t, "secret")
	now := time.Now()
	lastInput.Store(now.Add(-10 * time.Minute).UnixNano())
	if a.idleLockDue(now) {
		t.Error("due without lock.after_minutes")
	}
	lockAfter.Store(int64(10 * time.Minute))
	if !a.idleLockDue(now) {
		t.Error("not due after ten minutes")
	}
	a.sessions = []*accountSession{nil, {call: &callSession{}}}
	if a.idleLockDue(now) {
		t.Error("due during a call")
	}
	a.sessions = nil
	if a.idleLockDue(now.Add(9 * time.Minute)) {
		t.Error("due before ten minutes after the call")
	}
}

// TestLockedChatIsNotRead: a chat on a locked screen is notified about.
func TestLockedChatIsNotRead(t *testing.T) {
	newLockAdapter(t, "secret")
	r := newFocusRegistry()
	r.set(ipc.ClientID(1), focusState{focused: true, chatKey: "k"})
	if !r.chatVisible("k") || !r.anyFocused() {
		t.Fatal("not read unlocked")
	}
	screenLocked.Store(true)
	if r.chatVisible("k") || r.anyFocused() {
		t.Error("read while locked")
	}
}

// TestLockAtStart: the first window to open locks kage, another beside it
// doesn't, and closing them all has the next one lock it again.
func TestLockAtStart(t *testing.T) {
	a := newLockAdapter(t, "secret")
	t.Cleanup(func() { lockAtStart.Store(false) })
	open := func(id ipc.ClientID, want bool) {
		t.Helper()
		if locked, err := a.tuiOpened(id); err != nil || locked != want || screenLocked.Load() != want {
			t.Fatalf("window %d opens locked %v, %v; want %v", id, locked, err, want)
		}
	}
	open(1, false) // off by default
	a.tuiClosed(1)
	lockAtStart.Store(true)
	open(2, true)
	if err := a.Unlock("secret"); err != nil {
		t.Fatal(err)
	}
	open(3, false)
	a.tuiClosed(2)
	a.tuiClosed(3)
	if screenLocked.Load() {
		t.Error("closing the last window locked it")
	}
	open(4, true)

	a = newLockAdapter(t, "")
	screenLocked.Store(false)
	open(5, false) // nothing to unlock it with
}
