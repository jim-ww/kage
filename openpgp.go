package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/jim-ww/kage/config"
	"github.com/jim-ww/kage/crypto/gpg"
	"github.com/jim-ww/kage/storage"
	"github.com/jim-ww/kage/ui"
	"github.com/jim-ww/kage/xmpp"
	"mellium.im/xmpp/jid"
)

// OpenPGP for XMPP (XEP-0373, XEP-0374), daemon side: a contact's
// announced keys, by the user's trust in each, and messages signed and
// encrypted to them.

// openPGPKeySyncInterval is how long a contact's announced keys are used
// before they're fetched again on send.
const openPGPKeySyncInterval = 30 * time.Minute

// openPGPLockedBody stands in for a message that arrived while our key
// was locked, until it's unlocked (gpg_unlock.go).
const openPGPLockedBody = "[encrypted with OpenPGP: unlock your gpg key to read it]"

// openPGPKey trusts, as in openpgpKeys.trust; the same as OMEMO devices'.
const (
	openPGPUndecided = "undecided"
	openPGPTrusted   = "trusted"
	openPGPVerified  = "verified"
	openPGPBlocked   = "blocked"
)

// contactKeyring is the file with contacts' OpenPGP keys, apart from the
// user's own keyring, which kage only reads.
func contactKeyring() (string, error) {
	return config.File("contacts.kbx")
}

// syncOpenPGPKeys fetches the keys jid announces, imports those not in the
// keyrings or published again since (XEP-0373 §4.2: a later expiry, another
// subkey) and records them as announced, the others as no longer.
func syncOpenPGPKeys(ctx context.Context, s *accountSession, jid string) error {
	client, err := s.liveClient()
	if err != nil {
		return err
	}
	s.markOpenPGPSynced(jid)
	announced, err := client.FetchOpenPGPKeyMetadata(ctx, jid)
	if err != nil {
		return err
	}
	known, err := s.db.ListOpenPGPKeys(ctx, storage.ListOpenPGPKeysParams{AccountJid: s.account.JID, Jid: jid})
	if err != nil {
		return err
	}
	var keys []storage.AnnounceOpenPGPKeyParams
	for _, k := range announced {
		key := storage.AnnounceOpenPGPKeyParams{AccountJid: s.account.JID, Jid: jid, Fingerprint: k.Fingerprint, PublishedAt: k.Date.Unix()}
		i := slices.IndexFunc(known, func(r storage.ListOpenPGPKeysRow) bool { return r.Fingerprint == k.Fingerprint })
		// Known, it may have been deleted from the keyring since.
		have := i >= 0 && s.gpg.Has(k.Fingerprint)
		if have && known[i].PublishedAt == key.PublishedAt {
			keys = append(keys, key)
			continue
		}
		data, err := client.FetchOpenPGPKey(ctx, jid, k.Fingerprint)
		if err == nil {
			err = s.gpg.Import(data, k.Fingerprint)
		}
		if err != nil {
			slog.Warn("importing announced OpenPGP key", "jid", jid, "fingerprint", k.Fingerprint, "err", err)
			if !have {
				continue
			}
			key.PublishedAt = known[i].PublishedAt // for the next sync to try again
		}
		keys = append(keys, key)
	}
	if err := s.db.UnannounceOpenPGPKeys(ctx, storage.UnannounceOpenPGPKeysParams{AccountJid: s.account.JID, Jid: jid}); err != nil {
		return err
	}
	for _, key := range keys {
		if err := s.db.AnnounceOpenPGPKey(ctx, key); err != nil {
			return err
		}
	}
	return nil
}

// markOpenPGPSynced records jid's keys as fetched now.
func (s *accountSession) markOpenPGPSynced(jid string) {
	s.peerDeviceSyncMu.Lock()
	defer s.peerDeviceSyncMu.Unlock()
	if s.peerDeviceSyncedAt == nil {
		s.peerDeviceSyncedAt = make(map[string]time.Time)
	}
	s.peerDeviceSyncedAt["openpgp\x00"+jid] = time.Now()
}

