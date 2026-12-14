package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWritingALinkedConfigKeepsTheLink(t *testing.T) {
	dotfiles := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(dotfiles, []byte("[storage]\npassword = \"old\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "config.toml")
	if err := os.Symlink(dotfiles, link); err != nil {
		t.Fatal(err)
	}

	if err := SetStorageSettings(link, StorageConfig{Password: "new"}); err != nil {
		t.Fatalf("SetStorageSettings: %v", err)
	}

	fi, err := os.Lstat(link)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode()&os.ModeSymlink == 0 {
		t.Fatal("the link was replaced by a file")
	}
	s, err := StorageSettings(dotfiles)
	if err != nil {
		t.Fatal(err)
	}
	if s.Password != "new" {
		t.Fatalf("linked file's storage password = %q, want the new one", s.Password)
	}
}
