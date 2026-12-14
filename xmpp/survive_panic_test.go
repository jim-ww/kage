package xmpp

import "testing"

func TestSurvivePanicKeepsTheReaderGoing(t *testing.T) {
	ran := 0
	survivePanic("me@example.com", "message", func() {
		ran++
		var m map[string]int
		m["boom"] = 1
	})
	survivePanic("me@example.com", "message", func() { ran++ })
	if ran != 2 {
		t.Fatalf("ran %d handlers, want both", ran)
	}
}
