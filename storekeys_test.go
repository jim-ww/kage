package main

import (
	"database/sql"
	"testing"
	"time"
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
