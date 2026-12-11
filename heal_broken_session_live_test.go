//go:build integration

package main

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/jim-ww/kage/config"
	kageomemo "github.com/jim-ww/kage/crypto/omemo"
	"github.com/jim-ww/kage/storage"
	"github.com/jim-ww/kage/xmpp"
	omemolib "github.com/jim-ww/omemo-go"
)

// TestHealBrokenSessionReachesDevice checks healBrokenSession's
// key-transport reply reaches the device that needed it, and that device
// alone, even when the cached device list for its owner doesn't have it.
func TestHealBrokenSessionReachesDevice(t *testing.T) {
	tlsConfig := devtestTLSConfig(t)
	ctx := context.Background()

	aliceClient, err := xmpp.Dial(ctx, "alice@localhost", "alicepw", tlsConfig)
	if err != nil {
		t.Fatalf("dial alice: %v", err)
	}
	t.Cleanup(func() { aliceClient.Close() })

	_, aliceDB, err := storage.Open(filepath.Join(t.TempDir(), "alice-heal.db"))
	if err != nil {
		t.Fatalf("open alice storage: %v", err)
	}

	aliceSess := &accountSession{
		account: config.Account{JID: "alice@localhost", Password: "alicepw"},
		db:      aliceDB,
	}
	aliceSess.client.Store(aliceClient)
	setupOmemo(ctx, aliceSess)
	if aliceSess.omemoV1() == nil {
		t.Fatal("setupOmemo(alice): omemoMgrV1 is nil")
	}

	bob := newOmemoTestSession(ctx, t, "bob@localhost", "bobpw", tlsConfig)
	bobDevice := bob.omemoV1().LocalDevice()

	// Seed a stale, non-empty cache for bob that's missing his real device.
	store := kageomemo.NewStore(aliceDB, "alice@localhost", omemolib.ProtocolV1)
	if err := store.SetDevices(ctx, "bob@localhost", []omemolib.DeviceID{999999}); err != nil {
		t.Fatalf("seeding stale device cache: %v", err)
	}

	if err := healBrokenSession(ctx, aliceSess, aliceSess.omemoV1(), omemolib.ProtocolV1, bobDevice, "bob@localhost"); err != nil {
		t.Fatalf("healBrokenSession: %v", err)
	}

	// The strongest proof the heal actually reached bob's live device: a
	// real OMEMO stanza addressed to him arrives over the wire, not just
	// that healBrokenSession returned without logging an error.
	deadline := time.After(15 * time.Second)
	for {
		select {
		case ev := <-bob.client.Load().Events():
			msgEv, ok := ev.(xmpp.MessageEvent)
			// Presence bursts, and any unrelated message left queued
			// server-side by another test sharing this devtest instance
			// (e.g. an offline plaintext send to bob@localhost from a
			// different test's run) - keep waiting for the actual OMEMO
			// reply rather than failing on the first unrelated event.
			if !ok || msgEv.EncryptedV1 == nil {
				continue
			}
			enc, err := xmpp.DecodeOmemoMessageV1(msgEv.EncryptedV1, "alice@localhost")
			if err != nil {
				t.Fatal(err)
			}
			if len(enc.Keys) != 1 || enc.Keys[0].Device != bobDevice.ID {
				t.Fatalf("the reply has keys %+v, want one, for bob's device %d", enc.Keys, bobDevice.ID)
			}
			return
		case <-deadline:
			t.Fatal("timed out waiting for bob to receive the healing key-transport reply")
		}
	}
}
