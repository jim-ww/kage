package ui

import (
	"testing"

	"github.com/jim-ww/kage/textsafe"
)

func FuzzParseAddress(f *testing.F) {
	for _, s := range []string{"bob@example.org", "xmpp:room@muc.example.org?join;password=a%20b", "xmpp://me@example.org/bob@example.org?message;body=%1B[31m", "XMPP:%zz?;=;#"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		for k, v := range parseAddress(s).params {
			if textsafe.Clean(v) != v {
				t.Errorf("parseAddress(%q): %q = %q", s, k, v)
			}
		}
	})
}

func FuzzParsePageMeta(f *testing.F) {
	f.Add([]byte(`<html><head><title>A &amp; B</title><meta property="og:title" content="t"><meta name=description content=d></head><body>`))
	f.Add([]byte(`<title><meta property=og:image content="//x"`))
	f.Fuzz(func(t *testing.T, page []byte) {
		if m := parsePageMeta(page); len(m.title)+len(m.description) > 8*len(page) {
			t.Errorf("%d bytes of page made %d of text", len(page), len(m.title)+len(m.description))
		}
	})
}

func FuzzAttachmentDisplayName(f *testing.F) {
	f.Add("https://example.org/a%2Fb/photo%20booth.jpg?x#y")
	f.Add("aesgcm://example.org/%1B%5B31m.png#00")
	f.Fuzz(func(t *testing.T, target string) {
		if attachmentDownloadURL(target) == "" {
			return // no link: shown as it is, from text cleaned already
		}
		if name := attachmentDisplayName(target); textsafe.FileName(name) != name {
			t.Errorf("name of %q = %q", target, name)
		}
	})
}
