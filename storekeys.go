package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"

	"github.com/jim-ww/kage/crypto/localstore"
	"github.com/jim-ww/kage/storage"
)

// storeKeys are the local storage keys (crypto/localstore) private text is
// sealed under at rest, by generation: a row's keyGen names the key its text
// is sealed under, 0 meaning it's in the clear. New text is sealed under
// target. With no keys, or a nil *storeKeys, text is stored in the clear.
// The daemon holds one for its whole run, changed in place (set) when the
// storage password is set.
type storeKeys struct {
	mu     sync.RWMutex
	keys   map[int64][]byte
	target int64
	wrap   wrappingKey // the current slot's, for adding a key to it; none if unknown

	// extrasSealed is set once sealExtrasOnce has run: from then on a row's
	// attachment URLs and quote are sealed with its body, never in the clear.
	extrasSealed atomic.Bool
}

// newStoreKeys holds key as generation 1, the one new text is sealed under;
// none for a nil key.
func newStoreKeys(key []byte) *storeKeys {
	if key == nil {
		return &storeKeys{}
	}
	return &storeKeys{keys: map[int64][]byte{1: key}, target: 1}
}

// all is a copy of k's keys, by generation.
func (k *storeKeys) all() map[int64][]byte {
	out := map[int64][]byte{}
	if k == nil {
		return out
	}
	k.mu.RLock()
	defer k.mu.RUnlock()
	for gen, key := range k.keys {
		out[gen] = key
	}
	return out
}

// set replaces k's keys and target. The caller holds storageKeyGate for
// writing: nothing may be sealed meanwhile under what it replaces.
func (k *storeKeys) set(keys map[int64][]byte, target int64) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.keys, k.target = keys, target
}

// setWrapping records w as what the current slot's keys are wrapped under.
func (k *storeKeys) setWrapping(w wrappingKey) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.wrap = w
}

// wrapping is what the current slot's keys are wrapped under; a nil key if
// unknown.
func (k *storeKeys) wrapping() wrappingKey {
	k.mu.RLock()
	defer k.mu.RUnlock()
	return k.wrap
}

// key is generation gen's key, nil if there's none.
func (k *storeKeys) key(gen int64) []byte {
	if k == nil {
		return nil
	}
	k.mu.RLock()
	defer k.mu.RUnlock()
	return k.keys[gen]
}

// targetGen is the generation new text is sealed under, 0 for the clear.
func (k *storeKeys) targetGen() int64 {
	if k == nil {
		return 0
	}
	k.mu.RLock()
	defer k.mu.RUnlock()
	return k.target
}

var errNoStorageKey = errors.New("stored encrypted, but no local storage password is available")

// sealUnder is plaintext sealed under generation gen, as it is for gen 0.
func (k *storeKeys) sealUnder(gen int64, plaintext string) (string, error) {
	if gen == 0 {
		return plaintext, nil
	}
	key := k.key(gen)
	if key == nil {
		return "", fmt.Errorf("sealing under key generation %d: %w", gen, errNoStorageKey)
	}
	return localstore.Seal(key, plaintext)
}

// open is v, sealed under generation gen, in the clear.
func (k *storeKeys) open(gen int64, v string) (string, error) {
	if gen == 0 {
		return v, nil
	}
	key := k.key(gen)
	if key == nil {
		return "", errNoStorageKey
	}
	return localstore.Open(key, v)
}

// storedText is what of a stored message or queued send is private: its
// body, attachment URLs (an aesgcm one carries its file's key) and quoted
// text. All are sealed under key generation gen, 0 being the clear.
type storedText struct {
	body, attachments, quote sql.NullString
	gen                      int64
}

func plainText(body string, attachments []string, quote string) storedText {
	return storedText{body: sql.NullString{String: body, Valid: true}, attachments: joinOOBURLs(attachments), quote: nullString(quote)}
}

// sealTextUnder is t, in the clear, sealed under generation gen. An empty
// attachments or quote stays empty, so a query can still tell the rows that
// have one.
func (k *storeKeys) sealTextUnder(gen int64, t storedText) (storedText, error) {
	if gen == 0 {
		return t, nil
	}
	body, err := k.sealUnder(gen, t.body.String)
	if err != nil {
		return t, err
	}
	out := storedText{body: sql.NullString{String: body, Valid: t.body.Valid}, gen: gen}
	if out.attachments, err = k.sealOptional(gen, t.attachments); err != nil {
		return t, err
	}
	if out.quote, err = k.sealOptional(gen, t.quote); err != nil {
		return t, err
	}
	return out, nil
}

// openText is t in the clear.
func (k *storeKeys) openText(t storedText) (storedText, error) {
	if t.gen == 0 {
		return t, nil
	}
	body, err := k.open(t.gen, t.body.String)
	if err != nil {
		return t, err
	}
	out := storedText{body: sql.NullString{String: body, Valid: t.body.Valid}}
	if out.attachments, err = k.openOptional(t.gen, t.attachments); err != nil {
		return t, err
	}
	if out.quote, err = k.openOptional(t.gen, t.quote); err != nil {
		return t, err
	}
	return out, nil
}

func (k *storeKeys) sealOptional(gen int64, v sql.NullString) (sql.NullString, error) {
	if v.String == "" {
		return v, nil
	}
	ct, err := k.sealUnder(gen, v.String)
	return sql.NullString{String: ct, Valid: true}, err
}

