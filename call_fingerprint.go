package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"log/slog"
	"math/big"
	"strings"

	"github.com/pion/sdp/v3"
	"github.com/pion/webrtc/v4"

	"github.com/jim-ww/kage/storage"
	"github.com/jim-ww/kage/xmpp"
)

// normalizeFingerprint strips XEP-0320's colon separators and case-folds a
// DTLS-SRTP fingerprint, so two renderings of the same certificate hash
// compare equal regardless of which side produced them.
func normalizeFingerprint(fp string) string {
	return strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(fp), ":", ""))
}

// connectedFingerprint is the DTLS-SRTP fingerprint the connection to a peer
// who sent desc is checked against, picked as pion does: the contents may each
// name their own, of which the BUNDLE group's first counts (RFC 9143 §7), or
// with no group, the first. The SAS and the pin have to be about this one.
func connectedFingerprint(desc webrtc.SessionDescription) string {
	var parsed sdp.SessionDescription
	if err := parsed.Unmarshal([]byte(desc.SDP)); err != nil {
		return ""
	}
	group, _ := parsed.Attribute(sdp.AttrKeyGroup)
	tag, bundled := "", false
	if ids := strings.Split(group, " "); strings.Contains(group, "BUNDLE") && len(ids) > 1 {
		tag, bundled = ids[1], true
	}
	for _, m := range parsed.MediaDescriptions {
		if mid, _ := m.Attribute("mid"); bundled && mid != tag {
			continue
		}
		if fp, ok := m.Attribute("fingerprint"); ok {
			_, value, _ := strings.Cut(fp, " ")
			return value
		}
	}
	return ""
}

// firstFingerprint returns the DTLS-SRTP fingerprint (XEP-0320) carried by
// the first content that has one: for ours, which all have the same.
func firstFingerprint(contents []xmpp.JingleContent) string {
	for _, c := range contents {
		if c.Transport != nil && c.Transport.Fingerprint != nil && c.Transport.Fingerprint.Value != "" {
			return c.Transport.Fingerprint.Value
		}
	}
	return ""
}

// sasAlphabet excludes visually ambiguous characters (0/O, 1/I/L) - it only
// has to be read aloud or eyeballed once per call, not typed.
const sasAlphabet = "23456789ABCDEFGHJKMNPQRSTUVWXYZ"

// sasLength and sasRounds make finding two keys that give both ends the same
// code, which someone in the middle could do before the call, too much work:
// the code has some 79 bits, and each try costs sasRounds hashes.
const (
	sasLength = 16
	sasRounds = 1 << 16
)

// computeSAS derives a short authentication string from both sides' DTLS-SRTP
// fingerprints, for the two call participants to read aloud and compare: if a
// server in the middle swapped either fingerprint, the two ends compute
// different ones.
//
// Sorting the two fingerprints before hashing makes the result independent
// of which side is "local" vs "remote".
func computeSAS(fpA, fpB string) string {
	a, b := normalizeFingerprint(fpA), normalizeFingerprint(fpB)
	if a > b {
		a, b = b, a
	}
	sum := sha256.Sum256([]byte(a + "|" + b))
	for range sasRounds {
		sum = sha256.Sum256(sum[:])
	}
	val, n, digit := new(big.Int).SetBytes(sum[:]), big.NewInt(int64(len(sasAlphabet))), new(big.Int)
	var out strings.Builder
	for i := range sasLength {
		if i > 0 && i%4 == 0 {
			out.WriteByte(' ')
		}
		val.DivMod(val, n, digit)
		out.WriteByte(sasAlphabet[digit.Int64()])
	}
	return out.String()
}

// checkAndPinCallFingerprint remembers the DTLS-SRTP certificate a call peer
// was last seen with, and reports whether this one's is another though theirs
// had stayed the same before (two calls or more). Most clients make a new one
// for every call, which says nothing. A changed one isn't refused, as a
// reinstalled client has a new one too, and is then what's remembered.
func checkAndPinCallFingerprint(ctx context.Context, db *storage.Queries, accountJID, peerJID, remoteFP string) (changed bool) {
	norm := normalizeFingerprint(remoteFP)
	if norm == "" || db == nil {
		return false
	}
	pinned, err := db.GetCallPeerFingerprint(ctx, storage.GetCallPeerFingerprintParams{AccountJid: accountJID, Jid: peerJID})
	switch {
	case err == nil:
		changed = pinned.Fingerprint != norm && pinned.Calls > 1
	case errors.Is(err, sql.ErrNoRows):
		// First call with this contact - nothing to compare against yet.
	default:
		slog.Warn("reading cached call peer fingerprint", "peer", peerJID, "err", err)
	}
	if err := db.UpsertCallPeerFingerprint(ctx, storage.UpsertCallPeerFingerprintParams{
		AccountJid: accountJID, Jid: peerJID, Fingerprint: norm,
	}); err != nil {
		slog.Warn("pinning call peer fingerprint", "peer", peerJID, "err", err)
	}
	return changed
}
