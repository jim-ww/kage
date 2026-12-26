package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/jim-ww/kage/config"
	"github.com/jim-ww/kage/storage"
)

// TestUnknownEncryptionModeEncrypts: a stored mode kage no longer has never
// means plain text.
func TestUnknownEncryptionModeEncrypts(t *testing.T) {
	ctx := context.Background()
	s := newNotReadySession(t)
	for stored, want := range map[string]string{"omemo-auto": "omemo-v1", "omemo-v2": "omemo-v2", "none": "none", "gpg": "gpg"} {
		if err := s.db.SetChatEncryptionMode(ctx, storage.SetChatEncryptionModeParams{AccountJid: s.account.JID, RosterJid: "bob@example.com", Mode: stored}); err != nil {
			t.Fatal(err)
		}
		if got := resolveEncryptionMode(ctx, s, "bob@example.com"); got != want {
			t.Errorf("%q is %q, want %q", stored, got, want)
		}
	}
}

// TestFileNotUploadedBeforeOmemoIsReady: a file for an OMEMO chat isn't
// uploaded in the clear while OMEMO isn't set up.
func TestFileNotUploadedBeforeOmemoIsReady(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(path, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	// No client: getting as far as uploading would panic.
	if url, err := (&adapter{}).uploadFile(context.Background(), newNotReadySession(t), nil, "bob@example.com", path, nil); err == nil {
		t.Errorf("uploaded to %q", url)
	}
}

// TestDefaultEncryptionModeChecked: a typo in default_mode is refused.
func TestDefaultEncryptionModeChecked(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	for mode, ok := range map[string]bool{"omemo": false, "omemo-v2": true, "none": true} {
		if err := os.WriteFile(path, []byte("[encryption]\ndefault_mode = \""+mode+"\"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := config.Load(path); (err == nil) != ok {
			t.Errorf("default_mode %q: %v", mode, err)
		}
	}
}
