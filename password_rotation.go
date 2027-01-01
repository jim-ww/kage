package main

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"sync"

	"github.com/jim-ww/kage/config"
	"github.com/jim-ww/kage/crypto/localstore"
	"github.com/jim-ww/kage/storage"
)

// storageKeyAdmin serializes changes to the stored data keys and the
// password they are wrapped for.
var storageKeyAdmin sync.Mutex

// ChangeStoragePassword sets or changes the local storage password, or with
// an empty newPassword turns local storage encryption off. The ui layer
// confirms turning it off with the user first (see ui/storage_password.go's
// confirmDisableStorageEncryption flow).
func (a *adapter) ChangeStoragePassword(newPassword string) error {
	if a.queries == nil || a.keys == nil {
		return fmt.Errorf("storage isn't available")
	}
	save := storagePasswordSaver(a.cfgPath, a.useKeyring)
	ctx := context.Background()
	if newPassword == "" {
		if err := turnOffStorageEncryption(ctx, a.queries, a.keys, save); err != nil {
			return err
		}
		// Nothing left to lock kage with, and so to type it at.
		return a.queries.DeleteWipePassword(ctx)
	}
	if wipe, err := a.isWipePassword(ctx, newPassword); err != nil {
		return err
	} else if wipe {
		return errStorageIsWipe
	}
	return setStoragePassword(ctx, a.queries, a.keys, newPassword, save)
}

// storageRotation is a storage key rotation just started: the new key's
// generation, how many rows there are to reseal under it, and resealed as
// it was then (storageJobStatus counts from it).
type storageRotation struct {
	Gen, Total, ResealedBefore int64
}

// storageJobStatus is how far the storage job is: whether it runs, how many
// rows it has resealed since the daemon started, and, once it's done, what
// it failed with, if it did, and how many rows are left under another key
// than the target.
type storageJobStatus struct {
	Running        bool
	Resealed, Left int64
	Err            string
}

// RotateStorageKey rotates the local storage data key (rotateStorageKey).
func (a *adapter) RotateStorageKey() (storageRotation, error) {
	if a.queries == nil || a.keys == nil {
		return storageRotation{}, fmt.Errorf("storage isn't available")
	}
	ctx := context.Background()
	before := resealed.Load()
	gen, err := rotateStorageKey(ctx, a.queries, a.keys, storagePasswordSaver(a.cfgPath, a.useKeyring))
	if err != nil {
		return storageRotation{}, err
	}
	total, err := a.queries.CountStoredNotUnderGen(ctx, gen)
	if err != nil {
		return storageRotation{}, fmt.Errorf("the storage key is rotated, but counting what to reseal failed: %w", err)
	}
	return storageRotation{Gen: gen, Total: total, ResealedBefore: before}, nil
}

// StorageJobStatus is how far the storage job is.
func (a *adapter) StorageJobStatus() (storageJobStatus, error) {
	running, err := storageJobState()
	st := storageJobStatus{Running: running, Resealed: resealed.Load()}
	if err != nil {
		st.Err = err.Error()
	}
	if st.Running || a.queries == nil || a.keys == nil {
		return st, nil
	}
	left, err := a.queries.CountStoredNotUnderGen(context.Background(), a.keys.targetGen())
	if err != nil {
		return st, err
	}
	st.Left = left
	return st, nil
}

// errStorageLocked is a password set while the stored history is sealed
// under keys this run doesn't have.
var errStorageLocked = errors.New("the stored history is encrypted under a password kage didn't start with: " +
	"start it with that password (storage.password, storage.password_cmd or the keyring) to change it")

// setStoragePassword wraps the data keys for password, and saves password
// where the next start reads it (save); no stored text is rewritten. A first
// password gets a new data key; it, or one set while encryption is being
// turned off, seals new text from then on, and what is stored in the clear
// in the background.
//
// The keys are wrapped into the pending slot first, then the password is
// saved, then the pending slot becomes the current one. Cut short anywhere,
// the next start opens the keys with whichever password it reads: the old
// one opens the current slot, the new one the pending slot, and promotes it.
func setStoragePassword(ctx context.Context, q *storage.Queries, keys *storeKeys, password string, save func(string) error) error {
	storageKeyAdmin.Lock()
	defer storageKeyAdmin.Unlock()

	wrapped := keys.all()
	if len(wrapped) == 0 {
		gen, err := firstStorageKeyGen(ctx, q)
		if err != nil {
			return err
		}
		key, err := localstore.NewKey()
		if err != nil {
			return err
		}
		wrapped = map[int64][]byte{gen: key}
	}

	var w wrappingKey
	err := q.InTx(ctx, func(tx *storage.Queries) error {
		if err := tx.DeleteStorageKeySlot(ctx, pendingKeySlot); err != nil {
			return err
		}
		var err error
		w, err = wrapStorageKeys(ctx, tx, pendingKeySlot, password, wrapped)
		return err
	})
	if err != nil {
		return fmt.Errorf("storing the keys for the new password, nothing changed: %w", err)
	}
	if err := save(password); err != nil {
		if err := q.DeleteStorageKeySlot(ctx, pendingKeySlot); err != nil {
			slog.Warn("removing the keys wrapped for a password that wasn't saved", "err", err)
		}
		return fmt.Errorf("saving the new password, nothing changed: %w", err)
	}
	if err := promotePendingStorageKeys(ctx, q, wrapped); err != nil {
		// The new password is saved: the next start opens the pending
		// keys with it and promotes them. Until then no key is added.
		slog.Warn("switching to the new storage password, finished at the next start", "err", err)
		w = wrappingKey{}
	}
	keys.setWrapping(w)

	if keys.targetGen() == 0 {
		// A first password, or one set while turning encryption off:
		// seal from now on, and what is in the clear in the background.
		storageKeyGate.Lock()
		keys.set(wrapped, newestGen(wrapped))
		storageKeyGate.Unlock()
		startStorageJob(q, keys, save)
	}
	return nil
}

