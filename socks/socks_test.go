package socks

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/jim-ww/kage/socks/sockstest"
)

func TestParse(t *testing.T) {
	if p, err := Parse(""); p != nil || err != nil {
		t.Errorf("%v, %v, want no proxy", p, err)
	}
	for _, s := range []string{"socks5://127.0.0.1:9050", "socks5h://[::1]:9050", "socks5://me:s3cret@proxy.example:1080"} {
		if p, err := Parse(s); err != nil || p.String() != s {
			t.Errorf("%q: %v, %v", s, p, err)
		}
	}
	for _, s := range []string{"none", "127.0.0.1:9050", "http://127.0.0.1:9050", "socks5://127.0.0.1", "socks5://:9050", "socks5://h:1/path", "socks5://me:s3cret@h:bad"} {
		if p, err := Parse(s); err == nil || p != nil {
			t.Errorf("%q taken", s)
		} else if strings.Contains(err.Error(), "s3cret") {
			t.Errorf("the error tells the password: %v", err)
		}
	}
}

// TestNamesGoToProxy: the proxy is asked for a name, not for an address
// looked up here, and each account comes with its own user name.
func TestNamesGoToProxy(t *testing.T) {
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("hi")) }))
	defer web.Close()
	srv := sockstest.Start(t, func(string) string { return web.Listener.Addr().String() })
	p, err := Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	for _, setting := range []string{srv.URL, p.Isolated("alice").String(), p.Isolated("bob").String()} {
		resp, err := Client(setting, nil).Get("http://nowhere.onion/")
		if err != nil {
			t.Fatal(err)
		}
		if b, _ := io.ReadAll(resp.Body); string(b) != "hi" {
			t.Errorf("got %q", b)
		}
		resp.Body.Close()
	}
	if got := srv.Asked(); !slices.Equal(got, []string{"nowhere.onion:80", "nowhere.onion:80", "nowhere.onion:80"}) {
		t.Errorf("asked for %q", got)
	}
	if u := srv.Users(); len(u) != 3 || u[0] != "" || u[1] == "" || u[2] == "" || u[1] == u[2] {
		t.Errorf("came as %q", u)
	}
	if p.Isolated("alice").String() != p.Isolated("alice").String() {
		t.Error("an account's user name changes")
	}
}

// TestBadProxyFails: a setting that isn't a proxy, or one that's down, is
// never taken for none.
func TestBadProxyFails(t *testing.T) {
	web := httptest.NewServer(http.NotFoundHandler())
	defer web.Close()
	down := sockstest.Start(t, nil)
	down.Stop()
	for _, setting := range []string{"garbage", down.URL} {
		if resp, err := Client(setting, http.DefaultClient).Get(web.URL); err == nil {
			resp.Body.Close()
			t.Errorf("%q: fetched", setting)
		}
	}
}

// TestLookupSRV: SRV records are asked of a DNS server through the proxy.
func TestLookupSRV(t *testing.T) {
	web := httptest.NewUnstartedServer(nil) // for its certificate only
	web.StartTLS()
	defer web.Close()
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: web.TLS.Certificates})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	asked := make(chan []byte, 10)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go answerSRV(conn, asked)
		}
	}()
	roots := x509.NewCertPool()
	roots.AddCert(web.Certificate())
	servers, trusted := dnsServers, dnsRoots
	t.Cleanup(func() { dnsServers, dnsRoots = servers, trusted })
	dnsServers, dnsRoots = []string{"127.0.0.2:853", "127.0.0.1:853"}, &tls.Config{RootCAs: roots}

	srv := sockstest.Start(t, func(addr string) string {
		if addr == "127.0.0.1:853" {
			return ln.Addr().String()
		}
		return ""
	})
	p, _ := Parse(srv.URL)
	addrs, err := p.LookupSRV(context.Background(), "xmpp-client", "example.test")
	if err != nil || len(addrs) != 1 || addrs[0].Target != "x.example.test." || addrs[0].Port != 5299 {
		t.Fatalf("got %v, %v", addrs, err)
	}
	if q := <-asked; !bytes.Contains(q, []byte("\x0c_xmpp-client\x04_tcp\x07example\x04test\x00")) {
		t.Errorf("asked %q", q)
	}
	if got := srv.Asked(); !slices.Equal(got, []string{"127.0.0.2:853", "127.0.0.1:853"}) {
		t.Errorf("the proxy was asked for %q", got)
	}

	var notFound *net.DNSError
	if _, err := p.LookupSRV(context.Background(), "xmpp-client", "abc.onion"); !errors.As(err, &notFound) || !notFound.IsNotFound || len(srv.Asked()) != 2 {
		t.Errorf("an onion name: %v, asked %q", err, srv.Asked())
	}
}

func answerSRV(conn net.Conn, asked chan<- []byte) {
	defer conn.Close()
	for {
		var size [2]byte
		if _, err := io.ReadFull(conn, size[:]); err != nil {
			return
		}
		q := make([]byte, binary.BigEndian.Uint16(size[:]))
		if _, err := io.ReadFull(conn, q); err != nil {
			return
		}
		asked <- q
		end := 12 + bytes.IndexByte(q[12:], 0) + 5
		r := append(slices.Clone(q[:2]), 0x81, 0x80, 0, 1, 0, 1, 0, 0, 0, 0)
		r = append(r, q[12:end]...)
		data := append([]byte{0, 0, 0, 0, 0x14, 0xb3}, "\x01x\x07example\x04test\x00"...)
		r = append(r, 0xc0, 12, 0, 33, 0, 1, 0, 0, 0, 0, 0, byte(len(data)))
		r = append(r, data...)
		_, _ = conn.Write(append(binary.BigEndian.AppendUint16(nil, uint16(len(r))), r...))
	}
}

// TestNothingAroundProxy: outside this package nothing in kage connects by
// itself, where an account's proxy would be passed by.
func TestNothingAroundProxy(t *testing.T) {
	direct := regexp.MustCompile(`http\.(Get|Post|PostForm|Head)\(|http\.DefaultClient\.|net\.(Dial(TCP|UDP|IP)?\(|DialTimeout\(|Dialer\{|Dialer$|Lookup|Resolver\{|DefaultResolver)|tls\.Dial|&http\.Client\{`)
	// ipc is the daemon's own socket; publichttp takes the proxy itself.
	skipped := regexp.MustCompile(`^(ipc|publichttp|socks|devtest|docs|\.[^.].*)$`)
	err := filepath.WalkDir("..", func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if rel, _ := filepath.Rel("..", path); d.IsDir() && skipped.MatchString(rel) {
			return filepath.SkipDir
		}
		if filepath.Ext(path) != ".go" || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for i, line := range strings.Split(string(src), "\n") {
			if m := direct.FindString(line); m != "" && !strings.HasPrefix(strings.TrimSpace(line), "//") {
				t.Errorf("%s:%d: %s goes around the account's proxy", path, i+1, m)
			}
		}
		return nil
	})
	if err != nil {
		t.Error(err)
	}
}
