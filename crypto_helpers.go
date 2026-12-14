package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jim-ww/kage/config"
	"github.com/jim-ww/kage/crypto/localstore"
	kageomemo "github.com/jim-ww/kage/crypto/omemo"
	"github.com/jim-ww/kage/storage"
	"github.com/jim-ww/kage/ui"
	"github.com/jim-ww/kage/xmpp"
	omemolib "github.com/jim-ww/omemo-go"
)

// omemoPeerProtocolTTL bounds how long a cached peer-protocol negotiation
// result (storage.omemoPeerProtocol) is trusted before resolveOmemoProtocol
// re-probes - a peer might upgrade clients between conversations.
const omemoPeerProtocolTTL = 7 * 24 * time.Hour

// sealBody seals plaintext under localKey, the local storage key. With no
// key (no local storage password set), or if sealing fails, the body is
// stored as-is and encrypted comes back false.
func sealBody(localKey []byte, plaintext string) (body string, encrypted bool) {
	if localKey == nil {
		return plaintext, false
	}
	ct, err := localstore.Seal(localKey, plaintext)
	if err != nil {
		slog.Warn("encrypting for storage", "err", err)
		return plaintext, false
	}
	return ct, true
}

// openBody is sealBody's reverse.
func openBody(localKey []byte, body string, encrypted bool) (string, error) {
	if !encrypted {
		return body, nil
	}
	if localKey == nil {
		return "", errors.New("stored encrypted, but no local storage password is available")
	}
	return localstore.Open(localKey, body)
}

// storageKeyGate is held for reading from sealing a body until it is
// stored, and for writing by a storage password change: nothing sealed
// under the old key may land after the rows are resealed under the new one.
var storageKeyGate sync.RWMutex

// sealForStore is sealBody holding storageKeyGate; stored releases it and
// must be called once the body is written, or not, but never skipped.
func sealForStore(localKey []byte, plaintext string) (body string, encrypted bool, stored func()) {
	storageKeyGate.RLock()
	body, encrypted = sealBody(localKey, plaintext)
	return body, encrypted, storageKeyGate.RUnlock
}

// encryptForStorage is sealForStore for a message row's body.
func encryptForStorage(s *accountSession, plaintext string) (body sql.NullString, encrypted bool, stored func()) {
	ct, encrypted, stored := sealForStore(s.localKey, plaintext)
	return sql.NullString{String: ct, Valid: true}, encrypted, stored
}

// storedText is what of a stored message or queued send is private: its
// body, attachment URLs (an aesgcm one carries its file's key) and quoted
// text. All are sealed under the local key, or all in the clear, as
// encrypted says.
type storedText struct {
	body, attachments, quote sql.NullString
	encrypted                bool
}

func plainText(body string, attachments []string, quote string) storedText {
	return storedText{body: sql.NullString{String: body, Valid: true}, attachments: joinOOBURLs(attachments), quote: nullString(quote)}
}

// sealed is t under key. An empty attachments or quote stays empty, so a
// query can still tell the rows that have one.
func (t storedText) sealed(key []byte) (storedText, error) {
	body, err := localstore.Seal(key, t.body.String)
	if err != nil {
		return t, err
	}
	out := storedText{body: sql.NullString{String: body, Valid: t.body.Valid}, encrypted: true}
	if out.attachments, err = sealOptional(key, t.attachments); err != nil {
		return t, err
	}
	if out.quote, err = sealOptional(key, t.quote); err != nil {
		return t, err
	}
	return out, nil
}

// opened is t in the clear.
func (t storedText) opened(key []byte) (storedText, error) {
	if !t.encrypted {
		return t, nil
	}
	body, err := openBody(key, t.body.String, true)
	if err != nil {
		return t, err
	}
	out := storedText{body: sql.NullString{String: body, Valid: t.body.Valid}}
	if out.attachments, err = openOptional(key, t.attachments, true); err != nil {
		return t, err
	}
	if out.quote, err = openOptional(key, t.quote, true); err != nil {
		return t, err
	}
	return out, nil
}

