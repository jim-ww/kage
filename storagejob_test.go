package main

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/jim-ww/kage/config"
	"github.com/jim-ww/kage/storage"
)

// twoKeyStore is a database with data keys 1 and 2 wrapped for "pw", sealing
// under 1, and its keys.
func twoKeyStore(t *testing.T) (*sql.DB, *storage.Queries, *storeKeys) {
	t.Helper()
	db, q := openTestDB(t)
	ctx := context.Background()
	err := q.InTx(ctx, func(tx *storage.Queries) error {
		if err := wrapStorageKeys(ctx, tx, currentKeySlot, "pw", map[int64][]byte{1: newTestKey(1), 2: newTestKey(2)}); err != nil {
			return err
		}
		return tx.SetStorageKeyState(ctx, storage.SetStorageKeyStateParams{Target: 1, LastGen: 2})
	})
	if err != nil {
		t.Fatal(err)
	}
	keys, err := openLocalKey(config.StorageConfig{Password: "pw"}, false, q)
	if err != nil {
		t.Fatal(err)
	}
	if keys.targetGen() != 1 {
		t.Fatalf("sealing under %d, want 1", keys.targetGen())
	}
	return db, q, keys
}

// retarget has keys seal under target from now on.
func retarget(t *testing.T, q *storage.Queries, keys *storeKeys, target int64) {
	t.Helper()
	storageKeyGate.Lock()
	defer storageKeyGate.Unlock()
	if err := q.SetStorageKeyState(context.Background(), storage.SetStorageKeyStateParams{Target: target, LastGen: 2}); err != nil {
		t.Fatal(err)
	}
	keys.set(keys.all(), target)
}

func storeTestQueuedAndDraft(t *testing.T, q *storage.Queries, keys *storeKeys) {
	t.Helper()
	ctx := context.Background()
	text, stored := sealTextForStore(keys, "queued", []string{"https://x/f"}, "quoted")
	_, err := q.InsertOutboxEntry(ctx, storage.InsertOutboxEntryParams{
		AccountJid: "me@example.com", LocalID: "l1", ToAttr: "bob@example.com",
		Body: text.body.String, OobUrls: text.attachments, QuotedBody: text.quote, KeyGen: text.gen,
	})
	stored()
	if err != nil {
		t.Fatal(err)
	}
	body, gen, stored := sealForStore(keys, "draft")
	err = q.SetChatDraft(ctx, storage.SetChatDraftParams{AccountJid: "me@example.com", RosterJid: "bob@example.com", Body: body, KeyGen: gen})
	stored()
	if err != nil {
		t.Fatal(err)
	}
}

// assertAllUnder fails unless every message, queued send and draft is under
// gen, and opens with keys to what it was stored as: "message <its idAttr>"
// unless want says otherwise, by row ID.
func assertAllUnder(t *testing.T, db *sql.DB, keys *storeKeys, gen int64, want map[int64]string) {
	t.Helper()
	rows, err := db.Query("SELECT id, idAttr, body, keyGen FROM messages")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var id, g int64
		var idAttr, body string
		if err := rows.Scan(&id, &idAttr, &body, &g); err != nil {
			t.Fatal(err)
		}
		expected, ok := want[id]
		if !ok {
			expected = "message " + idAttr
		}
		got, err := keys.open(g, body)
		if g != gen || err != nil || got != expected {
			t.Fatalf("message %d under %d opens to %q, %v; want %q under %d", id, g, got, err, expected, gen)
		}
	}
	var o storage.ListOutboxTextsNotUnderGenRow
	if err := db.QueryRow("SELECT id, body, oobURLs, quotedBody, keyGen FROM outbox").Scan(&o.ID, &o.Body, &o.Ooburls, &o.Quotedbody, &o.Keygen); err != nil {
		t.Fatal(err)
	}
	queued, err := keys.openText(storedText{body: sql.NullString{String: o.Body, Valid: true}, attachments: o.Ooburls, quote: o.Quotedbody, gen: o.Keygen})
	if o.Keygen != gen || err != nil || queued.body.String != "queued" || queued.attachments.String != "https://x/f" || queued.quote.String != "quoted" {
		t.Fatalf("queued send under %d: %+v, %v", o.Keygen, queued, err)
	}
	var draft string
	var draftGen int64
	if err := db.QueryRow("SELECT body, keyGen FROM chatDraft").Scan(&draft, &draftGen); err != nil {
		t.Fatal(err)
	}
	if got, err := keys.open(draftGen, draft); draftGen != gen || err != nil || got != "draft" {
		t.Fatalf("draft under %d opens to %q, %v", draftGen, got, err)
	}
}

