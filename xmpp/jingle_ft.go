package xmpp

// Jingle file transfer (XEP-0234) over in-band bytestreams (XEP-0261),
// files' hashes per XEP-0300: stanzas only, no transfer state.

import (
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha3"
	"crypto/sha512"
	"encoding/base64"
	"hash"
	"strings"

	"golang.org/x/crypto/blake2b"
)

// XML namespaces used by this file.
const (
	jingleFTNS  = "urn:xmpp:jingle:apps:file-transfer:5"
	jingleIBBNS = "urn:xmpp:jingle:transports:ibb:1"
	hashesNS    = "urn:xmpp:hashes:2"
	dtlsSCTPNS  = "urn:xmpp:jingle:transports:dtls-sctp:1"
)

// Features a peer has when it takes files over Jingle as kage sends them.
const (
	JingleFileTransferFeature = jingleFTNS
	JingleIBBFeature          = jingleIBBNS
)

// DataChannelFeatures are what a peer has when it takes files over a WebRTC
// data channel (XEP-0343): ICE-UDP, and the transport's namespace, standing
// in for the feature XEP-0343 doesn't name, as other Jingle transports'
// namespaces are their features.
var DataChannelFeatures = []string{"urn:xmpp:jingle:transports:ice-udp:1", dtlsSCTPNS}

// SCTPProtocolDataChannel is what an <sctpmap/>'s port carries: WebRTC
// data channels.
const SCTPProtocolDataChannel = "webrtc-datachannel"

// SCTPMap is XEP-0343's <sctpmap/>: the SCTP port of an ICE-UDP
// transport's data channels, and what they carry (SDP's a=sctp-port).
type SCTPMap struct {
	Number   int    `xml:"number,attr"`
	Protocol string `xml:"protocol,attr"`
	Streams  int    `xml:"streams,attr,omitempty"`
}

// FileTransferDescription is XEP-0234's <description/>: the one file a
// content is about.
type FileTransferDescription struct {
	File JingleFile `xml:"file"`
}

// JingleFile is XEP-0234's <file/>, as offered or as a checksum names it.
type JingleFile struct {
	Date      string     `xml:"date,omitempty"`
	Desc      string     `xml:"desc,omitempty"`
	MediaType string     `xml:"media-type,omitempty"`
	Name      string     `xml:"name,omitempty"`
	Size      int64      `xml:"size,omitempty"`
	Range     *FileRange `xml:"range"`
	Hashes    []Hash     `xml:"urn:xmpp:hashes:2 hash"`
	HashUsed  []Hash     `xml:"urn:xmpp:hashes:2 hash-used"`
}

// FileRange is XEP-0234's <range/>: offered, the sender can send part of
// the file; in a session-accept, the part wanted.
type FileRange struct {
	Offset int64 `xml:"offset,attr,omitempty"`
	Length int64 `xml:"length,attr,omitempty"`
}

// Hash is a XEP-0300 <hash/>: Value is the base64 digest, empty in a
// <hash-used/>.
type Hash struct {
	Algo  string `xml:"algo,attr"`
	Value string `xml:",chardata"`
}

// IBBTransport is XEP-0261's <transport/>: the in-band bytestream a
// content goes over.
type IBBTransport struct {
	BlockSize int    `xml:"block-size,attr"`
	SID       string `xml:"sid,attr"`
	Stanza    string `xml:"stanza,attr,omitempty"`
}

// FileRef names the content a XEP-0234 <received/> is about.
type FileRef struct {
	Creator string `xml:"creator,attr"`
	Name    string `xml:"name,attr"`
}

// FileChecksum is XEP-0234's <checksum/>: the file's hash, sent once the
// sender has it.
type FileChecksum struct {
	Creator string     `xml:"creator,attr"`
	Name    string     `xml:"name,attr"`
	File    JingleFile `xml:"file"`
}

// SendFileReceived tells the sender a file arrived whole (XEP-0234 §8.1).
func (c *Client) SendFileReceived(ctx context.Context, to, sid string, file FileRef) error {
	return c.sendJingleIQ(ctx, to, JingleIQ{Action: JingleActionSessionInfo, SID: sid, Received: &file})
}

