package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	omemolib "github.com/jim-ww/omemo-go"

	kageomemo "github.com/jim-ww/kage/crypto/omemo"
	"github.com/jim-ww/kage/storage"
	"github.com/jim-ww/kage/ui"
)

// peerDevicesTimeout bounds listing a JID's devices: refreshing its device
// lists and fetching the bundles of devices whose key isn't known yet.
const peerDevicesTimeout = 15 * time.Second

// omemoProtocol is one of an account's OMEMO managers that's ready.
type omemoProtocol struct {
	name     string // "v1" | "v2", as ui.OmemoDevice has it
	protocol omemolib.Protocol
	mgr      *omemolib.Manager
}

// omemoProtocols lists the account's OMEMO managers that are ready.
func omemoProtocols(s *accountSession) []omemoProtocol {
	var out []omemoProtocol
	if mgr := s.omemoV2(); mgr != nil {
		out = append(out, omemoProtocol{"v2", omemolib.ProtocolV2, mgr})
	}
	if mgr := s.omemoV1(); mgr != nil {
		out = append(out, omemoProtocol{"v1", omemolib.ProtocolV1, mgr})
	}
	return out
}

// deviceTrust names an omemolib trust state for the UI.
func deviceTrust(state omemolib.TrustState) ui.DeviceTrust {
	switch state {
	case omemolib.TrustTrusted:
		return ui.DeviceTrusted
	case kageomemo.TrustVerified:
		return ui.DeviceVerified
	case omemolib.TrustUntrusted:
		return ui.DeviceBlocked
	}
	return ui.DeviceUndecided
}

// trustState is deviceTrust the other way.
func trustState(t ui.DeviceTrust) (omemolib.TrustState, error) {
	switch t {
	case ui.DeviceTrusted:
		return omemolib.TrustTrusted, nil
	case ui.DeviceVerified:
		return kageomemo.TrustVerified, nil
	case ui.DeviceBlocked:
		return omemolib.TrustUntrusted, nil
	case ui.DeviceUndecided:
		return omemolib.TrustUndecided, nil
	}
	return 0, fmt.Errorf("unknown device trust %q", t)
}

// localDevice is the device kage is under p, its fingerprint from the key
// it holds: the server's copy of it could be another.
func (p omemoProtocol) localDevice(ctx context.Context) (ui.OmemoDevice, error) {
	bundle, err := p.mgr.Bundle(ctx)
	if err != nil {
		return ui.OmemoDevice{}, fmt.Errorf("reading our omemo-%s key: %w", p.name, err)
	}
	return ui.OmemoDevice{
		Protocol: p.name, ID: uint32(p.mgr.LocalDevice().ID),
		Fingerprint: omemoFingerprint(bundle.IdentityKey), Trust: ui.DeviceVerified,
	}, nil
}

// OwnKeys lists the account's own devices whose keys are known to be its:
// the ones kage is, and those the user verified. Nothing is asked of the
// server.
func (a *adapter) OwnKeys(accountIdx int) (ui.OwnKeysMsg, error) {
	s, err := a.session(accountIdx)
	if err != nil {
		return ui.OwnKeysMsg{}, errors.New("account is still connecting")
	}
	protocols := omemoProtocols(s)
	if len(protocols) == 0 {
		return ui.OwnKeysMsg{}, errors.New("omemo isn't ready for this account")
	}
	ctx := context.Background()
	msg := ui.OwnKeysMsg{AccountIdx: accountIdx}
	for _, p := range protocols {
		local, err := p.localDevice(ctx)
		if err != nil {
			return ui.OwnKeysMsg{}, err
		}
		msg.Devices = append(msg.Devices, local)
		store := s.omemoStore(p.protocol)
		ids, err := store.Devices(ctx, s.account.JID)
		if err != nil {
			return ui.OwnKeysMsg{}, err
		}
		for _, id := range ids {
			dev := omemolib.Device{JID: s.account.JID, ID: id}
			if dev == p.mgr.LocalDevice() {
				continue
			}
			key, ok, err := store.RemoteIdentityKey(ctx, dev)
			if err != nil {
				return ui.OwnKeysMsg{}, err
			}
			if !ok {
				continue
			}
			state, err := store.TrustLevel(ctx, dev, key)
			if err != nil {
				return ui.OwnKeysMsg{}, err
			}
			if deviceTrust(state) == ui.DeviceVerified {
				msg.Devices = append(msg.Devices, ui.OmemoDevice{Protocol: p.name, ID: uint32(id), Fingerprint: omemoFingerprint(key), Trust: ui.DeviceVerified})
			}
		}
	}
	return msg, nil
}

