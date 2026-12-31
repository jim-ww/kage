package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRelayValues(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	load := func(v string) (Config, error) {
		if err := os.WriteFile(path, []byte("[calls]\nrelay = '"+v+"'\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		return Load(path)
	}
	if got := defaultConfig().Relay; got != RelayOff {
		t.Errorf("default relay = %q, want off", got)
	}
	for _, v := range []Relay{RelayOff, RelayStrangers, RelayAll} {
		if cfg, err := load(string(v)); err != nil || cfg.Relay != v {
			t.Errorf("relay = %q: got %q, err %v", v, cfg.Relay, err)
		}
	}
	if _, err := load("contacts"); err == nil || !strings.Contains(err.Error(), "calls.relay") {
		t.Errorf("an unknown value: %v", err)
	}
}