// resealed is t, sealed under oldKey, under newKey instead, or in the clear
// for a nil newKey.
func (t storedText) resealed(oldKey, newKey []byte) (storedText, error) {
	open, err := t.opened(oldKey)
	if err != nil || newKey == nil {
		return open, err
	}
	return open.sealed(newKey)
}

func sealOptional(key []byte, v sql.NullString) (sql.NullString, error) {
	if v.String == "" {
		return v, nil
	}
	ct, err := localstore.Seal(key, v.String)
	return sql.NullString{String: ct, Valid: true}, err
}

// openOptional is sealOptional's reverse. A value of an encrypted row that
// key doesn't open is in the clear: sealStoredInTheClear hasn't reached it.
func openOptional(key []byte, v sql.NullString, encrypted bool) (sql.NullString, error) {
	if v.String == "" || !encrypted {
		return v, nil
	}
	if key == nil {
		return v, errors.New("stored encrypted, but no local storage password is available")
	}
	pt, err := localstore.Open(key, v.String)
	if err != nil {
		return v, nil
	}
	return sql.NullString{String: pt, Valid: true}, nil
}

// sealTextForStore is sealForStore for a whole storedText: in the clear
// with no key, or if sealing fails.
func sealTextForStore(key []byte, body string, attachments []string, quote string) (storedText, func()) {
	storageKeyGate.RLock()
	t := plainText(body, attachments, quote)
	if key == nil {
		return t, storageKeyGate.RUnlock
	}
	sealed, err := t.sealed(key)
	if err != nil {
		slog.Warn("encrypting for storage", "err", err)
		return t, storageKeyGate.RUnlock
	}
	return sealed, storageKeyGate.RUnlock
}

// loadDraft returns row's draft, sealing and storing a plaintext one when
// there's a key. One that can't be opened is "".
func loadDraft(ctx context.Context, queries *storage.Queries, accountJID string, row storage.ListChatDraftsRow, localKey []byte) string {
	if !row.Encrypted {
		ct, sealed, stored := sealForStore(localKey, row.Body)
		if sealed {
			if err := queries.SetChatDraft(ctx, storage.SetChatDraftParams{
				AccountJid: accountJID, RosterJid: row.Rosterjid, Body: ct, Encrypted: true,
			}); err != nil {
				slog.Warn("encrypting stored draft", "err", err)
			}
		}
		stored()
		return row.Body
	}
	pt, err := openBody(localKey, row.Body, true)
	if err != nil {
		slog.Warn("decrypting stored draft", "err", err)
	}
	return pt
}

// openOutboxText is row's private text in the clear, or empty with a warning
// logged if it can't be opened, rather than blocking startup/flush.
func openOutboxText(row storage.Outbox, localKey []byte) storedText {
	t, err := storedText{
		body:        sql.NullString{String: row.Body, Valid: true},
		attachments: row.Ooburls,
		quote:       row.Quotedbody,
		encrypted:   row.Encrypted,
	}.opened(localKey)
	if err != nil {
		slog.Warn("decrypting stored outbox entry", "to", row.Toattr, "err", err)
		return storedText{}
	}
	return t
}

// outboxRowToMessage is a queued or failed outbox row as the placeholder the
// TUI shows. An attachment's URL isn't known yet, so its file name shows.
func outboxRowToMessage(row storage.Outbox, localKey []byte) ui.Message {
	content := openOutboxText(row, localKey).body.String
	if row.Filepath.Valid && row.Filepath.String != "" {
		name := filepath.Base(row.Filepath.String)
		if content != "" {
			content += "\n[queued: " + name + "]"
		} else {
			content = "[queued: " + name + "]"
		}
	}
	return ui.Message{
		LocalID: row.Localid,
		Author:  "me",
		Content: content,
		SentAt:  time.Unix(row.Createdat, 0),
		IsMe:    true,
		Pending: !row.Failed,
		Failed:  row.Failed,
	}
}

