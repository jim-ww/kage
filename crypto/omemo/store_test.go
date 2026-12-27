package omemo

import (
	"context"
	"path/filepath"
	"sync"
	"testing"

	omemolib "github.com/jim-ww/omemo-go"

	"github.com/jim-ww/kage/storage"
)

// fakeTransport is an in-memory omemolib.Transport shared by both ends of a
// test conversation, standing in for XEP-0384 PEP publish/fetch.
type fakeTransport struct {
	mu      sync.Mutex
	devices map[string]omemolib.DeviceList
	bundles map[omemolib.Device]omemolib.Bundle
}

func newFakeTransport() *fakeTransport {
	return &fakeTransport{
		devices: make(map[string]omemolib.DeviceList),
		bundles: make(map[omemolib.Device]omemolib.Bundle),
	}
}

func (t *fakeTransport) FetchDeviceList(_ context.Context, jid string) (omemolib.DeviceList, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.devices[jid], nil
}

func (t *fakeTransport) PublishDeviceList(_ context.Context, list omemolib.DeviceList) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.devices[list.JID] = list
	return nil
}

func (t *fakeTransport) FetchBundle(_ context.Context, dev omemolib.Device) (omemolib.Bundle, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.bundles[dev], nil
}

func (t *fakeTransport) PublishBundle(_ context.Context, bundle omemolib.Bundle) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.bundles[bundle.Device] = bundle
	return nil
}

func openTestDB(t *testing.T) *storage.Queries {
	t.Helper()
	_, db, err := storage.Open(filepath.Join(t.TempDir(), "kage.db"))
	if err != nil {
		t.Fatalf("opening test database: %v", err)
	}
	return db
}

// TestStoreEndToEndConversation exercises Store (backed by a real sqlite
// database, via the same schema kage ships) through a full OMEMO exchange,
// for both protocols: alice sends bob a first message (X3DH + key-exchange),
// bob decrypts and replies on the now-established session.
func TestStoreEndToEndConversation(t *testing.T) {
	for _, protocol := range []omemolib.Protocol{omemolib.ProtocolV2, omemolib.ProtocolV1} {
		t.Run(protocol.String(), func(t *testing.T) { testStoreEndToEndConversation(t, protocol) })
	}
}

func testStoreEndToEndConversation(t *testing.T, protocol omemolib.Protocol) {
	ctx := context.Background()
	db := openTestDB(t)
	transport := newFakeTransport()

	aliceJID, bobJID := "alice@example.com", "bob@example.com"
	aliceStore := NewStore(db, aliceJID, protocol, nil)
	bobStore := NewStore(db, bobJID, protocol, nil)

	if err := omemolib.InitIdentity(ctx, aliceStore, aliceJID, 1, protocol); err != nil {
		t.Fatalf("InitIdentity(alice): %v", err)
	}
	if err := omemolib.InitIdentity(ctx, bobStore, bobJID, 1, protocol); err != nil {
		t.Fatalf("InitIdentity(bob): %v", err)
	}

	trustAll := omemolib.WithTrustResolver(func(ctx context.Context, dev omemolib.Device, identityKey []byte) error { return nil })
	aliceMgr, err := omemolib.NewManager(ctx, aliceStore, transport, protocol, trustAll)
	if err != nil {
		t.Fatalf("NewManager(alice): %v", err)
	}
	bobMgr, err := omemolib.NewManager(ctx, bobStore, transport, protocol, trustAll)
	if err != nil {
		t.Fatalf("NewManager(bob): %v", err)
	}

	if err := aliceMgr.PublishBundle(ctx); err != nil {
		t.Fatalf("PublishBundle(alice): %v", err)
	}
	if err := bobMgr.PublishBundle(ctx); err != nil {
		t.Fatalf("PublishBundle(bob): %v", err)
	}
	if err := transport.PublishDeviceList(ctx, omemolib.DeviceList{JID: bobJID, Devices: []omemolib.DeviceID{bobMgr.LocalDevice().ID}}); err != nil {
		t.Fatalf("publishing bob's device list: %v", err)
	}
	if err := transport.PublishDeviceList(ctx, omemolib.DeviceList{JID: aliceJID, Devices: []omemolib.DeviceID{aliceMgr.LocalDevice().ID}}); err != nil {
		t.Fatalf("publishing alice's device list: %v", err)
	}

	msg, deviceErrs, err := aliceMgr.EncryptMessage(ctx, bobJID, []byte("hello bob"))
	if err != nil {
		t.Fatalf("EncryptMessage: %v (device errors: %v)", err, deviceErrs)
	}

	plaintext, err := bobMgr.DecryptMessage(ctx, msg)
	if err != nil {
		t.Fatalf("DecryptMessage: %v", err)
	}
	if string(plaintext) != "hello bob" {
		t.Fatalf("plaintext = %q, want %q", plaintext, "hello bob")
	}

	// Reply on the now-established session (no KeyExchange this time).
	reply, _, err := bobMgr.EncryptMessage(ctx, aliceJID, []byte("hi alice"))
	if err != nil {
		t.Fatalf("EncryptMessage (reply): %v", err)
	}
	if len(reply.Keys) != 1 || reply.Keys[0].KeyExchange != nil {
		t.Fatalf("reply should reuse the established session, got KeyExchange = %+v", reply.Keys)
	}

	replyPlaintext, err := aliceMgr.DecryptMessage(ctx, reply)
	if err != nil {
		t.Fatalf("DecryptMessage (reply): %v", err)
	}
	if string(replyPlaintext) != "hi alice" {
		t.Fatalf("reply plaintext = %q, want %q", replyPlaintext, "hi alice")
	}
}

