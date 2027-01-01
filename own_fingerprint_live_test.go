//go:build integration

package main

import (
	"bytes"
	"context"
	"testing"
)

// TestOwnFingerprintIsOurs: the fingerprint shown for the device kage is
// comes from the key it holds, not from the server, which could have
// swapped it for contacts and us alike.
func TestOwnFingerprintIsOurs(t *testing.T) {
	ctx := context.Background()
	a, s := newOmemoRoomTestAccount(ctx, t, devtestTLSConfig(t))
	bundle, err := s.omemoV1().Bundle(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ours := omemoFingerprint("v1", bundle.IdentityKey)
	bundle.IdentityKey = bytes.Repeat([]byte{0x42}, len(bundle.IdentityKey))
	if err := s.client.Load().PublishOmemoBundleV1(ctx, bundle); err != nil {
		t.Fatal(err)
	}
	got, err := a.FetchOwnDeviceList(0)
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, d := range append(got.Local, got.Devices...) {
		if d.Protocol != "v1" {
			continue
		}
		checked++
		if d.Fingerprint != ours {
			t.Errorf("device %d shown as %s, want %s", d.ID, d.Fingerprint, ours)
		}
	}
	if checked != 2 {
		t.Errorf("checked %d devices, want ours in both lists", checked)
	}
}
