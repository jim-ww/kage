package xmpp

import (
	"encoding/xml"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// namespaceSpecs maps every XMPP namespace kage's code uses to the spec
// defining it: a XEP's number, or an RFC as "rfc6121".
var namespaceSpecs = map[string]string{
	"http://jabber.org/protocol/caps":                   "0115",
	"http://jabber.org/protocol/chatstates":             "0085",
	"http://jabber.org/protocol/disco#info":             "0030",
	"http://jabber.org/protocol/disco#items":            "0030",
	"http://jabber.org/protocol/muc":                    "0045",
	"http://jabber.org/protocol/muc#admin":              "0045",
	"http://jabber.org/protocol/muc#owner":              "0045",
	"http://jabber.org/protocol/muc#roomconfig":         "0045",
	"http://jabber.org/protocol/muc#user":               "0045",
	"http://jabber.org/protocol/pubsub#event":           "0060",
	"http://jabber.org/protocol/pubsub#node_config":     "0060",
	"http://jabber.org/protocol/pubsub#owner":           "0060",
	"http://jabber.org/protocol/pubsub#publish-options": "0060",
	"http://jabber.org/protocol/rsm":                    "0059",
	"jabber:iq:private":                                 "0049",
	"jabber:iq:register":                                "0077",
	"jabber:iq:roster":                                  "rfc6121",
	"jabber:x:conference":                               "0249",
	"jabber:x:data":                                     "0004",
	"jabber:x:oob":                                      "0066",
	"storage:bookmarks":                                 "0048",
	"urn:ietf:rfc:5888":                                 "0338",
	"urn:xmpp:avatar:data":                              "0084",
	"urn:xmpp:avatar:metadata":                          "0084",
	"urn:xmpp:blocking":                                 "0191",
	"urn:xmpp:bookmarks:1":                              "0402",
	"urn:xmpp:carbons:2":                                "0280",
	"urn:xmpp:delay":                                    "0203",
	"urn:xmpp:extdisco:2":                               "0215",
	"urn:xmpp:fallback:0":                               "0428",
	"urn:xmpp:forward:0":                                "0297",
	"urn:xmpp:hints":                                    "0334",
	"urn:xmpp:invisible:0":                              "0186",
	"urn:xmpp:jingle:1":                                 "0166",
	"urn:xmpp:jingle:errors:1":                          "0166",
	"urn:xmpp:jingle:apps:dtls:0":                       "0320",
	"urn:xmpp:jingle:apps:grouping:0":                   "0338",
	"urn:xmpp:jingle:apps:rtp:1":                        "0167",
	"urn:xmpp:jingle:apps:rtp:audio":                    "0167",
	"urn:xmpp:jingle:apps:rtp:video":                    "0167",
	"urn:xmpp:jingle:apps:rtp:info:1":                   "0167",
	"urn:xmpp:jingle:apps:rtp:rtcp-fb:0":                "0293",
	"urn:xmpp:jingle:apps:rtp:rtp-hdrext:0":             "0294",
	"urn:xmpp:jingle:apps:rtp:ssma:0":                   "0339",
	"urn:xmpp:jingle:transports:ice-udp:1":              "0176",
	"urn:xmpp:jingle-message:0":                         "0353",
	"urn:xmpp:mam:2":                                    "0313",
	"urn:xmpp:message-correct:0":                        "0308",
	"urn:xmpp:message-retract:1":                        "0424",
	"urn:xmpp:occupant-id:0":                            "0421",
	"urn:xmpp:omemo:2":                                  "0384",
	"urn:xmpp:omemo:2:devices":                          "0384",
	"urn:xmpp:omemo:2:bundles":                          "0384",
	"eu.siacs.conversations.axolotl":                    "0384",
	"eu.siacs.conversations.axolotl.devicelist":         "0384",
	"eu.siacs.conversations.axolotl.bundles":            "0384",
	"urn:xmpp:openpgp:0":                                "0373",
	"urn:xmpp:openpgp:0:public-keys":                    "0373",
	"urn:xmpp:reactions:0":                              "0444",
	"urn:xmpp:receipts":                                 "0184",
	"urn:xmpp:reply:0":                                  "0461",
	"urn:xmpp:sid:0":                                    "0359",
	"urn:xmpp:time":                                     "0202",
}

// namespacelessSpecs are what kage.doap lists that no namespace in kage's
// own code shows: they have none, or mellium speaks them for us.
var namespacelessSpecs = []string{
	"rfc6120", "rfc7622",
	"rfc6121", // roster, through mellium's roster package
	"0191",    // blocking, through mellium's blocklist package
	"0410",    // MUC self-ping, through mellium's ping package
	"0082",    // date and time formats
	"0147",    // xmpp: URIs
	"0163",    // PEP: plain pubsub to our own JID
	"0199",    // ping, through mellium's ping package
	"0363",    // HTTP upload, through mellium's upload package
	"0393",    // message styling, markup in the body
	"0426",    // character counting
	"0453",    // kage.doap itself
	"0454",    // aesgcm:// URLs
}

// nsLiteral matches an XMPP namespace in a Go string literal, up to a space
// (an encoding/xml tag's element name), a '+' (a +notify feature) or the
// literal's end.
var nsLiteral = regexp.MustCompile(`"((?:urn:xmpp:|http://jabber\.org/protocol/|jabber:(?:iq|x):|storage:|urn:ietf:rfc:|eu\.siacs\.conversations\.axolotl)[^" +]*)`)

type doapProject struct {
	Implements []struct {
		Resource string `xml:"http://www.w3.org/1999/02/22-rdf-syntax-ns# resource,attr"`
		XEP      struct {
			XEP struct {
				Resource string `xml:"http://www.w3.org/1999/02/22-rdf-syntax-ns# resource,attr"`
			} `xml:"https://linkmauve.fr/ns/xmpp-doap# xep"`
			Status  string `xml:"https://linkmauve.fr/ns/xmpp-doap# status"`
			Version string `xml:"https://linkmauve.fr/ns/xmpp-doap# version"`
			Note    string `xml:"https://linkmauve.fr/ns/xmpp-doap# note"`
		} `xml:"https://linkmauve.fr/ns/xmpp-doap# SupportedXep"`
	} `xml:"http://usefulinc.com/ns/doap# implements"`
}

var (
	doapXEP = regexp.MustCompile(`^https://xmpp\.org/extensions/xep-(\d{4})\.html$`)
	doapRFC = regexp.MustCompile(`^https://xmpp\.org/rfcs/(rfc\d+)\.html$`)
)

// doapEntry is one spec kage.doap lists.
type doapEntry struct{ status, version, note string }

// readDOAP reads ../kage.doap's specs, keyed like namespaceSpecs' values.
func readDOAP(t *testing.T) map[string]doapEntry {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "kage.doap"))
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Project doapProject `xml:"http://usefulinc.com/ns/doap# Project"`
	}
	if err := xml.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("kage.doap: %v", err)
	}
	specs := map[string]doapEntry{}
	for _, im := range doc.Project.Implements {
		if m := doapRFC.FindStringSubmatch(im.Resource); m != nil {
			specs[m[1]] = doapEntry{status: "complete"}
			continue
		}
		x := im.XEP
		m := doapXEP.FindStringSubmatch(x.XEP.Resource)
		if m == nil {
			t.Errorf("kage.doap: <implements> is neither an RFC nor a XEP: %+v", im)
			continue
		}
		if _, dup := specs[m[1]]; dup {
			t.Errorf("kage.doap: XEP-%s listed twice", m[1])
		}
		specs[m[1]] = doapEntry{status: x.Status, version: x.Version, note: strings.TrimSpace(x.Note)}
	}
	return specs
}

