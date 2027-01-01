// Package sockstest is a SOCKS5 proxy for tests.
package sockstest

import (
	"encoding/binary"
	"io"
	"net"
	"slices"
	"strconv"
	"sync"
	"testing"
)

// Server is a proxy on this machine, noting what it's asked for.
type Server struct {
	// URL is its address as a setting.
	URL string

	ln    net.Listener
	route func(address string) string

	mu    sync.Mutex
	asked []string
	users []string
	conns []net.Conn
}

// Start runs a proxy until the test ends. route is where a connection to an
// address really goes, "" to refuse it.
func Start(t *testing.T, route func(address string) string) *Server {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{URL: "socks5://" + ln.Addr().String(), ln: ln, route: route}
	t.Cleanup(s.Stop)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			s.mu.Lock()
			s.conns = append(s.conns, conn)
			s.mu.Unlock()
			go s.serve(conn)
		}
	}()
	return s
}

// Stop ends the proxy and the connections through it.
func (s *Server) Stop() {
	s.ln.Close()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.conns {
		c.Close()
	}
}

// Asked is the addresses it was asked for, in order.
func (s *Server) Asked() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.asked)
}

// Users is the user:password each connection came with.
func (s *Server) Users() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.users)
}

func (s *Server) serve(conn net.Conn) {
	defer conn.Close()
	read := func(n int) []byte {
		b := make([]byte, n)
		if _, err := io.ReadFull(conn, b); err != nil {
			return make([]byte, n)
		}
		return b
	}
	methods := read(int(read(2)[1]))
	user := ""
	if slices.Contains(methods, 2) { // as Tor does, rather than no authentication
		_, _ = conn.Write([]byte{5, 2})
		name := read(int(read(2)[1]))
		user = string(name) + ":" + string(read(int(read(1)[0])))
		_, _ = conn.Write([]byte{1, 0})
	} else {
		_, _ = conn.Write([]byte{5, 0})
	}
	var host string
	switch read(4)[3] {
	case 1:
		host = net.IP(read(4)).String()
	case 3:
		host = string(read(int(read(1)[0])))
	case 4:
		host = net.IP(read(16)).String()
	default:
		return
	}
	address := net.JoinHostPort(host, strconv.Itoa(int(binary.BigEndian.Uint16(read(2)))))
	s.mu.Lock()
	s.asked, s.users = append(s.asked, address), append(s.users, user)
	s.mu.Unlock()

	reply := func(code byte) { _, _ = conn.Write([]byte{5, code, 0, 1, 0, 0, 0, 0, 0, 0}) }
	to := s.route(address)
	if to == "" {
		reply(2)
		return
	}
	out, err := net.Dial("tcp", to)
	if err != nil {
		reply(5)
		return
	}
	defer out.Close()
	reply(0)
	go func() {
		_, _ = io.Copy(out, conn)
		out.Close()
	}()
	_, _ = io.Copy(conn, out)
}
