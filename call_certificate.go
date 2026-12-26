package main

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"io"
	"log/slog"
	"math/big"
	"time"

	"github.com/pion/webrtc/v4"

	omemolib "github.com/jim-ww/omemo-go"
)

// callCertificate is the DTLS certificate this account's calls are made
// with, the same for all of them, so a contact can tell it changed. nil, for
// one of the call's own, if there's no OMEMO identity to derive it from.
func (s *accountSession) callCertificate(ctx context.Context) *webrtc.Certificate {
	if s.db == nil {
		return nil
	}
	identity, err := s.omemoStore(omemolib.ProtocolV1).IdentityKeyPair(ctx)
	if err != nil {
		slog.Warn("calling with a certificate for this call only", "jid", s.account.JID, "err", err)
		return nil
	}
	cert, err := deriveCallCertificate(identity)
	if err != nil {
		slog.Warn("calling with a certificate for this call only", "jid", s.account.JID, "err", err)
		return nil
	}
	return cert
}

// deriveCallCertificate is the call certificate that goes with an OMEMO
// identity key: always the same one, to the byte, as its hash is what peers
// know it by. Derived rather than stored, it needs no secret kept beside the
// identity's.
func deriveCallCertificate(identity []byte) (*webrtc.Certificate, error) {
	curve := elliptic.P256()
	// 16 bytes more than the key's, so reducing them leaves no bias.
	seed, err := hkdf.Key(sha256.New, identity, nil, "kage call certificate", 48)
	if err != nil {
		return nil, err
	}
	d := new(big.Int).Mod(new(big.Int).SetBytes(seed), new(big.Int).Sub(curve.Params().N, big.NewInt(1)))
	key, err := ecdsa.ParseRawPrivateKey(curve, d.Add(d, big.NewInt(1)).FillBytes(make([]byte, 32)))
	if err != nil {
		return nil, err
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "WebRTC"},
		NotBefore:    time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC),
		NotAfter:     time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC),
	}
	der, err := x509.CreateCertificate(nil, template, template, key.Public(), deterministicSigner{key})
	if err != nil {
		return nil, err
	}
	parsed, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}
	cert := webrtc.CertificateFromX509(key, parsed)
	return &cert, nil
}

// deterministicSigner signs with its key the same way every time (RFC 6979).
type deterministicSigner struct{ *ecdsa.PrivateKey }

func (s deterministicSigner) Sign(_ io.Reader, digest []byte, opts crypto.SignerOpts) ([]byte, error) {
	return s.PrivateKey.Sign(nil, digest, opts)
}
