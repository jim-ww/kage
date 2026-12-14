package main

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jim-ww/kage/config"
	"github.com/jim-ww/kage/crypto/localstore"
	"github.com/jim-ww/kage/storage"
	"github.com/zalando/go-keyring"
)

func newTestKey(seed byte) []byte {
	key := make([]byte, localstore.KeySize)
	for i := range key {
		key[i] = seed + byte(i)
	}
	return key
}

// noSave is a rotateStorageKey save that stores nothing.
func noSave() (func() error, error) { return func() error { return nil }, nil }

// insertSealedOutbox queues body for bob, sealed under key.
func insertSealedOutbox(t *testing.T, q *storage.Queries, key []byte, body string) {
	t.Helper()
	sealed, err := localstore.Seal(key, body)
	if err != nil {
		t.Fatalf("sealing outbox fixture: %v", err)
	}
	if _, err := q.InsertOutboxEntry(context.Background(), storage.InsertOutboxEntryParams{
		AccountJid: "me@example.com", LocalID: "local-1", ToAttr: "bob@example.com", Body: sealed, Encrypted: true,
	}); err != nil {
		t.Fatalf("InsertOutboxEntry: %v", err)
	}
}

// outboxBody is the one queued send's body, opened with key (nil: as stored).
func outboxBody(t *testing.T, q *storage.Queries, key []byte) string {
	t.Helper()
	rows, err := q.ListOutboxByAccount(context.Background(), "me@example.com")
	if err != nil {
		t.Fatalf("ListOutboxByAccount: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("got %d outbox rows, want 1", len(rows))
	}
	if key == nil {
		if rows[0].Encrypted {
			t.Fatal("outbox row still marked encrypted")
		}
		return rows[0].Body
	}
	if !rows[0].Encrypted {
		t.Fatal("outbox row not marked encrypted")
	}
	pt, err := localstore.Open(key, rows[0].Body)
	if err != nil {
		t.Fatalf("opening outbox row: %v", err)
	}
	return pt
}

// TestRotateStorageKeyReencryptsAllRows checks the core safety property this
// was built for: every encrypted message and draft row ends up sealed under
// the new key (and openable with it), plaintext rows are left untouched, and
// the new salt is committed alongside them in the same transaction.
func TestRotateStorageKeyReencryptsAllRows(t *testing.T) {
	dir := t.TempDir()
	db, queries, err := storage.Open(filepath.Join(dir, "kage.db"))
	if err != nil {
		t.Fatalf("opening storage: %v", err)
	}
	ctx := context.Background()

	oldKey := newTestKey(1)
	newKey := newTestKey(99)

	sealedHello, err := localstore.Seal(oldKey, "hello")
	if err != nil {
		t.Fatalf("sealing fixture: %v", err)
	}
	if _, err := queries.InsertMessage(ctx, storage.InsertMessageParams{
		AccountJid: "me@example.com", Sent: true, IDAttr: nullString("id-1"),
		Body: sql.NullString{String: sealedHello, Valid: true}, Encrypted: true,
		StanzaType: "normal", RosterJid: nullString("bob@example.com"),
	}); err != nil {
		t.Fatalf("InsertMessage (encrypted): %v", err)
	}
	if _, err := queries.InsertMessage(ctx, storage.InsertMessageParams{
		AccountJid: "me@example.com", Sent: true, IDAttr: nullString("id-2"),
		Body: sql.NullString{String: "plain body", Valid: true}, Encrypted: false,
		StanzaType: "normal", RosterJid: nullString("bob@example.com"),
	}); err != nil {
		t.Fatalf("InsertMessage (plaintext): %v", err)
	}

	sealedDraft, err := localstore.Seal(oldKey, "unsent draft")
	if err != nil {
		t.Fatalf("sealing draft fixture: %v", err)
	}
	if err := queries.SetChatDraft(ctx, storage.SetChatDraftParams{
		AccountJid: "me@example.com", RosterJid: "bob@example.com", Body: sealedDraft, Encrypted: true,
	}); err != nil {
		t.Fatalf("SetChatDraft: %v", err)
	}
	insertSealedOutbox(t, queries, oldKey, "queued while offline")

	newSalt := []byte("0123456789abcdef")
	if err := rotateStorageKey(ctx, db, queries, oldKey, newKey, newSalt, noSave); err != nil {
		t.Fatalf("rotateStorageKey: %v", err)
	}
	if got := outboxBody(t, queries, newKey); got != "queued while offline" {
		t.Fatalf("queued message under the new key = %q", got)
	}

	msgs, err := queries.ListMessagesByRoster(ctx, storage.ListMessagesByRosterParams{
		AccountJid: "me@example.com", RosterJid: nullString("bob@example.com"),
	})
	if err != nil {
		t.Fatalf("ListMessagesByRoster: %v", err)
	}
	if len(msgs) != 2 {
		t.Fatalf("got %d messages, want 2", len(msgs))
	}
	for _, m := range msgs {
		switch m.Idattr.String {
		case "id-1":
			if !m.Encrypted {
				t.Fatal("id-1 should still be marked encrypted")
			}
			pt, err := localstore.Open(newKey, m.Body.String)
			if err != nil {
				t.Fatalf("opening id-1 under new key: %v", err)
			}
			if pt != "hello" {
				t.Fatalf("id-1 decrypted = %q, want %q", pt, "hello")
			}
		case "id-2":
			if m.Encrypted || m.Body.String != "plain body" {
				t.Fatalf("id-2 (plaintext) was touched: encrypted=%v body=%q", m.Encrypted, m.Body.String)
			}
		default:
			t.Fatalf("unexpected message idAttr %q", m.Idattr.String)
		}
	}

	drafts, err := queries.ListChatDrafts(ctx, "me@example.com")
	if err != nil {
		t.Fatalf("ListChatDrafts: %v", err)
	}
	if len(drafts) != 1 || !drafts[0].Encrypted {
		t.Fatalf("ListChatDrafts = %+v, want one encrypted row", drafts)
	}
	pt, err := localstore.Open(newKey, drafts[0].Body)
	if err != nil {
		t.Fatalf("opening draft under new key: %v", err)
	}
	if pt != "unsent draft" {
		t.Fatalf("draft decrypted = %q, want %q", pt, "unsent draft")
	}

	salt, err := queries.GetLocalKeySalt(ctx)
	if err != nil {
		t.Fatalf("GetLocalKeySalt: %v", err)
	}
	if string(salt) != string(newSalt) {
		t.Fatalf("stored salt = %q, want %q", salt, newSalt)
	}
}

// Links and quotes still in the clear beside a sealed body, as releases before
// sealing them left messages and queued sends, end up sealed under the new key.
func TestRotateStorageKeySealsLinksAndQuotesNotYetSealed(t *testing.T) {
	db, q := openTestDB(t)
	ctx := context.Background()
	oldKey, newKey := newTestKey(1), newTestKey(99)
	const link, quote = "https://upload.example.com/f/cat.jpg", "the quoted line"

	body, err := localstore.Seal(oldKey, "a cat")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := q.InsertMessage(ctx, storage.InsertMessageParams{
		AccountJid: "me@example.com", IDAttr: nullString("m1"), Body: nullString(body), Encrypted: true,
		OobUrls: nullString(link), ReplyQuotePreview: nullString(quote),
		StanzaType: "chat", RosterJid: nullString("bob@example.com"),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := q.InsertOutboxEntry(ctx, storage.InsertOutboxEntryParams{
		AccountJid: "me@example.com", LocalID: "l1", ToAttr: "bob@example.com", Body: body, Encrypted: true,
		OobUrls: nullString(link), QuotedBody: nullString(quote),
	}); err != nil {
		t.Fatal(err)
	}

	if err := rotateStorageKey(ctx, db, q, oldKey, newKey, []byte("0123456789abcdef"), noSave); err != nil {
		t.Fatalf("rotateStorageKey: %v", err)
	}

	for _, query := range []string{
		"SELECT oobURLs, replyQuotePreview FROM messages",
		"SELECT oobURLs, quotedBody FROM outbox",
	} {
		var gotLink, gotQuote string
		if err := db.QueryRow(query).Scan(&gotLink, &gotQuote); err != nil {
			t.Fatal(err)
		}
		for stored, want := range map[string]string{gotLink: link, gotQuote: quote} {
			if got, err := localstore.Open(newKey, stored); err != nil || got != want {
				t.Errorf("%s: %q opens under the new key to %q (%v), want %q", query, stored, got, err, want)
			}
		}
	}
}

// TestRotateStorageKeyRollsBackOnFailure checks the atomicity guarantee: if
// any row fails to decrypt partway through the sweep (e.g. a corrupt row, or
// the wrong "old" key), the whole transaction rolls back — nothing is left
// half-migrated, and the old salt/rows are exactly as they were.
func TestRotateStorageKeyRollsBackOnFailure(t *testing.T) {
	dir := t.TempDir()
	db, queries, err := storage.Open(filepath.Join(dir, "kage.db"))
	if err != nil {
		t.Fatalf("opening storage: %v", err)
	}
	ctx := context.Background()

	oldKey := newTestKey(1)
	newKey := newTestKey(99)
	wrongKey := newTestKey(50) // will fail to decrypt oldKey-sealed rows

	sealed, err := localstore.Seal(oldKey, "hello")
	if err != nil {
		t.Fatalf("sealing fixture: %v", err)
	}
	if _, err := queries.InsertMessage(ctx, storage.InsertMessageParams{
		AccountJid: "me@example.com", Sent: true, IDAttr: nullString("id-1"),
		Body: sql.NullString{String: sealed, Valid: true}, Encrypted: true,
		StanzaType: "normal", RosterJid: nullString("bob@example.com"),
	}); err != nil {
		t.Fatalf("InsertMessage: %v", err)
	}

	originalSalt := []byte("original-salt-16")
	if err := queries.SetLocalKeySalt(ctx, originalSalt); err != nil {
		t.Fatalf("SetLocalKeySalt (seeding): %v", err)
	}

	err = rotateStorageKey(ctx, db, queries, wrongKey, newKey, []byte("shouldnotstick16"), noSave)
	if err == nil {
		t.Fatal("expected rotateStorageKey to fail with the wrong old key")
	}

	msgs, err := queries.ListMessagesByRoster(ctx, storage.ListMessagesByRosterParams{
		AccountJid: "me@example.com", RosterJid: nullString("bob@example.com"),
	})
	if err != nil {
		t.Fatalf("ListMessagesByRoster: %v", err)
	}
	if len(msgs) != 1 || msgs[0].Body.String != sealed {
		t.Fatalf("message body changed despite the failed rotation: %+v", msgs)
	}

	saltAfter, err := queries.GetLocalKeySalt(ctx)
	if err != nil {
		t.Fatalf("GetLocalKeySalt (after): %v", err)
	}
	if string(saltAfter) != string(originalSalt) {
		t.Fatal("salt changed despite the failed rotation")
	}
}

// TestRotateStorageKeyToPlaintext checks the nil-newKey path used to turn
// local storage encryption off: every previously-encrypted row is decrypted
// and written back as plaintext with encrypted=false, and the (now-unused)
// salt is left untouched rather than cleared.
func TestRotateStorageKeyToPlaintext(t *testing.T) {
	dir := t.TempDir()
	db, queries, err := storage.Open(filepath.Join(dir, "kage.db"))
	if err != nil {
		t.Fatalf("opening storage: %v", err)
	}
	ctx := context.Background()

	oldKey := newTestKey(1)

	sealedHello, err := localstore.Seal(oldKey, "hello")
	if err != nil {
		t.Fatalf("sealing fixture: %v", err)
	}
	if _, err := queries.InsertMessage(ctx, storage.InsertMessageParams{
		AccountJid: "me@example.com", Sent: true, IDAttr: nullString("id-1"),
		Body: sql.NullString{String: sealedHello, Valid: true}, Encrypted: true,
		StanzaType: "normal", RosterJid: nullString("bob@example.com"),
	}); err != nil {
		t.Fatalf("InsertMessage (encrypted): %v", err)
	}

	sealedDraft, err := localstore.Seal(oldKey, "unsent draft")
	if err != nil {
		t.Fatalf("sealing draft fixture: %v", err)
	}
	if err := queries.SetChatDraft(ctx, storage.SetChatDraftParams{
		AccountJid: "me@example.com", RosterJid: "bob@example.com", Body: sealedDraft, Encrypted: true,
	}); err != nil {
		t.Fatalf("SetChatDraft: %v", err)
	}

	insertSealedOutbox(t, queries, oldKey, "queued while offline")

	originalSalt := []byte("original-salt-16")
	if err := queries.SetLocalKeySalt(ctx, originalSalt); err != nil {
		t.Fatalf("SetLocalKeySalt (seeding): %v", err)
	}

	if err := rotateStorageKey(ctx, db, queries, oldKey, nil, nil, noSave); err != nil {
		t.Fatalf("rotateStorageKey: %v", err)
	}
	if got := outboxBody(t, queries, nil); got != "queued while offline" {
		t.Fatalf("queued message in plaintext = %q", got)
	}

	msgs, err := queries.ListMessagesByRoster(ctx, storage.ListMessagesByRosterParams{
		AccountJid: "me@example.com", RosterJid: nullString("bob@example.com"),
	})
	if err != nil {
		t.Fatalf("ListMessagesByRoster: %v", err)
	}
	if len(msgs) != 1 || msgs[0].Encrypted || msgs[0].Body.String != "hello" {
		t.Fatalf("message not migrated to plaintext: %+v", msgs)
	}

	drafts, err := queries.ListChatDrafts(ctx, "me@example.com")
	if err != nil {
		t.Fatalf("ListChatDrafts: %v", err)
	}
	if len(drafts) != 1 || drafts[0].Encrypted || drafts[0].Body != "unsent draft" {
		t.Fatalf("draft not migrated to plaintext: %+v", drafts)
	}

	salt, err := queries.GetLocalKeySalt(ctx)
	if err != nil {
		t.Fatalf("GetLocalKeySalt: %v", err)
	}
	if string(salt) != string(originalSalt) {
		t.Fatalf("salt should be left untouched, got %q", salt)
	}
}

// TestPersistStoragePasswordWritesPlaintextConfig checks the
// useKeyring=false path writes the new password into config.toml.
func TestPersistStoragePasswordWritesPlaintextConfig(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.toml")

	if _, err := persistStoragePassword(cfgPath, false, "new-storage-password"); err != nil {
		t.Fatalf("persistStoragePassword: %v", err)
	}

	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("reloading config: %v", err)
	}
	if cfg.Storage.Password != "new-storage-password" {
		t.Fatalf("config.Storage.Password = %q, want %q", cfg.Storage.Password, "new-storage-password")
	}
}

// TestPersistStoragePasswordClearsConfigOnEmpty checks that an empty
// password removes storage.password/password_cmd from config.toml (rather
// than writing an empty value), leaving no trace of local storage
// encryption ever having been configured.
func TestPersistStoragePasswordClearsConfigOnEmpty(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.toml")

	if _, err := persistStoragePassword(cfgPath, false, "old-storage-password"); err != nil {
		t.Fatalf("persistStoragePassword (seeding): %v", err)
	}
	if _, err := persistStoragePassword(cfgPath, false, ""); err != nil {
		t.Fatalf("persistStoragePassword (clearing): %v", err)
	}

	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("reloading config: %v", err)
	}
	if cfg.Storage.Password != "" || cfg.Storage.PasswordCmd != "" {
		t.Fatalf("config.Storage = %+v, want both fields cleared", cfg.Storage)
	}

	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("reading config.toml: %v", err)
	}
	if strings.Contains(string(raw), "password") {
		t.Fatalf("config.toml still mentions a password: %s", raw)
	}
}

