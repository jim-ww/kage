package main

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/jim-ww/kage/config"
)

// encryptForStorage is sealForStore for a message row's body, for tests that
// store rows by hand.
func encryptForStorage(s *accountSession, plaintext string) (body sql.NullString, gen int64, stored func()) {
	ct, gen, stored := sealForStore(s.keys, plaintext)
	return sql.NullString{String: ct, Valid: true}, gen, stored
}

// A write cut short by a panic, recovered, leaves storageKeyGate free once
// its release is deferred, and the release it then skips or repeats is
// harmless.
func TestSealingReleasesTheGateDespiteAPanic(t *testing.T) {
	func() {
		defer func() { recover() }()
		_, stored := sealTextForStore(newStoreKeys(newTestKey(1)), "body", nil, "")
		defer stored()
		panic("writing it")
	}()
	_, _, stored := sealForStore(newStoreKeys(nil), "draft")
	stored()
	stored()

	locked := make(chan struct{})
	go func() {
		storageKeyGate.Lock()
		storageKeyGate.Unlock()
		close(locked)
	}()
	select {
	case <-locked:
	case <-time.After(2 * time.Second):
		t.Fatal("storageKeyGate is still held")
	}
}

// Once attachment URLs and quotes are sealed with their bodies, one that
// doesn't open is damaged: an error, not ciphertext shown as a link.
func TestADamagedAttachmentURLIsNotShownOnceExtrasAreSealed(t *testing.T) {
	_, q, keys := twoKeyStore(t)
	body, err := keys.sealUnder(1, "look")
	if err != nil {
		t.Fatal(err)
	}
	sealedElsewhere, err := newStoreKeys(newTestKey(9)).sealUnder(1, "https://x/f")
	if err != nil {
		t.Fatal(err)
	}
	row := storedText{body: sql.NullString{String: body, Valid: true}, attachments: sql.NullString{String: sealedElsewhere, Valid: true}, gen: 1}

	// Before: what doesn't open is left from when they were in the clear.
	if got, err := keys.openText(row); err != nil || got.attachments.String != sealedElsewhere {
		t.Fatalf("before sealing extras: %+v, %v", got, err)
	}
	if err := sealExtrasOnce(context.Background(), q, keys); err != nil {
		t.Fatal(err)
	}
	if got, err := keys.openText(row); err == nil {
		t.Fatalf("a damaged attachment URL opened to %+v", got)
	}
	reopened, err := openLocalKey(config.StorageConfig{Password: "pw"}, false, q)
	if err != nil {
		t.Fatal(err)
	}
	if err := resealStored(context.Background(), q, reopened); err != nil {
		t.Fatal(err)
	}
	if _, err := reopened.openText(row); err == nil {
		t.Fatal("a later start took the damaged attachment URL for one in the clear")
	}
}
