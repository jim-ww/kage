package main

import (
	"bytes"
	"testing"
)

// TestCallCertificateIsStable: an identity's call certificate has to be the
// same one forever, or its contacts are warned that it changed. The
// fingerprint here is what it was when this was written.
func TestCallCertificateIsStable(t *testing.T) {
	const want = "f4:fd:3c:17:66:46:90:d4:14:65:89:7d:3d:63:39:c5:76:2a:ab:dd:c4:5d:fd:bc:bf:00:88:0b:b9:9d:08:32"
	identity := bytes.Repeat([]byte{7}, 32)
	cert, err := deriveCallCertificate(identity)
	if err != nil {
		t.Fatal(err)
	}
	fps, err := cert.GetFingerprints()
	if err != nil {
		t.Fatal(err)
	}
	if fps[0].Value != want {
		t.Errorf("fingerprint = %s, want %s", fps[0].Value, want)
	}
	other, err := deriveCallCertificate(bytes.Repeat([]byte{8}, 32))
	if err != nil {
		t.Fatal(err)
	}
	if other.Equals(*cert) {
		t.Error("another identity has the same certificate")
	}
}
