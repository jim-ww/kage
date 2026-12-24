//go:build integration

package xmpp

import (
	"context"
	"errors"
	"strings"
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

// TestStreamLimitsAgainstProsody: the limits Prosody advertises (XEP-0478)
// are read, and a message over them isn't sent.
func TestStreamLimitsAgainstProsody(t *testing.T) {
	alice, bob := newAccount(t), newAccount(t)
	c, err := Dial(context.Background(), alice.jid, alice.pw, devtestTLSConfig(t))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	max := c.MaxStanzaBytes()
	if max == 0 {
		t.Skip("the server advertises no stanza size limit")
	}
	t.Logf("max-bytes %d, idle %s", max, c.IdleTimeout())
	_, err = c.Send(context.Background(), bob.jid, strings.Repeat("x", max), SendOptions{})
	var tooLarge StanzaTooLargeError
	if !errors.As(err, &tooLarge) {
		t.Fatalf("sending %d bytes: %v, want StanzaTooLargeError", max, err)
	}
	if err := c.CheckAlive(context.Background(), 5*time.Second); err != nil {
		t.Errorf("the stream didn't survive: %v", err)
	}
}
