package config

import (
	"fmt"

	"github.com/pion/stun/v4"
)

// check reports what's wrong with s, if anything: an address calls can't
// use, or a TURN server without its credentials.
func (s ICEServer) check() error {
	u, err := stun.ParseURI(s.URL)
	if err != nil {
		return fmt.Errorf("url %q: %w", s.URL, err)
	}
	if (u.Scheme == stun.SchemeTypeTURN || u.Scheme == stun.SchemeTypeTURNS) && (s.Username == "" || s.Password == "") {
		return fmt.Errorf("url %q: a TURN server needs username and password", s.URL)
	}
	return nil
}
