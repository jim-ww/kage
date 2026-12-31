package main

import (
	"context"
	"testing"

	omemolib "github.com/jim-ww/omemo-go"

	"github.com/jim-ww/kage/config"
	kageomemo "github.com/jim-ww/kage/crypto/omemo"
	"github.com/jim-ww/kage/ui"
)

// TestOwnKeys: the account vouches for the device kage is, by the key it
// holds, and for its other devices the user verified, no others.
func TestOwnKeys(t *testing.T) {
	const jid = "alice@example.com"
	ctx := context.Background()
	s := newTestAccountSession(t)
	s.account = config.Account{JID: jid}
	mgr := newTestManager(t, jid)
	s.omemoMgrV1.Store(mgr)
	store := s.omemoStore(omemolib.ProtocolV1)

	if err := store.SetDevices(ctx, jid, []omemolib.DeviceID{mgr.LocalDevice().ID, 1, 2, 3}); err != nil {
		t.Fatal(err)
	}
	verified := []byte{1, 1, 1, 1}
	for id, trust := range map[omemolib.DeviceID]omemolib.TrustState{1: kageomemo.TrustVerified, 2: omemolib.TrustTrusted} {
		dev := omemolib.Device{JID: jid, ID: id}
		key := []byte{byte(id), 1, 1, 1}
		if err := store.PutRemoteIdentityKey(ctx, dev, key); err != nil {
			t.Fatal(err)
		}
		if err := store.SetTrust(ctx, dev, key, trust); err != nil {
			t.Fatal(err)
		}
	}

	got, err := (&adapter{sessions: []*accountSession{s}}).OwnKeys(0)
	if err != nil {
		t.Fatal(err)
	}
	bundle, err := mgr.Bundle(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := []ui.OmemoDevice{
		{Protocol: "v1", ID: uint32(mgr.LocalDevice().ID), Fingerprint: omemoFingerprint(bundle.IdentityKey), Trust: ui.DeviceVerified},
		{Protocol: "v1", ID: 1, Fingerprint: omemoFingerprint(verified), Trust: ui.DeviceVerified},
	}
	if len(got.Devices) != 2 || got.Devices[0] != want[0] || got.Devices[1] != want[1] {
		t.Errorf("got %+v\nwant %+v", got.Devices, want)
	}
}
