package main

import (
	"context"
	"sync"
	"time"

	"github.com/jim-ww/kage/xmpp"
)

// onlineWish is whether an account is meant to be online. While it is, one
// goroutine at a time connects it and gets it back after a drop; its context
// ends the moment the user takes the account offline or removes it.
type onlineWish struct {
	mu     sync.Mutex
	ctx    context.Context // nil or ended while it's meant to be offline
	cancel context.CancelFunc
	now    chan struct{} // has a wait before the next try cut short
}

// wantOnline has s meant to be online, returning the context that lasts
// while it is. ok is false if it already was: whoever wanted it first
// connects it, right away if it's waiting to try again.
func (s *accountSession) wantOnline(ctx context.Context) (want context.Context, ok bool) {
	w := &s.wish
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.ctx != nil && w.ctx.Err() == nil {
		select {
		case w.now <- struct{}{}:
		default:
		}
		return w.ctx, false
	}
	w.ctx, w.cancel = context.WithCancel(ctx)
	w.now = make(chan struct{}, 1)
	return w.ctx, true
}

// wantOffline has s meant to be offline, returning its client if it has one
// not closed yet, for the caller to close.
func (s *accountSession) wantOffline() *xmpp.Client {
	w := &s.wish
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.cancel != nil {
		w.cancel()
	}
	if client := s.client.Load(); client != nil && !client.Closed() {
		return client
	}
	return nil
}

// unwanted reports whether s was taken offline.
func (s *accountSession) unwanted() bool {
	s.wish.mu.Lock()
	defer s.wish.mu.Unlock()
	return s.wish.ctx != nil && s.wish.ctx.Err() != nil
}

// useClient makes client s's, unless want has ended or s's proxy changed
// meanwhile.
func (s *accountSession) useClient(want context.Context, client *xmpp.Client) bool {
	s.wish.mu.Lock()
	defer s.wish.mu.Unlock()
	if want.Err() != nil || client.Proxy() != s.proxy() {
		return false
	}
	s.client.Store(client)
	return true
}

// waitToRetry waits d, or until asked to be online again, before the next
// try to connect; false if want ended.
func (s *accountSession) waitToRetry(want context.Context, d time.Duration) bool {
	s.wish.mu.Lock()
	now := s.wish.now
	s.wish.mu.Unlock()
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-now:
	case <-want.Done():
	}
	return want.Err() == nil
}

// flushQueued sends what's queued, once s's rooms have let us in or refused.
func (s *accountSession) flushQueued(ctx context.Context) {
	if a := s.adapter.Load(); a != nil {
		a.flushOutbox(ctx, s)
	}
}
