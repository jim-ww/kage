package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/jim-ww/kage/config"
	"github.com/jim-ww/kage/crypto/gpg"
	"github.com/jim-ww/kage/crypto/localstore"
	"github.com/jim-ww/kage/storage"
	"github.com/jim-ww/kage/ui"
)

func TestLoadLocalKeyDeterministicAcrossOpens(t *testing.T) {
	path := filepath.Join(t.TempDir(), "kage.db")
	storageCfg := config.StorageConfig{Password: "hunter2"}

	db1, q1, err := storage.Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	key1, err := loadLocalKey(storageCfg, true, q1)
	if err != nil {
		t.Fatalf("loadLocalKey (mint): %v", err)
	}
	db1.Close()

	db2, q2, err := storage.Open(path)
	if err != nil {
		t.Fatalf("re-Open: %v", err)
	}
	defer db2.Close()
	key2, err := loadLocalKey(storageCfg, true, q2)
	if err != nil {
		t.Fatalf("loadLocalKey (reload): %v", err)
	}

	if string(key1) != string(key2) {
		t.Fatal("loadLocalKey derived a different key across opens with the same password")
	}
}

// storeSealed stores body sealed under key the way where says: as a
// "message", a "draft" or a queued send ("outbox").
func storeSealed(t *testing.T, q *storage.Queries, key []byte, where, body string) {
	t.Helper()
	ctx := context.Background()
	sealed, err := localstore.Seal(key, body)
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}
	switch where {
	case "message":
		_, err = q.InsertMessage(ctx, storage.InsertMessageParams{
			AccountJid: "me@example.com", Sent: true, Body: nullString(sealed), Encrypted: true,
			StanzaType: "chat", RosterJid: nullString("bob@example.com"),
		})
	case "draft":
		err = q.SetChatDraft(ctx, storage.SetChatDraftParams{
			AccountJid: "me@example.com", RosterJid: "bob@example.com", Body: sealed, Encrypted: true,
		})
	case "outbox":
		_, err = q.InsertOutboxEntry(ctx, storage.InsertOutboxEntryParams{
			AccountJid: "me@example.com", LocalID: "local-1", ToAttr: "bob@example.com", Body: sealed, Encrypted: true,
		})
	}
	if err != nil {
		t.Fatalf("storing a sealed %s: %v", where, err)
	}
}

func TestLoadLocalKeyRefusesAPasswordThatOpensNothing(t *testing.T) {
	for _, where := range []string{"message", "draft", "outbox"} {
		t.Run(where, func(t *testing.T) {
			db, q, err := storage.Open(filepath.Join(t.TempDir(), "kage.db"))
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			defer db.Close()
			key, err := loadLocalKey(config.StorageConfig{Password: "hunter2"}, false, q)
			if err != nil {
				t.Fatalf("loadLocalKey: %v", err)
			}
			storeSealed(t, q, key, where, "secret")

			if _, err := loadLocalKey(config.StorageConfig{Password: "hunter3"}, false, q); !errors.Is(err, errWrongStoragePassword) {
				t.Fatalf("loadLocalKey with the wrong password = %v, want errWrongStoragePassword", err)
			}
			if _, err := loadLocalKey(config.StorageConfig{Password: "hunter2"}, false, q); err != nil {
				t.Fatalf("loadLocalKey with the right password: %v", err)
			}
		})
	}
}