// PeerDevices lists jid's OMEMO devices in every protocol that's ready, its
// device lists refreshed from the server, with each device's fingerprint and
// trust. For the account's own JID, the devices kage runs as are left out.
func (a *adapter) PeerDevices(accountIdx int, jid string) (ui.PeerDevicesMsg, error) {
	s, err := a.session(accountIdx)
	if err != nil {
		return ui.PeerDevicesMsg{}, errors.New("account is still connecting")
	}
	client := s.client.Load()
	protocols := omemoProtocols(s)
	if client == nil || len(protocols) == 0 {
		return ui.PeerDevicesMsg{}, errors.New("omemo isn't ready for this account")
	}
	ctx, cancel := context.WithTimeout(context.Background(), peerDevicesTimeout)
	defer cancel()

	var (
		mu      sync.Mutex
		wg      sync.WaitGroup
		devices []ui.OmemoDevice
	)
	for _, p := range protocols {
		if err := p.mgr.SyncDevices(ctx, jid); err != nil {
			slog.Debug("listing devices: refreshing device list", "protocol", p.name, "jid", jid, "err", err)
		}
		ids, err := p.mgr.KnownDevices(ctx, jid)
		if err != nil {
			return ui.PeerDevicesMsg{}, fmt.Errorf("listing %s's omemo-%s devices: %w", jid, p.name, err)
		}
		store := s.omemoStore(p.protocol)
		fetch := client.FetchOmemoBundle
		if p.protocol == omemolib.ProtocolV1 {
			fetch = client.FetchOmemoBundleV1
		}
		for _, id := range ids {
			dev := omemolib.Device{JID: jid, ID: id}
			if dev == p.mgr.LocalDevice() {
				continue
			}
			wg.Go(func() {
				d := ui.OmemoDevice{Protocol: p.name, ID: uint32(id)}
				key, ok, err := store.RemoteIdentityKey(ctx, dev)
				if err == nil && !ok {
					var bundle omemolib.Bundle
					if bundle, err = fetch(ctx, dev); err == nil {
						key = bundle.IdentityKey
					}
				}
				if err != nil {
					slog.Debug("listing devices: device's key unknown", "protocol", p.name, "jid", jid, "device", id, "err", err)
				} else {
					d.Fingerprint = omemoFingerprint(key)
					state, err := store.TrustLevel(ctx, dev, key)
					if err != nil {
						slog.Warn("listing devices: reading trust", "jid", jid, "device", id, "err", err)
					}
					d.Trust = deviceTrust(state)
				}
				mu.Lock()
				devices = append(devices, d)
				mu.Unlock()
			})
		}
	}
	wg.Wait()
	slices.SortFunc(devices, func(x, y ui.OmemoDevice) int {
		return cmp.Or(cmp.Compare(x.Protocol, y.Protocol), cmp.Compare(x.ID, y.ID))
	})
	return ui.PeerDevicesMsg{AccountIdx: accountIdx, JID: jid, Devices: devices}, nil
}

// ResetOmemoSession replaces the session with jid's device d by a new
// one, telling the device with a key-transport message: the manual reset
// XEP-0384 §6 asks for, as sessions are never replaced by themselves on a
// decryption error (§8).
func (a *adapter) ResetOmemoSession(accountIdx int, jid string, d ui.OmemoDevice) error {
	s, err := a.session(accountIdx)
	if err != nil {
		return errors.New("account is still connecting")
	}
	protocol := omemolib.ProtocolV2
	if d.Protocol == "v1" {
		protocol = omemolib.ProtocolV1
	}
	mgr := s.omemoManagerFor(protocol)
	if mgr == nil {
		return fmt.Errorf("omemo (%s) isn't ready", d.Protocol)
	}
	return healBrokenSession(context.Background(), s, mgr, protocol, omemolib.Device{JID: jid, ID: omemolib.DeviceID(d.ID)}, jid)
}

// SetDeviceTrust sets the trust of the key d.Fingerprint shows, the one the
// user looked at, for jid's device d - refusing if the device's key has
// changed since. Every TUI hears of it.
func (a *adapter) SetDeviceTrust(accountIdx int, jid string, d ui.OmemoDevice, trust ui.DeviceTrust) error {
	s, err := a.session(accountIdx)
	if err != nil {
		return errors.New("account is still connecting")
	}
	state, err := trustState(trust)
	if err != nil {
		return err
	}
	key, err := hex.DecodeString(strings.ReplaceAll(d.Fingerprint, " ", ""))
	if err != nil || len(key) == 0 {
		return fmt.Errorf("device %d's key is unknown", d.ID)
	}
	protocol := omemolib.ProtocolV2
	if d.Protocol == "v1" {
		protocol = omemolib.ProtocolV1
	}
	ctx := context.Background()
	store := s.omemoStore(protocol)
	dev := omemolib.Device{JID: jid, ID: omemolib.DeviceID(d.ID)}
	stored, ok, err := store.RemoteIdentityKey(ctx, dev)
	switch {
	case err != nil:
		return err
	case ok && !bytes.Equal(stored, key):
		return fmt.Errorf("device %d's key changed since it was listed", d.ID)
	case !ok:
		// Known from its bundle only: kept, so it's the key the device's
		// session will be checked against.
		if err := store.PutRemoteIdentityKey(ctx, dev, key); err != nil {
			return err
		}
	}
	// No message of its is between being read and stored meanwhile, marked.
	s.omemoMu.Lock()
	defer s.omemoMu.Unlock()
	if err := store.SetTrust(ctx, dev, key, state); err != nil {
		return err
	}
	changed := ui.DeviceTrustChangedMsg{AccountIdx: accountIdx, JID: jid}
	if trust == ui.DeviceTrusted || trust == ui.DeviceVerified {
		changed.TrustedKey = untrustedKey(jid, key)
		if err := s.db.ClearUntrustedKey(ctx, storage.ClearUntrustedKeyParams{
			AccountJid: s.account.JID, UntrustedKey: nullString(changed.TrustedKey),
		}); err != nil {
			return err
		}
	}
	broadcast(a.srv, changed)
	return nil
}