func storedGens(t *testing.T, db *sql.DB) []int64 {
	t.Helper()
	rows, err := db.Query("SELECT DISTINCT keyGen FROM storageKeys ORDER BY keyGen")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var gens []int64
	for rows.Next() {
		var g int64
		if err := rows.Scan(&g); err != nil {
			t.Fatal(err)
		}
		gens = append(gens, g)
	}
	return gens
}

var numberedMessages atomic.Int64

// storeNumberedMessages stores n messages, each "message <its idAttr>",
// sealed under keys' target, in one step as everything stored is.
func storeNumberedMessages(t *testing.T, q *storage.Queries, keys *storeKeys, n int) {
	t.Helper()
	ctx := context.Background()
	for range n {
		idAttr := fmt.Sprint("m", numberedMessages.Add(1))
		body, gen, stored := sealForStore(keys, "message "+idAttr)
		_, err := q.InsertMessage(ctx, storage.InsertMessageParams{
			AccountJid: "me@example.com", IDAttr: nullString(idAttr), RosterJid: nullString("bob@example.com"),
			StanzaType: "chat", Body: nullString(body), KeyGen: gen,
		})
		stored()
		if err != nil {
			t.Error(err)
			return
		}
	}
}

func TestResealingMovesEverythingToTheTargetAndDropsTheOldKey(t *testing.T) {
	db, q, keys := twoKeyStore(t)
	storeNumberedMessages(t, q, keys, 2*sealBatchSize+7)
	storeNumberedMessages(t, q, newStoreKeys(nil), 3)
	storeTestQueuedAndDraft(t, q, keys)

	retarget(t, q, keys, 2)
	if err := resealStored(context.Background(), q, keys); err != nil {
		t.Fatalf("resealStored: %v", err)
	}
	assertAllUnder(t, db, keys, 2, nil)
	if gens := storedGens(t, db); len(gens) != 1 || gens[0] != 2 {
		t.Fatalf("stored keys %v, want 2 alone", gens)
	}
	if keys.key(1) != nil {
		t.Fatal("key 1 is still held")
	}
	reopened, err := openLocalKey(config.StorageConfig{Password: "pw"}, false, q)
	if err != nil {
		t.Fatal(err)
	}
	assertAllUnder(t, db, reopened, 2, nil)
}

func TestResealingToTheClear(t *testing.T) {
	db, q, keys := twoKeyStore(t)
	storeNumberedMessages(t, q, keys, 5)
	storeTestQueuedAndDraft(t, q, keys)

	retarget(t, q, keys, 0)
	if err := resealStored(context.Background(), q, keys); err != nil {
		t.Fatalf("resealStored: %v", err)
	}
	assertAllUnder(t, db, keys, 0, nil)
	if gens := storedGens(t, db); len(gens) != 2 {
		t.Fatalf("stored keys %v: turning encryption off drops them, not resealing", gens)
	}
}

