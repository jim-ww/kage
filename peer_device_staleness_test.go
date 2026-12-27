package main

import (
	"context"
	"errors"
	"testing"
	"time"

	omemolib "github.com/jim-ww/omemo-go"

	"github.com/jim-ww/kage/config"
)

// countingSync stands in for Manager.SyncDevices.
type countingSync struct {
	calls int
	err   error
}

func (c *countingSync) sync(context.Context, string) error {
	c.calls++
	return c.err
}

func syncKey(protocol omemolib.Protocol, peer string) string {
	return protocol.String() + "\x00" + peer
}

// TestRefreshPeerDevicesThrottles pins the throttle: without it a busy
// conversation puts a device-list PEP IQ in front of every single message.
func TestRefreshPeerDevicesThrottles(t *testing.T) {
	ctx := context.Background()
	s := &accountSession{account: config.Account{JID: "me@example.test"}}
	sync := &countingSync{}

	// First send on a cold cache must fetch - this is what closes the gap
	// omemo-go leaves: it only auto-fetches when the cache is completely
	// empty, so a stale-but-non-empty list silently encrypts to the wrong
	// devices and reports success.
	refreshPeerDevicesIfStale(ctx, s, omemolib.ProtocolV1, "bob@example.test", sync.sync)
	if sync.calls != 1 {
		t.Fatalf("cold cache: %d syncs, want 1", sync.calls)
	}

	for range 10 {
		refreshPeerDevicesIfStale(ctx, s, omemolib.ProtocolV1, "bob@example.test", sync.sync)
	}
	if sync.calls != 1 {
		t.Errorf("after 10 further sends: %d syncs, want 1 - the throttle is not holding", sync.calls)
	}

	// Each protocol keeps its own device list, so one being fresh says
	// nothing about the other.
	refreshPeerDevicesIfStale(ctx, s, omemolib.ProtocolV2, "bob@example.test", sync.sync)
	if sync.calls != 2 {
		t.Errorf("v2 on a fresh v1: %d syncs, want 2", sync.calls)
	}

	// So does each peer.
	refreshPeerDevicesIfStale(ctx, s, omemolib.ProtocolV1, "carol@example.test", sync.sync)
	if sync.calls != 3 {
		t.Errorf("a second peer: %d syncs, want 3", sync.calls)
	}
}

func TestRefreshPeerDevicesRefetchesOnceStale(t *testing.T) {
	ctx := context.Background()
	s := &accountSession{account: config.Account{JID: "me@example.test"}}
	sync := &countingSync{}
	const peer = "bob@example.test"

	s.peerDeviceSyncedAt = map[string]time.Time{
		syncKey(omemolib.ProtocolV1, peer): time.Now().Add(-peerDeviceSyncInterval - time.Minute),
	}
	refreshPeerDevicesIfStale(ctx, s, omemolib.ProtocolV1, peer, sync.sync)
	if sync.calls != 1 {
		t.Fatalf("a list older than peerDeviceSyncInterval was not re-fetched (%d syncs)", sync.calls)
	}
	if last := s.peerDeviceSyncedAt[syncKey(omemolib.ProtocolV1, peer)]; time.Since(last) > time.Minute {
		t.Errorf("sync timestamp was not refreshed (last = %v)", last)
	}
}

// A new connection may have missed a contact's new device: the next send to
// them fetches their list again, however lately it was. One not a contact
// sends us no changes at any time, so nothing's new about theirs.
func TestNewConnectionRefetchesContactsDevices(t *testing.T) {
	ctx := context.Background()
	s := &accountSession{account: config.Account{JID: "me@example.test"}}
	sync := &countingSync{}
	const contact, other = "bob@example.test", "carol@example.test"
	for _, peer := range []string{contact, other} {
		s.notePeerDevicesSynced(omemolib.ProtocolV1, peer)
		s.notePeerDevicesSynced(omemolib.ProtocolV2, peer)
	}

	resyncPeerDeviceLists(ctx, s, map[string]rosterEntry{contact: {}})
	refreshPeerDevicesIfStale(ctx, s, omemolib.ProtocolV1, contact, sync.sync)
	refreshPeerDevicesIfStale(ctx, s, omemolib.ProtocolV2, contact, sync.sync)
	if sync.calls != 2 {
		t.Errorf("%d syncs of a contact's lists on a new connection, want both", sync.calls)
	}
	refreshPeerDevicesIfStale(ctx, s, omemolib.ProtocolV1, other, sync.sync)
	if sync.calls != 2 {
		t.Error("the list of someone not a contact was fetched again")
	}
}

// A server that never answers holds a send only so long: it goes by the
// cached list, with time left to be sent in.
func TestRefreshPeerDevicesGivesUp(t *testing.T) {
	timeout := peerDeviceSyncTimeout
	peerDeviceSyncTimeout = 10 * time.Millisecond
	t.Cleanup(func() { peerDeviceSyncTimeout = timeout })
	if timeout >= requestTimeout {
		t.Errorf("waits %v for a device list, all the time a send has", timeout)
	}

	ctx, cancel := context.WithTimeout(context.Background(), comeOnlineWait)
	defer cancel()
	s := &accountSession{account: config.Account{JID: "me@example.test"}}
	refreshPeerDevicesIfStale(ctx, s, omemolib.ProtocolV1, "bob@example.test", func(ctx context.Context, _ string) error {
		<-ctx.Done()
		return ctx.Err()
	})
	if ctx.Err() != nil {
		t.Error("waited for as long as the whole send may take")
	}
}

// A server that is slow or refusing must not turn every subsequent message
// into another doomed IQ, so the timestamp is recorded before the fetch
// rather than on success.
func TestRefreshPeerDevicesThrottlesFailedFetchToo(t *testing.T) {
	ctx := context.Background()
	s := &accountSession{account: config.Account{JID: "me@example.test"}}
	sync := &countingSync{err: errors.New("service-unavailable")}

	refreshPeerDevicesIfStale(ctx, s, omemolib.ProtocolV1, "bob@example.test", sync.sync)
	refreshPeerDevicesIfStale(ctx, s, omemolib.ProtocolV1, "bob@example.test", sync.sync)
	if sync.calls != 1 {
		t.Errorf("%d syncs after a failure, want 1", sync.calls)
	}
}
