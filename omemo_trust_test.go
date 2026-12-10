package main

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	omemolib "github.com/jim-ww/omemo-go"

	"github.com/jim-ww/kage/config"
	kageomemo "github.com/jim-ww/kage/crypto/omemo"
	"github.com/jim-ww/kage/storage"
)

// TestOmemoTrustResolver checks each trust policy's decision on a new
// device, before and after another of the contact's devices is verified.
func TestOmemoTrustResolver(t *testing.T) {
	ctx := context.Background()
	_, db, err := storage.Open(filepath.Join(t.TempDir(), "kage.db"))
	if err != nil {
		t.Fatal(err)
	}
	store := kageomemo.NewStore(db, "alice@example.com", omemolib.ProtocolV2)
	resolve := omemoTrustResolver(store)
	newDevice := omemolib.Device{JID: "bob@example.com", ID: 2}
	t.Cleanup(func() { omemoTrust.Store("") })

	check := func(policy string, wantTrusted bool) {
		t.Helper()
		omemoTrust.Store(policy)
		err := resolve(ctx, newDevice, []byte("new key"))
		if wantTrusted && err != nil {
			t.Errorf("%s: new device refused: %v", policy, err)
		}
		if !wantTrusted && !errors.Is(err, omemolib.ErrUntrustedDevice) {
			t.Errorf("%s: err = %v, want ErrUntrustedDevice", policy, err)
		}
	}
	check(config.TrustBlind, true)
	check(config.TrustBTBV, true)
	check(config.TrustManual, false)

	verified := []byte("verified key")
	if err := store.PutRemoteIdentityKey(ctx, omemolib.Device{JID: "bob@example.com", ID: 1}, verified); err != nil {
		t.Fatal(err)
	}
	if err := store.SetTrust(ctx, verified, kageomemo.TrustVerified); err != nil {
		t.Fatal(err)
	}
	check(config.TrustBlind, true)
	check(config.TrustBTBV, false)
	check(config.TrustManual, false)
}
