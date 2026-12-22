package ui

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

// TestLogSlowFrame: an Update past a frame's time is logged at debug level
// with its message type; a quick one, or any at a higher level, isn't.
func TestLogSlowFrame(t *testing.T) {
	prev := slog.Default()
	defer slog.SetDefault(prev)
	var buf bytes.Buffer
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))

	logSlowFrame("update", tea.KeyPressMsg{}, time.Now())
	if buf.Len() != 0 {
		t.Fatalf("quick update logged: %s", buf.String())
	}
	logSlowFrame("update", tea.KeyPressMsg{}, time.Now().Add(-time.Second))
	if out := buf.String(); !strings.Contains(out, "ui: slow update") || !strings.Contains(out, "tea.KeyPressMsg") {
		t.Fatalf("slow update logged as %q", out)
	}

	buf.Reset()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelWarn})))
	logSlowFrame("view", nil, time.Now().Add(-time.Second))
	if buf.Len() != 0 {
		t.Fatalf("logged below the handler's level: %s", buf.String())
	}
}
