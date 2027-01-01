//go:build integration

package main

import (
	"context"
	"encoding/hex"
	"slices"
	"testing"
	"time"

	omemolib "github.com/jim-ww/omemo-go"

	kageomemo "github.com/jim-ww/kage/crypto/omemo"
	"github.com/jim-ww/kage/ui"
)

// verifyAnother has s's user have verified a device of jid's other than the
// ones it uses: those wait for approval from then on.
func verifyAnother(t *testing.T, s *accountSession, jid string) {
	t.Helper()
	ctx := context.Background()
	store := s.omemoStore(omemolib.ProtocolV1)
	dev, key := omemolib.Device{JID: jid, ID: 1}, []byte("the one compared in person")
	if err := store.PutRemoteIdentityKey(ctx, dev, key); err != nil {
		t.Fatal(err)
	}
	if err := store.SetTrust(ctx, dev, key, kageomemo.TrustVerified); err != nil {
		t.Fatal(err)
	}
}

// decide sets what a's user thinks of the device sender uses.
func decide(t *testing.T, a *adapter, sender *accountSession, trust ui.DeviceTrust) {
	t.Helper()
	dev := sender.omemoV1().LocalDevice()
	key, ok, err := a.sessions[0].omemoStore(omemolib.ProtocolV1).RemoteIdentityKey(context.Background(), dev)
	if err != nil || !ok {
		t.Fatalf("the sender's key: %v, %v", ok, err)
	}
	if err := a.SetDeviceTrust(0, dev.JID, ui.OmemoDevice{Protocol: "v1", ID: uint32(dev.ID), Key: hex.EncodeToString(key)}, trust); err != nil {
		t.Fatal(err)
	}
}

// awaitMark waits for chat's last message to be body, and checks whether
// it's marked as from an untrusted device.
func awaitMark(t *testing.T, s *accountSession, chat, body string, want bool) ui.Message {
	t.Helper()
	var last ui.Message
	eventually(t, 5*time.Second, "reading "+body, func() bool {
		hist := loadHistory(context.Background(), s, chat, chat)
		if len(hist) == 0 {
			return false
		}
		last = hist[len(hist)-1]
		return last.Content == body
	})
	if got := last.UntrustedKey != ""; got != want {
		t.Errorf("%q marked: %v, want %v", body, got, want)
	}
	return last
}

// TestUntrustedSenderMarked checks a message from a device waiting for the
// user's trust is marked (XEP-0384 §8) however it comes, until they trust
// it; one the trust policy lets in by itself isn't.
func TestUntrustedSenderMarked(t *testing.T) {
	ctx := context.Background()

	t.Run("live", func(t *testing.T) {
		tlsConfig := devtestTLSConfig(t)
		aliceA, alice := newOmemoRoomTestAccount(ctx, t, tlsConfig)
		bobA, bob := newOmemoRoomTestAccount(ctx, t, tlsConfig)
		from := alice.account.JID
		send := func(body string, opts ui.SendOptions) string {
			t.Helper()
			id, err := aliceA.Send(0, bob.account.JID, body, opts)
			if err != nil {
				t.Fatal(err)
			}
			return id
		}
		first := send("nobody is verified", ui.SendOptions{})
		awaitMark(t, bob, from, "nobody is verified", false)

		verifyAnother(t, bob, from)
		send("nobody is verified, corrected", ui.SendOptions{ReplaceID: first})
		awaitMark(t, bob, from, "nobody is verified, corrected", true)
		send("from a new phone", ui.SendOptions{})
		awaitMark(t, bob, from, "from a new phone", true)

		decide(t, bobA, alice, ui.DeviceUndecided)
		awaitMark(t, bob, from, "from a new phone", true)
		decide(t, bobA, alice, ui.DeviceVerified)
		for _, m := range loadHistory(ctx, bob, from, from) {
			if m.UntrustedKey != "" {
				t.Errorf("%q still marked, its device verified", m.Content)
			}
		}
		send("verified now", ui.SendOptions{})
		awaitMark(t, bob, from, "verified now", false)
	})

	t.Run("archive", func(t *testing.T) {
		aliceAcc, bobAcc := newAccount(t), newAccount(t)
		tlsConfig := devtestTLSConfig(t)
		alice := newOmemoTestSession(ctx, t, aliceAcc.jid, aliceAcc.pw, tlsConfig)
		bob := newOmemoTestSession(ctx, t, bobAcc.jid, bobAcc.pw, tlsConfig)
		alice.roster.Store(&map[string]rosterEntry{bobAcc.jid: {Subs: "both"}})
		bob.roster.Store(&map[string]rosterEntry{aliceAcc.jid: {Subs: "both"}})
		verifyAnother(t, bob, aliceAcc.jid)
		a := &adapter{sessions: []*accountSession{alice}}
		if _, err := a.send(ctx, 0, bobAcc.jid, "while you were away", ui.SendOptions{}); err != nil {
			t.Fatal(err)
		}
		eventually(t, 10*time.Second, "the archive has it", func() bool {
			if err := syncArchive(ctx, nil, 0, bob, bob.client.Load()); err != nil {
				t.Fatal(err)
			}
			return len(loadHistory(ctx, bob, aliceAcc.jid, aliceAcc.jid)) > 0
		})
		awaitMark(t, bob, aliceAcc.jid, "while you were away", true)
	})

	t.Run("room", func(t *testing.T) {
		tlsConfig := devtestTLSConfig(t)
		aliceA, alice := newOmemoRoomTestAccount(ctx, t, tlsConfig)
		bobA, bob := newOmemoRoomTestAccount(ctx, t, tlsConfig)
		room := newTestRoom(t, aliceA, "alice")
		client := alice.client.Load()
		if err := client.SetRoomConfig(ctx, room, map[string]string{"muc#roomconfig_membersonly": "1", "muc#roomconfig_whois": "anyone"}); err != nil {
			t.Fatal(err)
		}
		if err := client.SetAffiliation(ctx, room, bob.account.JID, "member"); err != nil {
			t.Fatal(err)
		}
		alice.refreshRoomInfo(ctx, client, room)
		joinTestRoom(t, bobA, room, "bob")
		verifyAnother(t, bob, alice.account.JID)
		eventually(t, 5*time.Second, "alice seeing bob", func() bool { return slices.Contains(alice.roomRecipients(room), bob.account.JID) })

		id, err := aliceA.Send(0, room, "to all", ui.SendOptions{})
		if err != nil {
			t.Fatal(err)
		}
		awaitMark(t, bob, room, "to all", true)
		decide(t, bobA, alice, ui.DeviceTrusted)
		awaitMark(t, bob, room, "to all", false)

		decide(t, bobA, alice, ui.DeviceUndecided)
		if _, err := aliceA.Send(0, room, "to all, corrected", ui.SendOptions{ReplaceID: id}); err != nil {
			t.Fatal(err)
		}
		awaitMark(t, bob, room, "to all, corrected", true)
	})
}
