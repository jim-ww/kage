package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestWhichConfigIsRead: the config asked for is read, or it's said that
// it's not there; one in the directory kage is started in isn't read in
// place of the user's own unasked.
func TestWhichConfigIsRead(t *testing.T) {
	home, here := t.TempDir(), t.TempDir()
	own := filepath.Join(home, ".config", "kage", "config.toml")
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Chdir(here)
	for name, tc := range map[string]struct {
		flag, env string
		ownConfig bool
		want      string // time_layout of the config read, "" for none
		missing   string // the config said not to be there
	}{
		"own":                      {ownConfig: true, want: "own"},
		"no own one":               {},
		"by flag":                  {flag: "config.toml", ownConfig: true, want: "here"},
		"by variable":              {env: "config.toml", ownConfig: true, want: "here"},
		"flag over variable":       {flag: "config.toml", env: own, ownConfig: true, want: "here"},
		"empty":                    {flag: "empty.toml", ownConfig: true},
		"missing, by flag":         {flag: "typo.toml", ownConfig: true, missing: "typo.toml"},
		"missing, by variable":     {env: "typo.toml", ownConfig: true, missing: "typo.toml"},
		"missing, with no own one": {flag: "typo.toml", missing: "typo.toml"},
		// How the daemon is started before there's any config.
		"own by flag, not there yet": {flag: own},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("KAGE_CONFIG", tc.env)
			writeFile(t, "config.toml", "[ui]\ntime_layout = 'here'\n")
			writeFile(t, "empty.toml", "")
			if tc.ownConfig {
				writeFile(t, own, "[ui]\ntime_layout = 'own'\n")
				t.Cleanup(func() { os.Remove(own) })
			}
			cfg, err := Load(tc.flag)
			if tc.missing != "" {
				if err == nil || !strings.Contains(err.Error(), tc.missing) || !strings.Contains(err.Error(), "no such file") {
					t.Fatalf("read %q (%v), want it said that %s isn't there", cfg.Path, err, tc.missing)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if cfg.TimeLayout != tc.want {
				t.Errorf("read %q's config (%s), want %q's", cfg.TimeLayout, cfg.Path, tc.want)
			}
			if want := tc.flag + tc.env; tc.flag == "" || tc.env == "" {
				if want == "" {
					want = own
				}
				if cfg.Path != want {
					t.Errorf("changes go to %q, want %q", cfg.Path, want)
				}
			}
		})
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}
