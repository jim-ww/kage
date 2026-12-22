//go:build integration

package xmpp

import (
	"bytes"
	"context"
	"testing"

	"mellium.im/xmpp/pubsub"
)

// TestPublishOpenPGPKey: publishing a key adds it to the keys announced,
// each node configured as XEP-0373 §4 and §6.2 have it, and a key is read
// from its node's newest item.
func TestPublishOpenPGPKey(t *testing.T) {
	aliceAcc := newAccount(t)
	alice, bob := dialAliceBob(t, aliceAcc, newAccount(t))
	ctx := context.Background()
	const fprA, fprB = "1357B01865B2503C18453D208CAC2A9678548E35", "67819B343B2AB70DED9320872C6464AF2A8E4C02"
	clear := func() {
		for _, n := range []string{pepMetadataNode, pepKeyNodePrefix + fprA, pepKeyNodePrefix + fprB} {
			_ = alice.deleteNode(ctx, n)
		}
	}
	clear()
	t.Cleanup(clear)

	if err := alice.PublishOpenPGPKey(ctx, fprA, []byte("key A, old")); err != nil {
		t.Fatal(err)
	}
	if err := alice.PublishOpenPGPKey(ctx, fprB, []byte("key B")); err != nil {
		t.Fatal(err)
	}
	if err := alice.PublishOpenPGPKey(ctx, fprA, []byte("key A")); err != nil {
		t.Fatal(err)
	}

	keys, err := bob.FetchOpenPGPKeyMetadata(ctx, aliceAcc.jid)
	if err != nil {
		t.Fatal(err)
	}
	if len(keys) != 2 || keys[0].Fingerprint != fprA || keys[1].Fingerprint != fprB {
		t.Fatalf("announced keys = %+v, want %s then %s", keys, fprA, fprB)
	}
	for _, k := range keys {
		if k.Date.IsZero() {
			t.Errorf("key %s announced without a date", k.Fingerprint)
		}
	}

	data, err := bob.FetchOpenPGPKey(ctx, aliceAcc.jid, fprA)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, []byte("key A")) {
		t.Errorf("key A = %q, want its newest item", data)
	}

	for _, n := range []string{pepMetadataNode, pepKeyNodePrefix + fprA} {
		cfg, err := pubsub.GetConfig(ctx, alice.session, n)
		if err != nil {
			t.Fatalf("node %s config: %v", n, err)
		}
		for _, o := range openPGPNodeOptions {
			v, _ := cfg.Raw(o.field)
			if len(v) != 1 || (v[0] != o.value && !(o.value == "false" && v[0] == "0")) {
				t.Errorf("node %s %s = %v, want %s", n, o.field, v, o.value)
			}
		}
	}
}