// publishOwnGPGKey publishes our public key over PEP (XEP-0373) for contacts
// to find. Best-effort; they can still configure gpg_peers.
func publishOwnGPGKey(ctx context.Context, s *accountSession) {
	if err := checkOwnOpenPGPKey(s); err != nil {
		slog.Warn("own gpg key", "jid", s.account.JID, "err", err)
	}
	keyData, err := s.gpg.Export(s.account.GPGKeyID)
	if err != nil {
		slog.Warn("exporting own gpg key", "err", err)
		return
	}
	if err := s.client.Load().PublishOpenPGPKey(ctx, s.account.GPGKeyID, keyData); err != nil {
		slog.Warn("publishing gpg key via PEP (XEP-0373)", "err", err)
		return
	}
}

// setupOmemo loads or generates the account's OMEMO identities, builds a
// Manager per protocol on the dialed client, and publishes bundles and
// device lists. New devices are trusted on first use.
func setupOmemo(ctx context.Context, s *accountSession) {
	client := s.client.Load()

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		storeOmemoManager(s, &s.omemoMgrV2, omemolib.ProtocolV2, setupOmemoProtocol(
			ctx, s, client, omemolib.ProtocolV2, client.OmemoTransport(),
			client.FetchOmemoDeviceList, client.PublishOmemoDeviceList))
	}()
	go func() {
		defer wg.Done()
		storeOmemoManager(s, &s.omemoMgrV1, omemolib.ProtocolV1, setupOmemoProtocol(
			ctx, s, client, omemolib.ProtocolV1, client.OmemoTransportV1(),
			client.FetchOmemoDeviceListV1, client.PublishOmemoDeviceListV1))
	}()
	wg.Wait()
	s.signalOmemoReady()
}

// storeOmemoManager stores a newly built Manager, keeping the previous one
// when setup failed (nil): a stale Manager only fails network operations
// until the next setup, while none decrypts nothing.
func storeOmemoManager(
	s *accountSession, slot *atomic.Pointer[omemolib.Manager],
	protocol omemolib.Protocol, mgr *omemolib.Manager,
) {
	if mgr != nil {
		slot.Store(mgr)
		return
	}
	if slot.Load() != nil {
		slog.Warn("omemo setup failed; keeping the previously working manager",
			"protocol", protocol, "jid", s.account.JID)
	}
}

// omemoV1 returns this account's legacy-protocol OMEMO Manager, or nil if
// setup hasn't completed (or has never succeeded) for it.
func (s *accountSession) omemoV1() *omemolib.Manager { return s.omemoMgrV1.Load() }

// omemoV2 returns this account's XEP-0384 OMEMO Manager, or nil if setup
// hasn't completed (or has never succeeded) for it.
func (s *accountSession) omemoV2() *omemolib.Manager { return s.omemoMgrV2.Load() }

// errAwaitingApproval skips a device the trust policy leaves to the user:
// omemolib keeps its key undecided, and the device gets no copy until the
// user trusts it.
var errAwaitingApproval = fmt.Errorf("%w: waiting for approval", omemolib.ErrUntrustedDevice)

// omemoTrustResolver decides, by the configured policy, on a device whose
// identity key kage hasn't decided on yet: a contact's new device, or one
// whose key changed.
func omemoTrustResolver(store *kageomemo.Store) omemolib.TrustResolver {
	return func(ctx context.Context, dev omemolib.Device, _ []byte) error {
		switch currentOmemoTrust() {
		case config.TrustBlind:
			return nil
		case config.TrustManual:
			return errAwaitingApproval
		}
		verified, err := store.HasVerified(ctx, dev.JID)
		if err != nil {
			return err
		}
		if verified {
			return errAwaitingApproval
		}
		return nil
	}
}

// untrusted counts the devices errs skipped for the trust policy.
func untrusted(errs []omemolib.DeviceError) int {
	n := 0
	for _, de := range errs {
		if errors.Is(de.Err, omemolib.ErrUntrustedDevice) {
			n++
		}
	}
	return n
}

// allUntrusted reports whether every device errs failed was skipped for the
// trust policy: no copy went out because none was trusted.
func allUntrusted(errs []omemolib.DeviceError) bool {
	return len(errs) > 0 && untrusted(errs) == len(errs)
}

// reportUntrusted tells the TUIs when a message to chat left out devices
// the trust policy leaves for the user to approve.
func (a *adapter) reportUntrusted(accountIdx int, chat string, errs []omemolib.DeviceError) {
	if n := untrusted(errs); n > 0 {
		broadcast(a.srv, ui.UntrustedDevicesMsg{AccountIdx: accountIdx, Chat: chat, Count: n})
	}
}