func TestLoadLocalKeyTakesAnyOpeningSample(t *testing.T) {
	db, q, err := storage.Open(filepath.Join(t.TempDir(), "kage.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer db.Close()
	key, err := loadLocalKey(config.StorageConfig{Password: "hunter2"}, false, q)
	if err != nil {
		t.Fatalf("loadLocalKey: %v", err)
	}
	storeSealed(t, q, key, "message", "older, intact")
	storeSealed(t, q, newTestKey(7), "message", "newest, under another key")

	if _, err := loadLocalKey(config.StorageConfig{Password: "hunter2"}, false, q); err != nil {
		t.Fatalf("loadLocalKey: %v", err)
	}
}

func TestLoadLocalKeyMintsNoSaltForAPasswordThatOpensNothing(t *testing.T) {
	db, q, err := storage.Open(filepath.Join(t.TempDir(), "kage.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer db.Close()
	storeSealed(t, q, newTestKey(7), "message", "sealed under a salt that's gone")

	if _, err := loadLocalKey(config.StorageConfig{Password: "hunter2"}, false, q); !errors.Is(err, errWrongStoragePassword) {
		t.Fatalf("loadLocalKey = %v, want errWrongStoragePassword", err)
	}
	if _, err := q.GetLocalKeySalt(context.Background()); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("GetLocalKeySalt = %v, want no salt stored", err)
	}
}

func TestLoadLocalKeyDifferentPasswordDifferentKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "kage.db")
	db, q, err := storage.Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer db.Close()

	key1, err := loadLocalKey(config.StorageConfig{Password: "hunter2"}, true, q)
	if err != nil {
		t.Fatalf("loadLocalKey: %v", err)
	}
	key2, err := loadLocalKey(config.StorageConfig{Password: "different"}, true, q)
	if err != nil {
		t.Fatalf("loadLocalKey: %v", err)
	}
	if string(key1) == string(key2) {
		t.Fatal("loadLocalKey produced the same key for two different passwords")
	}
}

// TestSharedDBAccountIsolation verifies that two accounts using the same
// database file (single shared db, distinguished by accountJID) never see
// each other's history, even when both happen to have a contact with the
// same JID.
func TestSharedDBAccountIsolation(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "kage.db")
	db, q, err := storage.Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer db.Close()

	key, err := loadLocalKey(config.StorageConfig{Password: "hunter2"}, true, q)
	if err != nil {
		t.Fatalf("loadLocalKey: %v", err)
	}

	alice := &accountSession{account: config.Account{JID: "alice@example.com"}, db: q, gpg: gpg.Encrypter{}, localKey: key}
	bob := &accountSession{account: config.Account{JID: "bob@example.com"}, db: q, gpg: gpg.Encrypter{}, localKey: key}

	const sharedContact = "shared@example.com"
	aliceBody, aliceEncrypted, aliceStored := encryptForStorage(alice, "alice's message")
	aliceStored()
	if _, err := q.InsertMessage(ctx, storage.InsertMessageParams{
		AccountJid: alice.account.JID, Sent: true, IDAttr: nullString("m1"),
		Body: aliceBody, Encrypted: aliceEncrypted, StanzaType: "chat", RosterJid: nullString(sharedContact),
	}); err != nil {
		t.Fatalf("InsertMessage(alice): %v", err)
	}
	bobBody, bobEncrypted, bobStored := encryptForStorage(bob, "bob's message")
	bobStored()
	if _, err := q.InsertMessage(ctx, storage.InsertMessageParams{
		AccountJid: bob.account.JID, Sent: true, IDAttr: nullString("m1"),
		Body: bobBody, Encrypted: bobEncrypted, StanzaType: "chat", RosterJid: nullString(sharedContact),
	}); err != nil {
		t.Fatalf("InsertMessage(bob): %v", err)
	}

	aliceHist := loadHistory(ctx, alice, sharedContact, sharedContact)
	if len(aliceHist) != 1 || aliceHist[0].Content != "alice's message" {
		t.Fatalf("alice's history = %+v, want exactly her own message", aliceHist)
	}
	bobHist := loadHistory(ctx, bob, sharedContact, sharedContact)
	if len(bobHist) != 1 || bobHist[0].Content != "bob's message" {
		t.Fatalf("bob's history = %+v, want exactly his own message", bobHist)
	}
}

