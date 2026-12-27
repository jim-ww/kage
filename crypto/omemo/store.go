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

// Sealer seals the secrets a Store keeps at rest (private keys and
// sessions) under a key generation, 0 being the clear.
type Sealer interface {
	// Seal is plain sealed under the generation new secrets are sealed
	// under, gen. stored must be called once sealed is written, or not.
	Seal(plain []byte) (sealed []byte, gen int64, stored func())
	// Open is sealed, under gen, in the clear.
	Open(sealed []byte, gen int64) ([]byte, error)
}

// inTheClear is the Sealer of a Store given none: everything in the clear.
type inTheClear struct{}

func (inTheClear) Seal(plain []byte) ([]byte, int64, func()) { return plain, 0, func() {} }

func (inTheClear) Open(sealed []byte, gen int64) ([]byte, error) {
	if gen != 0 {
		return nil, fmt.Errorf("sealed under local storage key generation %d, with no key to open it", gen)
	}
	return sealed, nil
}

// Store implements omemo.Store for one (account, protocol) pair, against the
// shared storage.Queries database.
type Store struct {
	db         *storage.Queries
	accountJID string
	protocol   string // "v1" | "v2"
	sealer     Sealer

	// PreKeyConsumed, if set, is called once a one-time prekey is used up,
	// so the bundle can stop offering it.
	PreKeyConsumed func()
}

// NewStore returns a Store scoped to accountJID and protocol, its secrets
// sealed by sealer; nil keeps them in the clear.
func NewStore(db *storage.Queries, accountJID string, protocol omemolib.Protocol, sealer Sealer) *Store {
	if sealer == nil {
		sealer = inTheClear{}
	}
	return &Store{db: db, accountJID: accountJID, protocol: protocolString(protocol), sealer: sealer}
}

// ErrUnopenable is a stored secret its Sealer can't open: never
// sql.ErrNoRows, as what's stored and can't be opened isn't missing.
var ErrUnopenable = errors.New("stored encrypted, and can't be opened")

// open is a secret read from storage, under gen, in the clear.
func (s *Store) open(what string, sealed []byte, gen int64) ([]byte, error) {
	plain, err := s.sealer.Open(sealed, gen)
	if err != nil {
		return nil, fmt.Errorf("the stored %s: %w: %w", what, ErrUnopenable, err)
	}
	return plain, nil
}

var _ omemolib.Store = (*Store)(nil)

// IdentityKeyPair returns the stored identity key pair.
func (s *Store) IdentityKeyPair(ctx context.Context) ([]byte, error) {
	row, err := s.db.GetOmemoIdentity(ctx, storage.GetOmemoIdentityParams{AccountJid: s.accountJID, Protocol: s.protocol})
	if err != nil {
		return nil, err
	}
	return s.open("identity key", row.Privatekey, row.Keygen)
}

// SetIdentityKeyPair persists the identity key pair.
func (s *Store) SetIdentityKeyPair(ctx context.Context, priv []byte) error {
	existingDeviceID, err := s.currentDeviceID(ctx)
	if err != nil {
		return err
	}
	return s.setIdentity(ctx, priv, existingDeviceID)
}