// firstStorageKeyGen is the generation of a first data key: one past any
// ever made, and only if nothing stored is sealed under keys that would be
// lost. Keys left from encryption turned off are of no use any more: the
// new password's replace them.
func firstStorageKeyGen(ctx context.Context, q *storage.Queries) (int64, error) {
	sealed, err := q.AnyStoredSealed(ctx)
	if err != nil {
		return 0, err
	}
	if sealed {
		return 0, errStorageLocked
	}
	st, err := q.GetStorageKeyState(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return 1, nil
	}
	if err != nil {
		return 0, err
	}
	return st.Lastgen + 1, nil
}

// errStillSealed is stored text left sealed when turning encryption off:
// text its key doesn't open, kept with the key and the password.
var errStillSealed = errors.New("some stored text doesn't decrypt, so it stays encrypted and the storage password is kept")

// turnOffStorageEncryption has new text stored in the clear, writes what is
// sealed back in the clear in batches (resealStored), then clears the saved
// password (save) and drops the data keys (finishTurningOff).
//
// Cut short anywhere, nothing is lost: until the password is cleared, the
// next start opens the keys with it and the storage job finishes turning
// encryption off; after, nothing is sealed any more.
func turnOffStorageEncryption(ctx context.Context, q *storage.Queries, keys *storeKeys, save func(string) error) error {
	if err := stopSealing(ctx, q, keys); err != nil {
		return fmt.Errorf("turning local storage encryption off, nothing changed: %w", err)
	}
	if err := resealStored(ctx, q, keys); err != nil {
		return fmt.Errorf("decrypting stored text, finished in the background at the next start: %w", err)
	}
	return finishTurningOff(ctx, q, keys, save)
}

// stopSealing has new text stored in the clear, the data keys kept to open
// what is sealed. With no keys, nothing sealed is fine: encryption is off.
func stopSealing(ctx context.Context, q *storage.Queries, keys *storeKeys) error {
	storageKeyAdmin.Lock()
	defer storageKeyAdmin.Unlock()

	all := keys.all()
	if len(all) == 0 {
		sealed, err := q.AnyStoredSealed(ctx)
		if err != nil {
			return err
		}
		if sealed {
			return errStorageLocked
		}
		return nil
	}

	storageKeyGate.Lock()
	defer storageKeyGate.Unlock()
	err := q.InTx(ctx, func(tx *storage.Queries) error {
		lastGen := newestGen(all)
		st, err := tx.GetStorageKeyState(ctx)
		switch {
		case err == nil:
			lastGen = max(lastGen, st.Lastgen)
		case !errors.Is(err, sql.ErrNoRows):
			return err
		}
		return tx.SetStorageKeyState(ctx, storage.SetStorageKeyStateParams{Target: 0, LastGen: lastGen})
	})
	if err != nil {
		return err
	}
	keys.set(all, 0)
	return nil
}

// finishTurningOff, once nothing stored is sealed while new text is stored
// in the clear, clears the saved password (save), then drops the data keys.
// It does nothing with no keys, or while there's a target generation: a
// password was set meanwhile.
func finishTurningOff(ctx context.Context, q *storage.Queries, keys *storeKeys, save func(string) error) error {
	storageKeyAdmin.Lock()
	defer storageKeyAdmin.Unlock()

	if keys.targetGen() != 0 || len(keys.all()) == 0 {
		return nil
	}
	sealed, err := q.AnyStoredSealed(ctx)
	if err != nil {
		return err
	}
	if sealed {
		return errStillSealed
	}
	// Cleared first: keys dropped with the password still saved would have
	// the next start seal everything under a new one.
	if err := save(""); err != nil {
		return fmt.Errorf("stored text is in the clear, but removing the saved storage password failed, retried at the next start: %w", err)
	}

	storageKeyGate.Lock()
	defer storageKeyGate.Unlock()
	err = q.InTx(ctx, func(tx *storage.Queries) error {
		for _, slot := range []string{currentKeySlot, pendingKeySlot} {
			if err := tx.DeleteStorageKeySlot(ctx, slot); err != nil {
				return err
			}
		}
		return tx.DeleteLocalKeySalt(ctx)
	})
	keys.set(nil, 0)
	keys.setWrapping(wrappingKey{})
	if err != nil {
		// Nothing is under them: the next start without a password drops
		// them (dropStaleStorageKeys).
		slog.Warn("dropping the storage keys after turning encryption off", "err", err)
	}
	return nil
}

