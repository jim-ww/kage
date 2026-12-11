package config

import (
	"fmt"
	"os/exec"
	"strings"

	"github.com/pion/stun/v4"
)

// check reports what's wrong with s, if anything: an address calls can't
// use, or a TURN server without its credentials.
func (s ICEServer) check() error {
	u, err := stun.ParseURI(s.URL)
	if err != nil {
		return fmt.Errorf("url %q: %w", s.URL, err)
	}
	if (u.Scheme == stun.SchemeTypeTURN || u.Scheme == stun.SchemeTypeTURNS) && (s.Username == "" || s.Password == "" && s.PasswordCmd == "") {
		return fmt.Errorf("url %q: a TURN server needs username and password or password_cmd", s.URL)
	}
	return nil
}

// ResolvePassword returns the server's password: PasswordCmd's output if
// set, else Password.
func (s ICEServer) ResolvePassword() (string, error) {
	if s.PasswordCmd == "" {
		return s.Password, nil
	}
	out, err := exec.Command("sh", "-c", s.PasswordCmd).Output()
	if err != nil {
		return "", fmt.Errorf("running password_cmd for %s: %w", s.URL, err)
	}
	return strings.TrimSpace(string(out)), nil
}
