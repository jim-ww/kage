//go:build integration

package xmpp

import (
	"bytes"
	"context"
	"testing"

	omemolib "github.com/jim-ww/omemo-go"
	"mellium.im/xmpp/jid"
	"mellium.im/xmpp/pubsub"
	"mellium.im/xmpp/stanza"
)

func testOmemoBundle(owner string, id omemolib.DeviceID, fill byte) omemolib.Bundle {
	return omemolib.Bundle{
		Device:      omemolib.Device{JID: owner, ID: id},
		IdentityKey: bytes.Repeat([]byte{fill}, 32),
		SignedPreKey: omemolib.SignedPreKey{
			ID:        7,
			Public:    bytes.Repeat([]byte{fill + 1}, 32),
			Signature: bytes.Repeat([]byte{fill + 2}, 64),
		},
		PreKeys: []omemolib.PreKey{{ID: 1, Public: bytes.Repeat([]byte{fill + 3}, 32)}},
	}
}

func dialAliceBob(t *testing.T, aliceAcc, bobAcc testAccount) (alice, bob *Client) {
	t.Helper()
	tlsConfig := devtestTLSConfig(t)
	ctx := context.Background()
	alice, err := Dial(ctx, aliceAcc.jid, aliceAcc.pw, tlsConfig)
	if err != nil {
		t.Fatalf("dial alice: %v", err)
	}
	t.Cleanup(func() { alice.Close() })
	bob, err = Dial(ctx, bobAcc.jid, bobAcc.pw, tlsConfig)
	if err != nil {
		t.Fatalf("dial bob: %v", err)
	}
	t.Cleanup(func() { bob.Close() })
	return alice, bob
}

// TestOmemoBundlesNode checks bundles are items of one node, each under its
// device id, every one kept even where the node existed configured to keep
// one (XEP-0384 §5.3.2), and fetched by anyone.
func TestOmemoBundlesNode(t *testing.T) {
	aliceAcc := newAccount(t)
	alice, bob := dialAliceBob(t, aliceAcc, newAccount(t))
	ctx := context.Background()
	_ = alice.deleteNode(ctx, omemoBundlesNode)
	// A node as PEP creates it by default: one item, presence access.
	if _, err := pubsub.Publish(ctx, alice.session, omemoBundlesNode, "1", omemoBundleTokens(testOmemoBundle(aliceAcc.jid, 1, 0x01))); err != nil {
		t.Fatalf("creating node: %v", err)
	}

	a, b := testOmemoBundle(aliceAcc.jid, 101, 0x10), testOmemoBundle(aliceAcc.jid, 102, 0x20)
	for _, bundle := range []omemolib.Bundle{a, b} {
		if err := alice.PublishOmemoBundle(ctx, bundle); err != nil {
			t.Fatalf("PublishOmemoBundle(%d): %v", bundle.Device.ID, err)
		}
	}

	ids := map[string]bool{}
	iter := pubsub.FetchIQ(ctx, stanza.IQ{To: jid.MustParse(aliceAcc.jid)}, bob.session, pubsub.Query{Node: omemoBundlesNode})
	for iter.Next() {
		id, _ := iter.Item()
		ids[id] = true
	}
	if err := iter.Err(); err != nil {
		t.Fatalf("fetching node: %v", err)
	}
	iter.Close()
	if !ids["101"] || !ids["102"] {
		t.Errorf("node items = %v, want 101 and 102", ids)
	}

	for _, want := range []omemolib.Bundle{a, b} {
		got, err := bob.FetchOmemoBundle(ctx, want.Device)
		if err != nil {
			t.Fatalf("FetchOmemoBundle(%d): %v", want.Device.ID, err)
		}
		if !bytes.Equal(got.IdentityKey, want.IdentityKey) {
			t.Errorf("bundle %d IdentityKey = %x, want %x", want.Device.ID, got.IdentityKey, want.IdentityKey)
		}
	}

	if err := alice.DeleteOmemoBundle(ctx, a.Device.ID); err != nil {
		t.Fatalf("DeleteOmemoBundle: %v", err)
	}
	if _, err := bob.FetchOmemoBundle(ctx, a.Device); err == nil {
		t.Error("deleted bundle still fetched")
	}
}

// TestOmemoBundleOldNode checks a bundle still at the node of its own kage
// used to publish it to is found, and that publishing it again moves it.
func TestOmemoBundleOldNode(t *testing.T) {
	aliceAcc := newAccount(t)
	alice, bob := dialAliceBob(t, aliceAcc, newAccount(t))
	ctx := context.Background()
	want := testOmemoBundle(aliceAcc.jid, 103, 0x30)
	old := omemoWireV2.bundleNode(want.Device.ID)
	if _, err := pubsub.Publish(ctx, alice.session, old, omemoItemID, omemoBundleTokens(want)); err != nil {
		t.Fatalf("publishing to old node: %v", err)
	}
	alice.makeNodeOpen(ctx, old)

	got, err := bob.FetchOmemoBundle(ctx, want.Device)
	if err != nil {
		t.Fatalf("FetchOmemoBundle: %v", err)
	}
	if !bytes.Equal(got.IdentityKey, want.IdentityKey) {
		t.Errorf("IdentityKey = %x, want %x", got.IdentityKey, want.IdentityKey)
	}

	if err := alice.PublishOmemoBundle(ctx, want); err != nil {
		t.Fatalf("PublishOmemoBundle: %v", err)
	}
	iter := pubsub.Fetch(ctx, alice.session, pubsub.Query{Node: old})
	for iter.Next() {
		t.Error("old node still has items after publishing again")
	}
	iter.Close()
	_ = alice.DeleteOmemoBundle(ctx, want.Device.ID)
}
