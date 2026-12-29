package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jim-ww/kage/config"
	"github.com/jim-ww/kage/crypto/gpg"
	"github.com/jim-ww/kage/xmpp"
)

func TestGPGPendingPromptsOncePerInterval(t *testing.T) {
	var g gpgPending
	now := time.Now()
	if !g.add(gpgPendingMsg{storeID: 1}, now) {
		t.Fatal("first locked message didn't prompt")
	}
	if g.add(gpgPendingMsg{storeID: 2}, now.Add(time.Second)) {
		t.Fatal("prompted again right away")
	}
	if !g.add(gpgPendingMsg{storeID: 3}, now.Add(gpgLockedPromptInterval)) {
		t.Fatal("no prompt after the interval")
	}
	if got := len(g.take()); got != 3 {
		t.Fatalf("took %d messages, want 3", got)
	}
}

// TestRetryGPGDecrypt checks messages that are read now are stored and
// leave the list, those refused too, with why, and the rest stay for the
// next retry.
func TestRetryGPGDecrypt(t *testing.T) {
	s := &accountSession{account: config.Account{JID: "alice@example.test"}}
	for i, data := range []string{"ok", "locked", "forged"} {
		s.gpgPending.add(gpgPendingMsg{storeID: int64(i + 1), from: "bob@example.test", msg: openPGPMessage{data: []byte(data)}}, time.Now())
	}
	read := func(_ context.Context, m openPGPMessage) (xmpp.EnvelopeContent, string, error) {
		switch string(m.data) {
		case "locked":
			return xmpp.EnvelopeContent{}, "", errors.New("gpg decrypt: public key decryption failed: Operation cancelled")
		case "forged":
			return xmpp.EnvelopeContent{}, "", errors.New("signed by key X, which bob@example.test doesn't announce")
		}
		return xmpp.EnvelopeContent{Body: "hello", Unstyled: true}, "", nil
	}
	updated := map[int64]string{}
	unstyled := map[int64]bool{}
	update := func(_ context.Context, storeID int64, body string, plain bool, _ string) error {
		updated[storeID], unstyled[storeID] = body, plain
		return nil
	}
	err := retryGPGDecrypt(context.Background(), nil, 0, s, read, update)
	if err == nil || !gpg.IsLocked(err) {
		t.Fatalf("err = %v, want the locked message's error", err)
	}
	if len(updated) != 2 || updated[1] != "hello" || !strings.Contains(updated[3], "doesn't announce") {
		t.Fatalf("updated %v, want 1 read and 3 refused", updated)
	}
	if !unstyled[1] || unstyled[3] {
		t.Errorf("unstyled %v, want message 1's <unstyled/> kept", unstyled)
	}
	left := s.gpgPending.take()
	if len(left) != 1 || left[0].storeID != 2 {
		t.Fatalf("left %+v, want message 2", left)
	}
}

func TestGPGIsLocked(t *testing.T) {
	locked := errors.New("gpg decrypt: exit status 2: gpg: public key decryption failed: Inappropriate ioctl for device\ngpg: decryption failed: No secret key")
	notOurs := errors.New("gpg decrypt: exit status 2: gpg: encrypted with rsa4096 key, ID 0123\ngpg: decryption failed: No secret key")
	if !gpg.IsLocked(locked) || gpg.IsLocked(notOurs) || gpg.IsLocked(nil) {
		t.Fatal("IsLocked misclassified")
	}
}
