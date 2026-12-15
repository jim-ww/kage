package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"

	"github.com/jim-ww/kage/config"
	"github.com/jim-ww/kage/crypto/localstore"
	"github.com/jim-ww/kage/storage"
)

// The slots of storageKeySlots: the data keys wrapped for the saved
// password, and for a new one while it is being saved.
const (
	currentKeySlot = "current"
	pendingKeySlot = "pending"
)

// errWrongStoragePassword is a storage password that opens none of the
// stored keys. Going on with it would store new messages under a key the
// rest of the history isn't under.
var errWrongStoragePassword = errors.New("the local storage password doesn't open the stored history: " +
	"start kage with the password it last ran with (storage.password, storage.password_cmd or the keyring), " +
	"then set the one you want under Storage password in the account menu")

// loadLocalKey resolves the local storage password (config.ResolveStoragePassword:
// password_cmd, then plaintext config, then OS keyring) and opens the data
// keys private text is sealed under at rest, shared by every account: random
// keys stored only wrapped under one derived from the password (see
// openStorageKeys). With no password configured there are none, not an
// error: text is then stored in the clear. A configured-but-failing
// password_cmd, or a password that opens nothing stored, is a real error.
// Bringing what is stored under the keys (resealStored) is not: a start that
// can't write gets the keys and retries next time.
func loadLocalKey(cfg config.StorageConfig, useKeyring bool, queries *storage.Queries) (*storeKeys, error) {
	keys, err := openLocalKey(cfg, useKeyring, queries)
	if err != nil {
		return nil, err
	}
	if err := resealStored(context.Background(), queries, keys); err != nil {
		slog.Warn("resealing stored text, retried at the next start", "err", err)
	}
	return keys, nil
}

// openLocalKey is loadLocalKey leaving what is stored as it is, for the
// daemon to reseal in the background (startStorageJob).
func openLocalKey(cfg config.StorageConfig, useKeyring bool, queries *storage.Queries) (*storeKeys, error) {
	return resolveStorageKeys(cfg, useKeyring, queries, true)
}

// readLocalKey is loadLocalKey writing nothing to queries, for reading alone.
func readLocalKey(cfg config.StorageConfig, useKeyring bool, queries *storage.Queries) (*storeKeys, error) {
	return resolveStorageKeys(cfg, useKeyring, queries, false)
}

func resolveStorageKeys(cfg config.StorageConfig, useKeyring bool, queries *storage.Queries, write bool) (*storeKeys, error) {
	password, configured, err := config.ResolveStoragePassword(cfg, useKeyring)
	if err != nil {
		return nil, fmt.Errorf("resolving local storage password: %w", err)
	}
	if !configured {
		if write {
			if err := dropStaleStorageKeys(context.Background(), queries); err != nil {
				slog.Warn("dropping storage keys left from turning encryption off", "err", err)
			}
		}
		return newStoreKeys(nil), nil
	}
	return openStorageKeys(context.Background(), queries, password, write)
}

// dropStaleStorageKeys drops the current storage keys when nothing is
// sealed and new text is stored in the clear: left by encryption turned off
// with the password cleared, they're of no use, and a password set by hand
// next would be refused for not opening them. A pending slot is left for the
// password change it may be part of.
func dropStaleStorageKeys(ctx context.Context, q *storage.Queries) error {
	return q.InTx(ctx, func(tx *storage.Queries) error {
		if _, err := tx.GetStorageKeySlotSalt(ctx, currentKeySlot); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil
			}
			return err
		}
		st, err := tx.GetStorageKeyState(ctx)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil || st.Target != 0 {
			return err
		}
		sealed, err := tx.AnyStoredSealed(ctx)
		if err != nil || sealed {
			return err
		}
		return tx.DeleteStorageKeySlot(ctx, currentKeySlot)
	})
}

