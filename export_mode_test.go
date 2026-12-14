package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestExportIsReadableByTheUserAlone(t *testing.T) {
	for _, tc := range []struct {
		name  string
		older bool
	}{
		{name: "new file"},
		{name: "replacing an older export", older: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			cfgPath := filepath.Join(t.TempDir(), "config.toml")
			if err := os.WriteFile(cfgPath, []byte("keyring_disabled = true\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			old := syscall.Umask(0o022)
			t.Cleanup(func() { syscall.Umask(old) })

			out := filepath.Join(t.TempDir(), "history.json")
			if tc.older {
				if err := os.WriteFile(out, []byte("an older, longer export"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if err := runExport(cfgPath, nil, nil, out); err != nil {
				t.Fatalf("runExport: %v", err)
			}

			fi, err := os.Stat(out)
			if err != nil {
				t.Fatal(err)
			}
			if mode := fi.Mode().Perm(); mode != 0o600 {
				t.Errorf("export mode = %o, want 600", mode)
			}
			data, err := os.ReadFile(out)
			if err != nil {
				t.Fatal(err)
			}
			if !json.Valid(data) {
				t.Errorf("export isn't JSON: %q", data)
			}
		})
	}
}