// resolvedStoragePassword is the password the next launch would use.
func resolvedStoragePassword(t *testing.T, cfgPath string, useKeyring bool) string {
	t.Helper()
	s, err := config.StorageSettings(cfgPath)
	if err != nil {
		t.Fatalf("StorageSettings: %v", err)
	}
	pw, _, err := config.ResolveStoragePassword(s, useKeyring)
	if err != nil {
		t.Fatalf("ResolveStoragePassword: %v", err)
	}
	return pw
}

func TestPersistStoragePasswordInKeyringIsWhatTheNextLaunchReads(t *testing.T) {
	for name, before := range map[string]config.StorageConfig{
		"password_cmd": {PasswordCmd: "echo old-password"},
		"password":     {Password: "old-password"},
		"nothing":      {},
	} {
		t.Run(name, func(t *testing.T) {
			keyring.MockInit()
			cfgPath := filepath.Join(t.TempDir(), "config.toml")
			if err := config.SetStorageSettings(cfgPath, before); err != nil {
				t.Fatalf("seeding config: %v", err)
			}
			if _, err := persistStoragePassword(cfgPath, true, "new-password"); err != nil {
				t.Fatalf("persistStoragePassword: %v", err)
			}
			if got := resolvedStoragePassword(t, cfgPath, true); got != "new-password" {
				t.Fatalf("next launch reads %q, want the new password", got)
			}
		})
	}
}

