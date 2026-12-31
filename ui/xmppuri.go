package ui

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/jim-ww/kage/textsafe"
)

// xmppURI is an xmpp: link (RFC 5122, XEP-0147) cut into its address,
// action ("join", "message", ...), parameters and OMEMO keys.
type xmppURI struct {
	addr   string
	action string
	params map[string]string
	keys   []linkedKey
}

// parseAddress reads s as an xmpp: link, or as a plain address when it
// isn't one, so either can be pasted where an address is asked for.
func parseAddress(s string) xmppURI {
	s = strings.TrimSpace(s)
	rest, ok := strings.CutPrefix(s, "xmpp:")
	if !ok {
		if lower := strings.ToLower(s); strings.HasPrefix(lower, "xmpp:") {
			rest, ok = s[len("xmpp:"):], true
		}
	}
	if !ok {
		return xmppURI{addr: s}
	}
	// An authority ("xmpp://me@host/...") names the account to act as,
	// which isn't the address.
	if after, found := strings.CutPrefix(rest, "//"); found {
		if slash := strings.IndexByte(after, '/'); slash >= 0 {
			rest = after[slash+1:]
		} else {
			rest = ""
		}
	}
	path, query, _ := strings.Cut(rest, "?")
	if frag := strings.IndexByte(query, '#'); frag >= 0 {
		query = query[:frag]
	}
	u := xmppURI{addr: path, params: map[string]string{}}
	// An address can't hold control characters (RFC 7622): one that
	// decodes to any stays encoded, so it's refused as an address rather
	// than turned into another.
	if a, err := url.PathUnescape(path); err == nil && textsafe.Clean(a) == a {
		u.addr = a
	}
	parts := strings.Split(query, ";")
	u.keys = linkedKeys(parts)
	if !strings.Contains(parts[0], "=") { // else a link with keys and no action
		u.action, parts = parts[0], parts[1:]
	}
	for _, p := range parts {
		k, v, _ := strings.Cut(p, "=")
		// Only percent-encoded: "+" is a plus, not a space as in a form.
		if uv, err := url.PathUnescape(v); err == nil {
			v = uv
		}
		u.params[k] = textsafe.Clean(v)
	}
	return u
}

// xmppLink is the xmpp: link to addr doing action (RFC 5122), an IRI:
// letters outside ASCII are kept, ASCII a path can't hold is
// percent-encoded, so "?", "#" and "%" in a name don't break the link.
func xmppLink(addr, action string) string {
	var b strings.Builder
	b.WriteString("xmpp:")
	for i := 0; i < len(addr); i++ {
		c := addr[i]
		if c >= 0x80 || ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z') || ('0' <= c && c <= '9') || strings.IndexByte("-._~!$&'()*+,=:@", c) >= 0 {
			b.WriteByte(c)
			continue
		}
		fmt.Fprintf(&b, "%%%02X", c)
	}
	if action != "" {
		b.WriteString("?" + action)
	}
	return b.String()
}
