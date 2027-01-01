package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jim-ww/kage/config"
	"github.com/jim-ww/kage/daemon"
	"github.com/jim-ww/kage/ipc"
	"github.com/jim-ww/kage/ui"
)

// screenLocked is whether kage is locked (adapter.Lock): TUIs show nothing,
// and notifications don't say who wrote what. Kept in state.toml, so that
// restarting kage doesn't unlock it.
var screenLocked atomic.Bool

// lockAfter mirrors cfg.LockAfterMinutes, as a time.Duration, for
// lockWhenIdle - same reasoning as notifyEnabled. lastInput is when a TUI last
// reported input, in Unix nanoseconds: the wall clock, for time asleep to
// count.
var lockAfter, lastInput atomic.Int64

// lockAtStart mirrors cfg.LockAtStart, for tuiOpened.
var lockAtStart atomic.Bool

// lockIdleCheck is how often lockWhenIdle looks for input having stopped.
const lockIdleCheck = 5 * time.Second

var (
	errNoLockPassword = errors.New("set a storage password first, to unlock it with")
	errWrongPassword  = errors.New("wrong password")
)

// lockMu serializes locking and unlocking: passwords are tried one at a time.
var lockMu sync.Mutex

// canLock is errNoLockPassword without a storage password to unlock with.
func (a *adapter) canLock(ctx context.Context) error {
	if a.queries == nil || a.keys == nil || a.keys.targetGen() == 0 {
		return errNoLockPassword
	}
	_, err := a.queries.GetStorageKeySlotSalt(ctx, currentKeySlot)
	if errors.Is(err, sql.ErrNoRows) {
		return errNoLockPassword
	}
	return err
}

// Lock locks every TUI until Unlock.
func (a *adapter) Lock() error {
	lockMu.Lock()
	defer lockMu.Unlock()
	if err := a.canLock(context.Background()); err != nil {
		return err
	}
	a.setLocked(true)
	return nil
}

// Unlock unlocks every TUI, if password is the storage password. The wipe
// password erases everything instead (SetWipePassword).
func (a *adapter) Unlock(password string) error {
	lockMu.Lock()
	defer lockMu.Unlock()
	if !screenLocked.Load() {
		return nil
	}
	ctx := context.Background()
	// Both are checked each time, for an answer to take as long.
	wipe, werr := a.isWipePassword(ctx, password)
	err := a.checkStoragePassword(ctx, password)
	if wipe && a.wipe != nil {
		a.wipe()
	}
	if err != nil {
		return err
	}
	if werr != nil {
		slog.Warn("unlocking", "err", werr)
	}
	a.setLocked(false)
	return nil
}

// tuiOpened notes a TUI starting, and is whether it starts locked:
// lock.at_start locks kage as the first one opens. Not as the last one
// closes, which would have notifications name nobody from then on.
func (a *adapter) tuiOpened(client ipc.ClientID) (locked bool, err error) {
	lockMu.Lock()
	defer lockMu.Unlock()
	if lockAtStart.Load() && len(a.tuis) == 0 {
		switch err := a.canLock(context.Background()); {
		case err == nil:
			a.setLocked(true)
		case !errors.Is(err, errNoLockPassword):
			return false, err
		}
	}
	if a.tuis == nil {
		a.tuis = map[ipc.ClientID]bool{}
	}
	a.tuis[client] = true
	return screenLocked.Load(), nil
}

// tuiClosed forgets a TUI that's gone.
func (a *adapter) tuiClosed(client ipc.ClientID) {
	lockMu.Lock()
	defer lockMu.Unlock()
	delete(a.tuis, client)
}

// checkStoragePassword is errWrongPassword unless password opens the storage
// keys, the pending ones too (see setStoragePassword).
func (a *adapter) checkStoragePassword(ctx context.Context, password string) error {
	for _, slot := range []string{currentKeySlot, pendingKeySlot} {
		_, _, err := unwrapStorageKeys(ctx, a.queries, slot, password)
		switch {
		case err == nil:
			return nil
		case !errors.Is(err, errWrongStoragePassword) && !errors.Is(err, sql.ErrNoRows):
			return fmt.Errorf("checking the password: %w", err)
		}
	}
	return errWrongPassword
}

// setLocked locks or unlocks, under lockMu.
func (a *adapter) setLocked(locked bool) {
	if screenLocked.Swap(locked) == locked {
		return
	}
	lastInput.Store(time.Now().UnixNano())
	if err := config.SetLocked(a.cfgPath, locked); err != nil {
		slog.Warn("saving that kage is locked or not, for the next start", "locked", locked, "err", err)
	}
	broadcast(a.srv, ui.LockedMsg{Locked: locked})
}

// restoreLock locks kage as it starts if it was when it stopped, unless the
// password to unlock it with is gone.
func (a *adapter) restoreLock(ctx context.Context, wasLocked bool) {
	lastInput.Store(time.Now().UnixNano())
	screenLocked.Store(wasLocked && a.canLock(ctx) == nil)
}

// lockWhenIdle locks kage after lockAfter without input, until ctx ends.
func (a *adapter) lockWhenIdle(ctx context.Context) {
	tick := time.NewTicker(lockIdleCheck)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if !a.idleLockDue(time.Now()) {
				continue
			}
			if err := a.Lock(); err != nil && !errors.Is(err, errNoLockPassword) {
				slog.Warn("locking for want of input", "err", err)
			}
		}
	}
}

// idleLockDue is whether kage is to lock now for want of input: not during a
// call, which needs none.
func (a *adapter) idleLockDue(now time.Time) bool {
	after := time.Duration(lockAfter.Load())
	if after <= 0 || screenLocked.Load() || now.Sub(time.Unix(0, lastInput.Load())) < after {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, s := range a.sessions {
		if s != nil && s.currentCall() != nil {
			lastInput.Store(now.UnixNano())
			return false
		}
	}
	return true
}

// notifyUser shows a desktop notification, or while kage is locked, one
// saying only locked: neither who nor what.
func notifyUser(title, body, locked string) {
	if screenLocked.Load() {
		title, body = "kage", locked
	}
	daemon.Notify(title, body)
}
