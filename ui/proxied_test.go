package ui

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/jim-ww/kage/socks/sockstest"
)

// proxiedModel is a window on an account behind a proxy, through which every
// host is web. It fails the test if anything but a file of a kind that loads
// nothing is opened.
func proxiedModel(t *testing.T, web http.Handler, msgs []Message) (Model, *sockstest.Server) {
	t.Helper()
	srv := httptest.NewServer(web)
	t.Cleanup(srv.Close)
	proxy := sockstest.Start(t, func(string) string { return srv.Listener.Addr().String() })
	m := linkPreviewModel(t, msgs)
	return m.onAccountProxy(AccountProxyMsg{AccountIdx: m.currentAccount, Proxy: proxy.URL}), proxy
}

// TestFetchesThroughProxy: what a window fetches for an account's chat goes
// through the account's proxy: a link's card and its picture, a file's size,
// and the file, opened, saved or previewed.
func TestFetchesThroughProxy(t *testing.T) {
	old := xdgOpen
	xdgOpen = func(string) error { return nil }
	t.Cleanup(func() { xdgOpen = old })
	t.Setenv("XDG_DOWNLOAD_DIR", t.TempDir())
	m, proxy := proxiedModel(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/page" {
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<head><title>A page</title><meta property="og:image" content="http://picture.example/p.png"></head>`))
			return
		}
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(captchaPicture(20, 20)))
	}), []Message{{ID: "1", Content: "http://site.example/page"}})
	setLinkPreviewsEnabled(true)
	m.refreshViewport()
	run := func(cmd Cmd) {
		t.Helper()
		if cmd == nil {
			t.Fatal("nothing to fetch")
		}
		for { // to the end of a transfer
			progress, ok := findMsg[transferProgressChanMsg](cmd)
			if !ok {
				return
			}
			cmd = listenForTransferChan(progress.ch)
		}
	}
	run(takeMediaThumbRequests())
	run(m.fetchAttachmentSize("http://size.example/f.png", "bob@example.test"))
	run(m.startOpen("http://open.example/f.png", true))
	run(m.startSave("http://save.example/f.png"))
	run(m.startSaveAs("http://saveas.example/f.png", t.TempDir()+"/f.png"))
	if err := DownloadToCache(m.webRoute(), "http://preview.example/f.png", "bob@example.test", 1<<20); err != nil {
		t.Error(err)
	}
	asked := proxy.Asked()
	for _, host := range []string{"site", "picture", "size", "open", "save", "saveas", "preview"} {
		if !slices.Contains(asked, host+".example:80") {
			t.Errorf("%s.example wasn't fetched through the proxy, asked for %q", host, asked)
		}
	}
}

// TestNothingOpenedAroundProxy: behind a proxy a web link is copied, not
// handed to a browser, and a file whose program could go online isn't opened.
func TestNothingOpenedAroundProxy(t *testing.T) {
	oldOpen, oldCopy := xdgOpen, writeClipboardText
	t.Cleanup(func() { xdgOpen, writeClipboardText = oldOpen, oldCopy })
	xdgOpen = func(path string) error { t.Errorf("opened %s", path); return nil }
	var copied []string
	writeClipboardText = func(s string) error { copied = append(copied, s); return nil }

	m, proxy := proxiedModel(t, http.NotFoundHandler(), nil)
	for _, target := range []string{"https://site.example/", "mailto:bob@site.example"} {
		copied = nil
		if _, ok := findMsg[linkCopiedMsg](m.startOpen(target, false)); !ok || !slices.Equal(copied, []string{target}) {
			t.Errorf("%s: copied %q", target, copied)
		}
	}
	copied = nil
	for _, target := range []string{"https://site.example/a.html", "aesgcm://site.example/a.svg#00", "/home/me/a.docx", "https://site.example/noextension"} {
		findMsg[openResultMsg](m.startOpen(target, true))
	}
	add := m.OpenAddAccountForm()
	add = updated(t, add, SignupFormMsg{Form: SignupForm{WebPage: "https://site.example/new", Proxied: true}})
	_, cmd := add.Update(keyText("y"))
	findMsg[linkCopiedMsg](cmd)
	if !slices.Equal(copied, []string{"https://site.example/new"}) || len(proxy.Asked()) != 0 {
		t.Errorf("copied %q, the proxy was asked for %q", copied, proxy.Asked())
	}
}

// TestProxyChangeStopsFetches: a download under way when the proxy changes
// doesn't go on the old way.
func TestProxyChangeStopsFetches(t *testing.T) {
	m := linkPreviewModel(t, []Message{{ID: "1", Content: "http://site.example/page"}})
	was := m.webRoute() // the link is queued to be fetched directly
	m = m.onAccountProxy(AccountProxyMsg{AccountIdx: m.currentAccount, Proxy: "socks5://127.0.0.1:1"})
	if takeMediaThumbRequests() != nil {
		t.Error("a link queued before is still fetched directly")
	}
	if now := m.webRoute(); was.ctx.Err() == nil || now.ctx.Err() != nil || now.via == was.via {
		t.Error("what was being fetched goes on, or nothing can be anymore")
	}
}
