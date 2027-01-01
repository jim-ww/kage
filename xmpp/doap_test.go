package xmpp

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/jim-ww/kage/doap"
)

// namespaceSpecs maps every XMPP namespace kage's code uses to the spec
// defining it: a XEP's number, or an RFC as "rfc6121".
var namespaceSpecs = map[string]string{
	"http://jabber.org/protocol/caps":                   "0115",
	"http://jabber.org/protocol/chatstates":             "0085",
	"http://jabber.org/protocol/disco#info":             "0030",
	"http://jabber.org/protocol/disco#items":            "0030",
	"http://jabber.org/protocol/ibb":                    "0047",
	"http://jabber.org/protocol/muc":                    "0045",
	"http://jabber.org/protocol/muc#admin":              "0045",
	"http://jabber.org/protocol/muc#owner":              "0045",
	"http://jabber.org/protocol/muc#request":            "0045",
	"http://jabber.org/protocol/muc#register":           "0045",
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
	"urn:xmpp:bob":                                      "0231",
	"urn:xmpp:media-element":                            "0221",
	"urn:xmpp:avatar:data":                              "0084",
	"urn:xmpp:avatar:metadata":                          "0084",
	"urn:xmpp:blocking":                                 "0191",
	"urn:xmpp:blocking:errors":                          "0191",
	"urn:xmpp:bookmarks:1":                              "0402",
	"urn:xmpp:carbons:2":                                "0280",
	"urn:xmpp:delay":                                    "0203",
	"urn:xmpp:extdisco:2":                               "0215",
	"urn:xmpp:fallback:0":                               "0428",
	"urn:xmpp:styling:0":                                "0393",
	"urn:xmpp:forward:0":                                "0297",
	"urn:xmpp:hash-function-text-names":                 "0300",
	"urn:xmpp:hashes:2":                                 "0300",
	"urn:xmpp:hints":                                    "0334",
	"urn:xmpp:invisible:1":                              "0186",
	"urn:xmpp:jingle:1":                                 "0166",
	"urn:xmpp:jingle:errors:1":                          "0166",
	"urn:xmpp:jingle:apps:dtls:0":                       "0320",
	"urn:xmpp:jingle:apps:file-transfer:5":              "0234",
	"urn:xmpp:jingle:jet:0":                             "0391",
	"urn:xmpp:jingle:jet-omemo:0":                       "0396",
	"urn:xmpp:ciphers:aes-128-gcm-nopadding:0":          "0391",
	"urn:xmpp:ciphers":                                  "0391",
	"urn:xmpp:jingle:apps:grouping:0":                   "0338",
	"urn:xmpp:jingle:apps:rtp:1":                        "0167",
	"urn:xmpp:jingle:apps:rtp:audio":                    "0167",
	"urn:xmpp:jingle:apps:rtp:video":                    "0167",
	"urn:xmpp:jingle:apps:rtp:info:1":                   "0167",
	"urn:xmpp:jingle:apps:rtp:rtcp-fb:0":                "0293",
	"urn:xmpp:jingle:apps:rtp:rtp-hdrext:0":             "0294",
	"urn:xmpp:jingle:apps:rtp:ssma:0":                   "0339",
	"urn:xmpp:jingle:transports:dtls-sctp:1":            "0343",
	"urn:xmpp:jingle:transports:ibb:1":                  "0261",
	"urn:xmpp:jingle:transports:ice-udp:1":              "0176",
	"urn:xmpp:jingle-message:0":                         "0353",
	"urn:xmpp:mam:2":                                    "0313",
	"urn:xmpp:message-correct:0":                        "0308",
	"urn:xmpp:message-retract:1":                        "0424",
	"urn:xmpp:message-moderate:1":                       "0425",
	"urn:xmpp:occupant-id:0":                            "0421",
	"urn:xmpp:omemo:2":                                  "0384",
	"urn:xmpp:sce:1":                                    "0420",
	"urn:xmpp:eme:0":                                    "0380",
	// Only named, as XEP-0380 lists them.
	"urn:xmpp:otr:0":                            "0380",
	"jabber:x:encrypted":                        "0380",
	"urn:xmpp:omemo:1":                          "0380",
	"urn:xmpp:omemo:2:devices":                  "0384",
	"urn:xmpp:omemo:2:bundles":                  "0384",
	"eu.siacs.conversations.axolotl":            "0384",
	"eu.siacs.conversations.axolotl.devicelist": "0384",
	"eu.siacs.conversations.axolotl.bundles":    "0384",
	"urn:xmpp:openpgp:0":                        "0373",
	"urn:xmpp:openpgp:0:public-keys":            "0373",
	"urn:xmpp:openpgp:im:0":                     "0374",
	"urn:xmpp:reactions:0":                      "0444",
	"urn:xmpp:reactions:0:restrictions":         "0444",
	"urn:xmpp:receipts":                         "0184",
	"urn:xmpp:reply:0":                          "0461",
	"urn:xmpp:sid:0":                            "0359",
	"urn:xmpp:time":                             "0202",
	"urn:xmpp:csi:0":                            "0352",
	"urn:xmpp:ping":                             "0199",
	"urn:xmpp:sm:3":                             "0198",
	"urn:xmpp:stream-limits:0":                  "0478",
}

