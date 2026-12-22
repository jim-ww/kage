//go:build integration

package xmpp

import (
	"context"
	"testing"
	"time"
)

// TestICEServicesAgainstProsody checks the devtest server's TURN service
// (mod_turn_external, pointing at devtest/turn) is listed with credentials.
func TestICEServicesAgainstProsody(t *testing.T) {
	aliceAcc := newAccount(t)
	ctx := context.Background()
	alice, err := Dial(ctx, aliceAcc.jid, aliceAcc.pw, devtestTLSConfig(t))
	if err != nil {
		t.Fatalf("dial alice: %v", err)
	}
	defer alice.Close()

	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	svcs, err := alice.ICEServices(ctx)
	if err != nil {
		t.Fatalf("ICEServices: %v", err)
	}
	var turn bool
	for _, s := range svcs {
		if s.Type == "turn" && s.Host == "127.0.0.1" && s.Port == 3478 {
			turn = true
			if s.Username == "" || s.Password == "" {
				t.Errorf("turn service without credentials: %+v", s)
			}
		}
	}
	if !turn {
		t.Errorf("no turn service at 127.0.0.1:3478 in %+v", svcs)
	}
}