// TestDOAPCoversCode checks kage.doap against the code: every namespace
// the code uses (advertised disco features included) belongs to a spec it
// lists, and every spec it lists as implemented is used.
func TestDOAPCoversCode(t *testing.T) {
	specs := readDOAP(t)

	used := map[string]bool{}
	err := filepath.WalkDir("..", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != ".." && strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, m := range nsLiteral.FindAllStringSubmatch(string(src), -1) {
			ns := strings.TrimSuffix(m[1], ":") // PEP node prefixes: "...bundles:"+id
			spec, ok := namespaceSpecs[ns]
			if !ok {
				t.Errorf("%s: namespace %q is in no spec: add it to namespaceSpecs and its spec to kage.doap", path, ns)
				continue
			}
			used[spec] = true
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range discoFeatures {
		f = strings.TrimSuffix(f, "+notify")
		if spec, ok := namespaceSpecs[f]; ok {
			used[spec] = true
		} else {
			t.Errorf("advertised feature %q is in no spec: add it to namespaceSpecs", f)
		}
	}
	for _, s := range namespacelessSpecs {
		used[s] = true
	}

	for spec := range used {
		if _, ok := specs[spec]; !ok {
			t.Errorf("kage.doap doesn't list %s, which the code uses", specName(spec))
		}
	}
	for spec, e := range specs {
		implemented := e.status == "complete" || e.status == "partial"
		if implemented && !used[spec] {
			t.Errorf("kage.doap lists %s as %s, but no code uses it", specName(spec), e.status)
		}
	}
}

// TestDOAPEntries checks each kage.doap entry follows its own rules: a
// known status, and an unaudited one (no version) never claims complete
// and says it isn't audited.
func TestDOAPEntries(t *testing.T) {
	for spec, e := range readDOAP(t) {
		switch e.status {
		case "complete", "partial", "planned", "deprecated", "removed", "wontfix":
		default:
			t.Errorf("%s: unknown status %q", specName(spec), e.status)
		}
		if strings.HasPrefix(spec, "rfc") {
			continue
		}
		if e.version == "" {
			if e.status == "complete" {
				t.Errorf("%s: complete without the version it was audited against", specName(spec))
			}
			if e.status == "partial" && !strings.Contains(strings.ToLower(e.note), "audited") {
				t.Errorf("%s: no version, and the note doesn't say how far it's audited", specName(spec))
			}
		}
		if e.status == "partial" && e.note == "" {
			t.Errorf("%s: partial without a note saying what's missing", specName(spec))
		}
	}
}

func specName(spec string) string {
	if strings.HasPrefix(spec, "rfc") {
		return strings.ToUpper(spec[:3]) + " " + spec[3:]
	}
	return "XEP-" + spec
}
