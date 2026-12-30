package main

import (
	"errors"
	"testing"
	"time"
)

// TestToldWhyKageClosed: the TUI quits once the daemon is gone, and says why
// only after it has given the terminal back, with what else went wrong.
func TestToldWhyKageClosed(t *testing.T) {
	unsaved := errors.New("draft not saved")
	for _, onExit := range []error{nil, unsaved} {
		gone, asked := make(chan struct{}), make(chan struct{})
		err := runAttached(gone, func() { close(asked) }, func() error {
			close(gone)
			select {
			case <-asked:
			case <-time.After(comeOnlineWait):
				t.Fatal("not told to quit")
			}
			return onExit
		})
		if !errors.Is(err, errDaemonGone) {
			t.Errorf("closed with %v, want it to say the service stopped", err)
		}
		if onExit != nil && !errors.Is(err, onExit) {
			t.Errorf("closed with %v, %v is lost", err, onExit)
		}
	}
}

// TestQuitWithDaemonThere: quitting is no error, and one on the way out is
// told alone.
func TestQuitWithDaemonThere(t *testing.T) {
	for _, onExit := range []error{nil, errors.New("draft not saved")} {
		err := runAttached(make(chan struct{}), func() { t.Error("told to quit") }, func() error { return onExit })
		if err != onExit {
			t.Errorf("closed with %v, want %v", err, onExit)
		}
	}
}
