package ui

import (
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// trackers are the query parameters that only tell who shared a link, or
// where it was found. A name ending in "*" is a prefix.
type trackers struct {
	host   string // and its subdomains; "" for any
	params []string
}

var linkTrackers = []trackers{
	{"", []string{
		"utm_*", "mtm_*", "hsa_*", "_hsenc", "_hsmi",
		"fbclid", "gclid", "gclsrc", "dclid", "gbraid", "wbraid", "msclkid", "twclid", "ttclid", "yclid",
		"igsh", "igshid", "mc_cid", "mc_eid", "mkt_tok", "vero_id", "oly_anon_id", "oly_enc_id", "srsltid",
	}},
	{"youtube.com", []string{"si", "pp", "feature"}},
	{"youtu.be", []string{"si", "pp", "feature"}},
	{"spotify.com", []string{"si"}},
	{"twitter.com", []string{"s", "t", "ref_src", "ref_url"}},
	{"x.com", []string{"s", "t", "ref_src", "ref_url"}},
	{"tiktok.com", []string{"_r", "_t"}},
	{"reddit.com", []string{"share_id"}},
}

var webLinkPattern = regexp.MustCompile(`(?i)https?://\S+`)

// stripLinkTrackers is text without the trackers in its web links, and
// whether there were any. Links in preformatted text (XEP-0393) are left
// as they are.
func stripLinkTrackers(text string) (string, bool) {
	lines := strings.Split(text, "\n")
	fenced, found := false, false
	for i, line := range lines {
		if strings.HasPrefix(line, "```") {
			fenced = !fenced
			continue
		}
		if fenced {
			continue
		}
		var b strings.Builder
		plain := 0
		for _, at := range webLinkPattern.FindAllStringIndex(line, -1) {
			before := line[:at[0]]
			if strings.Count(before, "`")%2 == 1 && strings.Contains(line[at[0]:], "`") {
				continue
			}
			link := line[at[0]:linkEnd(line, at[0], at[1])]
			if clean := stripTrackers(link); clean != link {
				b.WriteString(line[plain:at[0]])
				b.WriteString(clean)
				plain, found = at[0]+len(link), true
			}
		}
		lines[i] = b.String() + line[plain:]
	}
	if !found {
		return text, false
	}
	return strings.Join(lines, "\n"), true
}

// linkEnd is where the link in line[start:end] ends, the punctuation and
// styling of the text around it left out.
func linkEnd(line string, start, end int) int {
	for end > start {
		switch c := line[end-1]; c {
		case '.', ',', ';', ':', '!', '?', '\'', '"', '>':
		case ')', ']':
			open := map[byte]string{')': "(", ']': "["}[c]
			if link := line[start:end]; strings.Count(link, open) >= strings.Count(link, string(c)) {
				return end
			}
		case '*', '_', '~':
			// Part of the link, unless it closes what was opened before it.
			if start == 0 || line[start-1] != c {
				return end
			}
		default:
			return end
		}
		end--
	}
	return end
}

// stripTrackers is link without its trackers, the rest of it exactly as it
// was.
func stripTrackers(link string) string {
	base, fragment, hasFragment := strings.Cut(link, "#")
	base, query, ok := strings.Cut(base, "?")
	if !ok {
		return link
	}
	u, err := url.Parse(base)
	if err != nil {
		return link
	}
	host := strings.ToLower(u.Hostname())
	params := strings.Split(query, "&")
	kept := slices.DeleteFunc(slices.Clone(params), func(p string) bool {
		name, _, _ := strings.Cut(p, "=")
		return isTracker(host, name)
	})
	if len(kept) == len(params) {
		return link
	}
	if len(kept) > 0 {
		base += "?" + strings.Join(kept, "&")
	}
	if hasFragment {
		base += "#" + fragment
	}
	return base
}

func isTracker(host, name string) bool {
	name = strings.ToLower(name)
	for _, t := range linkTrackers {
		if t.host != "" && host != t.host && !strings.HasSuffix(host, "."+t.host) {
			continue
		}
		for _, p := range t.params {
			if prefix, ok := strings.CutSuffix(p, "*"); name == p || ok && strings.HasPrefix(name, prefix) {
				return true
			}
		}
	}
	return false
}

// withoutTrackers is text as it's sent: without the trackers in its links,
// with a notice if there were any, unless that's turned off.
func (m *Model) withoutTrackers(text string) (string, Cmd) {
	if m.linkTrackersKept {
		return text, nil
	}
	clean, found := stripLinkTrackers(text)
	if !found {
		return text, nil
	}
	return clean, m.showNotification("tracking removed from the link")
}
