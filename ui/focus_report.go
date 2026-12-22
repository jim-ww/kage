package ui

import (
	"log/slog"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
)

// orderedSender sends updates to the daemon off the UI goroutine, in order.
// Each goes out from its own tea.Cmd goroutine and the daemon runs every
// call on its own goroutine, so two close together could land in either
// order and leave the daemon with the stale one. Updates are numbered and
// sent one at a time; one overtaken by a later update is dropped.
type orderedSender struct {
	mu   sync.Mutex
	next uint64 // last number handed out
	sent uint64 // last number sent
}

// send returns a Cmd running fn, unless a later one has already run by the
// time it does.
func (r *orderedSender) send(fn func()) tea.Cmd {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	r.next++
	seq := r.next
	r.mu.Unlock()
	return func() tea.Msg {
		r.mu.Lock()
		defer r.mu.Unlock()
		if seq < r.sent {
			return nil
		}
		r.sent = seq
		fn()
		return nil
	}
}

// focusReporter keeps SetFocusState reports in order.
type focusReporter struct{ orderedSender }

// report returns a Cmd sending this focus state, unless a later one has
// already been sent by the time it runs.
func (r *focusReporter) report(d Daemon, accountJID, chatAddress string, focused bool) tea.Cmd {
	if r == nil || d == nil {
		return nil
	}
	return r.send(func() {
		start := time.Now()
		if err := d.SetFocusState(accountJID, chatAddress, focused); err != nil {
			slog.Warn("ui: SetFocusState RPC failed", "err", err, "elapsed", time.Since(start))
		}
	})
}