// openPGPSyncStale reports whether jid's keys weren't fetched within
// openPGPKeySyncInterval.
func (s *accountSession) openPGPSyncStale(jid string) bool {
	s.peerDeviceSyncMu.Lock()
	defer s.peerDeviceSyncMu.Unlock()
	last, ok := s.peerDeviceSyncedAt["openpgp\x00"+jid]
	return !ok || time.Since(last) >= openPGPKeySyncInterval
}

// openPGPKeyUsable reports whether a key with trust gets messages, by the
// trust policy, which goes for OMEMO devices too; anyVerified is whether
// one of its owner's keys is verified.
func openPGPKeyUsable(trust string, anyVerified bool) bool {
	switch trust {
	case openPGPTrusted, openPGPVerified:
		return true
	case openPGPBlocked:
		return false
	}
	switch currentOmemoTrust() {
	case config.TrustBlind:
		return true
	case config.TrustManual:
		return false
	}
	return !anyVerified
}

// ownOpenPGPKey is our own key (gpg_key_id) if jid is us, else "". The user
// chose it, so it counts as verified: any other key of ours is checked.
func ownOpenPGPKey(s *accountSession, jid string) string {
	if jid != bareJID(s.account.JID) {
		return ""
	}
	return s.account.GPGKeyID
}

// openPGPRecipients are the keys a message to jid is encrypted to: the one
// gpg_peers pins, else every key jid announces that the trust policy lets
// have it (XEP-0374 §2.3.1), our own always among them if it's to us;
// awaiting counts those it leaves for the user. A revoked or expired key is
// left out: gpg would refuse the message to all of them for it.
func openPGPRecipients(ctx context.Context, s *accountSession, jid string) (keys []string, awaiting int, err error) {
	if key := s.account.GPGPeers[jid]; key != "" {
		return []string{key}, 0, nil
	}
	if s.openPGPSyncStale(jid) {
		if err := syncOpenPGPKeys(ctx, s, jid); err != nil {
			slog.Info("fetching announced OpenPGP keys", "jid", jid, "err", err)
		}
	}
	rows, err := s.db.ListOpenPGPKeys(ctx, storage.ListOpenPGPKeysParams{AccountJid: s.account.JID, Jid: jid})
	if err != nil {
		return nil, 0, err
	}
	own := ownOpenPGPKey(s, jid)
	if own != "" {
		keys = append(keys, own)
	}
	anyVerified := anyOpenPGPVerified(rows) || own != ""
	rows = slices.DeleteFunc(rows, func(r storage.ListOpenPGPKeysRow) bool {
		return !r.Announced || strings.EqualFold(r.Fingerprint, own)
	})
	if len(rows) == 0 {
		return keys, 0, nil
	}
	announced := make([]string, len(rows))
	for i, r := range rows {
		announced[i] = r.Fingerprint
	}
	usable, err := s.gpg.CanEncryptTo(announced)
	if err != nil {
		return nil, 0, err
	}
	if len(usable) == 0 && own == "" {
		return nil, 0, fmt.Errorf("every OpenPGP key %s announces is revoked, expired or can't be encrypted to; not sent", jid)
	}
	for _, r := range rows {
		switch {
		case !slices.Contains(usable, strings.ToUpper(r.Fingerprint)):
			slog.Info("OpenPGP key left out: it can't be encrypted to", "jid", jid, "fingerprint", r.Fingerprint)
		case openPGPKeyUsable(r.Trust, anyVerified):
			keys = append(keys, r.Fingerprint)
		case r.Trust != openPGPBlocked:
			awaiting++
		}
	}
	return keys, awaiting, nil
}

// checkOwnOpenPGPKey is why our key can't sign messages contacts accept,
// nil if it can: it needs a User ID with our address (XEP-0373 §3.2).
func checkOwnOpenPGPKey(s *accountSession) error {
	if s.account.GPGKeyID == "" {
		return errors.New("no gpg key of your own is set (gpg_key_id)")
	}
	uids, err := s.gpg.UserIDs(s.account.GPGKeyID)
	if err != nil {
		return err
	}
	uid := "xmpp:" + bareJID(s.account.JID)
	if !hasXMPPUserID(uids, s.account.JID) {
		return fmt.Errorf("your gpg key has no User ID %s, which contacts check: add it with gpg --quick-add-uid %s %s", uid, s.account.GPGKeyID, uid)
	}
	return nil
}

