package main

import (
	"reflect"
	"testing"

	"github.com/jim-ww/kage/xmpp"
	"github.com/pion/stun/v4"
	"github.com/pion/webrtc/v4"
)

func TestICEServersFromServices(t *testing.T) {
	got := iceServersFromServices([]xmpp.ExternalService{
		{Type: "stun", Host: "stun.example.org", Port: 3478, Transport: "udp"},
		{Type: "turn", Host: "turn.example.org", Port: 3478, Transport: "udp", Username: "u", Password: "p"},
		{Type: "turns", Host: "2001:db8::1", Port: 5349, Transport: "tcp", Username: "u", Password: "p"},
		{Type: "stun", Host: "2001:db8::2"},
	})
	want := []webrtc.ICEServer{
		{URLs: []string{"stun:stun.example.org:3478"}},
		{URLs: []string{"turn:turn.example.org:3478?transport=udp"}, Username: "u", Credential: "p"},
		{URLs: []string{"turns:[2001:db8::1]:5349?transport=tcp"}, Username: "u", Credential: "p"},
		{URLs: []string{"stun:[2001:db8::2]"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
	// Each must be a URI pion accepts.
	for _, s := range got {
		if _, err := stun.ParseURI(s.URLs[0]); err != nil {
			t.Errorf("%s: %v", s.URLs[0], err)
		}
	}
}
