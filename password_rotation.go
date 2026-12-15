package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/jim-ww/kage/config"
	"github.com/jim-ww/kage/crypto/localstore"
	"github.com/jim-ww/kage/storage"
)

// ChangeStoragePassword re-encrypts every locally-encrypted message body,
// draft and queued send under a new password, derived from a freshly
// generated salt, and saves the new password where the next launch reads
// it. An empty newPassword instead turns local storage encryption off: every
// row is decrypted and written back as plaintext, and the stored password is
// cleared. The ui layer confirms that with the user first (see
// ui/storage_password.go's confirmDisableStorageEncryption flow).
//
// The rows, the new salt and the saved password change together or not at
// all: the password is saved inside the re-encryption's transaction, before
// its commit, and put back as it was if the commit fails.
//
// Every session keeps the old key in memory, so once the rows are resealed
// the daemon exits, and the next launch derives the new key. Until then
// storageKeyGate stays locked: anything sealed now would be under the old key.
// The TUI already handles a dropped daemon connection with a "please restart
// kage" message.
func (a *adapter) ChangeStoragePassword(newPassword string) error {
	if a.db == nil || a.queries == nil {
		return fmt.Errorf("storage isn't available")
	}

	ctx := context.Background()
	var newKey, newSalt []byte
	if newPassword != "" {
		var err error
		newSalt, err = localstore.NewSalt()
		if err != nil {
			return fmt.Errorf("generating new salt: %w", err)
		}
		newKey = localstore.DeriveKey(newPassword, newSalt)
	}

	storageKeyGate.Lock()
	save := func() (func() error, error) {
		return persistStoragePassword(a.cfgPath, a.useKeyring, newPassword)
	}
	if err := rotateStorageKey(ctx, a.db, a.queries, a.keys.key(1), newKey, newSalt, save); err != nil {
		storageKeyGate.Unlock()
		return err
	}

	slog.Warn("local storage password changed; shutting down so the next launch uses it")
	go func() {
		// Lets the reply carrying this success reach the TUI before the
		// socket drops.
		time.Sleep(500 * time.Millisecond)
		a.db.Close()
		exitProcess(0)
	}()
	return nil
}

var exitProcess = os.Exit

// rotateStorageKey reseals every encrypted messages, chatDraft and outbox row
// from oldKey under newKey, and stores newSalt, in one transaction. A nil
// newKey turns encryption off: rows are written back as plaintext, and the
// salt, no longer read, is left as it is. save stores the new password; it
// runs before the commit, which a failed save prevents, and its undo runs if
// the commit fails.
func rotateStorageKey(ctx context.Context, db *sql.DB, queries *storage.Queries, oldKey, newKey, newSalt []byte, save func() (undo func() error, err error)) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("beginning transaction: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // no-op once Commit has succeeded

	qtx := queries.WithTx(tx)
	from, to := newStoreKeys(oldKey), newStoreKeys(newKey)
	reseal := func(t storedText) (storedText, error) {
		open, err := from.openText(t)
		if err != nil {
			return t, err
		}
		return to.sealTextUnder(to.targetGen(), open)
	}

	msgs, err := qtx.ListEncryptedMessageTexts(ctx)
	if err != nil {
		return fmt.Errorf("listing encrypted messages: %w", err)
	}
	for _, m := range msgs {
		text, err := reseal(storedText{body: m.Body, attachments: m.Ooburls, quote: m.Replyquotepreview, gen: m.Keygen})
		if err != nil {
			return fmt.Errorf("re-encrypting message %d: %w", m.ID, err)
		}
		if err := qtx.SetMessageTextByRowID(ctx, storage.SetMessageTextByRowIDParams{
			ID:                m.ID,
			Body:              text.body,
			OobUrls:           text.attachments,
			ReplyQuotePreview: text.quote,
			KeyGen:            text.gen,
		}); err != nil {
			return fmt.Errorf("saving re-encrypted message %d: %w", m.ID, err)
		}
	}

	drafts, err := qtx.ListEncryptedChatDrafts(ctx)
	if err != nil {
		return fmt.Errorf("listing encrypted drafts: %w", err)
	}
	for _, d := range drafts {
		text, err := reseal(storedText{body: sql.NullString{String: d.Body, Valid: true}, gen: d.Keygen})
		if err != nil {
			return fmt.Errorf("re-encrypting the draft for %s: %w", d.Rosterjid, err)
		}
		if err := qtx.SetChatDraft(ctx, storage.SetChatDraftParams{
			AccountJid: d.Accountjid,
			RosterJid:  d.Rosterjid,
			Body:       text.body.String,
			KeyGen:     text.gen,
		}); err != nil {
			return fmt.Errorf("saving the re-encrypted draft for %s: %w", d.Rosterjid, err)
		}
	}

	queued, err := qtx.ListEncryptedOutboxTexts(ctx)
	if err != nil {
		return fmt.Errorf("listing encrypted queued messages: %w", err)
	}
	for _, q := range queued {
		text, err := reseal(storedText{body: sql.NullString{String: q.Body, Valid: true}, attachments: q.Ooburls, quote: q.Quotedbody, gen: q.Keygen})
		if err != nil {
			return fmt.Errorf("re-encrypting queued message %d: %w", q.ID, err)
		}
		if err := qtx.SetOutboxTextByID(ctx, storage.SetOutboxTextByIDParams{
			ID:         q.ID,
			Body:       text.body.String,
			OobUrls:    text.attachments,
			QuotedBody: text.quote,
			KeyGen:     text.gen,
		}); err != nil {
			return fmt.Errorf("saving re-encrypted queued message %d: %w", q.ID, err)
		}
	}

	if newKey != nil {
		if err := qtx.SetLocalKeySalt(ctx, newSalt); err != nil {
			return fmt.Errorf("saving new salt: %w", err)
		}
	}

	undo, err := save()
	if err != nil {
		return fmt.Errorf("saving the new password, nothing changed: %w", err)
	}
	if err := tx.Commit(); err != nil {
		if undoErr := undo(); undoErr != nil {
			return fmt.Errorf("committing (%w), and putting the old password back failed (%v): the old password still opens the history, set it in config.toml", err, undoErr)
		}
		return fmt.Errorf("committing, nothing changed: %w", err)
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
