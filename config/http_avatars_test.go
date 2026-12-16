package config

import (
	"strings"
	"testing"
)

func TestHTTPAvatarsValues(t *testing.T) {
	if got := defaultConfig().HTTPAvatars; got != HTTPAvatarsContacts {
		t.Fatalf("default http_avatars = %q, want contacts", got)
	}
	for _, v := range []HTTPAvatars{HTTPAvatarsOff, HTTPAvatarsContacts, HTTPAvatarsAll} {
		cfg, err := loadMedia(t, `http_avatars = "`+string(v)+`"`)
		if err != nil || cfg.HTTPAvatars != v {
			t.Fatalf("http_avatars = %q: got %q, err %v", v, cfg.HTTPAvatars, err)
		}
	}
	if _, err := loadMedia(t, `http_avatars = "everyone"`); err == nil || !strings.Contains(err.Error(), `"off", "contacts" or "all"`) {
		t.Fatalf("http_avatars = \"everyone\": err = %v, want one naming the valid values", err)
	}
}
