package ui

import (
	"context"
	"net/http"
	"path/filepath"
	"strings"
	"sync"

	"github.com/jim-ww/kage/socks"
)

// An account behind a proxy has nothing go around it, which what kage opens
// with other programs would: a browser, or a file loading something from the
// web.

// AccountProxyMsg is an account now going through another proxy, or none.
type AccountProxyMsg struct {
	AccountIdx int
	Proxy      string
}

func (m Model) onAccountProxy(msg AccountProxyMsg) Model {
	if msg.AccountIdx >= 0 && msg.AccountIdx < len(m.accounts) {
		m.accounts[msg.AccountIdx].Proxy = msg.Proxy
		stopFetches()
		forgetLinkPreviewRequests()
	}
	return m
}

var fetches struct {
	sync.Mutex
	ctx  context.Context
	stop context.CancelFunc
}

// webRoute is how something is fetched over HTTP for an account: through its
// proxy, under a context that ends when that changes. Taken when it's asked
// for, as it may be fetched much later.
type webRoute struct {
	ctx context.Context
	via string
}

// webRoute is how what's fetched for the open chat goes.
func (m Model) webRoute() webRoute {
	fetches.Lock()
	defer fetches.Unlock()
	if fetches.ctx == nil {
		fetches.ctx, fetches.stop = context.WithCancel(context.Background())
	}
	return webRoute{fetches.ctx, m.webProxy()}
}

func (r webRoute) context() context.Context {
	if r.ctx == nil {
		return context.Background()
	}
	return r.ctx
}

// client is what to fetch with: direct, without a proxy.
func (r webRoute) client(direct *http.Client) *http.Client { return socks.Client(r.via, direct) }

// stopFetches ends what's being fetched or waiting to be.
func stopFetches() {
	fetches.Lock()
	defer fetches.Unlock()
	if fetches.stop != nil {
		fetches.stop()
	}
	fetches.ctx, fetches.stop = nil, nil
}

// webProxy is the open chat's account's proxy, "" for none.
func (m Model) webProxy() string {
	if m.currentAccount < 0 || m.currentAccount >= len(m.accounts) {
		return ""
	}
	return m.accounts[m.currentAccount].Proxy
}

// selfContained are the kinds of files that load nothing from the web when
// opened.
var selfContained = func() map[string]bool {
	kinds := map[string]bool{}
	for _, ext := range strings.Fields("jpg jpeg png gif webp bmp tif tiff heic heif avif jxl mp4 m4v mkv webm mov avi 3gp mp3 m4a aac ogg oga opus flac wav txt log pdf") {
		kinds["."+ext] = true
	}
	return kinds
}()

// opensAroundProxy is whether opening the file called name may have its
// program go online.
func opensAroundProxy(name string) bool {
	return !selfContained[strings.ToLower(filepath.Ext(name))]
}

// linkCopiedMsg is copyLink's result.
type linkCopiedMsg struct{ err error }

// copyLink copies link, in place of opening it in a browser.
func copyLink(link string) Cmd {
	return func() Msg { return linkCopiedMsg{writeClipboardText(link)} }
}

func (m *Model) onLinkCopied(msg linkCopiedMsg) Cmd {
	if msg.err != nil {
		return m.showNotification("link not opened, as your browser would go around the proxy, nor copied: " + msg.err.Error())
	}
	return m.showNotification("link copied, not opened: your browser would go around the proxy")
}
