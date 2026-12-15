package main

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"testing"

	omemolib "github.com/jim-ww/omemo-go"

	kageomemo "github.com/jim-ww/kage/crypto/omemo"
	"github.com/jim-ww/kage/storage"
)

// testOmemo is what storeTestOmemo stored: an identity, its signed prekey,
// a pool of one-time prekeys, and sessions, read back through a store.
type testOmemo struct {
	identity []byte
	sessions int
}

const testOmemoJID = "me@example.com"

func testSessionDevice(i int) omemolib.Device {
	return omemolib.Device{JID: "bob@example.com", ID: omemolib.DeviceID(1000 + i)}
}

// storeTestOmemo stores an OMEMO identity with its prekeys, and sessions
// with n devices, sealed under keys' target.
func storeTestOmemo(t *testing.T, q *storage.Queries, keys *storeKeys, sessions int) testOmemo {
	t.Helper()
	ctx := context.Background()
	store := kageomemo.NewStore(q, testOmemoJID, omemolib.ProtocolV2, omemoSealer{keys})
	if err := omemolib.InitIdentity(ctx, store, testOmemoJID, 4242, omemolib.ProtocolV2); err != nil {
		t.Fatal(err)
	}
	for i := range sessions {
		if err := store.PutSession(ctx, testSessionDevice(i), fmt.Appendf(nil, "session %d", i)); err != nil {
			t.Fatal(err)
		}
	}
	identity, err := store.IdentityKeyPair(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return testOmemo{identity: identity, sessions: sessions}
}

// assertOmemoUnder fails unless every OMEMO secret is under gen, sealed
// unless gen is 0, and a store over keys reads them as they were stored.
func assertOmemoUnder(t *testing.T, db *sql.DB, q *storage.Queries, keys *storeKeys, gen int64, want testOmemo) {
	t.Helper()
	for _, query := range []string{
		"SELECT privateKey, keyGen FROM omemoIdentity",
		"SELECT private, keyGen FROM omemoSignedPreKey",
		"SELECT private, keyGen FROM omemoPreKey",
		"SELECT data, keyGen FROM omemoSession",
	} {
		rows, err := db.Query(query)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for rows.Next() {
			var secret []byte
			var g int64
			if err := rows.Scan(&secret, &g); err != nil {
				t.Fatal(err)
			}
			n++
			if g != gen {
				t.Fatalf("%s: a row under %d, want %d", query, g, gen)
			}
			if _, err := keys.open(g, string(secret)); err != nil {
				t.Fatalf("%s: a row doesn't open: %v", query, err)
			}
			if gen != 0 && bytes.HasPrefix(secret, []byte("session ")) {
				t.Fatalf("%s: a session in the clear: %q", query, secret)
			}
		}
		rows.Close()
		if n == 0 {
			t.Fatalf("%s: nothing stored", query)
		}
	}

	ctx := context.Background()
	store := kageomemo.NewStore(q, testOmemoJID, omemolib.ProtocolV2, omemoSealer{keys})
	identity, err := store.IdentityKeyPair(ctx)
	if err != nil || !bytes.Equal(identity, want.identity) {
		t.Fatalf("identity = %x, %v; want %x", identity, err, want.identity)
	}
	if gen != 0 {
		var raw []byte
		if err := db.QueryRow("SELECT privateKey FROM omemoIdentity").Scan(&raw); err != nil {
			t.Fatal(err)
		}
		if bytes.Equal(raw, identity) {
			t.Fatal("the identity key is stored in the clear")
		}
	}
	if _, err := store.CurrentSignedPreKey(ctx); err != nil {
		t.Fatalf("signed prekey: %v", err)
	}
	if prekeys, err := store.PreKeys(ctx); err != nil || len(prekeys) != omemolib.DefaultPreKeyCount {
		t.Fatalf("%d prekeys, %v; want %d", len(prekeys), err, omemolib.DefaultPreKeyCount)
	}
	for i := range want.sessions {
		data, ok, err := store.Session(ctx, testSessionDevice(i))
		if err != nil || !ok || string(data) != fmt.Sprintf("session %d", i) {
			t.Fatalf("session %d = %q, %v, %v", i, data, ok, err)
		}
	}
}

func TestOmemoSecretsAreSealedAtRest(t *testing.T) {
	db, q, keys := twoKeyStore(t)
	want := storeTestOmemo(t, q, keys, 3)
	assertOmemoUnder(t, db, q, keys, 1, want)
}

// TestOmemoSecretsStoredInTheClearAreSealed: those a release before they
// were sealed left in the clear are sealed by the storage job, in batches,
// and move with the rest when the data key is rotated.
func TestOmemoSecretsStoredInTheClearAreSealed(t *testing.T) {
	db, q, keys := twoKeyStore(t)
	want := storeTestOmemo(t, q, nil, 2*sealBatchSize+7)
	assertOmemoUnder(t, db, q, newStoreKeys(nil), 0, want)

	if err := resealStored(context.Background(), q, keys); err != nil {
		t.Fatal(err)
	}
	assertOmemoUnder(t, db, q, keys, 1, want)

	if gen := rotate(t, q, keys); gen != 3 {
		t.Fatalf("rotated to generation %d, want 3", gen)
	}
	assertOmemoUnder(t, db, q, keys, 3, want)
	if gens := storedGens(t, db); len(gens) != 1 || gens[0] != 3 {
		t.Fatalf("stored keys %v, want 3 alone", gens)
	}
}

func TestTurningEncryptionOffOpensOmemoSecrets(t *testing.T) {
	db, q, keys := twoKeyStore(t)
	want := storeTestOmemo(t, q, keys, 3)
	var saved = "unsaved"
	if err := turnOffStorageEncryption(context.Background(), q, keys, func(p string) error { saved = p; return nil }); err != nil {
		t.Fatalf("turnOffStorageEncryption: %v", err)
	}
	assertOmemoUnder(t, db, q, newStoreKeys(nil), 0, want)
	if saved != "" || keySlots(t, db) != 0 {
		t.Fatalf("saved %q, %d key slots left; want encryption off", saved, keySlots(t, db))
	}
}

// TestAKeyOmemoSecretsAreUnderIsKept: a data key nothing but OMEMO secrets
// is under isn't dropped.
func TestAKeyOmemoSecretsAreUnderIsKept(t *testing.T) {
	db, q, keys := twoKeyStore(t)
	retarget(t, q, keys, 2)
	want := storeTestOmemo(t, q, keys, 1)
	retarget(t, q, keys, 1)
	if err := dropUnusedStorageKeys(context.Background(), q, keys); err != nil {
		t.Fatal(err)
	}
	if gens := storedGens(t, db); len(gens) != 2 {
		t.Fatalf("stored keys %v, want 1 and 2", gens)
	}
	assertOmemoUnder(t, db, q, keys, 2, want)
}

// TestALockedOmemoIdentityIsNotMissing: an identity sealed with no key to
// open it, or damaged, is an error, never "no rows", which would have a new
// one made in its place.
func TestALockedOmemoIdentityIsNotMissing(t *testing.T) {
	sqlDB, q, keys := twoKeyStore(t)
	storeTestOmemo(t, q, keys, 1)
	locked := kageomemo.NewStore(q, testOmemoJID, omemolib.ProtocolV2, omemoSealer{newStoreKeys(nil)})
	_, err := locked.IdentityKeyPair(context.Background())
	if !errors.Is(err, kageomemo.ErrUnopenable) || !errors.Is(err, errNoStorageKey) || errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("err = %v, want it unopenable for errNoStorageKey, not sql.ErrNoRows", err)
	}

	// Damaged, with the key at hand.
	if _, err := sqlDB.Exec("UPDATE omemoIdentity SET privateKey = 'garbage'"); err != nil {
		t.Fatal(err)
	}
	_, err = kageomemo.NewStore(q, testOmemoJID, omemolib.ProtocolV2, omemoSealer{keys}).IdentityKeyPair(context.Background())
	if !errors.Is(err, kageomemo.ErrUnopenable) || errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("damaged: err = %v, want it unopenable, not sql.ErrNoRows", err)
	}
}
