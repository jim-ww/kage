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

// TestConfigHome: config.toml is looked for in $XDG_CONFIG_HOME, where
// what's kept beside it is; one in ~/.config from before that was so is read
// on, and changed, until there's one there.
func TestConfigHome(t *testing.T) {
	for name, tc := range map[string]struct {
		unset, old, new bool
		want            string // which config is read, "" for none
		path            string // the one changes go to
	}{
		"there":                {new: true, want: "new", path: "new"},
		"both":                 {old: true, new: true, want: "new", path: "new"},
		"only the old one":     {old: true, want: "old", path: "old"},
		"none":                 {path: "new"},
		"no $XDG_CONFIG_HOME":  {unset: true, old: true, want: "old", path: "old"},
		"none, no such either": {unset: true, path: "old"},
	} {
		t.Run(name, func(t *testing.T) {
			home, xdg := t.TempDir(), t.TempDir()
			paths := map[string]string{
				"old": filepath.Join(home, ".config", "kage", "config.toml"),
				"new": filepath.Join(xdg, "kage", "config.toml"),
			}
			t.Setenv("HOME", home)
			t.Setenv("KAGE_CONFIG", "")
			t.Setenv("XDG_CONFIG_HOME", xdg)
			if tc.unset {
				t.Setenv("XDG_CONFIG_HOME", "")
			}
			for which, there := range map[string]bool{"old": tc.old, "new": tc.new} {
				if there {
					writeFile(t, paths[which], "[ui]\ntime_layout = '"+which+"'\n")
				}
			}
			cfg, err := Load("")
			if err != nil {
				t.Fatal(err)
			}
			if cfg.TimeLayout != tc.want || cfg.Path != paths[tc.path] {
				t.Errorf("read %q's config, changes go to %s; want %q's, %s", cfg.TimeLayout, cfg.Path, tc.want, paths[tc.path])
			}
			// The daemon is given the path the TUI found.
			if _, err := Load(cfg.Path); err != nil {
				t.Errorf("by its path: %v", err)
			}
		})
	}
}

// TestBadConfigHome: a $XDG_CONFIG_HOME of no use is said to be so, rather
// than that there's no config.
func TestBadConfigHome(t *testing.T) {
	t.Setenv("KAGE_CONFIG", "")
	t.Setenv("XDG_CONFIG_HOME", "relative")
	if _, err := Load(""); err == nil || !strings.Contains(err.Error(), "XDG_CONFIG_HOME") {
		t.Errorf("%v, want it to name $XDG_CONFIG_HOME", err)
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