// sealOpenPGP signs content and encrypts it to keys and our own key, for
// SendOptions.OpenPGP (XEP-0373 §3.1).
func sealOpenPGP(s *accountSession, content xmpp.EnvelopeContent, to string, keys []string) ([]byte, error) {
	if err := checkOwnOpenPGPKey(s); err != nil {
		return nil, err
	}
	signcrypt, err := xmpp.SealSigncrypt(content, to)
	if err != nil {
		return nil, err
	}
	return s.gpg.SignEncrypt(signcrypt, s.account.GPGKeyID, keys)
}

// openPGPMessage is a received OpenPGP for XMPP message.
type openPGPMessage struct {
	// data is its <openpgp/>'s OpenPGP message.
	data []byte
	// from and to are its sender and recipient; sentAt when it was sent.
	from, to string
	sentAt   time.Time
}

// readOpenPGP decrypts m and reads its payload, once its signature is
// verified as one by a key its sender announces, not blocked, with a
// User ID with their address, and its <signcrypt/> found to be for its
// recipient (XEP-0373 §3.2). A signer not known yet has the sender's keys
// fetched again. untrusted is as checkOpenPGPSigner has it.
func readOpenPGP(ctx context.Context, s *accountSession, m openPGPMessage) (content xmpp.EnvelopeContent, untrusted string, err error) {
	sender := bareJID(m.from)
	v, err := s.gpg.DecryptVerify(m.data)
	var unknown *gpg.UnknownSignerError
	if errors.As(err, &unknown) || errors.Is(err, gpg.ErrSignerExpired) {
		if syncErr := syncOpenPGPKeys(ctx, s, sender); syncErr != nil {
			return xmpp.EnvelopeContent{}, "", fmt.Errorf("%w; fetching %s's keys: %v", err, sender, syncErr)
		}
		v, err = s.gpg.DecryptVerify(m.data)
	}
	if err != nil {
		return xmpp.EnvelopeContent{}, "", err
	}
	untrusted, err = checkOpenPGPSigner(ctx, s, sender, v.Signer)
	if err != nil {
		return xmpp.EnvelopeContent{}, "", err
	}
	content, err = xmpp.OpenSigncrypt(v.Plaintext, xmpp.SigncryptCheck{To: m.to, SentAt: m.sentAt})
	return content, untrusted, err
}

// checkOpenPGPSigner is why the key signer can't have signed a message
// from sender, nil if it can; untrusted is the key (see
// untrustedOpenPGPKey) if the trust policy leaves it to the user, who
// hasn't decided.
func checkOpenPGPSigner(ctx context.Context, s *accountSession, sender, signer string) (untrusted string, err error) {
	pinned := cmp.Or(ownOpenPGPKey(s, sender), s.account.GPGPeers[sender])
	if !pinsOpenPGPKey(pinned, signer) {
		key, anyVerified, err := findOpenPGPSigner(ctx, s, sender, signer)
		switch {
		case err != nil:
			return "", err
		case key.Trust == openPGPBlocked:
			return "", fmt.Errorf("signed by key %s, which you blocked", signer)
		case !openPGPKeyUsable(key.Trust, anyVerified || pinned != ""):
			untrusted = untrustedOpenPGPKey(sender, signer)
		}
	}
	uids, err := s.gpg.UserIDs(signer)
	if err != nil {
		return "", err
	}
	if !hasXMPPUserID(uids, sender) {
		return "", fmt.Errorf("signed by key %s, which has no User ID xmpp:%s", signer, sender)
	}
	return untrusted, nil
}

// pinsOpenPGPKey reports whether pinned, as the user wrote it, is the key
// fingerprint: all of it, or its long key id. A short id or an address
// doesn't pin one: anyone can make a key that has it.
func pinsOpenPGPKey(pinned, fingerprint string) bool {
	const longID = 16 // in hex
	pinned = strings.ToUpper(strings.Join(strings.Fields(pinned), ""))
	pinned = strings.TrimPrefix(pinned, "0X")
	return len(pinned) >= longID && strings.HasSuffix(strings.ToUpper(fingerprint), pinned)
}

