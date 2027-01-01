package main

import (
	"bytes"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/sha512"
	"encoding/hex"
	"strings"
	"testing"

	"github.com/jim-ww/kage/ui"
)

// TestOmemoFingerprint: a v2 key, Ed25519, is shown as the Curve25519 key of
// the same private key, as XEP-0384 §8 has it, and kept as it was.
func TestOmemoFingerprint(t *testing.T) {
	for i := range byte(8) {
		seed := bytes.Repeat([]byte{i}, ed25519.SeedSize)
		edKey := ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey)
		scalar := sha512.Sum512(seed)
		priv, err := ecdh.X25519().NewPrivateKey(scalar[:32])
		if err != nil {
			t.Fatal(err)
		}
		want := priv.PublicKey().Bytes()

		v2 := ui.OmemoDevice{Protocol: "v2"}
		setDeviceKey(&v2, edKey)
		if got := strings.ReplaceAll(v2.Fingerprint, " ", ""); got != hex.EncodeToString(want) {
			t.Errorf("v2 key %x shown as %s, want %x", edKey, got, want)
		}
		if v2.Key != hex.EncodeToString(edKey) {
			t.Errorf("v2 key kept as %s, want %x", v2.Key, edKey)
		}
		v1 := ui.OmemoDevice{Protocol: "v1"}
		setDeviceKey(&v1, want)
		if v1.Fingerprint != v2.Fingerprint || len(strings.Fields(v1.Fingerprint)) != 8 {
			t.Errorf("v1 key %x shown as %q", want, v1.Fingerprint)
		}
	}
	if got := omemoFingerprint("v2", []byte{1, 2, 3}); got != "" {
		t.Errorf("no v2 key shown as %q", got)
	}
}
