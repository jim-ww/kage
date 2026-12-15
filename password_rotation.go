package main

import (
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
	save := func(password string) error {
		_, err := persistStoragePassword(a.cfgPath, a.useKeyring, password)
		return err
	}
	ctx := context.Background()
	if newPassword == "" {
		return turnOffStorageEncryption(ctx, a.queries, a.keys, save)
	}
	return setStoragePassword(ctx, a.queries, a.keys, newPassword, save)
}

// errStorageLocked is a password set while the stored history is sealed
// under keys this run doesn't have.
var errStorageLocked = errors.New("the stored history is encrypted under a password kage didn't start with: " +
	"start it with that password (storage.password, storage.password_cmd or the keyring) to change it")

// setStoragePassword wraps the data keys for password, and saves password
// where the next start reads it (save); no stored text is rewritten. A first
// password gets a new data key, sealing new text from then on and what is
// stored in the clear in the background.
//
// The keys are wrapped into the pending slot first, then the password is
// saved, then the pending slot becomes the current one. Cut short anywhere,
// the next start opens the keys with whichever password it reads: the old
// one opens the current slot, the new one the pending slot, and promotes it.
func setStoragePassword(ctx context.Context, q *storage.Queries, keys *storeKeys, password string, save func(string) error) error {
	storageKeyAdmin.Lock()
	defer storageKeyAdmin.Unlock()

	wrapped := keys.all()
	var firstGen int64
	if len(wrapped) == 0 {
		gen, err := firstStorageKeyGen(ctx, q)
		if err != nil {
			return err
		}
		key, err := localstore.NewKey()
		if err != nil {
			return err
		}
		firstGen, wrapped = gen, map[int64][]byte{gen: key}
	}

	err := q.InTx(ctx, func(tx *storage.Queries) error {
		if err := tx.DeleteStorageKeySlot(ctx, pendingKeySlot); err != nil {
			return err
		}
		return wrapStorageKeys(ctx, tx, pendingKeySlot, password, wrapped)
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
		// keys with it and promotes them.
		slog.Warn("switching to the new storage password, finished at the next start", "err", err)
	}

	if firstGen != 0 {
		storageKeyGate.Lock()
		keys.set(wrapped, firstGen)
		storageKeyGate.Unlock()
		go func() {
			if err := sealStoredInTheClear(ctx, q, keys); err != nil {
				slog.Warn("encrypting what is stored in the clear, retried at the next start", "err", err)
			}
		}()
	}
	return nil
}

// firstStorageKeyGen is the generation of a first data key: one past any
// ever made, and only if nothing stored is sealed under keys that would be
// lost.
func firstStorageKeyGen(ctx context.Context, q *storage.Queries) (int64, error) {
	_, err := q.GetStorageKeySlotSalt(ctx, currentKeySlot)
	if err == nil {
		return 0, errStorageLocked
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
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

// turnOffStorageEncryption writes every sealed row back in the clear and
// drops the data keys, in one transaction, then clears the saved password
// (save). Holding storageKeyGate throughout, nothing is sealed meanwhile.
func turnOffStorageEncryption(ctx context.Context, q *storage.Queries, keys *storeKeys, save func(string) error) error {
	storageKeyAdmin.Lock()
	defer storageKeyAdmin.Unlock()

	storageKeyGate.Lock()
	err := q.InTx(ctx, func(tx *storage.Queries) error {
		if err := unsealStored(ctx, tx, keys); err != nil {
			return err
		}
		for _, slot := range []string{currentKeySlot, pendingKeySlot} {
			if err := tx.DeleteStorageKeySlot(ctx, slot); err != nil {
				return err
			}
		}
		var lastGen int64
		st, err := tx.GetStorageKeyState(ctx)
		switch {
		case err == nil:
			lastGen = st.Lastgen
		case !errors.Is(err, sql.ErrNoRows):
			return err
		}
		if err := tx.SetStorageKeyState(ctx, storage.SetStorageKeyStateParams{Target: 0, LastGen: lastGen}); err != nil {
			return err
		}
		return tx.DeleteLocalKeySalt(ctx)
	})
	if err == nil {
		keys.set(nil, 0)
	}
	storageKeyGate.Unlock()
	if err != nil {
		return fmt.Errorf("turning local storage encryption off, nothing changed: %w", err)
	}

	if err := save(""); err != nil {
		return fmt.Errorf("local storage encryption is off, but removing the saved password failed, so the next start turns it back on: %w", err)
	}
	return nil
}

// unsealStored writes every sealed messages, chatDraft and outbox row back
// in the clear.
func unsealStored(ctx context.Context, tx *storage.Queries, keys *storeKeys) error {
	msgs, err := tx.ListEncryptedMessageTexts(ctx)
	if err != nil {
		return fmt.Errorf("listing encrypted messages: %w", err)
	}
	for _, m := range msgs {
		text, err := keys.openText(storedText{body: m.Body, attachments: m.Ooburls, quote: m.Replyquotepreview, gen: m.Keygen})
		if err != nil {
			return fmt.Errorf("decrypting message %d: %w", m.ID, err)
		}
		if err := tx.SetMessageTextByRowID(ctx, storage.SetMessageTextByRowIDParams{
			ID: m.ID, Body: text.body, OobUrls: text.attachments, ReplyQuotePreview: text.quote,
		}); err != nil {
			return fmt.Errorf("saving decrypted message %d: %w", m.ID, err)
		}
	}

	drafts, err := tx.ListEncryptedChatDrafts(ctx)
	if err != nil {
		return fmt.Errorf("listing encrypted drafts: %w", err)
	}
	for _, d := range drafts {
		body, err := keys.open(d.Keygen, d.Body)
		if err != nil {
			return fmt.Errorf("decrypting the draft for %s: %w", d.Rosterjid, err)
		}
		if err := tx.SetChatDraft(ctx, storage.SetChatDraftParams{
			AccountJid: d.Accountjid, RosterJid: d.Rosterjid, Body: body,
		}); err != nil {
			return fmt.Errorf("saving the decrypted draft for %s: %w", d.Rosterjid, err)
		}
	}

	queued, err := tx.ListEncryptedOutboxTexts(ctx)
	if err != nil {
		return fmt.Errorf("listing encrypted queued messages: %w", err)
	}
	for _, o := range queued {
		text, err := keys.openText(storedText{body: sql.NullString{String: o.Body, Valid: true}, attachments: o.Ooburls, quote: o.Quotedbody, gen: o.Keygen})
		if err != nil {
			return fmt.Errorf("decrypting queued message %d: %w", o.ID, err)
		}
		if err := tx.SetOutboxTextByID(ctx, storage.SetOutboxTextByIDParams{
			ID: o.ID, Body: text.body.String, OobUrls: text.attachments, QuotedBody: text.quote,
		}); err != nil {
			return fmt.Errorf("saving decrypted queued message %d: %w", o.ID, err)
		}
	}
	return nil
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
