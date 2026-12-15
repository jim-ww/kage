package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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

// noSave is a save that stores nothing.
func noSave(string) error { return nil }

// errKilled stands for the process dying: a save panicking with it stops
// the change where it is, nothing after it running.
var errKilled = errors.New("killed")

// killedDuring runs change, whose save panics with errKilled, as a process
// killed at that point.
func killedDuring(t *testing.T, change func() error) {
	t.Helper()
	defer func() {
		if r := recover(); r != errKilled {
			panic(r)
		}
	}()
	err := change()
	t.Fatalf("the change returned (%v) instead of being killed", err)
}

func killedBeforeSaving(string) error { panic(errKilled) }

// savedThenKilled saves the password to *saved, then dies.
func savedThenKilled(saved *string) func(string) error {
	return func(password string) error {
		*saved = password
		panic(errKilled)
	}
}

// storeTestMessage stores body from bob as an incoming message, sealed under
// keys, and is its row ID.
func storeTestMessage(t *testing.T, q *storage.Queries, keys *storeKeys, id, body string) int64 {
	t.Helper()
	text, stored := sealTextForStore(keys, body, nil, "")
	defer stored()
	rowID, err := q.InsertMessage(context.Background(), storage.InsertMessageParams{
		AccountJid: "me@example.com", IDAttr: nullString(id), RosterJid: nullString("bob@example.com"),
		StanzaType: "chat", Body: text.body, KeyGen: text.gen,
	})
	if err != nil {
		t.Fatalf("InsertMessage: %v", err)
	}
	return rowID
}

type storedBody struct {
	body string
	gen  int64
}

func readStoredBody(t *testing.T, db *sql.DB, rowID int64) storedBody {
	t.Helper()
	var b storedBody
	if err := db.QueryRow("SELECT body, keyGen FROM messages WHERE id = ?", rowID).Scan(&b.body, &b.gen); err != nil {
		t.Fatalf("reading message %d: %v", rowID, err)
	}
	return b
}

// opensTo fails unless password opens the stored keys and they open rowID to
// want.
func opensTo(t *testing.T, db *sql.DB, q *storage.Queries, password string, rowID int64, want string) *storeKeys {
	t.Helper()
	keys, err := loadLocalKey(config.StorageConfig{Password: password}, false, q)
	if err != nil {
		t.Fatalf("loading the keys with %q: %v", password, err)
	}
	b := readStoredBody(t, db, rowID)
	got, err := keys.open(b.gen, b.body)
	if err != nil || got != want {
		t.Fatalf("message %d opens to %q, %v; want %q", rowID, got, err, want)
	}
	return keys
}

func refuses(t *testing.T, q *storage.Queries, password string) {
	t.Helper()
	if _, err := loadLocalKey(config.StorageConfig{Password: password}, false, q); !errors.Is(err, errWrongStoragePassword) {
		t.Fatalf("loading the keys with %q = %v, want errWrongStoragePassword", password, err)
	}
}

func TestChangingThePasswordRewritesNoRow(t *testing.T) {
	db, q := openTestDB(t)
	keys := opensTo(t, db, q, "old", storeTestMessage(t, q, newStoreKeys(nil), "m0", "before"), "before")
	row := storeTestMessage(t, q, keys, "m1", "hello")
	before := readStoredBody(t, db, row)

	if err := setStoragePassword(context.Background(), q, keys, "new", noSave); err != nil {
		t.Fatalf("setStoragePassword: %v", err)
	}
	if after := readStoredBody(t, db, row); after != before {
		t.Fatalf("the row was rewritten: %+v, was %+v", after, before)
	}
	opensTo(t, db, q, "new", row, "hello")
	refuses(t, q, "old")

	// Sealing goes on under the same keys, no restart needed.
	opensTo(t, db, q, "new", storeTestMessage(t, q, keys, "m2", "after"), "after")
}