func TestPersistStoragePasswordUndoPutsBackWhatWasThere(t *testing.T) {
	keyring.MockInit()
	cfgPath := filepath.Join(t.TempDir(), "config.toml")
	before := config.StorageConfig{Password: "old-password"}
	if err := config.SetStorageSettings(cfgPath, before); err != nil {
		t.Fatalf("seeding config: %v", err)
	}
	if err := config.SetStorageKeyringPassword("old-keyring-password"); err != nil {
		t.Fatalf("seeding keyring: %v", err)
	}

	undo, err := persistStoragePassword(cfgPath, true, "new-password")
	if err != nil {
		t.Fatalf("persistStoragePassword: %v", err)
	}
	if err := undo(); err != nil {
		t.Fatalf("undo: %v", err)
	}

	if s, _ := config.StorageSettings(cfgPath); s != before {
		t.Fatalf("config after undo = %+v, want %+v", s, before)
	}
	if pw, _, _ := config.StorageKeyringPassword(); pw != "old-keyring-password" {
		t.Fatalf("keyring after undo = %q", pw)
	}
}

func TestPersistStoragePasswordUndoRemovesAKeyringEntryItAdded(t *testing.T) {
	keyring.MockInit()
	cfgPath := filepath.Join(t.TempDir(), "config.toml")
	undo, err := persistStoragePassword(cfgPath, true, "new-password")
	if err != nil {
		t.Fatalf("persistStoragePassword: %v", err)
	}
	if err := undo(); err != nil {
		t.Fatalf("undo: %v", err)
	}
	if _, found, _ := config.StorageKeyringPassword(); found {
		t.Fatal("keyring still holds the password after undo")
	}
}

