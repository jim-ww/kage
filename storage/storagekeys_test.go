package storage

import (
	"context"
	"database/sql"
	"errors"
	"testing"
)

func addTestSlot(t *testing.T, q *Queries, slot, salt string, gens ...int64) {
	t.Helper()
	ctx := context.Background()
	if err := q.CreateStorageKeySlot(ctx, CreateStorageKeySlotParams{Slot: slot, Salt: []byte(salt)}); err != nil {
		t.Fatalf("CreateStorageKeySlot(%s): %v", slot, err)
	}
	for _, g := range gens {
		if err := q.AddStorageKey(ctx, AddStorageKeyParams{Slot: slot, KeyGen: g, Wrapped: slot + "-wrapped"}); err != nil {
			t.Fatalf("AddStorageKey(%s, %d): %v", slot, g, err)
		}
	}
}

func testSlotGens(t *testing.T, q *Queries, slot string) []int64 {
	t.Helper()
	rows, err := q.ListStorageKeys(context.Background(), slot)
	if err != nil {
		t.Fatalf("ListStorageKeys(%s): %v", slot, err)
	}
	var gens []int64
	for _, r := range rows {
		if r.Wrapped != slot+"-wrapped" {
			t.Errorf("slot %s generation %d holds %q", slot, r.Keygen, r.Wrapped)
		}
		gens = append(gens, r.Keygen)
	}
	return gens
}

func TestPromotingThePendingStorageKeysReplacesTheCurrentOnes(t *testing.T) {
	_, q := openTestDB(t)
	ctx := context.Background()
	addTestSlot(t, q, "current", "old salt", 1, 2)
	addTestSlot(t, q, "pending", "new salt", 1, 2)

	err := q.InTx(ctx, func(tx *Queries) error {
		if err := tx.DeleteStorageKeySlot(ctx, "current"); err != nil {
			return err
		}
		n, err := tx.PromotePendingStorageKeys(ctx)
		if err == nil && n != 1 {
			t.Errorf("PromotePendingStorageKeys changed %d slots, want 1", n)
		}
		return err
	})
	if err != nil {
		t.Fatalf("promoting: %v", err)
	}

	salt, err := q.GetStorageKeySlotSalt(ctx, "current")
	if err != nil || string(salt) != "new salt" {
		t.Fatalf("current salt = %q, %v, want the pending one", salt, err)
	}
	if _, err := q.GetStorageKeySlotSalt(ctx, "pending"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("pending slot after promoting: %v, want none", err)
	}
	rows, err := q.ListStorageKeys(ctx, "current")
	if err != nil || len(rows) != 2 || rows[0].Wrapped != "pending-wrapped" || rows[1].Wrapped != "pending-wrapped" {
		t.Fatalf("current keys = %+v, %v, want the two pending ones", rows, err)
	}
	if gens := testSlotGens(t, q, "pending"); len(gens) != 0 {
		t.Fatalf("pending keys left: %v", gens)
	}
}

func TestDeletingAStorageKeySlotDeletesItsKeys(t *testing.T) {
	_, q := openTestDB(t)
	ctx := context.Background()
	addTestSlot(t, q, "current", "salt", 1)
	addTestSlot(t, q, "pending", "salt", 1)

	if err := q.DeleteStorageKeySlot(ctx, "pending"); err != nil {
		t.Fatalf("DeleteStorageKeySlot: %v", err)
	}
	if gens := testSlotGens(t, q, "pending"); len(gens) != 0 {
		t.Fatalf("pending keys left: %v", gens)
	}
	if gens := testSlotGens(t, q, "current"); len(gens) != 1 {
		t.Fatalf("current keys = %v, want generation 1 kept", gens)
	}
}

func TestAStorageKeyNeedsItsSlot(t *testing.T) {
	_, q := openTestDB(t)
	err := q.AddStorageKey(context.Background(), AddStorageKeyParams{Slot: "pending", KeyGen: 1, Wrapped: "x"})
	if err == nil {
		t.Fatal("AddStorageKey without its slot succeeded")
	}
}

func TestStorageKeyStateNeverTargetsPastItsLastGeneration(t *testing.T) {
	_, q := openTestDB(t)
	ctx := context.Background()
	if _, err := q.GetStorageKeyState(ctx); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("GetStorageKeyState on a new database = %v, want none", err)
	}
	if err := q.SetStorageKeyState(ctx, SetStorageKeyStateParams{Target: 2, LastGen: 1}); err == nil {
		t.Fatal("SetStorageKeyState took a target past the last generation")
	}
	if err := q.SetStorageKeyState(ctx, SetStorageKeyStateParams{Target: 1, LastGen: 1}); err != nil {
		t.Fatal(err)
	}
	if err := q.SetStorageKeyState(ctx, SetStorageKeyStateParams{Target: 0, LastGen: 3}); err != nil {
		t.Fatal(err)
	}
	st, err := q.GetStorageKeyState(ctx)
	if err != nil || st.Target != 0 || st.Lastgen != 3 {
		t.Fatalf("GetStorageKeyState = %+v, %v, want target 0, last 3", st, err)
	}
}

func TestAnyStoredSealed(t *testing.T) {
	db, q := openTestDB(t)
	ctx := context.Background()
	sealed := func() bool {
		t.Helper()
		got, err := q.AnyStoredSealed(ctx)
		if err != nil {
			t.Fatalf("AnyStoredSealed: %v", err)
		}
		return got
	}

	insertTestMessage(t, q, "plain", str("hi"), sql.NullString{}, sql.NullString{}, 0)
	if sealed() {
		t.Fatal("AnyStoredSealed with only plaintext = true")
	}
	if _, err := db.Exec("INSERT INTO chatDraft (accountJID, rosterJID, body, keyGen) VALUES ('me@example.com', 'peer@example.com', 'x', 1)"); err != nil {
		t.Fatal(err)
	}
	if !sealed() {
		t.Fatal("AnyStoredSealed with a sealed draft = false")
	}
}