// rotateStorageKey has new text sealed under a new data key, added to the
// current slot, and starts resealing what is stored under it in the
// background (startStorageJob, save as for it); it is the new key's
// generation. The old keys are dropped once nothing is under them. One
// transaction adds the key and makes it the target: cut short, either
// nothing changed or the next start reseals under it.
func rotateStorageKey(ctx context.Context, q *storage.Queries, keys *storeKeys, save func(string) error) (int64, error) {
	storageKeyAdmin.Lock()
	defer storageKeyAdmin.Unlock()

	all := keys.all()
	switch {
	case len(all) == 0:
		return 0, errors.New("local storage encryption is off: there's no key to rotate")
	case keys.targetGen() == 0:
		return 0, errors.New("local storage encryption is being turned off")
	}
	w := keys.wrapping()
	if w.key == nil {
		return 0, errors.New("a storage password change is unfinished: restart kage first")
	}
	key, err := localstore.NewKey()
	if err != nil {
		return 0, err
	}
	wrapped, err := localstore.WrapKey(w.key, key)
	if err != nil {
		return 0, err
	}

	storageKeyGate.Lock()
	defer storageKeyGate.Unlock()
	var gen int64
	err = q.InTx(ctx, func(tx *storage.Queries) error {
		salt, err := tx.GetStorageKeySlotSalt(ctx, currentKeySlot)
		if err != nil {
			return err
		}
		if !bytes.Equal(salt, w.salt) {
			return errors.New("the storage keys changed since kage started: restart it")
		}
		st, err := tx.GetStorageKeyState(ctx)
		if err != nil {
			return err
		}
		gen = max(st.Lastgen, newestGen(all)) + 1
		// What it holds was wrapped for a password never saved: the saved
		// one opened the current slot.
		if err := tx.DeleteStorageKeySlot(ctx, pendingKeySlot); err != nil {
			return err
		}
		if err := tx.AddStorageKey(ctx, storage.AddStorageKeyParams{Slot: currentKeySlot, KeyGen: gen, Wrapped: wrapped}); err != nil {
			return err
		}
		return tx.SetStorageKeyState(ctx, storage.SetStorageKeyStateParams{Target: gen, LastGen: gen})
	})
	if err != nil {
		return 0, fmt.Errorf("rotating the storage key, nothing changed: %w", err)
	}
	all[gen] = key
	keys.set(all, gen)
	startStorageJob(q, keys, save)
	return gen, nil
}

// storagePasswordSaver saves a storage password with persistStoragePassword.
func storagePasswordSaver(cfgPath string, useKeyring bool) func(string) error {
	return func(password string) error {
		_, err := persistStoragePassword(cfgPath, useKeyring, password)
		return err
	}
}

// persistStoragePassword saves password where ResolveStoragePassword reads
// it next: the OS keyring if useKeyring is on and it works, else
// config.toml's storage.password. Whatever config.toml set before is cleared,
// since it is read before the keyring. An empty password clears it
// everywhere. undo puts back what was there.
func persistStoragePassword(cfgPath string, useKeyring bool, password string) (undo func() error, err error) {
	before, err := config.StorageSettings(cfgPath)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", cfgPath, err)
	}
	var keyringBefore string
	var keyringHad, keyringChanged, configChanged bool
	if useKeyring {
		// Unreadable is as good as absent: ResolveStoragePassword won't
		// read it either.
		keyringBefore, keyringHad, _ = config.StorageKeyringPassword()
	}
	undo = func() error {
		var errs []error
		if keyringChanged {
			if keyringHad {
				errs = append(errs, config.SetStorageKeyringPassword(keyringBefore))
			} else {
				errs = append(errs, config.ClearStorageKeyringPassword())
			}
		}
		if configChanged {
			errs = append(errs, config.SetStorageSettings(cfgPath, before))
		}
		return errors.Join(errs...)
	}

	var after config.StorageConfig
	switch {
	case password == "":
		if keyringHad {
			if err := config.ClearStorageKeyringPassword(); err != nil {
				return nil, fmt.Errorf("removing the password from the keyring: %w", err)
			}
			keyringChanged = true
		}
	case useKeyring && config.SetStorageKeyringPassword(password) == nil:
		keyringChanged = true
	default:
		after.Password = password
	}
	if after != before {
		if err := config.SetStorageSettings(cfgPath, after); err != nil {
			return nil, errors.Join(fmt.Errorf("writing %s: %w", cfgPath, err), undo())
		}
		configChanged = true
	}
	return undo, nil
}
