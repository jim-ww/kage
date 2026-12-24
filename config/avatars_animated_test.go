package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestAvatarsAnimatedStillLoads: the old key, now the default, still
// loads, and the next write of config.toml leaves it out.
func TestAvatarsAnimatedStillLoads(t *testing.T) {
	cfg, err := loadMedia(t, `avatars_animated = true`)
	if err != nil || cfg.AvatarsAnimationDisabled {
		t.Fatalf("got disabled=%v, err %v", cfg.AvatarsAnimationDisabled, err)
	}
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("[media]\navatars_animated = true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := WriteAccount(path, Account{JID: "a@example.com"}); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	if strings.Contains(string(data), "avatars_animated") {
		t.Errorf("old key written back:\n%s", data)
	}
}