func TestEncryptForStorageUsesAESNotGPG(t *testing.T) {
	path := filepath.Join(t.TempDir(), "kage.db")
	db, q, err := storage.Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer db.Close()

	key, err := loadLocalKey(config.StorageConfig{Password: "hunter2"}, true, q)
	if err != nil {
		t.Fatalf("loadLocalKey: %v", err)
	}
	s := &accountSession{account: config.Account{JID: "me@example.com"}, db: q, gpg: gpg.Encrypter{}, localKey: key}

	sealed, encrypted, stored := encryptForStorage(s, "hello")
	stored()
	if !sealed.Valid {
		t.Fatal("encryptForStorage returned invalid")
	}
	if !encrypted {
		t.Fatal("encryptForStorage returned encrypted=false with a key configured")
	}
	got, err := localstore.Open(key, sealed.String)
	if err != nil {
		t.Fatalf("localstore.Open: %v", err)
	}
	if got != "hello" {
		t.Fatalf("got %q, want %q", got, "hello")
	}
}

// TestLoadLocalKeyNotConfiguredIsNotAnError verifies that leaving the local
// storage password entirely unset is a deliberate, error-free choice — it
// means messages are stored in plain text, not that startup should fail.
func TestLoadLocalKeyNotConfiguredIsNotAnError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "kage.db")
	db, q, err := storage.Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer db.Close()

	key, err := loadLocalKey(config.StorageConfig{}, true, q)
	if err != nil {
		t.Fatalf("loadLocalKey with no password configured returned an error: %v", err)
	}
	if key != nil {
		t.Fatalf("loadLocalKey with no password configured returned a key: %v", key)
	}
}

// TestEncryptForStorageNoKeyStoresPlaintext verifies encryptForStorage's
// fallback when no local storage password is configured: the body is stored
// as-is, flagged encrypted=false.
func TestEncryptForStorageNoKeyStoresPlaintext(t *testing.T) {
	s := &accountSession{account: config.Account{JID: "me@example.com"}, gpg: gpg.Encrypter{}, localKey: nil}

	body, encrypted, stored := encryptForStorage(s, "plain hello")
	stored()
	if encrypted {
		t.Fatal("encryptForStorage returned encrypted=true with no key configured")
	}
	if !body.Valid || body.String != "plain hello" {
		t.Fatalf("body = %+v, want valid plaintext", body)
	}
}

// TestLoadHistoryHandlesPlaintextAndEncryptedRows verifies loadHistory reads
// both a plaintext row (encrypted=false, stored before any password was
// configured) and an AES-sealed row (encrypted=true) correctly in the same
// conversation, and that reading the plaintext row while a key IS available
// re-seals it in place — so it's read as plaintext at most once.
func TestLoadHistoryHandlesPlaintextAndEncryptedRows(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "kage.db")
	db, q, err := storage.Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer db.Close()

	key, err := loadLocalKey(config.StorageConfig{Password: "hunter2"}, true, q)
	if err != nil {
		t.Fatalf("loadLocalKey: %v", err)
	}
	s := &accountSession{account: config.Account{JID: "me@example.com"}, db: q, gpg: gpg.Encrypter{}, localKey: key}
	const chatAddr = "peer@example.com"

	// A row written back when no password was configured yet.
	if _, err := q.InsertMessage(ctx, storage.InsertMessageParams{
		AccountJid: s.account.JID, Sent: true, IDAttr: nullString("plain1"),
		Body: nullString("stored in the clear"), Encrypted: false,
		StanzaType: "chat", RosterJid: nullString(chatAddr),
	}); err != nil {
		t.Fatalf("InsertMessage (plaintext): %v", err)
	}
	// A row written with encryption.
	sealedBody, encrypted, stored := encryptForStorage(s, "stored sealed")
	stored()
	if _, err := q.InsertMessage(ctx, storage.InsertMessageParams{
		AccountJid: s.account.JID, Sent: true, IDAttr: nullString("enc1"),
		Body: sealedBody, Encrypted: encrypted,
		StanzaType: "chat", RosterJid: nullString(chatAddr),
	}); err != nil {
		t.Fatalf("InsertMessage (encrypted): %v", err)
	}

	msgs := loadHistory(ctx, s, chatAddr, chatAddr)
	if len(msgs) != 2 {
		t.Fatalf("got %d messages, want 2", len(msgs))
	}
	byID := map[string]string{}
	for _, m := range msgs {
		byID[m.ID] = m.Content
	}
	if byID["plain1"] != "stored in the clear" || byID["enc1"] != "stored sealed" {
		t.Fatalf("unexpected content: %+v", byID)
	}

	// The plaintext row should now be sealed in storage.
	rows, err := q.ListMessagesByRoster(ctx, storage.ListMessagesByRosterParams{
		AccountJid: s.account.JID, RosterJid: nullString(chatAddr),
	})
	if err != nil {
		t.Fatalf("ListMessagesByRoster: %v", err)
	}
	for _, row := range rows {
		if row.Idattr.String == "plain1" && !row.Encrypted {
			t.Fatal("plaintext row was not re-sealed after being read with a key available")
		}
	}
}

