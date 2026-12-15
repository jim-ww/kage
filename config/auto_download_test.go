package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func loadMedia(t *testing.T, media string) (Config, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("[media]\n"+media+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, _, err := loadConfigFile(path)
	return cfg, err
}

func TestAutoDownloadValues(t *testing.T) {
	if got := defaultConfig().AutoDownload; got != AutoDownloadContacts {
		t.Fatalf("default auto_download = %q, want contacts", got)
	}
	for _, v := range []AutoDownload{AutoDownloadOff, AutoDownloadContacts, AutoDownloadAll} {
		cfg, err := loadMedia(t, `auto_download = "`+string(v)+`"`)
		if err != nil || cfg.AutoDownload != v {
			t.Fatalf("auto_download = %q: got %q, err %v", v, cfg.AutoDownload, err)
		}
	}
	if _, err := loadMedia(t, `auto_download = "everyone"`); err == nil || !strings.Contains(err.Error(), `"off", "contacts" or "all"`) {
		t.Fatalf("auto_download = \"everyone\": err = %v, want one naming the valid values", err)
	}
}

// TestAutoDownloadDisabledStillLoads: the old key still loads, as "off",
// and the next write of config.toml has only the new one.
func TestAutoDownloadDisabledStillLoads(t *testing.T) {
	cfg, err := loadMedia(t, `auto_download_disabled = true`)
	if err != nil || cfg.AutoDownload != AutoDownloadOff {
		t.Fatalf("got %q, err %v, want off", cfg.AutoDownload, err)
	}
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("[media]\nauto_download_disabled = true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := WriteAccount(path, Account{JID: "a@example.com"}); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	if strings.Contains(string(data), "auto_download_disabled") || !strings.Contains(string(data), "auto_download = 'off'") {
		t.Fatalf("rewritten config:\n%s", data)
	}
}
