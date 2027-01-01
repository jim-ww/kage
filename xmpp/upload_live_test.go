//go:build integration

package xmpp

import (
	"context"
	"errors"
	"testing"
	"time"
)

// TestUploadDiscoveryAgainstProsody: the devtest server's items (a MUC
// service, no upload) are all asked, the answer that it has no upload
// service is kept, and a reconnected client inherits it rather than
// walking again.
func TestUploadDiscoveryAgainstProsody(t *testing.T) {
	acc := newAccount(t)
	ctx := context.Background()
	c, err := Dial(ctx, acc.jid, acc.pw, devtestTLSConfig(t))
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	c.PrefetchUploadService(ctx)
	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("discovery took %s", took)
	}
	c.mu.Lock()
	set, cached := c.uploadSvcSet, c.uploadSvcErr
	c.mu.Unlock()
	if !set || !errors.Is(cached, ErrUploadUnavailable) {
		t.Fatalf("cached %v (set %v), want ErrUploadUnavailable", cached, set)
	}

	c.Kill()
	for range c.Events() {
	}
	next, err := Reconnect(ctx, c, acc.pw, devtestTLSConfig(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	next.mu.Lock()
	set, cached = next.uploadSvcSet, next.uploadSvcErr
	next.mu.Unlock()
	if !set || !errors.Is(cached, ErrUploadUnavailable) {
		t.Errorf("reconnected: cached %v (set %v), want it inherited", cached, set)
	}
}