// TestTrustVerified checks a verified key reads as trusted to omemolib, as
// verified to kage, and marks its peer as having one.
func TestTrustVerified(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	v1 := NewStore(db, "alice@example.com", omemolib.ProtocolV1, nil)
	v2 := NewStore(db, "alice@example.com", omemolib.ProtocolV2, nil)
	key := []byte("bob's key")
	bob := omemolib.Device{JID: "bob@example.com", ID: 7}
	if err := v1.PutRemoteIdentityKey(ctx, bob, key); err != nil {
		t.Fatal(err)
	}
	if ok, err := v2.HasVerified(ctx, "bob@example.com"); err != nil || ok {
		t.Fatalf("HasVerified before = %v, %v", ok, err)
	}
	if err := v1.SetTrust(ctx, bob, key, TrustVerified); err != nil {
		t.Fatal(err)
	}
	if got, _ := v1.Trust(ctx, bob, key); got != omemolib.TrustTrusted {
		t.Errorf("Trust = %v, want trusted", got)
	}
	if got, _ := v1.TrustLevel(ctx, bob, key); got != TrustVerified {
		t.Errorf("TrustLevel = %v, want verified", got)
	}
	if ok, err := v2.HasVerified(ctx, "bob@example.com"); err != nil || !ok {
		t.Errorf("HasVerified after, from the other protocol = %v, %v", ok, err)
	}
	if ok, _ := v1.HasVerified(ctx, "carol@example.com"); ok {
		t.Error("HasVerified true for a peer with no verified key")
	}
}

// TestTrustIsPerPeer checks a decision on a key says nothing about the same
// key listed among another peer's devices, verified included.
func TestTrustIsPerPeer(t *testing.T) {
	ctx := context.Background()
	s := NewStore(openTestDB(t), "alice@example.com", omemolib.ProtocolV2, nil)
	key := []byte("mallory's key")
	mallory := omemolib.Device{JID: "mallory@example.com", ID: 5}
	planted := omemolib.Device{JID: "bob@example.com", ID: 5}
	for _, dev := range []omemolib.Device{mallory, planted} {
		if err := s.PutRemoteIdentityKey(ctx, dev, key); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SetTrust(ctx, mallory, key, TrustVerified); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Trust(ctx, planted, key); err != nil || got != omemolib.TrustUndecided {
		t.Errorf("trust at bob = %v, %v; want undecided", got, err)
	}
	if ok, err := s.HasVerified(ctx, planted.JID); err != nil || ok {
		t.Errorf("HasVerified(bob) = %v, %v; want false", ok, err)
	}
	if err := s.PutRemoteIdentityKey(ctx, planted, []byte("bob's key")); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.HasVerified(ctx, planted.JID); err != nil || ok {
		t.Errorf("HasVerified(bob) after the key was replaced = %v, %v; want false", ok, err)
	}
	if err := s.SetTrust(ctx, planted, key, omemolib.TrustUntrusted); err != nil {
		t.Fatal(err)
	}
	if got, err := s.TrustLevel(ctx, mallory, key); err != nil || got != TrustVerified {
		t.Errorf("trust at mallory after blocking at bob = %v, %v; want verified", got, err)
	}
}