func TestKilledBeforeSavingThePasswordKeepsTheOldOne(t *testing.T) {
	db, q := openTestDB(t)
	keys := opensTo(t, db, q, "old", storeTestMessage(t, q, newStoreKeys(nil), "m0", "hello"), "hello")
	row := storeTestMessage(t, q, keys, "m1", "sealed")

	killedDuring(t, func() error {
		return setStoragePassword(context.Background(), q, keys, "new", killedBeforeSaving)
	})
	opensTo(t, db, q, "old", row, "sealed")
	// The next change replaces what was left pending.
	if err := setStoragePassword(context.Background(), q, keys, "newer", noSave); err != nil {
		t.Fatalf("setStoragePassword: %v", err)
	}
	opensTo(t, db, q, "newer", row, "sealed")
	refuses(t, q, "old")
	refuses(t, q, "new")
}

func TestKilledAfterSavingThePasswordFinishesAtTheNextStart(t *testing.T) {
	db, q := openTestDB(t)
	keys := opensTo(t, db, q, "old", storeTestMessage(t, q, newStoreKeys(nil), "m0", "hello"), "hello")
	row := storeTestMessage(t, q, keys, "m1", "sealed")

	var saved string
	killedDuring(t, func() error {
		return setStoragePassword(context.Background(), q, keys, "new", savedThenKilled(&saved))
	})
	if saved != "new" {
		t.Fatalf("saved %q", saved)
	}
	opensTo(t, db, q, "new", row, "sealed")
	if _, err := q.GetStorageKeySlotSalt(context.Background(), pendingKeySlot); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("the pending keys weren't promoted: %v", err)
	}
	refuses(t, q, "old")
	opensTo(t, db, q, "new", row, "sealed")
}

func TestAFailedSaveChangesNothing(t *testing.T) {
	db, q := openTestDB(t)
	keys := opensTo(t, db, q, "old", storeTestMessage(t, q, newStoreKeys(nil), "m0", "hello"), "hello")
	row := storeTestMessage(t, q, keys, "m1", "sealed")

	failed := func(string) error { return errors.New("no keyring, no writable config") }
	if err := setStoragePassword(context.Background(), q, keys, "new", failed); err == nil {
		t.Fatal("setStoragePassword succeeded without saving the password")
	}
	if _, err := q.GetStorageKeySlotSalt(context.Background(), pendingKeySlot); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("keys left wrapped for the unsaved password: %v", err)
	}
	opensTo(t, db, q, "old", row, "sealed")
	refuses(t, q, "new")
}

// waitForNothingInTheClear waits for the background pass sealing what is
// stored in the clear.
func waitForNothingInTheClear(t *testing.T, db *sql.DB) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		var clear int
		if err := db.QueryRow("SELECT count(*) FROM messages WHERE keyGen = 0").Scan(&clear); err != nil {
			t.Fatal(err)
		}
		if clear == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d messages still in the clear", clear)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestAFirstPasswordSealsWithoutARestart(t *testing.T) {
	db, q := openTestDB(t)
	keys, err := loadLocalKey(config.StorageConfig{}, false, q)
	if err != nil {
		t.Fatal(err)
	}
	row := storeTestMessage(t, q, keys, "m1", "in the clear")

	if err := setStoragePassword(context.Background(), q, keys, "first", noSave); err != nil {
		t.Fatalf("setStoragePassword: %v", err)
	}
	if keys.targetGen() != 1 {
		t.Fatalf("sealing under generation %d, want 1", keys.targetGen())
	}
	waitForNothingInTheClear(t, db)
	opensTo(t, db, q, "first", row, "in the clear")
	opensTo(t, db, q, "first", storeTestMessage(t, q, keys, "m2", "sealed"), "sealed")
}

func TestAFirstPasswordKilledAfterSavingFinishesAtTheNextStart(t *testing.T) {
	db, q := openTestDB(t)
	keys := newStoreKeys(nil)
	row := storeTestMessage(t, q, keys, "m1", "in the clear")

	var saved string
	killedDuring(t, func() error {
		return setStoragePassword(context.Background(), q, keys, "first", savedThenKilled(&saved))
	})
	reopened := opensTo(t, db, q, saved, row, "in the clear")
	if reopened.targetGen() != 1 {
		t.Fatalf("sealing under generation %d, want 1", reopened.targetGen())
	}
	if b := readStoredBody(t, db, row); b.gen != 1 {
		t.Fatalf("the message is under generation %d at the next start, want 1", b.gen)
	}
}

