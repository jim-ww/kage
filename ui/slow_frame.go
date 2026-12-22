package ui

import (
	"context"
	"fmt"
	"log/slog"
	"time"
)

// slowFrame is longer than a frame at 60 fps: an Update or View past it
// shows as lag.
const slowFrame = 16 * time.Millisecond

// logSlowFrame logs, at debug level, an Update or View (what) that took
// slowFrame or more since start, with the message Update handled.
func logSlowFrame(what string, msg any, start time.Time) {
	elapsed := time.Since(start)
	if elapsed < slowFrame || !slog.Default().Enabled(context.Background(), slog.LevelDebug) {
		return
	}
	if msg != nil {
		slog.Debug("ui: slow "+what, "elapsed", elapsed, "msg", fmt.Sprintf("%T", msg))
		return
	}
	slog.Debug("ui: slow "+what, "elapsed", elapsed)
}