// setupOmemoProtocol is setupOmemo's per-protocol worker, shared by
// ProtocolV2 (XEP-0384) and ProtocolV1 (legacy) since the setup steps are
// identical modulo which Transport/PEP wire format is used.
func setupOmemoProtocol(
	ctx context.Context, s *accountSession, client *xmpp.Client, protocol omemolib.Protocol,
	transport omemolib.Transport,
	fetchDeviceList func(context.Context, string) (omemolib.DeviceList, error),
	publishDeviceList func(context.Context, omemolib.DeviceList) error,
) *omemolib.Manager {
	store := kageomemo.NewStore(s.db, s.account.JID, protocol)
	store.PreKeyConsumed = func() { go republishBundle(ctx, s, protocol) }

	if _, err := store.IdentityKeyPair(ctx); err != nil {
		// No rows: no identity yet, so generate one. Anything else is the
		// database failing, which is fatal rather than going on without
		// encryption.
		if !errors.Is(err, sql.ErrNoRows) {
			log.Fatalf("fatal: loading omemo(%s) identity for %s: %v", protocol, s.account.JID, err)
		}

		id, err := freshDeviceID(ctx, s.account.JID, fetchDeviceList)
		if err != nil {
			slog.Warn("generating omemo device id", "protocol", protocol, "jid", s.account.JID, "err", err)
			return nil
		}
		if err := omemolib.InitIdentity(ctx, store, s.account.JID, id, protocol); err != nil {
			// The database failing, as above.
			log.Fatalf("fatal: initializing omemo(%s) identity for %s: %v", protocol, s.account.JID, err)
		}
	}

	mgr, err := omemolib.NewManager(ctx, store, transport, protocol,
		omemolib.WithTrustResolver(omemoTrustResolver(store)))
	if err != nil {
		slog.Warn("setting up omemo manager", "protocol", protocol, "jid", s.account.JID, "err", err)
		return nil
	}

	// Must happen before the bundle publish below, so the publish lands on
	// the new device's node rather than one we're about to abandon.
	rotatedFrom := rotateOutOfRangeDeviceID(ctx, s, protocol, mgr, fetchDeviceList)

	if err := mgr.PublishBundle(ctx); err != nil {
		slog.Warn("publishing omemo bundle", "protocol", protocol, "jid", s.account.JID, "err", err)
	}

	// One-time prekeys are used up by new sessions: replenished here too,
	// as republishBundle does once one is.
	if replenishPreKeys(ctx, s, protocol, mgr) {
		if err := mgr.PublishBundle(ctx); err != nil {
			slog.Warn("republishing omemo bundle after prekey replenishment", "protocol", protocol, "jid", s.account.JID, "err", err)
		}
	}

	devices, err := fetchDeviceList(ctx, s.account.JID)
	if err != nil {
		slog.Warn("fetching own omemo device list", "protocol", protocol, "jid", s.account.JID, "err", err)
		return mgr
	}
	local := mgr.LocalDevice().ID
	slog.Debug("omemo setup: local device ID and current device list", "protocol", protocol, "jid", s.account.JID, "local_device", local, "devices", devices.Devices)
	kept, alreadyListed := pruneOwnDeviceList(devices.Devices, local, rotatedFrom, protocol, s.account.JID)
	devices.Devices = kept
	// Republished even when listed: publishing is what makes the node open
	// (makeNodeOpen), in case that failed before.
	devices.JID = s.account.JID
	if !alreadyListed {
		devices.Devices = append(devices.Devices, local)
	}
	slog.Debug("omemo setup: publishing device list", "protocol", protocol, "jid", s.account.JID, "devices", devices.Devices)
	if err := publishDeviceList(ctx, devices); err != nil {
		slog.Warn("publishing omemo device list", "protocol", protocol, "jid", s.account.JID, "err", err)
	} else if rotatedFrom != 0 {
		// Only once peers have been told to stop using it: the old bundle
		// going away before the new device list is published would leave a
		// window where a peer resolves the abandoned ID and finds nothing.
		deleteOmemoBundle(ctx, client, protocol, rotatedFrom)
	}

	// The fetch above bypassed mgr's device cache, which encryption uses:
	// sync it for our own JID, as resyncPeerDeviceLists does for contacts,
	// or our other devices added meanwhile get no key.
	if err := mgr.SyncDevices(ctx, s.account.JID); err != nil {
		slog.Warn("resyncing own omemo device list on connect", "protocol", protocol, "jid", s.account.JID, "err", err)
	}
	return mgr
}

