package main

import (
	"testing"

	"github.com/pion/webrtc/v4"

	"github.com/jim-ww/kage/config"
)

// useRelay sets calls.relay for the test.
func useRelay(t *testing.T, r config.Relay) {
	t.Helper()
	was, _ := callRelay.Load().(config.Relay)
	callRelay.Store(r)
	t.Cleanup(func() { callRelay.Store(was) })
}

func TestRelayOnly(t *testing.T) {
	s := &accountSession{}
	useRelay(t, config.RelayStrangers)
	if !s.relayOnly("bob@example.com") {
		t.Error("connects directly before it's known who's a contact")
	}
	s.roster.Store(&map[string]rosterEntry{"bob@example.com": {Subs: "both"}, "carol@example.com": {}})
	for _, tc := range []struct {
		relay config.Relay
		peer  string
		want  bool
	}{
		{config.RelayOff, "mallory@example.com", false},
		{config.RelayStrangers, "bob@example.com/phone", false},
		{config.RelayStrangers, "carol@example.com", true},
		{config.RelayStrangers, "mallory@example.com", true},
		{config.RelayAll, "bob@example.com", true},
	} {
		callRelay.Store(tc.relay)
		if got := s.relayOnly(tc.peer); got != tc.want {
			t.Errorf("%s, %s: relay only %v, want %v", tc.relay, tc.peer, got, tc.want)
		}
	}
}

// TestRelayCandidateHidesBase: a relay candidate's related address, ours,
// isn't told, whichever way the candidate is read.
func TestRelayCandidateHidesBase(t *testing.T) {
	line, err := jingleCandidateFromSDPLine("1 1 udp 41885439 203.0.113.9 49170 typ relay raddr 192.168.1.5 rport 51234")
	if err != nil {
		t.Fatal(err)
	}
	ice := jingleCandidateFromICE(&webrtc.ICECandidate{
		Typ: webrtc.ICECandidateTypeRelay, Address: "203.0.113.9", Port: 49170, RelatedAddress: "192.168.1.5", RelatedPort: 51234,
	})
	for _, c := range []struct{ typ, ip, rel string }{{line.Type, line.IP, line.RelAddr}, {ice.Type, ice.IP, ice.RelAddr}} {
		if c.typ != "relay" || c.ip != "203.0.113.9" || c.rel != "" {
			t.Errorf("candidate %+v, want a relay with no related address", c)
		}
	}
}