// TestLoadHistoryWindow verifies loadHistoryWindow's two shapes: anchor ==
// nil returns the live tail (hasNewer always false, hasOlder true iff more
// remains before it), and an anchored call builds a window symmetric around
// that anchor (a heuristic older/newer half each) with the anchor message
// itself always included.
func TestLoadHistoryWindow(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "kage.db")
	db, q, err := storage.Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer db.Close()

	s := &accountSession{account: config.Account{JID: "me@example.com"}, db: q, gpg: gpg.Encrypter{}}
	const chatAddr = "peer@example.com"

	// 5 messages, insertion order == chronological order (increasing delay).
	// InsertMessage's delay defaults to "now" (second granularity), so a
	// fixed sleep isn't used — id (insertion order) breaks same-second ties,
	// which is exactly what the id tiebreaker in the query is for.
	for i := range 5 {
		if _, err := q.InsertMessage(ctx, storage.InsertMessageParams{
			AccountJid: s.account.JID, Sent: true, IDAttr: nullString(fmt.Sprintf("m%d", i)),
			Body: nullString(fmt.Sprintf("body %d", i)), Encrypted: false,
			StanzaType: "chat", RosterJid: nullString(chatAddr),
		}); err != nil {
			t.Fatalf("InsertMessage %d: %v", i, err)
		}
	}
	// Read them back through loadHistoryWindow itself (nil anchor, whole
	// history fits) purely to get each message's real StoreID/Delay to
	// anchor on below — InsertMessage doesn't hand those back directly.
	msgs, _, _ := loadHistoryWindow(ctx, s, chatAddr, chatAddr, nil, 10)
	if len(msgs) != 5 {
		t.Fatalf("setup: got %d messages back, want 5", len(msgs))
	}

	idsOf := func(got []ui.Message) []string {
		ids := make([]string, len(got))
		for i, m := range got {
			ids[i] = m.ID
		}
		return ids
	}
	wantIDs := func(t *testing.T, got []ui.Message, want ...string) {
		t.Helper()
		gotIDs := idsOf(got)
		if len(gotIDs) != len(want) {
			t.Fatalf("got %v, want %v", gotIDs, want)
		}
		for i := range want {
			if gotIDs[i] != want[i] {
				t.Fatalf("got %v, want %v", gotIDs, want)
			}
		}
	}

	t.Run("nil anchor returns the live tail", func(t *testing.T) {
		got, hasOlder, hasNewer := loadHistoryWindow(ctx, s, chatAddr, chatAddr, nil, 2)
		wantIDs(t, got, "m3", "m4")
		if !hasOlder {
			t.Fatal("hasOlder = false, want true — m0/m1/m2 exist before this window")
		}
		if hasNewer {
			t.Fatal("hasNewer = true, want false — this is the live tail, nothing is newer")
		}
	})

	t.Run("anchored window centers on the anchor and includes it", func(t *testing.T) {
		anchor := &ui.HistoryAnchor{Delay: msgs[1].SentAt.Unix(), StoreID: msgs[1].StoreID}
		got, hasOlder, hasNewer := loadHistoryWindow(ctx, s, chatAddr, chatAddr, anchor, 4)
		// olderHalf=2 (only m0 exists before m1: correctly detected as
		// exhausted since it didn't fill the requested 2), newerHalf=2
		// (m1, m2: filled exactly, so hasNewer is true — m3/m4 do exist).
		wantIDs(t, got, "m0", "m1", "m2")
		if hasOlder {
			t.Fatal("hasOlder = true, want false — only m0 exists before the anchor, and it was returned")
		}
		if !hasNewer {
			t.Fatal("hasNewer = false, want true — m3/m4 exist beyond this window")
		}
	})

	t.Run("counts the whole history and what is before the window", func(t *testing.T) {
		got, _, _ := loadHistoryWindow(ctx, s, chatAddr, chatAddr, nil, 2)
		if total, older := countHistory(ctx, s, chatAddr, &got[0]); total != 5 || older != 3 {
			t.Fatalf("countHistory = %d, %d, want 5, 3", total, older)
		}
		if total, older := countHistory(ctx, s, chatAddr, nil); total != 5 || older != 0 {
			t.Fatalf("countHistory without a window = %d, %d, want 5, 0", total, older)
		}
	})

	t.Run("anchor by index resolves to that message", func(t *testing.T) {
		got := resolveIndexAnchor(ctx, s, chatAddr, &ui.HistoryAnchor{Index: 2})
		if got == nil || got.StoreID != msgs[2].StoreID {
			t.Fatalf("anchor %+v, want m2's row %d", got, msgs[2].StoreID)
		}
		if got := resolveIndexAnchor(ctx, s, chatAddr, &ui.HistoryAnchor{Index: 99}); got != nil {
			t.Fatalf("anchor past the end %+v, want nil", got)
		}
		day := &ui.HistoryAnchor{Delay: msgs[3].SentAt.Unix()}
		if got := resolveIndexAnchor(ctx, s, chatAddr, day); got != day {
			t.Fatalf("day anchor resolved to %+v, want it kept as is", got)
		}
	})
}

