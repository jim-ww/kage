// Package omemo implements omemo.Store (github.com/jim-ww/omemo-go) backed
// by kage's shared sqlite database, one Store per (account, protocol) — the
// upstream Store interface is single-device/single-account by design, and an
// account speaking both OMEMO protocols maintains two separate Store
// instances (see account.go's setupOmemo).
package omemo

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	omemolib "github.com/jim-ww/omemo-go"

	"github.com/jim-ww/kage/storage"
)

// protocolString converts an omemolib.Protocol to the "v1"/"v2" strings
// stored in the database.
func protocolString(p omemolib.Protocol) string {
	if p == omemolib.ProtocolV1 {
		return "v1"
	}
	return "v2"
}

// Store implements omemo.Store for one (account, protocol) pair, against the
// shared storage.Queries database.
type Store struct {
	db         *storage.Queries
	accountJID string
	protocol   string // "v1" | "v2"

	// PreKeyConsumed, if set, is called once a one-time prekey is used up,
	// so the bundle can stop offering it.
	PreKeyConsumed func()
}

// NewStore returns a Store scoped to accountJID and protocol.
func NewStore(db *storage.Queries, accountJID string, protocol omemolib.Protocol) *Store {
	return &Store{db: db, accountJID: accountJID, protocol: protocolString(protocol)}
}

var _ omemolib.Store = (*Store)(nil)

// IdentityKeyPair returns the stored identity key pair.
func (s *Store) IdentityKeyPair(ctx context.Context) ([]byte, error) {
	row, err := s.db.GetOmemoIdentity(ctx, storage.GetOmemoIdentityParams{AccountJid: s.accountJID, Protocol: s.protocol})
	if err != nil {
		return nil, err
	}
	return row.Privatekey, nil
}

// SetIdentityKeyPair persists the identity key pair.
func (s *Store) SetIdentityKeyPair(ctx context.Context, priv []byte) error {
	existingDeviceID, err := s.currentDeviceID(ctx)
	if err != nil {
		return err
	}
	return s.db.SetOmemoIdentity(ctx, storage.SetOmemoIdentityParams{
		AccountJid: s.accountJID,
		Protocol:   s.protocol,
		PrivateKey: priv,
		DeviceID:   existingDeviceID,
	})
}

// currentDeviceID returns the device ID already stored for this account, or
// 0 if none is stored yet — SetLocalDevice is expected to fill it in
// separately (InitIdentity calls SetIdentityKeyPair before SetLocalDevice).
func (s *Store) currentDeviceID(ctx context.Context) (int64, error) {
	row, err := s.db.GetOmemoIdentity(ctx, storage.GetOmemoIdentityParams{AccountJid: s.accountJID, Protocol: s.protocol})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, nil
		}
		return 0, err
	}
	return row.Deviceid, nil
}

// LocalDevice returns the local device.
func (s *Store) LocalDevice(ctx context.Context) (omemolib.Device, error) {
	row, err := s.db.GetOmemoIdentity(ctx, storage.GetOmemoIdentityParams{AccountJid: s.accountJID, Protocol: s.protocol})
	if err != nil {
		return omemolib.Device{}, err
	}
	return omemolib.Device{JID: s.accountJID, ID: omemolib.DeviceID(row.Deviceid)}, nil
}

// SetLocalDevice persists the local device.
func (s *Store) SetLocalDevice(ctx context.Context, dev omemolib.Device) error {
	priv, err := s.IdentityKeyPair(ctx)
	if err != nil {
		return err
	}
	return s.db.SetOmemoIdentity(ctx, storage.SetOmemoIdentityParams{
		AccountJid: s.accountJID,
		Protocol:   s.protocol,
		PrivateKey: priv,
		DeviceID:   int64(dev.ID),
	})
}

// CurrentSignedPreKey returns the current signed prekey.
func (s *Store) CurrentSignedPreKey(ctx context.Context) (omemolib.SignedPreKeyRecord, error) {
	row, err := s.db.GetOmemoCurrentSignedPreKey(ctx, storage.GetOmemoCurrentSignedPreKeyParams{AccountJid: s.accountJID, Protocol: s.protocol})
	if err != nil {
		return omemolib.SignedPreKeyRecord{}, err
	}
	return omemolib.SignedPreKeyRecord{
		ID:        uint32(row.ID),
		Public:    row.Public,
		Private:   row.Private,
		Signature: row.Signature,
	}, nil
}

// StaleSignedPreKey returns the stale signed prekey, if any.
func (s *Store) StaleSignedPreKey(ctx context.Context) (omemolib.SignedPreKeyRecord, bool, error) {
	row, err := s.db.GetOmemoStaleSignedPreKey(ctx, storage.GetOmemoStaleSignedPreKeyParams{AccountJid: s.accountJID, Protocol: s.protocol})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return omemolib.SignedPreKeyRecord{}, false, nil
		}
		return omemolib.SignedPreKeyRecord{}, false, err
	}
	return omemolib.SignedPreKeyRecord{
		ID:        uint32(row.ID),
		Public:    row.Public,
		Private:   row.Private,
		Signature: row.Signature,
	}, true, nil
}

