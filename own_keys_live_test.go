//go:build integration

package main

import (
	"context"
	"testing"
)

// TestOwnKeysArePeerDevices: the keys an account vouches for are what a
// contact sees its devices have.
func TestOwnKeysArePeerDevices(t *testing.T) {
	ctx := context.Background()
	tlsConfig := devtestTLSConfig(t)
	aliceA, alice := newOmemoRoomTestAccount(ctx, t, tlsConfig)
	bobA, _ := newOmemoRoomTestAccount(ctx, t, tlsConfig)
	own, err := aliceA.OwnKeys(0)
	if err != nil {
		t.Fatal(err)
	}
	seen, err := bobA.PeerDevices(0, bareJID(alice.account.JID))
	if err != nil {
		t.Fatal(err)
	}
	if len(own.Devices) == 0 || len(own.Devices) != len(seen.Devices) {
		t.Fatalf("own %+v\nseen %+v", own.Devices, seen.Devices)
	}
	for _, o := range own.Devices {
		found := false
		for _, d := range seen.Devices {
			found = found || d.Protocol == o.Protocol && d.ID == o.ID && d.Fingerprint == o.Fingerprint
		}
		if !found {
			t.Errorf("%+v isn't among what's seen: %+v", o, seen.Devices)
		}
	}
}