// A run cut short (here by a batch that can't commit) leaves every row it
// reached resealed and the rest as they were, each readable, and the next
// run finishes.
func TestResealingCutShortResumes(t *testing.T) {
	db, q, keys := twoKeyStore(t)
	storeNumberedMessages(t, q, keys, 2*sealBatchSize+7)
	storeTestQueuedAndDraft(t, q, keys)
	retarget(t, q, keys, 2)

	stopAt := sealBatchSize + 50
	if _, err := db.Exec(fmt.Sprintf(`CREATE TRIGGER killed BEFORE UPDATE ON messages WHEN old.id = %d
		BEGIN SELECT RAISE(ABORT, 'killed'); END`, stopAt)); err != nil {
		t.Fatal(err)
	}
	if err := resealStored(context.Background(), q, keys); err == nil || !strings.Contains(err.Error(), "killed") {
		t.Fatalf("resealStored = %v, want it cut short", err)
	}
	var moved, left int
	if err := db.QueryRow("SELECT count(*) FILTER (WHERE keyGen = 2), count(*) FILTER (WHERE keyGen = 1) FROM messages").Scan(&moved, &left); err != nil {
		t.Fatal(err)
	}
	if moved != sealBatchSize || left != sealBatchSize+7 {
		t.Fatalf("%d moved, %d left; want the first batch alone moved", moved, left)
	}
	if gens := storedGens(t, db); len(gens) != 2 {
		t.Fatalf("stored keys %v, want both while rows are under each", gens)
	}

	// The next start.
	if _, err := db.Exec("DROP TRIGGER killed"); err != nil {
		t.Fatal(err)
	}
	reopened, err := openLocalKey(config.StorageConfig{Password: "pw"}, false, q)
	if err != nil {
		t.Fatal(err)
	}
	if reopened.targetGen() != 2 {
		t.Fatalf("the next start seals under %d, want 2", reopened.targetGen())
	}
	if err := resealStored(context.Background(), q, reopened); err != nil {
		t.Fatalf("resealStored: %v", err)
	}
	assertAllUnder(t, db, reopened, 2, nil)
}

// Messages stored and corrected while resealing runs end up under the
// target, each with what was last written.
func TestResealingAlongsideNewAndCorrectedMessages(t *testing.T) {
	db, q, keys := twoKeyStore(t)
	storeNumberedMessages(t, q, keys, 3*sealBatchSize)
	storeTestQueuedAndDraft(t, q, keys)
	retarget(t, q, keys, 2)

	ctx := context.Background()
	corrected := map[int64]string{}
	var wg sync.WaitGroup
	wg.Go(func() {
		for i := range 3 * sealBatchSize {
			id := int64(i + 1)
			if i%3 == 0 {
				body := fmt.Sprint("corrected ", id)
				if err := updateMessageBodyByRowID(ctx, keys, q, id, body); err != nil {
					t.Errorf("correcting %d: %v", id, err)
					return
				}
				corrected[id] = body
			}
			if i%10 == 0 {
				storeNumberedMessages(t, q, keys, 1)
			}
		}
	})
	if err := resealStored(ctx, q, keys); err != nil {
		t.Fatalf("resealStored: %v", err)
	}
	wg.Wait()
	// What was written after the last pass is under the target already.
	assertAllUnder(t, db, keys, 2, corrected)
	if gens := storedGens(t, db); len(gens) != 1 || gens[0] != 2 {
		t.Fatalf("stored keys %v, want 2 alone", gens)
	}
}

// A row its key doesn't open stays as it is, and so does that key.
func TestResealingLeavesWhatDoesNotOpen(t *testing.T) {
	db, q, keys := twoKeyStore(t)
	storeNumberedMessages(t, q, keys, 3)
	storeTestQueuedAndDraft(t, q, keys)
	damaged, err := q.InsertMessage(context.Background(), storage.InsertMessageParams{
		AccountJid: "me@example.com", IDAttr: nullString("damaged"), RosterJid: nullString("bob@example.com"),
		StanzaType: "chat", Body: nullString("not sealed under key 1"), KeyGen: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	retarget(t, q, keys, 2)
	if err := resealStored(context.Background(), q, keys); err != nil {
		t.Fatalf("resealStored: %v", err)
	}
	var gen int64
	if err := db.QueryRow("SELECT keyGen FROM messages WHERE id = ?", damaged).Scan(&gen); err != nil || gen != 1 {
		t.Fatalf("the damaged row is under %d, %v", gen, err)
	}
	if gens := storedGens(t, db); len(gens) != 2 || keys.key(1) == nil {
		t.Fatalf("stored keys %v: key 1 dropped while a row is under it", gens)
	}
	if _, err := db.Exec("DELETE FROM messages WHERE id = ?", damaged); err != nil {
		t.Fatal(err)
	}
	assertAllUnder(t, db, keys, 2, nil)
}