// RotateSignedPreKey marks the current signed prekey stale and installs next.
func (s *Store) RotateSignedPreKey(ctx context.Context, next omemolib.SignedPreKeyRecord) error {
	if err := s.db.DeleteOmemoStaleSignedPreKey(ctx, storage.DeleteOmemoStaleSignedPreKeyParams{AccountJid: s.accountJID, Protocol: s.protocol}); err != nil {
		return err
	}
	if err := s.db.MarkOmemoSignedPreKeyStale(ctx, storage.MarkOmemoSignedPreKeyStaleParams{AccountJid: s.accountJID, Protocol: s.protocol}); err != nil {
		return err
	}
	return s.db.InsertOmemoSignedPreKey(ctx, storage.InsertOmemoSignedPreKeyParams{
		AccountJid: s.accountJID,
		Protocol:   s.protocol,
		ID:         int64(next.ID),
		Public:     next.Public,
		Private:    next.Private,
		Signature:  next.Signature,
	})
}

// PreKeyCount returns the number of unused prekeys.
func (s *Store) PreKeyCount(ctx context.Context) (int, error) {
	n, err := s.db.CountOmemoPreKeys(ctx, storage.CountOmemoPreKeysParams{AccountJid: s.accountJID, Protocol: s.protocol})
	return int(n), err
}

// PreKeys returns all stored prekeys.
func (s *Store) PreKeys(ctx context.Context) ([]omemolib.PreKeyRecord, error) {
	rows, err := s.db.ListOmemoPreKeys(ctx, storage.ListOmemoPreKeysParams{AccountJid: s.accountJID, Protocol: s.protocol})
	if err != nil {
		return nil, err
	}
	recs := make([]omemolib.PreKeyRecord, len(rows))
	for i, r := range rows {
		recs[i] = omemolib.PreKeyRecord{ID: uint32(r.ID), Public: r.Public, Private: r.Private}
	}
	return recs, nil
}

// NextPreKeyID returns and reserves the next prekey ID.
func (s *Store) NextPreKeyID(ctx context.Context) (uint32, error) {
	row, err := s.db.GetOmemoNextPreKeyID(ctx, storage.GetOmemoNextPreKeyIDParams{AccountJid: s.accountJID, Protocol: s.protocol})
	next := int64(1)
	if err == nil {
		next = row
	} else if !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	if err := s.db.SetOmemoNextPreKeyID(ctx, storage.SetOmemoNextPreKeyIDParams{
		AccountJid: s.accountJID,
		Protocol:   s.protocol,
		NextID:     next + 1,
	}); err != nil {
		return 0, err
	}
	return uint32(next), nil
}

// PutPreKeys stores the given prekeys.
func (s *Store) PutPreKeys(ctx context.Context, recs []omemolib.PreKeyRecord) error {
	for _, r := range recs {
		if err := s.db.InsertOmemoPreKey(ctx, storage.InsertOmemoPreKeyParams{
			AccountJid: s.accountJID,
			Protocol:   s.protocol,
			ID:         int64(r.ID),
			Public:     r.Public,
			Private:    r.Private,
		}); err != nil {
			return err
		}
	}
	return nil
}

// ConsumePreKey removes and returns the prekey with id.
func (s *Store) ConsumePreKey(ctx context.Context, id uint32) (omemolib.PreKeyRecord, error) {
	row, err := s.db.ConsumeOmemoPreKey(ctx, storage.ConsumeOmemoPreKeyParams{
		AccountJid: s.accountJID,
		Protocol:   s.protocol,
		ID:         int64(id),
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return omemolib.PreKeyRecord{}, fmt.Errorf("consume prekey %d: %w", id, omemolib.ErrPreKeyNotFound)
		}
		return omemolib.PreKeyRecord{}, fmt.Errorf("consume prekey %d: %w", id, err)
	}
	if s.PreKeyConsumed != nil {
		s.PreKeyConsumed()
	}
	return omemolib.PreKeyRecord{ID: uint32(row.ID), Public: row.Public, Private: row.Private}, nil
}

// Session returns the stored session data for dev.
func (s *Store) Session(ctx context.Context, dev omemolib.Device) ([]byte, bool, error) {
	data, err := s.db.GetOmemoSession(ctx, storage.GetOmemoSessionParams{
		AccountJid: s.accountJID,
		Protocol:   s.protocol,
		PeerJid:    dev.JID,
		DeviceID:   int64(dev.ID),
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, false, nil
		}
		return nil, false, err
	}
	return data, true, nil
}

// PutSession stores session data for dev.
func (s *Store) PutSession(ctx context.Context, dev omemolib.Device, data []byte) error {
	return s.db.PutOmemoSession(ctx, storage.PutOmemoSessionParams{
		AccountJid: s.accountJID,
		Protocol:   s.protocol,
		PeerJid:    dev.JID,
		DeviceID:   int64(dev.ID),
		Data:       data,
	})
}

