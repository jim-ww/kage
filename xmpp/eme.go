package xmpp

// XEP-0380 (Explicit Message Encryption): what a message is encrypted with,
// so a client that can't read it says so instead of showing its fallback.
const emeNS = "urn:xmpp:eme:0"

// emeNames are the names of the encryptions XEP-0380 §3.2 lists, which a
// message's own 'name' doesn't override.
var emeNames = map[string]string{
	"urn:xmpp:otr:0":                 "OTR",
	"jabber:x:encrypted":             "Legacy OpenPGP",
	"urn:xmpp:openpgp:0":             "OpenPGP for XMPP",
	"eu.siacs.conversations.axolotl": "OMEMO",
	"urn:xmpp:omemo:1":               "OMEMO 1",
	omemoNS:                          "OMEMO 2",
}

type emeElem struct {
	Namespace string `xml:"namespace,attr"`
	Name      string `xml:"name,attr,omitempty"`
}

// unreadable is the name of the encryption e says its message is encrypted
// with if kage can't decrypt it, "" if it can or there's no e.
func (e *emeElem) unreadable() string {
	if e == nil || e.Namespace == omemoNS || e.Namespace == omemoV1NS {
		return ""
	}
	if name := emeNames[e.Namespace]; name != "" {
		return name
	}
	if e.Name != "" {
		return e.Name
	}
	return e.Namespace
}
