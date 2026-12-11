package xmpp

import (
	"encoding/xml"
	"strings"
	"testing"
)

// TestEMEOnOmemoMessages checks every OMEMO message says what it's
// encrypted with, without a name for the listed ones (XEP-0380 §3.2).
func TestEMEOnOmemoMessages(t *testing.T) {
	for name, tc := range map[string]struct {
		opts SendOptions
		want string
	}{
		"omemo 2": {SendOptions{Encrypted: &OmemoEncryptedElem{}}, `<encryption xmlns="urn:xmpp:eme:0" namespace="urn:xmpp:omemo:2"></encryption>`},
		"legacy":  {SendOptions{EncryptedV1: &OmemoEncryptedElemV1{}}, `<encryption xmlns="urn:xmpp:eme:0" namespace="eu.siacs.conversations.axolotl"></encryption>`},
		"plain":   {SendOptions{}, ""},
	} {
		msg, err := newMessage("bob@example.test", "hi", tc.opts)
		if err != nil {
			t.Fatal(err)
		}
		out, _ := xml.Marshal(msg)
		if tc.want == "" {
			if strings.Contains(string(out), emeNS) {
				t.Errorf("%s: has an EME element:\n%s", name, out)
			}
		} else if !strings.Contains(string(out), tc.want) {
			t.Errorf("%s: lacks %s:\n%s", name, tc.want, out)
		}
	}
}

// TestUnreadableEncryption checks a message encrypted with something kage
// can't decrypt is reported as such by its listed name, else its own, and
// one without a body still comes through (XEP-0380 §4).
func TestUnreadableEncryption(t *testing.T) {
	for _, tc := range []struct {
		name, payload, want string
	}{
		{"otr", `<body>?OTR?v23?...</body><encryption xmlns="urn:xmpp:eme:0" namespace="urn:xmpp:otr:0" name="Something"/>`, "OTR"},
		{"ox without body", `<openpgp xmlns="urn:xmpp:openpgp:0">...</openpgp><encryption xmlns="urn:xmpp:eme:0" namespace="urn:xmpp:openpgp:0"/>`, "OpenPGP for XMPP"},
		{"unlisted", `<body>x</body><encryption xmlns="urn:xmpp:eme:0" namespace="urn:example:crypt" name="Crypt"/>`, "Crypt"},
		{"unlisted unnamed", `<body>x</body><encryption xmlns="urn:xmpp:eme:0" namespace="urn:example:crypt"/>`, "urn:example:crypt"},
		{"omemo 2 tag only", `<body>x</body><encryption xmlns="urn:xmpp:eme:0" namespace="urn:xmpp:omemo:2"/>`, ""},
		{"none", `<body>x</body>`, ""},
	} {
		_, events := serveMessage(t, `<message xmlns="jabber:client" from="bob@example.test/pc" to="alice@example.test/laptop" type="chat" id="m1">`+tc.payload+`</message>`)
		msgs := messages(events)
		if len(msgs) != 1 {
			t.Errorf("%s: %d messages, want 1", tc.name, len(msgs))
			continue
		}
		if msgs[0].Unreadable != tc.want {
			t.Errorf("%s: Unreadable = %q, want %q", tc.name, msgs[0].Unreadable, tc.want)
		}
	}
}
