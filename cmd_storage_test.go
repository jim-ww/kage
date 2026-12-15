package main

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/jim-ww/kage/storage"
)

func TestRotateKeyReportsResealingUntilDone(t *testing.T) {
	db, q, keys := twoKeyStore(t)
	storeNumberedMessages(t, q, keys, 2*sealBatchSize+7)
	storeTestQueuedAndDraft(t, q, keys)

	a := &adapter{queries: q, keys: keys}
	rot, err := a.RotateStorageKey()
	if err != nil {
		t.Fatal(err)
	}
	if rot.Gen != 3 || rot.Total != 2*sealBatchSize+7+2 {
		t.Fatalf("rotation %+v, want generation 3 with every row to reseal", rot)
	}
	var out bytes.Buffer
	if err := reportResealing(&out, rot, a.StorageJobStatus); err != nil {
		t.Fatalf("reportResealing: %v", err)
	}
	if !strings.Contains(out.String(), "re-encrypted 209 ") {
		t.Fatalf("reported %q", out.String())
	}
	assertAllUnder(t, db, keys, 3, nil)
}

func TestRotateKeyReportsWhatDoesNotDecrypt(t *testing.T) {
	_, q, keys := twoKeyStore(t)
	storeTestQueuedAndDraft(t, q, keys)
	if _, err := q.InsertMessage(context.Background(), storage.InsertMessageParams{
		AccountJid: "me@example.com", IDAttr: nullString("damaged"), RosterJid: nullString("bob@example.com"),
		StanzaType: "chat", Body: nullString("not sealed under key 1"), KeyGen: 1,
	}); err != nil {
		t.Fatal(err)
	}
	a := &adapter{queries: q, keys: keys}
	rot, err := a.RotateStorageKey()
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := reportResealing(&out, rot, a.StorageJobStatus); err == nil || !strings.Contains(err.Error(), "1 stored items don't decrypt") {
		t.Fatalf("reportResealing = %v", err)
	}
}
