package aesgcm

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"io"
	"testing"
	"testing/iotest"
)

// TestStreamMatchesAEAD: a sealed stream is byte for byte cipher.AEAD's
// Seal of the whole, and opens back, whatever the lengths and chunking.
func TestStreamMatchesAEAD(t *testing.T) {
	for _, keySize := range []int{16, 32} {
		key, iv := make([]byte, keySize), make([]byte, StreamIVSize)
		rand.Read(key)
		rand.Read(iv)
		block, _ := aes.NewCipher(key)
		gcm, _ := cipher.NewGCM(block)
		for _, n := range []int{0, 1, 15, 16, 17, 31, 32, 33, 1000, 65537} {
			plain := make([]byte, n)
			rand.Read(plain)
			want := gcm.Seal(nil, iv, plain, nil)

			r, err := NewSealReader(key, iv, iotest.OneByteReader(bytes.NewReader(plain)))
			if err != nil {
				t.Fatal(err)
			}
			got, err := io.ReadAll(r)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("key %d, %d bytes: sealed differs from AEAD", keySize, n)
			}

			var out bytes.Buffer
			w, _ := NewOpenWriter(key, iv, &out)
			for rest := want; len(rest) > 0; {
				k := min(len(rest), 7)
				if _, err := w.Write(rest[:k]); err != nil {
					t.Fatal(err)
				}
				rest = rest[k:]
			}
			if err := w.Close(); err != nil || !bytes.Equal(out.Bytes(), plain) {
				t.Fatalf("key %d, %d bytes: opened %v, plaintext equal %v", keySize, n, err, bytes.Equal(out.Bytes(), plain))
			}
		}
	}
}

// TestStreamTampered: a changed byte, a cut-off tag or the wrong key
// fails at Close.
func TestStreamTampered(t *testing.T) {
	key, iv := make([]byte, 16), make([]byte, StreamIVSize)
	rand.Read(key)
	r, _ := NewSealReader(key, iv, bytes.NewReader([]byte("attack at dawn, bring snacks")))
	sealed, _ := io.ReadAll(r)
	open := func(key, data []byte) error {
		w, _ := NewOpenWriter(key, iv, io.Discard)
		w.Write(data)
		return w.Close()
	}
	flipped := bytes.Clone(sealed)
	flipped[3] ^= 1
	other := bytes.Clone(key)
	other[0] ^= 1
	for name, err := range map[string]error{
		"flipped":   open(key, flipped),
		"truncated": open(key, sealed[:len(sealed)-1]),
		"short":     open(key, sealed[:5]),
		"wrong key": open(other, sealed),
	} {
		if !errors.Is(err, ErrStreamAuth) {
			t.Errorf("%s: err = %v, want ErrStreamAuth", name, err)
		}
	}
}