// omemoManagerFor returns s's Manager for protocol, or nil if that
// protocol's setup hasn't completed (or failed) for this account.
func (s *accountSession) omemoManagerFor(protocol omemolib.Protocol) *omemolib.Manager {
	if protocol == omemolib.ProtocolV1 {
		return s.omemoV1()
	}
	return s.omemoV2()
}

// resolveEncryptionMode is peerJID's chat's outgoing encryption, or the
// default.
func resolveEncryptionMode(ctx context.Context, s *accountSession, peerJID string) string {
	// OMEMO in a room needs every member's real JID; a private chat in one
	// goes through the room, plaintext.
	if s.isRoom(peerJID) {
		return s.roomEncryptionMode(ctx, peerJID)
	}
	if s.isRoomPrivate(peerJID) {
		return "none"
	}
	mode, err := s.db.GetChatEncryptionMode(ctx, storage.GetChatEncryptionModeParams{
		AccountJid: s.account.JID,
		RosterJid:  peerJID,
	})
	if err != nil || mode == "" {
		return currentDefaultEncryptionMode()
	}
	return mode
}

// resolveOmemoProtocol picks peerJID's OMEMO protocol: omemo_peers, else the
// cached result within omemoPeerProtocolTTL, else whichever device list the
// peer publishes, v2 first, cached.
func resolveOmemoProtocol(ctx context.Context, s *accountSession, peerJID string) omemolib.Protocol {
	if override := s.account.OmemoPeers[peerJID]; override != "" {
		if override == "v1" {
			return omemolib.ProtocolV1
		}
		return omemolib.ProtocolV2
	}

	if row, err := s.db.GetOmemoPeerProtocol(ctx, storage.GetOmemoPeerProtocolParams{
		AccountJid: s.account.JID, PeerJid: peerJID,
	}); err == nil {
		if time.Since(time.Unix(row.Probedat, 0)) < omemoPeerProtocolTTL {
			return protocolFromString(row.Protocol)
		}
	}

	client := s.client.Load()
	v2Devices, v2Err := client.FetchOmemoDeviceList(ctx, peerJID)
	v1Devices, v1Err := client.FetchOmemoDeviceListV1(ctx, peerJID)

	protocol := omemolib.ProtocolV2
	switch {
	case v2Err == nil && len(v2Devices.Devices) > 0:
		protocol = omemolib.ProtocolV2
	case v1Err == nil && len(v1Devices.Devices) > 0:
		protocol = omemolib.ProtocolV1
	}

	if err := s.db.SetOmemoPeerProtocol(ctx, storage.SetOmemoPeerProtocolParams{
		AccountJid: s.account.JID,
		PeerJid:    peerJID,
		Protocol:   protocolString(protocol),
		ProbedAt:   time.Now().Unix(),
	}); err != nil {
		slog.Warn("caching omemo protocol negotiation", "peer", peerJID, "err", err)
	}
	return protocol
}

func protocolString(p omemolib.Protocol) string {
	if p == omemolib.ProtocolV1 {
		return "v1"
	}
	return "v2"
}

func protocolFromString(s string) omemolib.Protocol {
	if s == "v1" {
		return omemolib.ProtocolV1
	}
	return omemolib.ProtocolV2
}

// resolveOmemoManagerForMode is the protocol and Manager for mode; another
// mode, an old stored one, picks by resolveOmemoProtocol.
func resolveOmemoManagerForMode(ctx context.Context, s *accountSession, mode, peerJID string) (omemolib.Protocol, *omemolib.Manager) {
	var protocol omemolib.Protocol
	switch mode {
	case "omemo-v1":
		protocol = omemolib.ProtocolV1
	case "omemo-v2":
		protocol = omemolib.ProtocolV2
	default:
		protocol = resolveOmemoProtocol(ctx, s, peerJID)
	}
	return protocol, s.omemoManagerFor(protocol)
}