// openStorageKeys is the data keys password opens. They are tried in the
// current slot, then in the pending one, which a password change fills
// before saving the new password and promotes once it has: if the pending
// keys open, the new password was saved and the change is finished here. A
// database with neither, from before data keys were wrapped or never
// encrypted, gets its first one. write false finds the keys alone, writing
// nothing.
func openStorageKeys(ctx context.Context, q *storage.Queries, password string, write bool) (*storeKeys, error) {
	keys, w, err := unwrapStorageKeys(ctx, q, currentKeySlot, password)
	if err == nil {
		// A pending slot left beside it is a change whose password was never
		// saved; the next change replaces it.
		return storageKeysAt(ctx, q, keys, w)
	}
	noCurrent := errors.Is(err, sql.ErrNoRows)
	if !noCurrent && !errors.Is(err, errWrongStoragePassword) {
		return nil, err
	}

	keys, w, err = unwrapStorageKeys(ctx, q, pendingKeySlot, password)
	if err == nil {
		if !write {
			// Not promoted: no key is added to the current slot.
			w = wrappingKey{}
		} else if err := promotePendingStorageKeys(ctx, q, keys); err != nil {
			return nil, fmt.Errorf("finishing a password change: %w", err)
		}
		return storageKeysAt(ctx, q, keys, w)
	}
	if !errors.Is(err, sql.ErrNoRows) && !errors.Is(err, errWrongStoragePassword) {
		return nil, err
	}
	if !noCurrent {
		return nil, errWrongStoragePassword
	}
	return firstStorageKey(ctx, q, password, write)
}

// unwrapStorageKeys is slot's data keys, unwrapped with password, and the
// key they're wrapped under: sql.ErrNoRows for no such slot,
// errWrongStoragePassword if password doesn't open them.
func unwrapStorageKeys(ctx context.Context, q *storage.Queries, slot, password string) (map[int64][]byte, wrappingKey, error) {
	salt, err := q.GetStorageKeySlotSalt(ctx, slot)
	if err != nil {
		return nil, wrappingKey{}, err
	}
	wrapped, err := q.ListStorageKeys(ctx, slot)
	if err != nil {
		return nil, wrappingKey{}, fmt.Errorf("reading the %s storage keys: %w", slot, err)
	}
	if len(wrapped) == 0 {
		return nil, wrappingKey{}, fmt.Errorf("the %s storage key slot holds no keys", slot)
	}
	w := wrappingKey{salt: salt, key: localstore.DeriveKey(password, salt)}
	keys := make(map[int64][]byte, len(wrapped))
	for _, k := range wrapped {
		key, err := localstore.UnwrapKey(w.key, k.Wrapped)
		if err != nil {
			return nil, wrappingKey{}, errWrongStoragePassword
		}
		keys[k.Keygen] = key
	}
	return keys, w, nil
}

// storageKeysAt is keys, sealing under the stored target generation, with
// the current slot's wrapping key w.
func storageKeysAt(ctx context.Context, q *storage.Queries, keys map[int64][]byte, w wrappingKey) (*storeKeys, error) {
	target := newestGen(keys)
	st, err := q.GetStorageKeyState(ctx)
	switch {
	case err == nil:
		target = st.Target
	case !errors.Is(err, sql.ErrNoRows):
		return nil, fmt.Errorf("reading the storage key state: %w", err)
	}
	if target != 0 && keys[target] == nil {
		return nil, fmt.Errorf("storage key generation %d, the one new text is sealed under, is missing", target)
	}
	k := newStoreKeys(nil)
	k.set(keys, target)
	k.setWrapping(w)
	return k, nil
}

func newestGen(keys map[int64][]byte) int64 {
	var newest int64
	for gen := range keys {
		newest = max(newest, gen)
	}
	return newest
}

var errNoPendingStorageKeys = errors.New("no pending storage keys to promote")

// promotePendingStorageKeys makes the pending slot, which keys came from,
// the current one; with no pending slot, it changes nothing. A first password
// (no key state yet, or target 0 since encryption was turned off) seals from
// then on under its key's generation.
func promotePendingStorageKeys(ctx context.Context, q *storage.Queries, keys map[int64][]byte) error {
	return q.InTx(ctx, func(tx *storage.Queries) error {
		if err := tx.DeleteStorageKeySlot(ctx, currentKeySlot); err != nil {
			return err
		}
		promoted, err := tx.PromotePendingStorageKeys(ctx)
		if err != nil {
			return err
		}
		if promoted == 0 {
			return errNoPendingStorageKeys
		}
		st, err := tx.GetStorageKeyState(ctx)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if st.Target != 0 {
			return nil
		}
		gen := newestGen(keys)
		return tx.SetStorageKeyState(ctx, storage.SetStorageKeyStateParams{Target: gen, LastGen: max(st.Lastgen, gen)})
	})
}

