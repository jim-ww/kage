package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jim-ww/kage/config"
	"github.com/jim-ww/kage/socks"
	"github.com/jim-ww/kage/socks/sockstest"
	"github.com/jim-ww/kage/xmpp"
)

// fakeProxy is a proxy reaching o's server alone, the DNS servers not either.
// The func returned has any name looked up on this machine fail the test
// from then on.
func fakeProxy(t *testing.T, o *onlineAccount) (*sockstest.Server, func()) {
	t.Helper()
	was := net.DefaultResolver
	_, addrs, err := was.LookupSRV(context.Background(), "xmpps-client", "tcp", fakeDomain)
	if err != nil {
		t.Fatal(err)
	}
	srv := sockstest.Start(t, func(addr string) string {
		if addr == fakeDomain+":5223" {
			return net.JoinHostPort("127.0.0.1", strconv.Itoa(int(addrs[0].Port)))
		}
		return ""
	})
	t.Cleanup(func() { net.DefaultResolver = was })
	return srv, func() {
		net.DefaultResolver = &net.Resolver{PreferGo: true, Dial: func(context.Context, string, string) (net.Conn, error) {
			t.Error("a name was looked up around the proxy")
			return nil, errors.New("no DNS here")
		}}
	}
}

func writeConfig(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestOnlineThroughProxy: an account with a proxy connects through it alone,
// by the conventional port when the DNS servers can't be reached, and comes
// online again the same way.
func TestOnlineThroughProxy(t *testing.T) {
	o := newOnlineAccount(t)
	proxy, noDNS := fakeProxy(t, o)
	noDNS()
	o.account.Proxy = proxy.URL
	o.start(t)
	o.awaitOnline(t)
	before := len(proxy.Asked())
	o.srv.drop()
	eventually(t, comeOnlineWait, "it's online again, through the proxy", func() bool {
		return o.srv.isOnline() && len(proxy.Asked()) > before
	})
	for _, u := range proxy.Users() {
		if u == "" || u != proxy.Users()[0] {
			t.Fatalf("came as %q, want one user name of the account's own", proxy.Users())
		}
	}
	s, err := o.a.session(0)
	if err != nil {
		t.Fatal(err)
	}
	if !s.relayOnly(carol) {
		t.Error("calls connect directly")
	}
}

// TestProxySetWhileOnline: an account online directly when a proxy is set in
// config.toml leaves that connection and comes back through the proxy; with
// the proxy gone down, it stays offline.
func TestProxySetWhileOnline(t *testing.T) {
	o := newOnlineAccount(t)
	proxy, _ := fakeProxy(t, o)
	writeConfig(t, o.a.cfgPath, "")
	o.start(t)
	o.awaitOnline(t)
	s, err := o.a.session(0)
	if err != nil {
		t.Fatal(err)
	}
	direct := s.client.Load()
	upload, via, release := s.throughProxy(context.Background())
	defer release()
	if via != nil {
		t.Fatal("has a proxy already")
	}

	writeConfig(t, o.a.cfgPath, "proxy = \""+proxy.URL+"\"\n")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); o.a.followProxies(ctx) }()
	defer func() { cancel(); <-done }()
	eventually(t, comeOnlineWait, "it's online through the proxy", func() bool {
		c := s.client.Load()
		return c != direct && c.Proxy() != nil && o.srv.isOnline()
	})
	if upload.Err() == nil {
		t.Error("what was under way directly goes on")
	}
	if !slices.Contains(proxy.Asked(), fakeDomain+":5223") {
		t.Errorf("the proxy was asked for %q", proxy.Asked())
	}

	proxied := s.client.Load()
	proxy.Stop()
	o.srv.drop()
	time.Sleep(3 * time.Second) // a few tries
	if s.client.Load() != proxied || o.srv.isOnline() {
		t.Error("online with the proxy down")
	}
}

