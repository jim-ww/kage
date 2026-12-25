package ipc

import (
	"encoding/gob"
	"errors"
	"net"
	"testing"
	"time"
)

// TestCallAfterUndecodableFrame: once the read loop can't decode what the
// daemon sent, the call waiting on a reply and every later one fail with
// ErrClosed instead of waiting forever.
func TestCallAfterUndecodableFrame(t *testing.T) {
	client, server := net.Pipe()
	defer server.Close()
	c := NewConn(client, nil)
	defer c.Close()

	// The daemon reads the call, then answers with garbage.
	go func() {
		var f frame
		if err := gob.NewDecoder(server).Decode(&f); err != nil {
			return
		}
		server.Write([]byte("\x05not gob at all"))
	}()

	done := make(chan error, 1)
	go func() {
		_, err := c.Call(echoCall{Text: "hi"})
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, ErrClosed) {
			t.Fatalf("waiting call: err = %v, want ErrClosed", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("waiting call hung after an undecodable frame")
	}

	<-c.Done()
	go func() {
		_, err := c.Call(echoCall{Text: "again"})
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, ErrClosed) {
			t.Fatalf("later call: err = %v, want ErrClosed", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("call after the read loop ended hung")
	}
}