// rotateOutOfRangeDeviceID re-numbers the account's OMEMO device if its ID
// is outside 1..2^31-1, returning the old ID (0 if none) to prune.
// libsignal-based clients parse device IDs as signed int32 and drop the
// whole stanza on overflow. The identity key, and so its fingerprint, is
// kept (see omemolib.RotateDeviceID).
func rotateOutOfRangeDeviceID(
	ctx context.Context, s *accountSession, protocol omemolib.Protocol, mgr *omemolib.Manager,
	fetchDeviceList func(context.Context, string) (omemolib.DeviceList, error),
) omemolib.DeviceID {
	old := mgr.LocalDevice().ID
	if old.Valid() {
		return 0
	}
	next, err := freshDeviceID(ctx, s.account.JID, fetchDeviceList)
	if err != nil {
		slog.Warn("generating replacement omemo device id", "protocol", protocol, "jid", s.account.JID, "err", err)
		return 0
	}
	if err := mgr.RotateDeviceID(ctx, next); err != nil {
		slog.Warn("rotating out-of-range omemo device id", "protocol", protocol, "jid", s.account.JID,
			"old_device", old, "new_device", next, "err", err)
		return 0
	}
	slog.Warn("rotated omemo device id out of the unaddressable uint32 range; peers will rebuild sessions",
		"protocol", protocol, "jid", s.account.JID, "old_device", old, "new_device", next)
	return old
}

// republishBundle publishes our bundle again once a one-time prekey in it
// is used up, so nobody else builds a session with it (XEP-0384 §5.6),
// with more prekeys first if few are left.
func republishBundle(ctx context.Context, s *accountSession, protocol omemolib.Protocol) {
	mgr := s.omemoManagerFor(protocol)
	if mgr == nil {
		return
	}
	replenishPreKeys(ctx, s, protocol, mgr)
	if err := mgr.PublishBundle(ctx); err != nil {
		slog.Warn("republishing omemo bundle after a prekey was used", "protocol", protocol, "jid", s.account.JID, "err", err)
	}
}

// replenishPreKeys makes more one-time prekeys if few are left, reporting
// whether it did.
func replenishPreKeys(ctx context.Context, s *accountSession, protocol omemolib.Protocol, mgr *omemolib.Manager) bool {
	needsMore, err := mgr.NeedsMorePreKeys(ctx)
	if err != nil {
		slog.Warn("checking omemo prekey count", "protocol", protocol, "jid", s.account.JID, "err", err)
		return false
	}
	if !needsMore {
		return false
	}
	if err := mgr.GenerateOneTimePreKeys(ctx, omemolib.DefaultPreKeyCount); err != nil {
		slog.Warn("replenishing omemo prekeys", "protocol", protocol, "jid", s.account.JID, "err", err)
		return false
	}
	slog.Debug("omemo prekeys replenished", "protocol", protocol, "jid", s.account.JID, "count", omemolib.DefaultPreKeyCount)
	return true
}

// reannounceOwnDevice puts this device back on our device list when the
// list as just synced leaves it out (XEP-0384 §5.3.1).
func reannounceOwnDevice(ctx context.Context, s *accountSession, protocol omemolib.Protocol, mgr *omemolib.Manager) {
	devices, err := mgr.KnownDevices(ctx, s.account.JID)
	local := mgr.LocalDevice().ID
	if err != nil || slices.Contains(devices, local) {
		return
	}
	client := s.client.Load()
	if client == nil {
		return
	}
	list := omemolib.DeviceList{JID: s.account.JID, Devices: append(devices, local)}
	publish := client.PublishOmemoDeviceList
	if protocol == omemolib.ProtocolV1 {
		publish = client.PublishOmemoDeviceListV1
	}
	if err := publish(ctx, list); err != nil {
		slog.Warn("re-announcing our omemo device", "protocol", protocol, "jid", s.account.JID, "device", local, "err", err)
		return
	}
	slog.Info("our omemo device was left off our device list; re-announced it", "protocol", protocol, "jid", s.account.JID, "device", local)
}