// namespacelessSpecs are what kage.doap lists that no namespace in kage's
// own code shows: they have none, or mellium speaks them for us.
var namespacelessSpecs = []string{
	"0158", // CAPTCHAs, within a registration form
	"rfc6120", "rfc7622",
	"rfc7590", // TLS, through mellium's StartTLS and dialer
	"rfc6121", // roster, through mellium's roster package
	"0191",    // blocking, through mellium's blocklist package
	"0410",    // MUC self-ping, through mellium's ping package
	"0054",    // vcard-temp, a namespace without a prefix nsLiteral knows
	"0082",    // date and time formats
	"0153",    // vCard avatars: vcard-temp:x:update, a prefix nsLiteral doesn't know
	"0398",    // avatar conversion: the server's, kage only reads vCard photos
	"0147",    // xmpp: URIs
	"0163",    // PEP: plain pubsub to our own JID
	"0199",    // ping, through mellium's ping package
	"0245",    // /me, read from the body
	"0223",    // private PEP nodes: bookmarks' publish-options
	"0363",    // HTTP upload, through mellium's upload package
	"0368",    // direct TLS, through mellium's dialer
	"0426",    // character counting
	"0453",    // kage.doap itself
	"0454",    // aesgcm:// URLs
}

// nsLiteral matches an XMPP namespace in a Go string literal, up to a space
// (an encoding/xml tag's element name), a '+' (a +notify feature) or the
// literal's end.
var nsLiteral = regexp.MustCompile(`"((?:urn:xmpp:|http://jabber\.org/protocol/|jabber:(?:iq|x):|storage:|urn:ietf:rfc:|eu\.siacs\.conversations\.axolotl)[^" +]*)`)

// doapEntry is one spec kage.doap lists.
type doapEntry struct{ status, version, note string }

// readDOAP reads ../kage.doap's specs, keyed like namespaceSpecs' values.
func readDOAP(t *testing.T) map[string]doapEntry {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "kage.doap"))
	if err != nil {
		t.Fatal(err)
	}
	list, err := doap.Parse(raw)
	if err != nil {
		t.Fatalf("kage.doap: %v", err)
	}
	specs := map[string]doapEntry{}
	for _, s := range list {
		key := s.Number()
		if !s.IsXEP() {
			key = "rfc" + key
		}
		specs[key] = doapEntry{status: s.Status, version: s.Version, note: s.Note}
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
		if strings.HasPrefix(f, "urn:xmpp:hash-function-text-names:") {
			f = "urn:xmpp:hash-function-text-names"
		}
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
		implemented := e.status == "complete" || e.status == "partial" || strings.HasPrefix(spec, "rfc")
		if implemented && !used[spec] {
			t.Errorf("kage.doap lists %s, but no code uses it", specName(spec))
		}
	}
}

// TestDOAPEntries checks each kage.doap entry follows its own rules: an
// unaudited one (no version) never claims complete
// and says it isn't audited.
func TestDOAPEntries(t *testing.T) {
	for spec, e := range readDOAP(t) {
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
