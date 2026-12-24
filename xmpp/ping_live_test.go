//go:build integration

package xmpp

import (
	"context"
	"testing"
	"time"
)

// TestCheckAliveAgainstProsody: a live server's connection is found alive,
// and its traffic counted.
func TestCheckAliveAgainstProsody(t *testing.T) {
	acc := newAccount(t)
	c, err := Dial(context.Background(), acc.jid, acc.pw, devtestTLSConfig(t))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := c.CheckAlive(context.Background(), 5*time.Second); err != nil {
		t.Fatalf("CheckAlive: %v", err)
	}
	if c.traffic.read.Load() == 0 || c.traffic.written.Load() == 0 {
		t.Errorf("traffic read %d, written %d", c.traffic.read.Load(), c.traffic.written.Load())
	}
}