// openOptional is sealOptional's reverse. Until sealExtrasOnce has run, a
// value of a row under gen that its key doesn't open is in the clear, left
// from before they were sealed; after, it's damaged, and an error rather
// than shown as what it would be in the clear.
func (k *storeKeys) openOptional(gen int64, v sql.NullString) (sql.NullString, error) {
	if v.String == "" || gen == 0 {
		return v, nil
	}
	pt, err := k.open(gen, v.String)
	if errors.Is(err, errNoStorageKey) || err != nil && k.extrasSealed.Load() {
		return v, err
	}
	if err != nil {
		return v, nil
	}
	return sql.NullString{String: pt, Valid: true}, nil
}

// storageKeyGate is held for reading from sealing private text until it is
// stored, and for writing by whatever reseals stored rows: nothing sealed
// under a key may land after the rows under it are resealed.
var storageKeyGate sync.RWMutex

// sealForStore is plaintext sealed under k's target generation, holding
// storageKeyGate; stored releases it and must be called once the text is
// written, or not, but never skipped: in code a recover keeps running,
// deferred too, since a lock left held stops every later key change and,
// behind it, every write. Calling it again does nothing. If sealing fails
// it's in the clear.
func sealForStore(k *storeKeys, plaintext string) (body string, gen int64, stored func()) {
	storageKeyGate.RLock()
	stored = sync.OnceFunc(storageKeyGate.RUnlock)
	gen = k.targetGen()
	body, err := k.sealUnder(gen, plaintext)
	if err != nil {
		slog.Warn("encrypting for storage", "err", err)
		return plaintext, 0, stored
	}
	return body, gen, stored
}

// sealTextForStore is sealForStore for a whole storedText.
func sealTextForStore(k *storeKeys, body string, attachments []string, quote string) (storedText, func()) {
	storageKeyGate.RLock()
	stored := sync.OnceFunc(storageKeyGate.RUnlock)
	t := plainText(body, attachments, quote)
	sealed, err := k.sealTextUnder(k.targetGen(), t)
	if err != nil {
		slog.Warn("encrypting for storage", "err", err)
		return t, stored
	}
	return sealed, stored
}

// correctionTries bounds how often a correction is retried on a row resealed
// under another key generation between reading it and writing it.
const correctionTries = 5

// correctMessageBody writes body as the corrected body of the message p
// names, sealed under the key generation its row is under so that it stays
// with its attachment URLs and quote. A row resealed meanwhile is read
// again. It returns how many rows it changed: 0 for a message that isn't
// stored.
func correctMessageBody(ctx context.Context, k *storeKeys, db *storage.Queries, p storage.UpdateMessageBodyByIDParams, body string) (int64, error) {
	storageKeyGate.RLock()
	defer storageKeyGate.RUnlock()
	for range correctionTries {
		gen, err := db.MessageKeyGenByID(ctx, storage.MessageKeyGenByIDParams{
			AccountJid: p.AccountJid, IDAttr: p.IDAttr, RosterJid: p.RosterJid, Sent: p.Sent,
		})
		if errors.Is(err, sql.ErrNoRows) {
			return 0, nil
		}
		if err != nil {
			return 0, err
		}
		sealed, err := k.sealUnder(gen, body)
		if err != nil {
			return 0, err
		}
		p.Body, p.KeyGen = sql.NullString{String: sealed, Valid: true}, gen
		n, err := db.UpdateMessageBodyByID(ctx, p)
		if err != nil || n > 0 {
			return n, err
		}
	}
	return 0, errResealedMeanwhile
}

var errResealedMeanwhile = errors.New("the message kept being resealed under another storage key")

// updateMessageBodyByRowID is correctMessageBody for the row id, its body
// unstyled or not (XEP-0393), and from untrusted, "" if there's no doubt
// (see ui.Message.UntrustedKey).
func updateMessageBodyByRowID(ctx context.Context, k *storeKeys, db *storage.Queries, id int64, body string, unstyled bool, untrusted string) error {
	storageKeyGate.RLock()
	defer storageKeyGate.RUnlock()
	for range correctionTries {
		gen, err := db.MessageKeyGenByRowID(ctx, id)
		if err != nil {
			return err
		}
		sealed, err := k.sealUnder(gen, body)
		if err != nil {
			return err
		}
		n, err := db.UpdateMessageBodyByRowID(ctx, storage.UpdateMessageBodyByRowIDParams{
			ID: id, Body: sql.NullString{String: sealed, Valid: true}, Unstyled: unstyled, UntrustedKey: nullString(untrusted), KeyGen: gen,
		})
		if err != nil || n > 0 {
			return err
		}
	}
	return errResealedMeanwhile
}

// omemoSealer seals the OMEMO secrets a crypto/omemo Store keeps at rest
// under k, as stored text is: under its target generation, holding
// storageKeyGate until written.
type omemoSealer struct{ keys *storeKeys }

func (o omemoSealer) Seal(plain []byte) ([]byte, int64, func()) {
	sealed, gen, stored := sealForStore(o.keys, string(plain))
	return []byte(sealed), gen, stored
}

func (o omemoSealer) Open(sealed []byte, gen int64) ([]byte, error) {
	plain, err := o.keys.open(gen, string(sealed))
	if err != nil {
		return nil, err
	}
	return []byte(plain), nil
}
