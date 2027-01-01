package ui

import (
	"strings"
	"testing"

	"github.com/jim-ww/kage/ui/sty"
)

func TestFingerprintLines(t *testing.T) {
	const key = "05a1b2c3 d4e5f607 18293a4b 5c6d7e8f 90a1b2c3 d4e5f607 18293a4b 5c6d7e8f"
	s := &fingerprintStyle{}
	if got := strings.Join(s.lines(60, key), "\n"); got != "  05a1b2c3 d4e5f607 18293a4b 5c6d7e8f\n  90a1b2c3 d4e5f607 18293a4b 5c6d7e8f" {
		t.Errorf("letters:\n%s", got)
	}
	s.words = true
	for _, tc := range []struct{ width, lines int }{{wordsWidth, 4}, {30, 8}} {
		got := s.lines(tc.width, key)
		if len(got) != tc.lines || !strings.HasPrefix(got[0], "  actress man flash") {
			t.Errorf("%d wide:\n%s", tc.width, strings.Join(got, "\n"))
		}
		for _, l := range got {
			if sty.Width(l) > tc.width {
				t.Errorf("%q is over %d wide", l, tc.width)
			}
		}
		if n := len(strings.Fields(strings.Join(got, " "))); n != 24 {
			t.Errorf("%d words", n)
		}
	}
	if got := s.lines(60, ""); len(got) != 1 || !strings.Contains(got[0], "unavailable") {
		t.Errorf("no fingerprint: %q", got)
	}
}

// TestFingerprintWords: w puts fingerprints in words on every screen of keys
// and in the question verifying asks, and back; the device's menu does too.
func TestFingerprintWords(t *testing.T) {
	m := newTestModelWithMessages(nil, goldenDaemon{})
	m.width, m.height, m.termHeight = 120, 40, 40
	m.updateSizes()
	const letters = "00ffeedd"
	show := func(open func(m *Model) Cmd) string {
		t.Helper()
		cmd := open(&m)
		if msg, ok := findMsg[PeerDevicesMsg](cmd); ok {
			m = updated(t, m, msg)
		}
		return plainText(m.View())
	}
	open := func(m *Model) Cmd { return m.openDeviceTrust(0, "bob@example.test", "Bob") }
	if v := show(open); !strings.Contains(v, letters) {
		t.Fatalf("no letters to begin with:\n%s", v)
	}
	m = updated(t, m, keyText("w"))
	inWords := (&fingerprintStyle{words: true}).lines(1, "05ffeedd")[0]
	if v := plainText(m.View()); !strings.Contains(v, strings.TrimSpace(inWords)) || strings.Contains(v, letters) {
		t.Errorf("not in words:\n%s", v)
	}
	m = updated(t, m, keyText("v"))
	if v := plainText(m.View()); !strings.Contains(v, "Only if the device") || !strings.Contains(v, strings.TrimSpace(inWords)) {
		t.Errorf("asked about in letters:\n%s", v)
	}
	m = updated(t, m, evKey("esc"))
	m = updated(t, m, evKey("enter"))
	if v := plainText(m.View()); !strings.Contains(v, "Show fingerprints in letters") {
		t.Errorf("not in the menu:\n%s", v)
	}
	m = updated(t, m, keyText("w"))
	if v := plainText(m.View()); !strings.Contains(v, letters) {
		t.Errorf("not back in letters:\n%s", v)
	}
}