func TestAFirstPasswordKilledBeforeSavingLeavesTheClear(t *testing.T) {
	db, q := openTestDB(t)
	keys := newStoreKeys(nil)
	row := storeTestMessage(t, q, keys, "m1", "in the clear")

	killedDuring(t, func() error {
		return setStoragePassword(context.Background(), q, keys, "first", killedBeforeSaving)
	})
	reopened, err := loadLocalKey(config.StorageConfig{}, false, q)
	if err != nil || reopened.targetGen() != 0 {
		t.Fatalf("a start with no password: target %d, %v", reopened.targetGen(), err)
	}
	if b := readStoredBody(t, db, row); b != (storedBody{"in the clear", 0}) {
		t.Fatalf("message = %+v", b)
	}
}

func TestAPasswordIsRefusedOverHistoryItCannotOpen(t *testing.T) {
	db, q := openTestDB(t)
	keys := opensTo(t, db, q, "old", storeTestMessage(t, q, newStoreKeys(nil), "m0", "hello"), "hello")
	row := storeTestMessage(t, q, keys, "m1", "sealed")

	// A start without the password has no keys.
	if err := setStoragePassword(context.Background(), q, newStoreKeys(nil), "new", noSave); !errors.Is(err, errStorageLocked) {
		t.Fatalf("setStoragePassword = %v, want errStorageLocked", err)
	}
	opensTo(t, db, q, "old", row, "sealed")
}

func TestTurningEncryptionOff(t *testing.T) {
	db, q := openTestDB(t)
	keys := opensTo(t, db, q, "old", storeTestMessage(t, q, newStoreKeys(nil), "m0", "hello"), "hello")
	row := storeTestMessage(t, q, keys, "m1", "sealed")

	var saved = "unsaved"
	save := func(p string) error { saved = p; return nil }
	if err := turnOffStorageEncryption(context.Background(), q, keys, save); err != nil {
		t.Fatalf("turnOffStorageEncryption: %v", err)
	}
	if saved != "" {
		t.Fatalf("saved %q, want the password cleared", saved)
	}
	if b := readStoredBody(t, db, row); b != (storedBody{"sealed", 0}) {
		t.Fatalf("message = %+v, want it in the clear", b)
	}
	if keys.targetGen() != 0 {
		t.Fatalf("still sealing under generation %d", keys.targetGen())
	}
	if b := readStoredBody(t, db, storeTestMessage(t, q, keys, "m2", "after")); b.gen != 0 {
		t.Fatalf("a new message is under generation %d", b.gen)
	}
	var slots int
	if err := db.QueryRow("SELECT count(*) FROM storageKeySlots").Scan(&slots); err != nil || slots != 0 {
		t.Fatalf("%d key slots left, %v", slots, err)
	}

	// A password set again gets a key of a generation never used before.
	if err := setStoragePassword(context.Background(), q, keys, "again", noSave); err != nil {
		t.Fatalf("setStoragePassword: %v", err)
	}
	if keys.targetGen() != 2 {
		t.Fatalf("sealing under generation %d, want 2", keys.targetGen())
	}
	waitForNothingInTheClear(t, db)
	if reopened := opensTo(t, db, q, "again", row, "sealed"); reopened.targetGen() != 2 {
		t.Fatalf("the next start seals under generation %d, want 2", reopened.targetGen())
	}
}

func TestAPasswordSetAgainKilledAfterSavingSealsAtTheNextStart(t *testing.T) {
	db, q := openTestDB(t)
	keys := opensTo(t, db, q, "old", storeTestMessage(t, q, newStoreKeys(nil), "m0", "hello"), "hello")
	if err := turnOffStorageEncryption(context.Background(), q, keys, noSave); err != nil {
		t.Fatalf("turnOffStorageEncryption: %v", err)
	}
	row := storeTestMessage(t, q, keys, "m1", "in the clear")

	var saved string
	killedDuring(t, func() error {
		return setStoragePassword(context.Background(), q, keys, "again", savedThenKilled(&saved))
	})
	if reopened := opensTo(t, db, q, saved, row, "in the clear"); reopened.targetGen() != 2 {
		t.Fatalf("the next start seals under generation %d, want 2", reopened.targetGen())
	}
	if b := readStoredBody(t, db, row); b.gen != 2 {
		t.Fatalf("the message is under generation %d, want 2", b.gen)
	}
}