// hashAlgos are the XEP-0300 algorithms kage computes, strongest first.
var hashAlgos = []struct {
	name string
	new  func() hash.Hash
}{
	{"blake2b-512", func() hash.Hash { h, _ := blake2b.New512(nil); return h }},
	{"sha3-512", func() hash.Hash { return sha3.New512() }},
	{"sha-512", sha512.New},
	{"sha3-256", func() hash.Hash { return sha3.New256() }},
	{"blake2b-256", func() hash.Hash { h, _ := blake2b.New256(nil); return h }},
	{"sha-256", sha256.New},
	// Weak (XEP-0414), but what older clients send.
	{"sha-1", sha1.New},
}

// HashFeatures are the XEP-0300 features of the algorithms kage computes.
func HashFeatures() []string {
	features := []string{hashesNS}
	for _, a := range hashAlgos {
		features = append(features, "urn:xmpp:hash-function-text-names:"+a.name)
	}
	return features
}

// NewFileHash is what a file is hashed with when offered: SHA-256, which
// every client has.
func NewFileHash() hash.Hash { return sha256.New() }

// FileHash is the <hash/> of a digest NewFileHash made.
func FileHash(h hash.Hash) Hash {
	return Hash{Algo: "sha-256", Value: base64.StdEncoding.EncodeToString(h.Sum(nil))}
}

// HashCheck hashes a file as it comes with the strongest algorithm
// offered that kage computes, to check against the hash given for it.
type HashCheck struct {
	hash.Hash
	algo string
}

// NewHashCheck is a HashCheck with the strongest algorithm of hashes (or
// <hash-used/>s) kage computes; nil when there's none.
func NewHashCheck(hashes []Hash) *HashCheck {
	for _, a := range hashAlgos {
		for _, h := range hashes {
			if h.Algo == a.name {
				return &HashCheck{Hash: a.new(), algo: a.name}
			}
		}
	}
	return nil
}

// Comparable reports whether hashes have a digest of c's algorithm.
func (c *HashCheck) Comparable(hashes []Hash) bool {
	_, ok := c.digest(hashes)
	return ok
}

// Matches reports whether what was written has the digest hashes give for
// c's algorithm; known is false when they give none.
func (c *HashCheck) Matches(hashes []Hash) (ok, known bool) {
	want, known := c.digest(hashes)
	if !known {
		return false, false
	}
	got := base64.StdEncoding.EncodeToString(c.Sum(nil))
	return want == got, true
}

func (c *HashCheck) digest(hashes []Hash) (string, bool) {
	for _, h := range hashes {
		if h.Algo == c.algo && h.Value != "" {
			return h.Value, true
		}
	}
	return "", false
}

// Jingle Encrypted Transports (XEP-0391) with OMEMO (XEP-0396): a file's
// bytestream encrypted with a key sent in a legacy OMEMO key transport.
const (
	jetNS      = "urn:xmpp:jingle:jet:0"
	jetOmemoNS = "urn:xmpp:jingle:jet-omemo:0"

	// JETCipher is the only cipher JET-OMEMO has: legacy OMEMO's
	// AES-128-GCM (XEP-0391 §5, XEP-0396 §3).
	JETCipher = "urn:xmpp:ciphers:aes-128-gcm-nopadding:0"
)

// JETFeatures are what a device that takes files encrypted with
// JET-OMEMO advertises (XEP-0396 §5).
var JETFeatures = []string{jetNS, jetOmemoNS}

// JETSecurity is a content's <security/> (XEP-0391): the transport key,
// encrypted to the peer.
type JETSecurity struct {
	Name    string                `xml:"name,attr"`
	Cipher  string                `xml:"cipher,attr"`
	Type    string                `xml:"type,attr"`
	OmemoV1 *OmemoEncryptedElemV1 `xml:"eu.siacs.conversations.axolotl encrypted"`
}

// NewOmemoSecurity is the <security/> of content name, its key in enc, a
// legacy OMEMO key transport.
func NewOmemoSecurity(name string, enc *OmemoEncryptedElemV1) *JETSecurity {
	return &JETSecurity{Name: name, Cipher: JETCipher, Type: omemoV1NS, OmemoV1: enc}
}

// OmemoKey is s's key transport, if it's one kage decrypts: legacy OMEMO,
// AES-128-GCM. The cipher is taken as XEP-0391's table and both
// specs' examples write it.
func (s *JETSecurity) OmemoKey() (*OmemoEncryptedElemV1, bool) {
	if s == nil || s.Type != omemoV1NS || s.OmemoV1 == nil {
		return nil, false
	}
	switch strings.TrimPrefix(s.Cipher, "urn:xmpp:ciphers:") {
	case "aes-128-gcm-nopadding:0", "aes-128-gcm-nopadding":
		return s.OmemoV1, true
	}
	return nil, false
}