// DeleteSession removes the stored session for dev.
func (s *Store) DeleteSession(ctx context.Context, dev omemolib.Device) error {
	return s.db.DeleteOmemoSession(ctx, storage.DeleteOmemoSessionParams{
		AccountJid: s.accountJID,
		Protocol:   s.protocol,
		PeerJid:    dev.JID,
		DeviceID:   int64(dev.ID),
	})
}

// DeleteAllSessions removes every session this account holds for this
// protocol. Only Manager.RotateDeviceID uses it - see omemo-go's
// SessionStore for why re-numbering our own device invalidates all of them.
func (s *Store) DeleteAllSessions(ctx context.Context) error {
	return s.db.DeleteAllOmemoSessions(ctx, storage.DeleteAllOmemoSessionsParams{
		AccountJid: s.accountJID,
		Protocol:   s.protocol,
	})
}

// TrustVerified is kage's trust state beside omemolib's three: a key whose
// fingerprint the user compared with the device's own. omemolib sees it as
// TrustTrusted (see Trust); kage tells the two apart with TrustLevel.
const TrustVerified omemolib.TrustState = 3

// Trust returns the trust state for identityKey, as omemolib knows them:
// a verified key is trusted.
func (s *Store) Trust(ctx context.Context, identityKey []byte) (omemolib.TrustState, error) {
	state, err := s.TrustLevel(ctx, identityKey)
	if state == TrustVerified {
		state = omemolib.TrustTrusted
	}
	return state, err
}

// HasVerified reports whether any of peerJID's devices, in either protocol,
// has a key the user verified.
func (s *Store) HasVerified(ctx context.Context, peerJID string) (bool, error) {
	return s.db.HasVerifiedOmemoIdentity(ctx, storage.HasVerifiedOmemoIdentityParams{
		AccountJid: s.accountJID,
		PeerJid:    peerJID,
	})
}

// TrustLevel returns the trust state for identityKey, TrustVerified
// included.
func (s *Store) TrustLevel(ctx context.Context, identityKey []byte) (omemolib.TrustState, error) {
	state, err := s.db.GetOmemoTrust(ctx, storage.GetOmemoTrustParams{
		AccountJid:  s.accountJID,
		Protocol:    s.protocol,
		IdentityKey: identityKey,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return omemolib.TrustUndecided, nil
		}
		return omemolib.TrustUndecided, err
	}
	return omemolib.TrustState(state), nil
}

// SetTrust sets the trust state for identityKey.
func (s *Store) SetTrust(ctx context.Context, identityKey []byte, state omemolib.TrustState) error {
	return s.db.SetOmemoTrust(ctx, storage.SetOmemoTrustParams{
		AccountJid:  s.accountJID,
		Protocol:    s.protocol,
		IdentityKey: identityKey,
		State:       int64(state),
	})
}

// Devices returns the known device IDs for jid.
func (s *Store) Devices(ctx context.Context, jid string) ([]omemolib.DeviceID, error) {
	rows, err := s.db.ListOmemoDevices(ctx, storage.ListOmemoDevicesParams{
		AccountJid: s.accountJID,
		Protocol:   s.protocol,
		PeerJid:    jid,
	})
	if err != nil {
		return nil, err
	}
	ids := make([]omemolib.DeviceID, len(rows))
	for i, r := range rows {
		ids[i] = omemolib.DeviceID(r)
	}
	return ids, nil
}

// SetDevices replaces the known device IDs for jid.
func (s *Store) SetDevices(ctx context.Context, jid string, devices []omemolib.DeviceID) error {
	if err := s.db.DeleteOmemoDevices(ctx, storage.DeleteOmemoDevicesParams{
		AccountJid: s.accountJID,
		Protocol:   s.protocol,
		PeerJid:    jid,
	}); err != nil {
		return err
	}
	for _, id := range devices {
		if err := s.db.InsertOmemoDevice(ctx, storage.InsertOmemoDeviceParams{
			AccountJid: s.accountJID,
			Protocol:   s.protocol,
			PeerJid:    jid,
			DeviceID:   int64(id),
		}); err != nil {
			return err
		}
	}
	return nil
}

// RemoteIdentityKey returns the stored identity key for dev.
func (s *Store) RemoteIdentityKey(ctx context.Context, dev omemolib.Device) ([]byte, bool, error) {
	key, err := s.db.GetOmemoRemoteIdentity(ctx, storage.GetOmemoRemoteIdentityParams{
		AccountJid: s.accountJID,
		Protocol:   s.protocol,
		PeerJid:    dev.JID,
		DeviceID:   int64(dev.ID),
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, false, nil
		}
		return nil, false, err
	}
	return key, true, nil
}

// PutRemoteIdentityKey stores the identity key for dev.
func (s *Store) PutRemoteIdentityKey(ctx context.Context, dev omemolib.Device, key []byte) error {
	return s.db.PutOmemoRemoteIdentity(ctx, storage.PutOmemoRemoteIdentityParams{
		AccountJid:  s.accountJID,
		Protocol:    s.protocol,
		PeerJid:     dev.JID,
		DeviceID:    int64(dev.ID),
		IdentityKey: key,
	})
}