// firstStorageKey is the first data key of a database that has no wrapped
// keys. One from before they were wrapped has its rows under the key
// derived from the password and localKeySalt: that key becomes data key 1,
// and localKeySalt goes, so that a password changed later can't derive it
// any more. Otherwise a random key is made, of a generation never used; rows sealed with no key to open
// them mean the password isn't the one they were sealed with.
func firstStorageKey(ctx context.Context, q *storage.Queries, password string, write bool) (*storeKeys, error) {
	var key []byte
	gen := int64(1) // what rows sealed under a derived key are under
	legacySalt, err := q.GetLocalKeySalt(ctx)
	switch {
	case err == nil:
		key = localstore.DeriveKey(password, legacySalt)
		if err := checkLegacyKey(ctx, q, key); err != nil {
			return nil, err
		}
	case errors.Is(err, sql.ErrNoRows):
		gen, err = firstStorageKeyGen(ctx, q)
		if errors.Is(err, errStorageLocked) {
			return nil, errWrongStoragePassword
		}
		if err != nil {
			return nil, fmt.Errorf("reading stored messages: %w", err)
		}
		if !write {
			// Nothing is sealed, and nothing will be.
			return newStoreKeys(nil), nil
		}
		if key, err = localstore.NewKey(); err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("reading local storage salt: %w", err)
	}

	keys := map[int64][]byte{gen: key}
	var w wrappingKey
	if write {
		err := q.InTx(ctx, func(tx *storage.Queries) error {
			var err error
			if w, err = wrapStorageKeys(ctx, tx, currentKeySlot, password, keys); err != nil {
				return err
			}
			if err := tx.SetStorageKeyState(ctx, storage.SetStorageKeyStateParams{Target: gen, LastGen: gen}); err != nil {
				return err
			}
			return tx.DeleteLocalKeySalt(ctx)
		})
		if err != nil {
			return nil, fmt.Errorf("storing the storage key: %w", err)
		}
	}
	k := newStoreKeys(nil)
	k.set(keys, gen)
	k.setWrapping(w)
	return k, nil
}

// wrappingKey is what a slot's data keys are wrapped under: derived from the
// password and the slot's salt.
type wrappingKey struct {
	salt, key []byte
}

// wrapStorageKeys stores keys in slot, wrapped under a key derived from
// password and a new salt, which it is.
func wrapStorageKeys(ctx context.Context, tx *storage.Queries, slot, password string, keys map[int64][]byte) (wrappingKey, error) {
	salt, err := localstore.NewSalt()
	if err != nil {
		return wrappingKey{}, err
	}
	if err := tx.CreateStorageKeySlot(ctx, storage.CreateStorageKeySlotParams{Slot: slot, Salt: salt}); err != nil {
		return wrappingKey{}, err
	}
	w := wrappingKey{salt: salt, key: localstore.DeriveKey(password, salt)}
	for gen, key := range keys {
		wrapped, err := localstore.WrapKey(w.key, key)
		if err != nil {
			return wrappingKey{}, err
		}
		if err := tx.AddStorageKey(ctx, storage.AddStorageKeyParams{Slot: slot, KeyGen: gen, Wrapped: wrapped}); err != nil {
			return wrappingKey{}, err
		}
	}
	return w, nil
}

// legacyKeySamples is how many of the newest encrypted messages a key derived
// the way it was before data keys were wrapped is tried on: any one opening
// is enough, so a damaged row doesn't lock the history.
const legacyKeySamples = 8

// checkLegacyKey fails with errWrongStoragePassword unless key opens one of
// the newest encrypted messages, drafts or queued sends, or there are none.
func checkLegacyKey(ctx context.Context, queries *storage.Queries, key []byte) error {
	var sealed []string
	msgs, err := queries.NewestEncryptedMessageBodies(ctx, legacyKeySamples)
	if err != nil {
		return fmt.Errorf("reading stored messages: %w", err)
	}
	for _, m := range msgs {
		if m.Keygen == 1 {
			sealed = append(sealed, m.Body.String)
		}
	}
	drafts, err := queries.ListEncryptedChatDrafts(ctx)
	if err != nil {
		return fmt.Errorf("reading stored drafts: %w", err)
	}
	for _, d := range drafts {
		if d.Keygen == 1 {
			sealed = append(sealed, d.Body)
		}
	}
	queued, err := queries.ListEncryptedOutboxTexts(ctx)
	if err != nil {
		return fmt.Errorf("reading queued messages: %w", err)
	}
	for _, q := range queued {
		if q.Keygen == 1 {
			sealed = append(sealed, q.Body)
		}
	}

	if len(sealed) == 0 {
		return nil
	}
	for _, s := range sealed {
		if _, err := localstore.Open(key, s); err == nil {
			return nil
		}
	}
	return errWrongStoragePassword
}