func TestPersistStoragePasswordIntoManagedConfigChangesNothing(t *testing.T) {
	keyring.MockInit()
	cfgPath := filepath.Join(t.TempDir(), "config.toml")
	managed := config.ManagedHeader + "\n[storage]\npassword = \"old-password\"\n"
	if err := os.WriteFile(cfgPath, []byte(managed), 0o600); err != nil {
		t.Fatalf("writing config: %v", err)
	}

	if _, err := persistStoragePassword(cfgPath, true, "new-password"); err == nil {
		t.Fatal("persistStoragePassword succeeded into a managed config")
	}
	if raw, _ := os.ReadFile(cfgPath); string(raw) != managed {
		t.Fatalf("managed config changed:\n%s", raw)
	}
	if _, found, _ := config.StorageKeyringPassword(); found {
		t.Fatal("the keyring kept a password the config shadows")
	}
}

func TestPersistEmptyStoragePasswordClearsTheKeyring(t *testing.T) {
	keyring.MockInit()
	cfgPath := filepath.Join(t.TempDir(), "config.toml")
	if err := config.SetStorageKeyringPassword("old-password"); err != nil {
		t.Fatalf("seeding keyring: %v", err)
	}
	if _, err := persistStoragePassword(cfgPath, true, ""); err != nil {
		t.Fatalf("persistStoragePassword: %v", err)
	}
	if _, found, _ := config.StorageKeyringPassword(); found {
		t.Fatal("keyring still holds the password")
	}
}

