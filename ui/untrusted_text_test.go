package ui

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// What the TUI decodes itself from other people's text never brings
// control characters along (see textsafe): a URL's escapes, a page's
// entities, an xmpp: link's parameters.

func TestAttachmentNameDropsControls(t *testing.T) {
	if got := attachmentDisplayName("https://h.example/a%1B%5B31mred%1B%5D%07.png"); got != "a[31mred].png" {
		t.Fatalf("attachmentDisplayName = %q", got)
	}
}

func TestLinkPreviewDropsControls(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) {
		rw.Header().Set("Content-Type", "text/html; charset=utf-8")
		rw.Write([]byte(`<html><head><title>t&#27;[2Jitle</title>
<meta property="og:site_name" content="si&#x1b;]8;;x&#7;te">
<meta name="description" content="de&#27;[31msc"></head></html>`))
	}))
	defer srv.Close()
	p, err := fetchLinkPreview(webRoute{}, srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	if p.title != "t[2Jitle" || p.site != "si]8;;xte" || p.description != "de[31msc" {
		t.Fatalf("preview = %q / %q / %q", p.site, p.title, p.description)
	}
}

func TestXMPPURIDropsControls(t *testing.T) {
	u := parseAddress("xmpp:room%1B@muc.example?join;password=p%1B%5B2Jw")
	if u.addr != "room%1B@muc.example" {
		t.Errorf("address decoded to %q, want it left encoded (and refused)", u.addr)
	}
	if u.params["password"] != "p[2Jw" {
		t.Errorf("param = %q", u.params["password"])
	}
}