// refreshUnlistedSender refetches the device list of a message's sender
// when the device it came from isn't on it (XEP-0384 §6), once per device,
// in the background.
func refreshUnlistedSender(ctx context.Context, s *accountSession, protocol omemolib.Protocol, mgr *omemolib.Manager, sender omemolib.Device) {
	known, err := mgr.KnownDevices(ctx, sender.JID)
	if err != nil || slices.Contains(known, sender.ID) {
		return
	}
	key := fmt.Sprint(protocol, " ", sender.JID, " ", sender.ID)
	if _, seen := s.unlistedSenders.LoadOrStore(key, true); seen {
		return
	}
	go func() {
		if err := mgr.SyncDevices(ctx, sender.JID); err != nil {
			slog.Warn("refetching the device list of a message's sender", "protocol", protocol, "jid", sender.JID, "device", sender.ID, "err", err)
		}
	}()
}

// noteOmemoOptOut records that peer asked, for reason, to get plain text
// instead of OMEMO messages, which kage stops sending them until the user
// picks the chat's encryption again (XEP-0384 §5.7). It's what shows of
// the message.
func noteOmemoOptOut(ctx context.Context, s *accountSession, peer, reason string) string {
	if err := s.db.SetOmemoOptOut(ctx, storage.SetOmemoOptOutParams{AccountJid: s.account.JID, RosterJid: peer, Reason: reason}); err != nil {
		slog.Warn("recording an omemo opt-out", "jid", s.account.JID, "peer", peer, "err", err)
	}
	text := "[asked to get unencrypted messages instead"
	if reason != "" {
		text += ": " + reason
	}
	return text + ". Messages to them aren't sent until you choose this chat's encryption again.]"
}

// clearOmemoOptOut forgets peer's opt-out, if any.
func clearOmemoOptOut(ctx context.Context, s *accountSession, peer string) {
	if err := s.db.ClearOmemoOptOut(ctx, storage.ClearOmemoOptOutParams{AccountJid: s.account.JID, RosterJid: peer}); err != nil {
		slog.Warn("clearing an omemo opt-out", "jid", s.account.JID, "peer", peer, "err", err)
	}
}

// decryptOmemo decrypts enc's payload; see decryptOmemoMessage.
func decryptOmemo(ctx context.Context, s *accountSession, protocol omemolib.Protocol, mgr *omemolib.Manager, enc *omemolib.EncryptedMessage) ([]byte, error) {
	d, err := decryptOmemoMessage(ctx, s, protocol, mgr, enc)
	return d.Plaintext, err
}

// decryptOmemoMessage decrypts enc, answering its sender's device with an
// empty message when the message built a session with us or its sending
// chain has run long (XEP-0384 §6).
func decryptOmemoMessage(ctx context.Context, s *accountSession, protocol omemolib.Protocol, mgr *omemolib.Manager, enc *omemolib.EncryptedMessage) (omemolib.Decrypted, error) {
	d, err := mgr.Decrypt(ctx, enc)
	if err == nil && (d.KeyExchange || d.Heartbeat) {
		go func() {
			answer, err := mgr.EncryptKeyTransportFor(ctx, enc.Sender)
			if err == nil {
				err = sendKeyTransport(ctx, s, protocol, enc.Sender.JID, answer)
			}
			if err != nil {
				slog.Warn("answering an omemo message with an empty one", "protocol", protocol, "to", enc.Sender.JID, "device", enc.Sender.ID, "key_exchange", d.KeyExchange, "heartbeat", d.Heartbeat, "err", err)
			}
		}()
	}
	return d, err
}

// sendKeyTransport sends enc, a key-transport message, to to.
func sendKeyTransport(ctx context.Context, s *accountSession, protocol omemolib.Protocol, to string, enc *omemolib.EncryptedMessage) error {
	client := s.client.Load()
	if client == nil {
		return errors.New("not connected")
	}
	opts := xmpp.SendOptions{Encrypted: xmpp.EncodeOmemoMessage(enc)}
	if protocol == omemolib.ProtocolV1 {
		opts = xmpp.SendOptions{EncryptedV1: xmpp.EncodeOmemoMessageV1(enc)}
	}
	_, err := client.Send(ctx, to, "", opts)
	return err
}

