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
	"github.com/jim-ww/kage/ui"
)

// TestOmemoTrustResolver checks each trust policy's decision on a new
// device, before and after another of the contact's devices is verified.
func TestOmemoTrustResolver(t *testing.T) {
	ctx := context.Background()
	_, db, err := storage.Open(filepath.Join(t.TempDir(), "kage.db"))
	if err != nil {
		t.Fatal(err)
	}
	store := kageomemo.NewStore(db, "alice@example.com", omemolib.ProtocolV2, nil)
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
	if err := store.SetTrust(ctx, omemolib.Device{JID: "bob@example.com", ID: 1}, verified, kageomemo.TrustVerified); err != nil {
		t.Fatal(err)
	}
	check(config.TrustBlind, true)
	check(config.TrustBTBV, false)
	check(config.TrustManual, false)

	// Another key under the verified device's ID doesn't undo that.
	if err := store.PutRemoteIdentityKey(ctx, omemolib.Device{JID: "bob@example.com", ID: 1}, []byte("swapped key")); err != nil {
		t.Fatal(err)
	}
	check(config.TrustBlind, true)
	check(config.TrustBTBV, false)
	check(config.TrustManual, false)

	// Replacing a key nobody verified changes nothing for its peer.
	carol := omemolib.Device{JID: "carol@example.com", ID: 1}
	for _, key := range []string{"carol's key", "carol's new key"} {
		if err := store.PutRemoteIdentityKey(ctx, carol, []byte(key)); err != nil {
			t.Fatal(err)
		}
	}
	newDevice = omemolib.Device{JID: "carol@example.com", ID: 2}
	check(config.TrustBTBV, true)
}

// TestSetDeviceTrust checks the trust lands on the key the user was shown,
// kept for the device if it wasn't yet, and is refused once the device's
// key is another.
func TestSetDeviceTrust(t *testing.T) {
	ctx := context.Background()
	_, db, err := storage.Open(filepath.Join(t.TempDir(), "kage.db"))
	if err != nil {
		t.Fatal(err)
	}
	a := &adapter{sessions: []*accountSession{{account: config.Account{JID: "alice@example.com"}, db: db}}}
	store := kageomemo.NewStore(db, "alice@example.com", omemolib.ProtocolV2, nil)
	key := []byte{0xaa, 0xbb, 0xcc, 0xdd}
	d := ui.OmemoDevice{Protocol: "v2", ID: 7, Fingerprint: omemoFingerprint(key)}

	if err := a.SetDeviceTrust(0, "bob@example.com", d, ui.DeviceVerified); err != nil {
		t.Fatal(err)
	}
	if got, _ := store.TrustLevel(ctx, omemolib.Device{JID: "bob@example.com", ID: 7}, key); got != kageomemo.TrustVerified {
		t.Errorf("trust = %v, want verified", got)
	}
	if got, _ := store.TrustLevel(ctx, omemolib.Device{JID: "carol@example.com", ID: 7}, key); got != omemolib.TrustUndecided {
		t.Errorf("trust of the same key at carol = %v, want undecided", got)
	}
	if ok, _ := store.HasVerified(ctx, "bob@example.com"); !ok {
		t.Error("the device's key wasn't kept: bob has no verified device")
	}

	d.Fingerprint = omemoFingerprint([]byte{1, 2, 3, 4})
	if err := a.SetDeviceTrust(0, "bob@example.com", d, ui.DeviceTrusted); err == nil {
		t.Error("trust set on a key the device no longer has")
	}
}
