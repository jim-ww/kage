package main

import (
	"context"
	"testing"

	omemolib "github.com/jim-ww/omemo-go"
)

// TestHealingDoesNotBlock: sessions are built anew in the background, one at
// a time per device and few at once, however many messages ask for it.
func TestHealingDoesNotBlock(t *testing.T) {
	var h healing
	started, release := make(chan omemolib.DeviceID, 100), make(chan struct{})
	for range 3 {
		for id := range omemolib.DeviceID(50) {
			h.inBackground(omemolib.Device{JID: "mallory@example.com", ID: id}, func() {
				started <- id
				<-release
			})
		}
	}
	seen := map[omemolib.DeviceID]bool{}
	for range maxHealing {
		id := <-started
		if seen[id] {
			t.Errorf("device %d healed twice at once", id)
		}
		seen[id] = true
	}
	if len(started) != 0 {
		t.Errorf("more than %d at once", maxHealing)
	}
	close(release)
}

// TestPrefetchedBundle: a bundle in the context is used for its device only.
func TestPrefetchedBundle(t *testing.T) {
	dev := omemolib.Device{JID: "bob@example.com", ID: 7}
	ctx := context.WithValue(context.Background(), fetchedBundleKey{}, fetchedBundle{dev, omemolib.Bundle{Device: dev}})
	tr := prefetchTransport{failingTransport{}}
	if b, err := tr.FetchBundle(ctx, dev); err != nil || b.Device != dev {
		t.Errorf("got %+v, %v", b, err)
	}
	if _, err := tr.FetchBundle(ctx, omemolib.Device{JID: "bob@example.com", ID: 8}); err == nil {
		t.Error("another device got the bundle too")
	}
}

type failingTransport struct{ omemolib.Transport }

func (failingTransport) FetchBundle(context.Context, omemolib.Device) (omemolib.Bundle, error) {
	return omemolib.Bundle{}, context.DeadlineExceeded
}
