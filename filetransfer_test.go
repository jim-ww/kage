package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestFileName: an offered file is saved under its last path element
// only, never hidden or nameless (XEP-0234 §12).
func TestFileName(t *testing.T) {
	for offered, want := range map[string]string{
		"photo.jpg":          "photo.jpg",
		"../../.ssh/id_rsa":  "id_rsa",
		`..\..\boot.ini`:     "boot.ini",
		".bashrc":            "bashrc",
		"..":                 "file",
		"":                   "file",
		"a\x00b\nc.txt":      "abc.txt",
		"dir/":               "file",
		"report (final).pdf": "report (final).pdf",
	} {
		if got := fileName(offered); got != want {
			t.Errorf("fileName(%q) = %q, want %q", offered, got, want)
		}
	}
}

func tempSinkFile(t *testing.T) *os.File {
	t.Helper()
	f, err := os.Create(filepath.Join(t.TempDir(), "f.part"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	return f
}

// TestReceiveSinkUnsizedCap: a file offered without its size is still
// refused past a limit.
func TestReceiveSinkUnsizedCap(t *testing.T) {
	prev := unsizedReceiveMax
	unsizedReceiveMax = 8
	t.Cleanup(func() { unsizedReceiveMax = prev })
	s := newReceiveSink(tempSinkFile(t), 0, nil)
	if _, err := s.Write([]byte("12345678")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Write([]byte("9")); err == nil {
		t.Fatal("byte past the limit written")
	}
}

// TestReceiveSinkIdle: idle time counts from the last byte written.
func TestReceiveSinkIdle(t *testing.T) {
	s := newReceiveSink(tempSinkFile(t), 0, nil)
	later := time.Now().Add(time.Hour)
	if s.idleFor(later) < time.Hour-time.Minute {
		t.Fatal("new sink not idle since it was made")
	}
	if _, err := s.Write([]byte("x")); err != nil {
		t.Fatal(err)
	}
	if s.idleFor(time.Now()) > time.Minute {
		t.Fatal("a write didn't reset idle time")
	}
}
