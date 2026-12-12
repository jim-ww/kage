package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jim-ww/kage/ui"
)

func TestAutofocusValues(t *testing.T) {
	for _, v := range []string{"own", "others", "all"} {
		path := filepath.Join(t.TempDir(), "config.toml")
		if err := os.WriteFile(path, []byte("[chats]\nautofocus = \""+v+"\"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		cfg, _, err := loadConfigFile(path)
		if err != nil || cfg.Autofocus != ui.Autofocus(v) {
			t.Fatalf("autofocus = %q: got %q, err %v", v, cfg.Autofocus, err)
		}
	}

	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("[chats]\nautofocus = \"self\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := loadConfigFile(path); err == nil || !strings.Contains(err.Error(), `"own", "others" or "all"`) {
		t.Fatalf("autofocus = \"self\": err = %v, want one naming the valid values", err)
	}
}

func TestTransferProgressHiddenValues(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("[ui]\ntransfer_progress_hidden = [\"speed\", \"time_left\"]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, _, err := loadConfigFile(path)
	if err != nil || len(cfg.TransferProgressHidden) != 2 || cfg.TransferProgressHidden[1] != ui.TransferTimeLeft {
		t.Fatalf("got %v, err %v", cfg.TransferProgressHidden, err)
	}
	if err := os.WriteFile(path, []byte("[ui]\ntransfer_progress_hidden = [\"eta\"]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := loadConfigFile(path); err == nil || !strings.Contains(err.Error(), `"time_left"`) {
		t.Fatalf("eta: err = %v, want one naming the valid values", err)
	}
}