// TestReadStoredBodyErrorsWithoutKey verifies that an encrypted row can't be
// silently misread as plaintext — with no local storage key available, it's
// a hard error, not garbage content.
func TestReadStoredBodyErrorsWithoutKey(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "kage.db")
	db, q, err := storage.Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer db.Close()

	keyed := &accountSession{account: config.Account{JID: "me@example.com"}, db: q, gpg: gpg.Encrypter{}}
	keyed.localKey, err = loadLocalKey(config.StorageConfig{Password: "hunter2"}, true, q)
	if err != nil {
		t.Fatalf("loadLocalKey: %v", err)
	}
	const chatAddr = "peer@example.com"
	sealedBody, encrypted, stored := encryptForStorage(keyed, "secret")
	stored()
	if _, err := q.InsertMessage(ctx, storage.InsertMessageParams{
		AccountJid: keyed.account.JID, Sent: true, IDAttr: nullString("enc1"),
		Body: sealedBody, Encrypted: encrypted, StanzaType: "chat", RosterJid: nullString(chatAddr),
	}); err != nil {
		t.Fatalf("InsertMessage: %v", err)
	}

	unkeyed := &accountSession{account: keyed.account, db: q, gpg: gpg.Encrypter{}, localKey: nil}
	rows, err := q.ListMessagesByRoster(ctx, storage.ListMessagesByRosterParams{
		AccountJid: unkeyed.account.JID, RosterJid: nullString(chatAddr),
	})
	if err != nil || len(rows) != 1 {
		t.Fatalf("ListMessagesByRoster: %d rows, err %v", len(rows), err)
	}
	r := rows[0]
	hrow := storage.Message{Sent: r.Sent, Idattr: r.Idattr, Body: r.Body, Encrypted: r.Encrypted, E2eencrypted: r.E2eencrypted, Delay: r.Delay, Replytoidattr: r.Replytoidattr, Retracted: r.Retracted}
	if _, err := readStoredBody(ctx, unkeyed, chatAddr, hrow); err == nil {
		t.Fatal("expected readStoredBody to fail decrypting an encrypted row with no key available")
	}
}
