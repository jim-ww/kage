package xmpp

import (
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"hash"
	"log/slog"
	"sync"

	"mellium.im/xmpp/disco"
	"mellium.im/xmpp/jid"
)

// capsHashes are the hash functions a XEP-0115 'hash' may name (IANA's
// textual names) that kage verifies caps with; SHA-1 is mandatory (§9.1).
var capsHashes = map[string]func() hash.Hash{
	"sha-1":   sha1.New,
	"sha-224": sha256.New224,
	"sha-256": sha256.New,
	"sha-384": sha512.New384,
	"sha-512": sha512.New,
}

// verifiedCaps are the identities and features of each verification
// string checked so far, by hash and ver: one query per string, whoever
// advertises it (XEP-0115 §5.4), for every account.
var verifiedCaps = struct {
	sync.Mutex
	m map[string]disco.Info
}{m: map[string]disco.Info{}}

// peerCaps are the caps each entity's latest available presence carried,
// by full JID.
type peerCaps struct {
	capsMu sync.Mutex
	caps   map[string]capsElem
}

// noteCaps records what from's presence says of its caps: an available one
// with caps sets them, an unavailable one forgets them. An available one
// without caps leaves them: a server may leave them off a presence that
// doesn't change them (§8.4).
func (c *Client) noteCaps(from jid.JID, available bool, caps *capsElem) {
	key := from.String()
	c.capsMu.Lock()
	defer c.capsMu.Unlock()
	switch {
	case !available:
		delete(c.caps, key)
	case caps != nil:
		if c.caps == nil {
			c.caps = map[string]capsElem{}
		}
		c.caps[key] = *caps
	}
}

func (c *Client) capsOf(j jid.JID) (capsElem, bool) {
	c.capsMu.Lock()
	defer c.capsMu.Unlock()
	caps, ok := c.caps[j.String()]
	return caps, ok
}

// entityInfo is what j says it is and supports (XEP-0030 disco#info),
// through its caps when it advertised any it can be checked by: their
// node#ver is asked once and, if the answer hashes to ver, kept for every
// entity advertising it (XEP-0115 §5.4). One without caps, or with legacy
// ones, is asked itself.
func (c *Client) entityInfo(ctx context.Context, j jid.JID) (disco.Info, error) {
	caps, ok := c.capsOf(j)
	newHash := capsHashes[caps.Hash]
	if !ok || newHash == nil || caps.Ver == "" {
		return disco.GetInfo(ctx, "", j, c.session)
	}
	key := caps.Hash + " " + caps.Ver
	verifiedCaps.Lock()
	info, cached := verifiedCaps.m[key]
	verifiedCaps.Unlock()
	if cached {
		return info, nil
	}
	info, err := disco.GetInfo(ctx, caps.Node+"#"+caps.Ver, j, c.session)
	if err != nil {
		return disco.Info{}, err
	}
	if !capsMatch(caps, info) {
		// Good for j alone (§5.4).
		slog.Warn("entity caps don't match what it says it supports", "jid", j.String(), "ver", caps.Ver, "hash", caps.Hash)
		return info, nil
	}
	verifiedCaps.Lock()
	verifiedCaps.m[key] = info
	verifiedCaps.Unlock()
	return info, nil
}

// capsMatch reports whether info hashes to caps' verification string.
func capsMatch(caps capsElem, info disco.Info) bool {
	newHash := capsHashes[caps.Hash]
	return newHash != nil && info.Hash(newHash()) == caps.Ver
}