// startedWith is a daemon start with password: its keys, once the storage
// job it starts, clearing the password with save, is done.
func startedWith(t *testing.T, q *storage.Queries, password string, save func(string) error) *storeKeys {
	t.Helper()
	keys, err := openLocalKey(config.StorageConfig{Password: password}, false, q)
	if err != nil {
		t.Fatalf("opening the keys with %q: %v", password, err)
	}
	startStorageJob(q, keys, save)
	waitForStorageJob()
	return keys
}

func keySlots(t *testing.T, db *sql.DB) int {
	t.Helper()
	var slots int
	if err := db.QueryRow("SELECT count(*) FROM storageKeySlots").Scan(&slots); err != nil {
		t.Fatal(err)
	}
	return slots
}

// assertTurnedOff fails unless what is stored is in the clear, the password
// cleared and the keys gone.
func assertTurnedOff(t *testing.T, db *sql.DB, keys *storeKeys, saved string) {
	t.Helper()
	assertAllUnder(t, db, newStoreKeys(nil), 0, nil)
	if saved != "" {
		t.Fatalf("saved %q, want the password cleared", saved)
	}
	if n := keySlots(t, db); n != 0 || len(keys.all()) != 0 {
		t.Fatalf("%d key slots and %d keys left", n, len(keys.all()))
	}
}

func TestTurningEncryptionOffKilledBeforeClearingThePasswordFinishesAtTheNextStart(t *testing.T) {
	db, q, keys := twoKeyStore(t)
	storeNumberedMessages(t, q, keys, 5)
	storeTestQueuedAndDraft(t, q, keys)

	killedDuring(t, func() error {
		return turnOffStorageEncryption(context.Background(), q, keys, killedBeforeSaving)
	})
	saved := "pw"
	save := func(p string) error { saved = p; return nil }
	assertTurnedOff(t, db, startedWith(t, q, saved, save), saved)
}

func TestTurningEncryptionOffCutShortFinishesAtTheNextStart(t *testing.T) {
	db, q, keys := twoKeyStore(t)
	storeNumberedMessages(t, q, keys, 2*sealBatchSize+7)
	storeTestQueuedAndDraft(t, q, keys)
	if _, err := db.Exec(fmt.Sprintf(`CREATE TRIGGER killed BEFORE UPDATE ON messages WHEN old.id = %d
		BEGIN SELECT RAISE(ABORT, 'killed'); END`, sealBatchSize+50)); err != nil {
		t.Fatal(err)
	}
	saved := "pw"
	save := func(p string) error { saved = p; return nil }
	if err := turnOffStorageEncryption(context.Background(), q, keys, save); err == nil || !strings.Contains(err.Error(), "killed") {
		t.Fatalf("turnOffStorageEncryption = %v, want it cut short", err)
	}
	if saved != "pw" || keySlots(t, db) != 1 {
		t.Fatalf("saved %q, %d key slots: cleared before everything was in the clear", saved, keySlots(t, db))
	}
	if _, err := db.Exec("DROP TRIGGER killed"); err != nil {
		t.Fatal(err)
	}
	reopened := startedWith(t, q, saved, save)
	assertTurnedOff(t, db, reopened, saved)
	if b := readStoredBody(t, db, storeTestMessage(t, q, reopened, "after", "after")); b.gen != 0 {
		t.Fatalf("a new message is under generation %d", b.gen)
	}
}

// Killed once the password is cleared, the keys are left: of no use, the
// next start drops them, and a password set by hand then is taken.
func TestTurningEncryptionOffKilledAfterClearingThePassword(t *testing.T) {
	db, q, keys := twoKeyStore(t)
	storeNumberedMessages(t, q, keys, 5)
	storeTestQueuedAndDraft(t, q, keys)

	saved := "pw"
	killedDuring(t, func() error {
		return turnOffStorageEncryption(context.Background(), q, keys, savedThenKilled(&saved))
	})
	assertTurnedOff(t, db, startedWith(t, q, saved, noSave), saved)

	byHand := startedWith(t, q, "by hand", noSave)
	if byHand.targetGen() != 3 {
		t.Fatalf("a password set by hand seals under generation %d, want 3", byHand.targetGen())
	}
	assertAllUnder(t, db, byHand, 3, nil)
}

