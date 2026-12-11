package ui

import "testing"

func TestWithResourceKeepsName(t *testing.T) {
	rs := []ResourcePresence{{Resource: "phone", Presence: PresenceOnline, Name: "Conversations"}}
	rs = WithResource(rs, "phone", PresenceAway)
	if len(rs) != 1 || rs[0].Name != "Conversations" || rs[0].Presence != PresenceAway {
		t.Fatalf("after a status change: %+v", rs)
	}
	rs = WithResource(rs, "phone", PresenceOffline)
	rs = WithResource(rs, "phone", PresenceOnline)
	if rs[0].Name != "" {
		t.Errorf("name outlived the device going offline: %+v", rs)
	}
}

func TestWithResourceBareOffline(t *testing.T) {
	rs := []ResourcePresence{{Resource: "phone", Presence: PresenceOnline}, {Resource: "pc", Presence: PresenceAway}}
	if got := WithResource(rs, "", PresenceOffline); len(got) != 0 {
		t.Errorf("bare unavailable left %+v", got)
	}
	if got := WithResource(rs, "", PresenceOnline); len(got) != 2 {
		t.Errorf("bare available changed resources: %+v", got)
	}
}