// TestSignUpThroughProxy: registering, and the account it adds, go through
// the proxy config.toml has for every account.
func TestSignUpThroughProxy(t *testing.T) {
	o := signupAccount(t)
	proxy, noDNS := fakeProxy(t, o)
	noDNS()
	writeConfig(t, o.a.cfgPath, "proxy = \""+proxy.URL+"\"\n")
	_, form, err := o.a.SignUp(1, fakeUser, "pw", "")
	if err != nil || form == nil || !form.Proxied {
		t.Fatalf("asked %+v, %v", form, err)
	}
	acct, _, err := o.a.AnswerSignUp(1, map[string]string{"ocr": "code1"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = o.a.RemoveAccount(0) })
	if !strings.HasSuffix(acct.Proxy, strings.TrimPrefix(proxy.URL, "socks5://")) {
		t.Errorf("windows are told its proxy is %q", acct.Proxy)
	}
	written, err := os.ReadFile(o.a.cfgPath)
	if err != nil || strings.Count(string(written), "proxy") != 1 {
		t.Errorf("the account got the proxy written for its own: %s, %v", written, err)
	}
}

// TestProxyPerAccount: an account's own proxy goes before the one for all,
// and none can go without.
func TestProxyPerAccount(t *testing.T) {
	path := t.TempDir() + "/config.toml"
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	writeConfig(t, path, `proxy = "socks5://127.0.0.1:9050"
[[accounts]]
jid = "a@x"
[[accounts]]
jid = "b@x"
proxy = "socks5://127.0.0.1:1"
`)
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"socks5://127.0.0.1:9050", "socks5://127.0.0.1:1"} {
		if got := cfg.Accounts[i].Proxy; got != want {
			t.Errorf("%s: %q, want %q", cfg.Accounts[i].JID, got, want)
		}
	}
	for _, bad := range []string{`proxy = "http://x:1"`, "[[accounts]]\njid = \"a@x\"\nproxy = \"none\""} {
		writeConfig(t, path, bad)
		if _, err := config.Load(path); err == nil {
			t.Errorf("loaded %q", bad)
		}
	}
}

// TestAvatarThroughProxy: the proxy is asked for an avatar's host, unless
// that's an address of a private network.
func TestAvatarThroughProxy(t *testing.T) {
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("png")) }))
	defer web.Close()
	srv := sockstest.Start(t, func(string) string { return web.Listener.Addr().String() })
	via, err := socks.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if data, err := fetchHTTPAvatar(ctx, via, "http://avatars.example/a.png"); err != nil || string(data) != "png" {
		t.Errorf("fetched %q, %v", data, err)
	}
	for _, host := range []string{"127.0.0.1", "[::1]", "192.168.1.1", "localhost", "router", "printer.local", "127.1", "a.."} {
		if _, err := fetchHTTPAvatar(ctx, via, "http://"+host+"/a.png"); err == nil {
			t.Errorf("fetched from %s", host)
		}
	}
	if got := srv.Asked(); !slices.Equal(got, []string{"avatars.example:80"}) {
		t.Errorf("asked for %q", got)
	}
}

// TestICEPathThroughProxy: TURN servers over TCP are all that's left.
func TestICEPathThroughProxy(t *testing.T) {
	was := listICEServices
	t.Cleanup(func() { listICEServices = was })
	svcs := []xmpp.ExternalService{
		{Type: "stun", Host: "s.example", Port: 3478},
		{Type: "turn", Host: "t.example", Port: 3478, Transport: "udp", Username: "u", Password: "p"},
		{Type: "turn", Host: "t.example", Port: 3478, Username: "u", Password: "p"},
	}
	listICEServices = func(context.Context, *xmpp.Client) ([]xmpp.ExternalService, error) { return svcs, nil }
	via, err := socks.Parse("socks5://127.0.0.1:1")
	if err != nil {
		t.Fatal(err)
	}
	s := &accountSession{}
	s.setProxy(via)
	if _, err := s.icePathTo(context.Background(), nil, carol, "call", "sid"); !errors.Is(err, errNoProxiedRelay) {
		t.Errorf("with TURN over UDP only: %v", err)
	}
	svcs = append(svcs,
		xmpp.ExternalService{Type: "turn", Host: "t.example", Port: 3478, Transport: "tcp", Username: "u", Password: "p"},
		xmpp.ExternalService{Type: "turns", Host: "t.example", Port: 5349, Transport: "tcp", Username: "u", Password: "p"})
	path, err := s.icePathTo(context.Background(), nil, carol, "call", "sid")
	if err != nil || !path.relayed || path.dialer == nil || len(path.servers) != 2 {
		t.Fatalf("path %+v, %v", path, err)
	}
	if d := path.dialer.(socks.RelayDialer); len(d.OverTLS) != 1 || !d.OverTLS["t.example:5349"] {
		t.Errorf("over TLS: %v", d.OverTLS)
	}
}
