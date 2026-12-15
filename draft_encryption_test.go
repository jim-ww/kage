package main

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/jim-ww/kage/crypto/localstore"
	"github.com/jim-ww/kage/storage"
)

// TestSaveDraftSealsUnderLocalKey checks that SaveDraft seals the draft body
// with crypto/localstore (same as message bodies) when a local storage key
// is configured, and that loadDraft correctly opens both the encrypted
// and the legacy-plaintext (encrypted=false) row shapes.
func TestSaveDraftSealsUnderLocalKey(t *testing.T) {
	dir := t.TempDir()
	_, queries, err := storage.Open(filepath.Join(dir, "kage.db"))
	if err != nil {
		t.Fatalf("opening storage: %v", err)
	}
	ctx := context.Background()

	key := make([]byte, localstore.KeySize)
	for i := range key {
		key[i] = byte(i + 1)
	}
	a := &adapter{queries: queries, keys: newStoreKeys(key)}

	if err := a.SaveDraft("me@example.com", "you@example.com", "sealed draft"); err != nil {
		t.Fatalf("SaveDraft: %v", err)
	}
	rows, err := queries.ListChatDrafts(ctx, "me@example.com")
	if err != nil {
		t.Fatalf("ListChatDrafts: %v", err)
	}
	if len(rows) != 1 || rows[0].Keygen == 0 {
		t.Fatalf("ListChatDrafts = %+v, want one encrypted row", rows)
	}
	if rows[0].Body == "sealed draft" {
		t.Fatal("stored draft body should be sealed ciphertext, not the plaintext")
	}
	if got := loadDraft(rows[0], newStoreKeys(key)); got != "sealed draft" {
		t.Fatalf("loadDraft with the right key = %q, want %q", got, "sealed draft")
	}
	if got := loadDraft(rows[0], nil); got != "" {
		t.Fatalf("loadDraft with no key = %q, want empty (best-effort)", got)
	}
}

// TestClearingADraftItCantReadKeepsIt: with no key (the keyring didn't
// answer at start) a sealed draft shows empty, and the TUI saving that empty
// box must not erase it; one it can read is cleared as asked.
func TestClearingADraftItCantReadKeepsIt(t *testing.T) {
	_, queries, err := storage.Open(filepath.Join(t.TempDir(), "kage.db"))
	if err != nil {
		t.Fatalf("opening storage: %v", err)
	}
	key := newTestKey(1)
	if err := (&adapter{queries: queries, keys: newStoreKeys(key)}).SaveDraft("me@example.com", "you@example.com", "sealed draft"); err != nil {
		t.Fatalf("SaveDraft: %v", err)
	}
	drafts := func() int {
		rows, err := queries.ListChatDrafts(context.Background(), "me@example.com")
		if err != nil {
			t.Fatalf("ListChatDrafts: %v", err)
		}
		return len(rows)
	}

	if err := (&adapter{queries: queries}).SaveDraft("me@example.com", "you@example.com", ""); err != nil {
		t.Fatalf("SaveDraft without a key: %v", err)
	}
	if drafts() != 1 {
		t.Fatal("an empty box erased a draft it couldn't show")
	}

	if err := (&adapter{queries: queries, keys: newStoreKeys(key)}).SaveDraft("me@example.com", "you@example.com", ""); err != nil {
		t.Fatalf("SaveDraft with the key: %v", err)
	}
	if drafts() != 0 {
		t.Fatal("clearing a readable draft kept it")
	}
}

// TestAdapterSaveDraftNoLocalKeyStoresPlaintext checks the no-storage-password
// case: SaveDraft falls back to storing the body as-is.
func TestAdapterSaveDraftNoLocalKeyStoresPlaintext(t *testing.T) {
	dir := t.TempDir()
	_, queries, err := storage.Open(filepath.Join(dir, "kage.db"))
	if err != nil {
		t.Fatalf("opening storage: %v", err)
	}
	a := &adapter{queries: queries}

	if err := a.SaveDraft("me@example.com", "you@example.com", "unsealed draft"); err != nil {
		t.Fatalf("SaveDraft: %v", err)
	}
	rows, err := queries.ListChatDrafts(context.Background(), "me@example.com")
	if err != nil {
		t.Fatalf("ListChatDrafts: %v", err)
	}
	if len(rows) != 1 || (rows[0].Keygen != 0) || rows[0].Body != "unsealed draft" {
		t.Fatalf("ListChatDrafts = %+v, want one plaintext row = %q", rows, "unsealed draft")
	}
}

// TestADraftInTheClearIsSealedOnceKeyAvailable: a draft saved before a
// storage password existed is plaintext in the db; loadDraft reads it as
// is, and the storage job seals it.
func TestADraftInTheClearIsSealedOnceKeyAvailable(t *testing.T) {
	dir := t.TempDir()
	_, queries, err := storage.Open(filepath.Join(dir, "kage.db"))
	if err != nil {
		t.Fatalf("opening storage: %v", err)
	}
	ctx := context.Background()

	// Saved with no key configured (mirrors SaveDraft's own no-localKey path).
	if err := queries.SetChatDraft(ctx, storage.SetChatDraftParams{
		AccountJid: "me@example.com", RosterJid: "you@example.com", Body: "typed before password set", KeyGen: 0,
	}); err != nil {
		t.Fatalf("SetChatDraft: %v", err)
	}

	key := make([]byte, localstore.KeySize)
	for i := range key {
		key[i] = byte(i + 7)
	}

	rows, err := queries.ListChatDrafts(ctx, "me@example.com")
	if err != nil {
		t.Fatalf("ListChatDrafts: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("ListChatDrafts = %+v, want one row", rows)
	}

	keys := newStoreKeys(key)
	got := loadDraft(rows[0], keys)
	if got != "typed before password set" {
		t.Fatalf("loadDraft returned %q, want %q", got, "typed before password set")
	}
	if err := resealStored(ctx, queries, keys); err != nil {
		t.Fatalf("resealStored: %v", err)
	}

	migrated, err := queries.ListChatDrafts(ctx, "me@example.com")
	if err != nil {
		t.Fatalf("ListChatDrafts after migration: %v", err)
	}
	if len(migrated) != 1 || migrated[0].Keygen == 0 {
		t.Fatalf("ListChatDrafts after resealing = %+v, want the row sealed", migrated)
	}
	if migrated[0].Body == "typed before password set" {
		t.Fatal("migrated row's body should now be sealed ciphertext, not the original plaintext")
	}
	if got := loadDraft(migrated[0], keys); got != "typed before password set" {
		t.Fatalf("loadDraft on the migrated row = %q, want %q", got, "typed before password set")
	}
}