// generateDeviceID draws a random device id.
var generateDeviceID = omemolib.GenerateDeviceID

// freshDeviceID is a new device id for account, none of those on its
// device list (XEP-0384 §6): with the list unknown, none.
func freshDeviceID(ctx context.Context, account string, fetchDeviceList func(context.Context, string) (omemolib.DeviceList, error)) (omemolib.DeviceID, error) {
	list, err := fetchDeviceList(ctx, account)
	if err != nil {
		return 0, fmt.Errorf("fetching the device list to check a new id against: %w", err)
	}
	for {
		id, err := generateDeviceID()
		if err != nil {
			return 0, err
		}
		if !slices.Contains(list.Devices, id) {
			return id, nil
		}
	}
}

// deleteOmemoBundle removes the bundle node of a device ID we stopped using.
// Best-effort.
func deleteOmemoBundle(ctx context.Context, client *xmpp.Client, protocol omemolib.Protocol, id omemolib.DeviceID) {
	var err error
	if protocol == omemolib.ProtocolV1 {
		err = client.DeleteOmemoBundleV1(ctx, id)
	} else {
		err = client.DeleteOmemoBundle(ctx, id)
	}
	if err != nil {
		slog.Warn("deleting abandoned omemo bundle node", "protocol", protocol, "device", id, "err", err)
		return
	}
	slog.Debug("deleted abandoned omemo bundle node", "protocol", protocol, "device", id)
}

// pruneOwnDeviceList drops from our own device list rotatedFrom and any
// out-of-range ID (see rotateOutOfRangeDeviceID): one such ID makes our
// messages unreadable for libsignal-based peers. Such a device re-numbers
// itself when it next connects. local is always kept, and reported.
func pruneOwnDeviceList(
	devices []omemolib.DeviceID, local, rotatedFrom omemolib.DeviceID,
	protocol omemolib.Protocol, accountJID string,
) (kept []omemolib.DeviceID, hasLocal bool) {
	kept = make([]omemolib.DeviceID, 0, len(devices)+1)
	for _, id := range devices {
		if id == local {
			hasLocal = true
			kept = append(kept, id)
			continue
		}
		if rotatedFrom != 0 && id == rotatedFrom {
			continue
		}
		if !id.Valid() {
			slog.Warn("omemo setup: dropping unaddressable device from our own published device list",
				"protocol", protocol, "jid", accountJID, "device", id)
			continue
		}
		kept = append(kept, id)
	}
	return kept, hasLocal
}

// omemoPayload is what an OMEMO message from from to to encrypts: for
// OMEMO 2 an SCE envelope holding content (XEP-0384 §5.5.1), for legacy
// OMEMO its body alone.
func omemoPayload(protocol omemolib.Protocol, content xmpp.EnvelopeContent, from, to string) ([]byte, error) {
	if protocol == omemolib.ProtocolV1 {
		return []byte(content.Body), nil
	}
	return xmpp.SealEnvelope(content, from, to)
}

// omemoContent is what a decrypted OMEMO payload carries, an empty body
// for none: OMEMO 2's is an SCE envelope, which has to agree with check
// (XEP-0384 §5.5.1), legacy OMEMO's the body itself, which leaves the
// reply and correction it is to the stanza.
func omemoContent(protocol omemolib.Protocol, payload []byte, check xmpp.EnvelopeCheck) (xmpp.EnvelopeContent, error) {
	if protocol == omemolib.ProtocolV1 {
		return xmpp.EnvelopeContent{Body: string(payload)}, nil
	}
	return xmpp.OpenEnvelope(payload, check)
}

// unreadableBody is what's shown of a message encrypted with name, which
// kage can't decrypt, in place of its fallback body (XEP-0380 §4).
func unreadableBody(name string) string {
	return "[message could not be decrypted: it's encrypted with " + name + ", which kage doesn't support]"
}