// findOpenPGPSigner is sender's key signer, their keys fetched again if it
// isn't among the known ones, and whether one of their keys is verified.
func findOpenPGPSigner(ctx context.Context, s *accountSession, sender, signer string) (key storage.ListOpenPGPKeysRow, anyVerified bool, err error) {
	find := func() (bool, error) {
		rows, err := s.db.ListOpenPGPKeys(ctx, storage.ListOpenPGPKeysParams{AccountJid: s.account.JID, Jid: sender})
		if err != nil {
			return false, err
		}
		anyVerified = anyOpenPGPVerified(rows)
		i := slices.IndexFunc(rows, func(r storage.ListOpenPGPKeysRow) bool { return strings.EqualFold(r.Fingerprint, signer) })
		if i < 0 {
			return false, nil
		}
		key = rows[i]
		return true, nil
	}
	if found, err := find(); found || err != nil {
		return key, anyVerified, err
	}
	if err := syncOpenPGPKeys(ctx, s, sender); err != nil {
		return key, false, fmt.Errorf("signed by key %s, and fetching %s's keys: %w", signer, sender, err)
	}
	found, err := find()
	if err == nil && !found {
		err = fmt.Errorf("signed by key %s, which %s doesn't announce", signer, sender)
	}
	return key, anyVerified, err
}

func anyOpenPGPVerified(rows []storage.ListOpenPGPKeysRow) bool {
	return slices.ContainsFunc(rows, func(r storage.ListOpenPGPKeysRow) bool { return r.Trust == openPGPVerified })
}

// untrustedOpenPGPKey names the key fingerprint as jid's, like untrustedKey.
func untrustedOpenPGPKey(jid, fingerprint string) string {
	return jid + " openpgp:" + strings.ToUpper(fingerprint)
}

// openPGPRecipient is to on a received message, or who it was for if the
// stanza didn't say: us, or the chat for our own.
func openPGPRecipient(s *accountSession, to, chat string, outgoing bool) string {
	if outgoing {
		return cmp.Or(to, chat)
	}
	return cmp.Or(to, s.account.JID)
}

// openPGPRecipientsFor is openPGPRecipients, refusing a chat with no key
// to encrypt to, and telling the TUIs of keys left out (accountIdx -1
// doesn't).
func (a *adapter) openPGPRecipientsFor(ctx context.Context, accountIdx int, s *accountSession, to string) ([]string, error) {
	keys, awaiting, err := openPGPRecipients(ctx, s, to)
	switch {
	case err != nil:
		return nil, err
	case len(keys) == 0 && awaiting > 0:
		return nil, fmt.Errorf("none of %s's OpenPGP keys is trusted: approve them in the chat menu's OpenPGP keys; not sent", to)
	case len(keys) == 0:
		// Never fall back to plaintext in an encrypted chat.
		return nil, fmt.Errorf("no OpenPGP key found for %s; not sent", to)
	}
	if awaiting > 0 && accountIdx >= 0 {
		broadcast(a.srv, ui.NoticeMsg{Text: fmt.Sprintf("%d untrusted OpenPGP key(s) of %s didn't get it: see the chat menu's OpenPGP keys", awaiting, to)})
	}
	return keys, nil
}

// openPGPKeysChanged acts on jid announcing other keys (XEP-0373 §4.5): a
// contact we have keys of has them fetched again; our own account has our
// key announced again if it was taken off (§6.3).
func openPGPKeysChanged(ctx context.Context, s *accountSession, jid string) {
	if jid != bareJID(s.account.JID) {
		rows, err := s.db.ListOpenPGPKeys(ctx, storage.ListOpenPGPKeysParams{AccountJid: s.account.JID, Jid: jid})
		if err != nil || len(rows) == 0 {
			return // not someone we write to with OpenPGP
		}
		if err := syncOpenPGPKeys(ctx, s, jid); err != nil {
			slog.Info("fetching changed OpenPGP keys", "jid", jid, "err", err)
		}
		return
	}
	if s.account.GPGKeyID == "" {
		return
	}
	client, err := s.liveClient()
	if err != nil {
		return
	}
	announced, err := client.FetchOpenPGPKeyMetadata(ctx, jid)
	if err != nil {
		slog.Info("fetching our announced OpenPGP keys", "err", err)
		return
	}
	if !slices.ContainsFunc(announced, func(k xmpp.OpenPGPKeyMetadata) bool { return strings.EqualFold(k.Fingerprint, s.account.GPGKeyID) }) {
		slog.Info("our OpenPGP key was taken off the announced ones; announcing it again", "jid", jid)
		publishOwnGPGKey(ctx, s)
	}
}

