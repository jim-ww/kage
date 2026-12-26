package main

import (
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/jim-ww/kage/storage"
)

func TestComputeSASSymmetric(t *testing.T) {
	a := "AB:CD:EF:01:02:03"
	b := "11:22:33:44:55:66"
	if computeSAS(a, b) != computeSAS(b, a) {
		t.Fatal("SAS must be the same regardless of which side is local vs remote")
	}
}

func TestComputeSASDifferentForDifferentFingerprints(t *testing.T) {
	a := "AB:CD:EF:01:02:03"
	b := "11:22:33:44:55:66"
	c := "99:88:77:66:55:44"
	if computeSAS(a, b) == computeSAS(a, c) {
		t.Fatal("SAS should differ when either fingerprint changes (that's the whole point)")
	}
}

func TestComputeSASFormat(t *testing.T) {
	format := regexp.MustCompile("^([" + sasAlphabet + "]{4} ){3}[" + sasAlphabet + "]{4}$")
	for i := range 20 {
		if sas := computeSAS(fmt.Sprintf("AA:%04d", i), "BB"); !format.MatchString(sas) {
			t.Errorf("code %q isn't 4 groups of 4", sas)
		}
	}
}

func TestNormalizeFingerprint(t *testing.T) {
	if got, want := normalizeFingerprint("ab:cd:ef"), "ABCDEF"; got != want {
		t.Fatalf("normalizeFingerprint() = %q, want %q", got, want)
	}
}

// TestCheckAndPinCallFingerprint checks a change is reported only for a peer
// whose fingerprint had stayed the same, and once.
func TestCheckAndPinCallFingerprint(t *testing.T) {
	_, db, err := storage.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	for i, call := range []struct {
		fp   string
		want bool
	}{
		{"AA:01", false}, {"AA:02", false}, {"AA:03", false}, // a new one per call
		{"BB:BB", false}, {"bb:bb", false}, {"CC:CC", true}, {"CC:CC", false}, {"CC:CC", false}, {"DD:DD", true},
	} {
		if got := checkAndPinCallFingerprint(context.Background(), db, "me@example.com", "alice@example.com", call.fp); got != call.want {
			t.Errorf("call %d, with %s: changed = %v, want %v", i, call.fp, got, call.want)
		}
	}
}
