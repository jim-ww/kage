package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestTablesRoundTrip checks settings in a table load into the promoted
// fields, and only the ones differing from default are written back.
func TestTablesRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("[ui]\nmouse_disabled = true\n[calls]\nvideo_quality = \"high\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, _, err := loadConfigFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.MouseDisabled || cfg.VideoQuality != "high" || cfg.NoticeDuration != DefaultNoticeDurationSeconds {
		t.Fatalf("loaded %+v", cfg)
	}
	if err := writeFileConfig(path, cfg); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	got := string(raw)
	for _, want := range []string{"[ui]", "mouse_disabled = true", "[calls]", "video_quality = 'high'"} {
		if !strings.Contains(got, want) {
			t.Errorf("written config lacks %q:\n%s", want, got)
		}
	}
	for _, unwanted := range []string{"notice_duration", "history_page_size", "[media]", "screen_recorder"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("written config has default %q:\n%s", unwanted, got)
		}
	}
}

// TestUnknownSettingRejected checks a setting outside its table, as an old
// config would have it, is refused rather than ignored.
func TestUnknownSettingRejected(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("mouse_disabled = true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := loadConfigFile(path); err == nil || !strings.Contains(err.Error(), "mouse_disabled") {
		t.Fatalf("err = %v, want one naming mouse_disabled", err)
	}
}