// PeerOpenPGPKeys lists the OpenPGP keys jid announces, fetched again,
// and those it no longer does, with the user's trust in each. The key we sign
// with isn't among our own.
func (a *adapter) PeerOpenPGPKeys(accountIdx int, jid string) (ui.PeerOpenPGPKeysMsg, error) {
	s, err := a.session(accountIdx)
	if err != nil {
		return ui.PeerOpenPGPKeysMsg{}, errors.New("account is still connecting")
	}
	if !a.useGPG {
		return ui.PeerOpenPGPKeysMsg{}, errors.New("gpg is disabled")
	}
	ctx, cancel := context.WithTimeout(context.Background(), peerDevicesTimeout)
	defer cancel()
	if err := syncOpenPGPKeys(ctx, s, jid); err != nil {
		slog.Debug("listing OpenPGP keys: fetching them", "jid", jid, "err", err)
	}
	rows, err := s.db.ListOpenPGPKeys(ctx, storage.ListOpenPGPKeysParams{AccountJid: s.account.JID, Jid: jid})
	if err != nil {
		return ui.PeerOpenPGPKeysMsg{}, err
	}
	own := ownOpenPGPKey(s, jid)
	keys := make([]ui.OpenPGPKey, 0, len(rows))
	for _, r := range rows {
		if strings.EqualFold(r.Fingerprint, own) {
			continue // nothing to decide
		}
		keys = append(keys, ui.OpenPGPKey{Fingerprint: r.Fingerprint, Announced: r.Announced, Trust: ui.DeviceTrust(r.Trust)})
	}
	return ui.PeerOpenPGPKeysMsg{AccountIdx: accountIdx, JID: jid, Keys: keys}, nil
}

// SetOpenPGPKeyTrust sets the user's trust in jid's key fingerprint: what
// lets it get messages, and its signatures be accepted (XEP-0373 §9).
// Every TUI hears of it.
func (a *adapter) SetOpenPGPKeyTrust(accountIdx int, jid, fingerprint string, trust ui.DeviceTrust) error {
	s, err := a.session(accountIdx)
	if err != nil {
		return errors.New("account is still connecting")
	}
	switch string(trust) {
	case openPGPUndecided, openPGPTrusted, openPGPVerified, openPGPBlocked:
	default:
		return fmt.Errorf("unknown trust %q", trust)
	}
	ctx := context.Background()
	s.omemoMu.Lock()
	defer s.omemoMu.Unlock()
	n, err := s.db.SetOpenPGPKeyTrust(ctx, storage.SetOpenPGPKeyTrustParams{
		AccountJid: s.account.JID, Jid: jid, Fingerprint: fingerprint, Trust: string(trust),
	})
	if err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("%s has no key %s", jid, fingerprint)
	}
	changed := ui.DeviceTrustChangedMsg{AccountIdx: accountIdx, JID: jid}
	if trust == ui.DeviceTrusted || trust == ui.DeviceVerified {
		changed.TrustedKey = untrustedOpenPGPKey(jid, fingerprint)
		if err := s.db.ClearUntrustedKey(ctx, storage.ClearUntrustedKeyParams{
			AccountJid: s.account.JID, UntrustedKey: nullString(changed.TrustedKey),
		}); err != nil {
			return err
		}
	}
	broadcast(a.srv, changed)
	return nil
}

// hasXMPPUserID reports whether one of uids is "xmpp:" and addr's bare
// JID, compared normalized (XEP-0373 §7.3).
func hasXMPPUserID(uids []string, addr string) bool {
	want, err := jid.Parse(addr)
	if err != nil {
		return false
	}
	for _, uid := range uids {
		rest, ok := strings.CutPrefix(uid, "xmpp:")
		if !ok {
			continue
		}
		if got, err := jid.Parse(rest); err == nil && got.Bare().Equal(want.Bare()) {
			return true
		}
	}
	return false
}
