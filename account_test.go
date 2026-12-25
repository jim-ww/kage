package main

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestForEachConcurrently: every item is handled, no more than n at once,
// and several at once when there are.
func TestForEachConcurrently(t *testing.T) {
	var (
		mu         sync.Mutex
		seen       []int
		running    atomic.Int32
		maxRunning atomic.Int32
	)
	err := forEachConcurrently(context.Background(), slices.Values([]int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}), 3, func(_ context.Context, i int) error {
		now := running.Add(1)
		defer running.Add(-1)
		for {
			m := maxRunning.Load()
			if now <= m || maxRunning.CompareAndSwap(m, now) {
				break
			}
		}
		time.Sleep(10 * time.Millisecond)
		mu.Lock()
		seen = append(seen, i)
		mu.Unlock()
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(seen)
	if !slices.Equal(seen, []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}) {
		t.Fatalf("handled %v", seen)
	}
	if m := maxRunning.Load(); m < 2 || m > 3 {
		t.Fatalf("%d ran at once, want 2-3", m)
	}
}

// TestForEachConcurrentlyStopsOnError: the first error is returned, the
// others running see their ctx cancelled, and no more items are started.
func TestForEachConcurrentlyStopsOnError(t *testing.T) {
	boom := errors.New("boom")
	var started atomic.Int32
	items := func(yield func(int) bool) {
		for i := range 1000 {
			if !yield(i) {
				return
			}
		}
	}
	err := forEachConcurrently(context.Background(), items, 4, func(ctx context.Context, i int) error {
		started.Add(1)
		if i == 0 {
			return boom
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(5 * time.Second):
			t.Error("ctx not cancelled after the first error")
			return nil
		}
	})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want boom", err)
	}
	if n := started.Load(); n > 8 {
		t.Fatalf("%d items started after the error", n)
	}
}
