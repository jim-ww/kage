package main

import (
	"sync/atomic"
	"testing"
)

// TestCoalesceArchiveSync: callers arriving while a sync runs get one more
// run after it, not one each and not none; after a run that didn't go
// through, none.
func TestCoalesceArchiveSync(t *testing.T) {
	for _, tc := range []struct {
		name     string
		done     bool
		wantRuns int32
	}{
		{"went through", true, 2},
		{"cut short", false, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &accountSession{}
			var runs atomic.Int32
			started := make(chan struct{})
			release := make(chan struct{})
			finished := make(chan struct{})
			go func() {
				defer close(finished)
				s.coalesceArchiveSync(func() bool {
					if runs.Add(1) == 1 {
						close(started)
						<-release
					}
					return tc.done
				})
			}()
			<-started
			for range 3 {
				s.coalesceArchiveSync(func() bool {
					t.Error("ran alongside the sync under way")
					return true
				})
			}
			close(release)
			<-finished
			if got := runs.Load(); got != tc.wantRuns {
				t.Errorf("%d runs, want %d", got, tc.wantRuns)
			}
		})
	}
}
