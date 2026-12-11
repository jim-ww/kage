//go:build integration

package main

import (
	"context"
	"slices"
	"testing"
	"time"

	omemolib "github.com/jim-ww/omemo-go"

	"github.com/jim-ww/kage/xmpp"
)

// TestOwnDeviceReannounced checks a push of our own device list that leaves
// this device out puts it back on the list (XEP-0384 §5.3.1), for both
// protocols.
func TestOwnDeviceReannounced(t *testing.T) {
	tlsConfig := devtestTLSConfig(t)
	ctx := context.Background()
	alice := newOmemoTestSession(ctx, t, "alice@localhost", "alicepw", tlsConfig)
	other, err := xmpp.Dial(ctx, "alice@localhost", "alicepw", tlsConfig)
	if err != nil {
		t.Fatalf("dial alice's other client: %v", err)
	}
	t.Cleanup(func() { other.Close() })

	for _, tc := range []struct {
		protocol omemolib.Protocol
		mgr      *omemolib.Manager
		publish  func(context.Context, omemolib.DeviceList) error
		fetch    func(context.Context, string) (omemolib.DeviceList, error)
	}{
		{omemolib.ProtocolV2, alice.omemoV2(), other.PublishOmemoDeviceList, other.FetchOmemoDeviceList},
		{omemolib.ProtocolV1, alice.omemoV1(), other.PublishOmemoDeviceListV1, other.FetchOmemoDeviceListV1},
	} {
		local := tc.mgr.LocalDevice().ID
		if err := tc.publish(ctx, omemolib.DeviceList{JID: "alice@localhost", Devices: []omemolib.DeviceID{12345}}); err != nil {
			t.Fatalf("%v: publishing a list without us: %v", tc.protocol, err)
		}
		deadline := time.After(15 * time.Second)
		events := alice.client.Load().Events()
	wait:
		for {
			select {
			case ev := <-events:
				dispatchEvent(ctx, nil, 0, alice, ev)
				list, err := tc.fetch(ctx, "alice@localhost")
				if err == nil && slices.Contains(list.Devices, local) && slices.Contains(list.Devices, 12345) {
					break wait
				}
			case <-deadline:
				list, _ := tc.fetch(ctx, "alice@localhost")
				t.Fatalf("%v: device list is %v, want it to have our %d back beside 12345", tc.protocol, list.Devices, local)
			}
		}
	}
}
