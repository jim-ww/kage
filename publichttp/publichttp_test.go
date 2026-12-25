package publichttp

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestControl: nothing on this machine or its network is reachable.
func TestControl(t *testing.T) {
	for _, addr := range []string{"127.0.0.1:80", "[::1]:443", "10.1.2.3:80", "192.168.1.1:80", "172.16.0.5:80", "169.254.169.254:80", "[fe80::1]:80", "[fd00::1]:80", "0.0.0.0:80"} {
		if Control("tcp", addr, nil) == nil {
			t.Errorf("%s allowed", addr)
		}
	}
	for _, addr := range []string{"1.1.1.1:443", "[2606:4700::1111]:443"} {
		if err := Control("tcp", addr, nil); err != nil {
			t.Errorf("%s refused: %v", addr, err)
		}
	}
}

// TestClientRefusesLoopback: the client won't fetch from localhost unless
// a test allows it.
func TestClientRefusesLoopback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()
	c := NewClient(5 * time.Second)
	if _, err := c.Get(srv.URL); err == nil || !strings.Contains(err.Error(), "not a public address") {
		t.Fatalf("loopback fetched: %v", err)
	}
	AllowLoopback(true)
	t.Cleanup(func() { AllowLoopback(false) })
	resp, err := c.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
}

// TestClientTrustedHost: a trusted host is reached on a private address;
// another name for the same address isn't.
func TestClientTrustedHost(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()
	port := srv.URL[strings.LastIndex(srv.URL, ":")+1:]
	c := NewClient(5*time.Second, "LOCALHOST")
	resp, err := c.Get("http://localhost:" + port)
	if err != nil {
		t.Fatalf("trusted host refused: %v", err)
	}
	resp.Body.Close()
	if _, err := c.Get("http://127.0.0.1:" + port); err == nil {
		t.Fatal("untrusted name for a private address fetched")
	}
}