// setIdentity stores the identity key pair priv, sealed, with deviceID.
func (s *Store) setIdentity(ctx context.Context, priv []byte, deviceID int64) error {
	sealed, gen, stored := s.sealer.Seal(priv)
	defer stored()
	return s.db.SetOmemoIdentity(ctx, storage.SetOmemoIdentityParams{
		AccountJid: s.accountJID,
		Protocol:   s.protocol,
		PrivateKey: sealed,
		DeviceID:   deviceID,
		KeyGen:     gen,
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
	return s.setIdentity(ctx, priv, int64(dev.ID))
}

// CurrentSignedPreKey returns the current signed prekey.
func (s *Store) CurrentSignedPreKey(ctx context.Context) (omemolib.SignedPreKeyRecord, error) {
	row, err := s.db.GetOmemoCurrentSignedPreKey(ctx, storage.GetOmemoCurrentSignedPreKeyParams{AccountJid: s.accountJID, Protocol: s.protocol})
	if err != nil {
		return omemolib.SignedPreKeyRecord{}, err
	}
	priv, err := s.open("signed prekey", row.Private, row.Keygen)
	if err != nil {
		return omemolib.SignedPreKeyRecord{}, err
	}
	return omemolib.SignedPreKeyRecord{
		ID:        uint32(row.ID),
		Public:    row.Public,
		Private:   priv,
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
	priv, err := s.open("signed prekey", row.Private, row.Keygen)
	if err != nil {
		return omemolib.SignedPreKeyRecord{}, false, err
	}
	return omemolib.SignedPreKeyRecord{
		ID:        uint32(row.ID),
		Public:    row.Public,
		Private:   priv,
		Signature: row.Signature,
	}, true, nil
}

// RotateSignedPreKey marks the current signed prekey stale and installs next.
func (s *Store) RotateSignedPreKey(ctx context.Context, next omemolib.SignedPreKeyRecord) error {
	sealed, gen, stored := s.sealer.Seal(next.Private)
	defer stored()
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
		Private:    sealed,
		Signature:  next.Signature,
		KeyGen:     gen,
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
		priv, err := s.open("prekey", r.Private, r.Keygen)
		if err != nil {
			return nil, err
		}
		recs[i] = omemolib.PreKeyRecord{ID: uint32(r.ID), Public: r.Public, Private: priv}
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
		sealed, gen, stored := s.sealer.Seal(r.Private)
		err := s.db.InsertOmemoPreKey(ctx, storage.InsertOmemoPreKeyParams{
			AccountJid: s.accountJID,
			Protocol:   s.protocol,
			ID:         int64(r.ID),
			Public:     r.Public,
			Private:    sealed,
			KeyGen:     gen,
		})
		stored()
		if err != nil {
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
	priv, err := s.open("prekey", row.Private, row.Keygen)
	if err != nil {
		return omemolib.PreKeyRecord{}, fmt.Errorf("consume prekey %d: %w", id, err)
	}
	return omemolib.PreKeyRecord{ID: uint32(row.ID), Public: row.Public, Private: priv}, nil
}

// Session returns the stored session data for dev.
func (s *Store) Session(ctx context.Context, dev omemolib.Device) ([]byte, bool, error) {
	row, err := s.db.GetOmemoSession(ctx, storage.GetOmemoSessionParams{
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
	data, err := s.open("session", row.Data, row.Keygen)
	if err != nil {
		return nil, false, err
	}
	return data, true, nil
}

// PutSession stores session data for dev.
func (s *Store) PutSession(ctx context.Context, dev omemolib.Device, data []byte) error {
	sealed, gen, stored := s.sealer.Seal(data)
	defer stored()
	return s.db.PutOmemoSession(ctx, storage.PutOmemoSessionParams{
		AccountJid: s.accountJID,
		Protocol:   s.protocol,
		PeerJid:    dev.JID,
		DeviceID:   int64(dev.ID),
		Data:       sealed,
		KeyGen:     gen,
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

// Trust returns the trust state for identityKey as dev's owner's, as
// omemolib knows them: a verified key is trusted.
func (s *Store) Trust(ctx context.Context, dev omemolib.Device, identityKey []byte) (omemolib.TrustState, error) {
	state, err := s.TrustLevel(ctx, dev, identityKey)
	if state == TrustVerified {
		state = omemolib.TrustTrusted
	}
	return state, err
}

// HasVerified reports whether any of peerJID's devices, in either protocol,
// has a key the user verified, or had one until another replaced it.
func (s *Store) HasVerified(ctx context.Context, peerJID string) (bool, error) {
	return s.db.HasVerifiedOmemoIdentity(ctx, storage.HasVerifiedOmemoIdentityParams{
		AccountJid: s.accountJID,
		PeerJid:    peerJID,
	})
}

// TrustLevel returns the trust state for identityKey as dev's owner's,
// TrustVerified included. The same key at another peer is another decision.
func (s *Store) TrustLevel(ctx context.Context, dev omemolib.Device, identityKey []byte) (omemolib.TrustState, error) {
	state, err := s.db.GetOmemoTrust(ctx, storage.GetOmemoTrustParams{
		AccountJid:  s.accountJID,
		Protocol:    s.protocol,
		PeerJid:     dev.JID,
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

// SetTrust sets the trust state for identityKey as dev's owner's.
func (s *Store) SetTrust(ctx context.Context, dev omemolib.Device, identityKey []byte, state omemolib.TrustState) error {
	return s.db.SetOmemoTrust(ctx, storage.SetOmemoTrustParams{
		AccountJid:  s.accountJID,
		Protocol:    s.protocol,
		PeerJid:     dev.JID,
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

// PutRemoteIdentityKey stores the identity key for dev. Replacing one the
// user verified leaves dev's owner a peer with a verified device (see
// HasVerified): whoever replaced it - the server can - would otherwise get
// the new key trusted as a contact's nobody ever verified.
func (s *Store) PutRemoteIdentityKey(ctx context.Context, dev omemolib.Device, key []byte) error {
	if err := s.db.NoteOmemoVerifiedReplaced(ctx, storage.NoteOmemoVerifiedReplacedParams{
		AccountJid:  s.accountJID,
		Protocol:    s.protocol,
		PeerJid:     dev.JID,
		DeviceID:    int64(dev.ID),
		IdentityKey: key,
	}); err != nil {
		return err
	}
	return s.db.PutOmemoRemoteIdentity(ctx, storage.PutOmemoRemoteIdentityParams{
		AccountJid:  s.accountJID,
		Protocol:    s.protocol,
		PeerJid:     dev.JID,
		DeviceID:    int64(dev.ID),
		IdentityKey: key,
	})
}