func TestTurningEncryptionOffLeavesWhatDoesNotOpenWithThePassword(t *testing.T) {
	db, q, keys := twoKeyStore(t)
	storeNumberedMessages(t, q, keys, 3)
	damaged, err := q.InsertMessage(context.Background(), storage.InsertMessageParams{
		AccountJid: "me@example.com", IDAttr: nullString("damaged"), RosterJid: nullString("bob@example.com"),
		StanzaType: "chat", Body: nullString("not sealed under key 1"), KeyGen: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	saved := "pw"
	save := func(p string) error { saved = p; return nil }
	if err := turnOffStorageEncryption(context.Background(), q, keys, save); !errors.Is(err, errStillSealed) {
		t.Fatalf("turnOffStorageEncryption = %v, want errStillSealed", err)
	}
	if saved != "pw" || keySlots(t, db) != 1 || keys.key(1) == nil {
		t.Fatalf("saved %q, %d key slots: the password or keys went with a row still under them", saved, keySlots(t, db))
	}
	if b := readStoredBody(t, db, damaged); b.gen != 1 {
		t.Fatalf("the damaged row is under %d", b.gen)
	}
	opensTo(t, db, q, "pw", damaged-1, "message "+fmt.Sprint("m", numberedMessages.Load()))
}

// A password set while encryption is being turned off keeps it on.
func TestAPasswordSetWhileTurningEncryptionOff(t *testing.T) {
	db, q, keys := twoKeyStore(t)
	storeNumberedMessages(t, q, keys, 5)
	storeTestQueuedAndDraft(t, q, keys)
	ctx := context.Background()
	if err := stopSealing(ctx, q, keys); err != nil {
		t.Fatal(err)
	}
	if err := resealStored(ctx, q, keys); err != nil {
		t.Fatal(err)
	}

	saved := "pw"
	save := func(p string) error { saved = p; return nil }
	if err := setStoragePassword(ctx, q, keys, "new", save); err != nil {
		t.Fatalf("setStoragePassword: %v", err)
	}
	waitForStorageJob()
	if err := finishTurningOff(ctx, q, keys, save); err != nil {
		t.Fatal(err)
	}
	if saved != "new" || keys.targetGen() != 2 {
		t.Fatalf("saved %q, sealing under %d; want \"new\", 2", saved, keys.targetGen())
	}
	assertAllUnder(t, db, keys, 2, nil)
	assertAllUnder(t, db, startedWith(t, q, "new", save), 2, nil)
}

func TestTurningEncryptionOffWhenItIsOff(t *testing.T) {
	_, q := openTestDB(t)
	if err := turnOffStorageEncryption(context.Background(), q, newStoreKeys(nil), noSave); err != nil {
		t.Fatalf("turnOffStorageEncryption: %v", err)
	}
}

func TestTurningEncryptionOffWithoutTheKeysChangesNothing(t *testing.T) {
	db, q := openTestDB(t)
	keys := opensTo(t, db, q, "old", storeTestMessage(t, q, newStoreKeys(nil), "m0", "hello"), "hello")
	row := storeTestMessage(t, q, keys, "m1", "sealed")

	if err := turnOffStorageEncryption(context.Background(), q, newStoreKeys(nil), noSave); err == nil {
		t.Fatal("turnOffStorageEncryption succeeded without the keys")
	}
	opensTo(t, db, q, "old", row, "sealed")
}

func TestChangeStoragePasswordIntoManagedConfigChangesNothing(t *testing.T) {
	db, q := openTestDB(t)
	keys := opensTo(t, db, q, "old", storeTestMessage(t, q, newStoreKeys(nil), "m0", "hello"), "hello")
	row := storeTestMessage(t, q, keys, "m1", "sealed")
	cfgPath := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(cfgPath, []byte(config.ManagedHeader+"\n"), 0o600); err != nil {
		t.Fatalf("writing config: %v", err)
	}

	a := &adapter{queries: q, keys: keys, cfgPath: cfgPath}
	if err := a.ChangeStoragePassword("new"); err == nil {
		t.Fatal("ChangeStoragePassword succeeded into a managed config")
	}
	refuses(t, q, "new")
	opensTo(t, db, q, "old", row, "sealed")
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

