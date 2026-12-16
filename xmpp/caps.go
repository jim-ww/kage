package xmpp

import (
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io/fs"
	"log/slog"
	"os"
	"sync"

	"mellium.im/xmpp/disco"
	"mellium.im/xmpp/disco/info"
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
	saveCaps()
	return info, nil
}

// capsMatch reports whether info hashes to caps' verification string.
func capsMatch(caps capsElem, info disco.Info) bool {
	newHash := capsHashes[caps.Hash]
	return newHash != nil && info.Hash(newHash()) == caps.Ver
}

// capsFile is where verified caps are kept across restarts (§8.2), "" for
// nowhere.
var capsFile struct {
	sync.Mutex
	path string
}

// storedCaps is one verified caps entry in the caps file: what kage reads
// of it, identities and features.
type storedCaps struct {
	Identity []info.Identity `json:"identity"`
	Features []string        `json:"features"`
}

// KeepCapsIn keeps verified entity caps in the file at path across
// restarts: what it holds is read now, and it's rewritten whenever a
// verification string is newly verified. Entries are trusted as read:
// only verified ones are ever written.
func KeepCapsIn(path string) error {
	capsFile.Lock()
	capsFile.path = path
	capsFile.Unlock()
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var stored map[string]storedCaps
	if err := json.Unmarshal(raw, &stored); err != nil {
		return fmt.Errorf("reading %s: %w", path, err)
	}
	verifiedCaps.Lock()
	defer verifiedCaps.Unlock()
	for key, s := range stored {
		d := disco.Info{Identity: s.Identity}
		for _, f := range s.Features {
			d.Features = append(d.Features, info.Feature{Var: f})
		}
		verifiedCaps.m[key] = d
	}
	return nil
}

// storableCaps is every verified caps entry as the caps file keeps it.
func storableCaps() map[string]storedCaps {
	verifiedCaps.Lock()
	defer verifiedCaps.Unlock()
	stored := make(map[string]storedCaps, len(verifiedCaps.m))
	for key, d := range verifiedCaps.m {
		s := storedCaps{Identity: d.Identity}
		for _, f := range d.Features {
			s.Features = append(s.Features, f.Var)
		}
		stored[key] = s
	}
	return stored
}

// saveCaps writes every verified caps entry to the caps file, if there is
// one.
func saveCaps() {
	capsFile.Lock()
	defer capsFile.Unlock()
	if capsFile.path == "" {
		return
	}
	raw, err := json.Marshal(storableCaps())
	if err == nil {
		tmp := capsFile.path + ".tmp"
		if err = os.WriteFile(tmp, raw, 0o600); err == nil {
			err = os.Rename(tmp, capsFile.path)
		}
	}
	if err != nil {
		slog.Warn("saving entity caps", "path", capsFile.path, "err", err)
	}
}
