package config

import "testing"

func TestICEServerCheck(t *testing.T) {
	for _, tc := range []struct {
		s  ICEServer
		ok bool
	}{
		{ICEServer{URL: "stun:stun.example.org:3478"}, true},
		{ICEServer{URL: "stuns:stun.example.org"}, true},
		{ICEServer{URL: "turn:turn.example.org:3478", Username: "u", Password: "p"}, true},
		{ICEServer{URL: "turns:turn.example.org:5349?transport=tcp", Username: "u", Password: "p"}, true},
		{ICEServer{URL: "turn:turn.example.org:3478"}, false},
		{ICEServer{URL: "turn:turn.example.org:3478", Username: "u"}, false},
		{ICEServer{URL: "stun:stun.example.org?transport=udp"}, false},
		{ICEServer{URL: "http://example.org"}, false},
		{ICEServer{URL: ""}, false},
	} {
		if err := tc.s.check(); (err == nil) != tc.ok {
			t.Errorf("%+v: err = %v, want ok = %v", tc.s, err, tc.ok)
		}
	}
}