// sealedStore is a database holding one message, sealed under key, and the
// given salt.
func sealedStore(t *testing.T, key, salt []byte) (*sql.DB, *storage.Queries, string) {
	t.Helper()
	db, q, err := storage.Open(filepath.Join(t.TempDir(), "kage.db"))
	if err != nil {
		t.Fatalf("opening storage: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	sealed, err := localstore.Seal(key, "hello")
	if err != nil {
		t.Fatalf("sealing fixture: %v", err)
	}
	if _, err := q.InsertMessage(context.Background(), storage.InsertMessageParams{
		AccountJid: "me@example.com", Sent: true, IDAttr: nullString("id-1"),
		Body: sql.NullString{String: sealed, Valid: true}, Encrypted: true,
		StanzaType: "chat", RosterJid: nullString("bob@example.com"),
	}); err != nil {
		t.Fatalf("InsertMessage: %v", err)
	}
	if err := q.SetLocalKeySalt(context.Background(), salt); err != nil {
		t.Fatalf("SetLocalKeySalt: %v", err)
	}
	return db, q, sealed
}

// assertUnchanged fails unless the message is still sealed as given and the
// salt is still salt.
func assertUnchanged(t *testing.T, q *storage.Queries, sealed string, salt []byte) {
	t.Helper()
	ctx := context.Background()
	msgs, err := q.ListMessagesByRoster(ctx, storage.ListMessagesByRosterParams{
		AccountJid: "me@example.com", RosterJid: nullString("bob@example.com"),
	})
	if err != nil {
		t.Fatalf("ListMessagesByRoster: %v", err)
	}
	if len(msgs) != 1 || msgs[0].Body.String != sealed {
		t.Fatalf("message changed: %+v", msgs)
	}
	if got, err := q.GetLocalKeySalt(ctx); err != nil || string(got) != string(salt) {
		t.Fatalf("salt = %q (%v), want %q", got, err, salt)
	}
}

func TestRotateStorageKeyFailedSaveChangesNothing(t *testing.T) {
	oldKey, salt := newTestKey(1), []byte("original-salt-16")
	db, q, sealed := sealedStore(t, oldKey, salt)

	failed := func() (func() error, error) { return nil, errors.New("no keyring, no writable config") }
	if err := rotateStorageKey(context.Background(), db, q, oldKey, newTestKey(99), []byte("shouldnotstick16"), failed); err == nil {
		t.Fatal("rotateStorageKey succeeded without saving the password")
	}
	assertUnchanged(t, q, sealed, salt)
}

func TestRotateStorageKeyFailedCommitUndoesTheSave(t *testing.T) {
	oldKey, salt := newTestKey(1), []byte("original-salt-16")
	db, q, sealed := sealedStore(t, oldKey, salt)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	undone := false
	save := func() (func() error, error) {
		cancel() // the commit fails on a cancelled transaction
		return func() error { undone = true; return nil }, nil
	}
	if err := rotateStorageKey(ctx, db, q, oldKey, newTestKey(99), []byte("shouldnotstick16"), save); err == nil {
		t.Fatal("rotateStorageKey succeeded with a failed commit")
	}
	if !undone {
		t.Fatal("the saved password wasn't put back after the failed commit")
	}
	assertUnchanged(t, q, sealed, salt)
}

// stubExit replaces exitProcess for the test; exited is closed on the call.
func stubExit(t *testing.T) (exited chan struct{}) {
	t.Helper()
	exited = make(chan struct{})
	prev := exitProcess
	exitProcess = func(int) { close(exited) }
	t.Cleanup(func() { exitProcess = prev })
	return exited
}

func TestChangeStoragePasswordHoldsOffSealingUntilExit(t *testing.T) {
	oldKey, salt := newTestKey(1), []byte("original-salt-16")
	db, q, _ := sealedStore(t, oldKey, salt)
	cfgPath := filepath.Join(t.TempDir(), "config.toml")
	exited := stubExit(t)

	a := &adapter{db: db, queries: q, localKey: oldKey, cfgPath: cfgPath}
	if err := a.ChangeStoragePassword("new-password"); err != nil {
		t.Fatalf("ChangeStoragePassword: %v", err)
	}
	// Released here only so the rest of the package's tests can seal.
	t.Cleanup(storageKeyGate.Unlock)

	if storageKeyGate.TryRLock() {
		storageKeyGate.RUnlock()
		t.Fatal("sealing under the old key is still possible after the rows were resealed")
	}
	if got := resolvedStoragePassword(t, cfgPath, false); got != "new-password" {
		t.Fatalf("next launch reads %q", got)
	}
	newSalt, err := q.GetLocalKeySalt(context.Background())
	if err != nil {
		t.Fatalf("GetLocalKeySalt: %v", err)
	}
	if err := checkLocalKey(context.Background(), q, localstore.DeriveKey("new-password", newSalt)); err != nil {
		t.Fatalf("the new password doesn't open the history: %v", err)
	}
	<-exited
}

func TestChangeStoragePasswordFailureLeavesSealingOpen(t *testing.T) {
	oldKey, salt := newTestKey(1), []byte("original-salt-16")
	db, q, sealed := sealedStore(t, oldKey, salt)
	cfgPath := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(cfgPath, []byte(config.ManagedHeader+"\n"), 0o600); err != nil {
		t.Fatalf("writing config: %v", err)
	}
	stubExit(t)

	a := &adapter{db: db, queries: q, localKey: oldKey, cfgPath: cfgPath}
	if err := a.ChangeStoragePassword("new-password"); err == nil {
		t.Fatal("ChangeStoragePassword succeeded into a managed config")
	}
	if !storageKeyGate.TryRLock() {
		t.Fatal("sealing is still held off after a failed change")
	}
	storageKeyGate.RUnlock()
	assertUnchanged(t, q, sealed, salt)
}
