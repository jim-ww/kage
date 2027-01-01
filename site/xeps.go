package site

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/jim-ww/kage/doap"
)

// Spec is a spec kage implements, for the XEP support page.
type Spec struct {
	doap.Spec
	Title string
}

// specTitles names the specs kage.doap lists, which it gives only by URL.
var specTitles = map[string]string{
	"RFC 6120": "XMPP Core",
	"RFC 6121": "XMPP Instant Messaging and Presence",
	"RFC 7590": "Use of TLS in XMPP",
	"RFC 7622": "XMPP Address Format",
	"XEP-0004": "Data Forms",
	"XEP-0030": "Service Discovery",
	"XEP-0045": "Multi-User Chat",
	"XEP-0047": "In-Band Bytestreams",
	"XEP-0048": "Bookmarks",
	"XEP-0049": "Private XML Storage",
	"XEP-0054": "vcard-temp",
	"XEP-0059": "Result Set Management",
	"XEP-0060": "Publish-Subscribe",
	"XEP-0066": "Out of Band Data",
	"XEP-0077": "In-Band Registration",
	"XEP-0082": "XMPP Date and Time Profiles",
	"XEP-0084": "User Avatar",
	"XEP-0085": "Chat State Notifications",
	"XEP-0115": "Entity Capabilities",
	"XEP-0147": "XMPP URI Scheme Query Components",
	"XEP-0153": "vCard-Based Avatars",
	"XEP-0158": "CAPTCHA Forms",
	"XEP-0163": "Personal Eventing Protocol",
	"XEP-0166": "Jingle",
	"XEP-0167": "Jingle RTP Sessions",
	"XEP-0176": "Jingle ICE-UDP Transport Method",
	"XEP-0184": "Message Delivery Receipts",
	"XEP-0186": "Invisible Command",
	"XEP-0191": "Blocking Command",
	"XEP-0198": "Stream Management",
	"XEP-0199": "XMPP Ping",
	"XEP-0202": "Entity Time",
	"XEP-0203": "Delayed Delivery",
	"XEP-0215": "External Service Discovery",
	"XEP-0221": "Data Forms Media Element",
	"XEP-0223": "Persistent Storage of Private Data via PubSub",
	"XEP-0231": "Bits of Binary",
	"XEP-0234": "Jingle File Transfer",
	"XEP-0245": "The /me Command",
	"XEP-0249": "Direct MUC Invitations",
	"XEP-0261": "Jingle In-Band Bytestreams Transport Method",
	"XEP-0280": "Message Carbons",
	"XEP-0293": "Jingle RTP Feedback Negotiation",
	"XEP-0294": "Jingle RTP Header Extensions Negotiation",
	"XEP-0297": "Stanza Forwarding",
	"XEP-0300": "Use of Cryptographic Hash Functions in XMPP",
	"XEP-0308": "Last Message Correction",
	"XEP-0313": "Message Archive Management",
	"XEP-0320": "Use of DTLS-SRTP in Jingle Sessions",
	"XEP-0334": "Message Processing Hints",
	"XEP-0338": "Jingle Grouping Framework",
	"XEP-0339": "Source-Specific Media Attributes in Jingle",
	"XEP-0343": "Signaling WebRTC datachannels in Jingle",
	"XEP-0352": "Client State Indication",
	"XEP-0353": "Jingle Message Initiation",
	"XEP-0357": "Push Notifications",
	"XEP-0359": "Unique and Stable Stanza IDs",
	"XEP-0363": "HTTP File Upload",
	"XEP-0368": "SRV records for XMPP over TLS",
	"XEP-0373": "OpenPGP for XMPP",
	"XEP-0374": "OpenPGP for XMPP Instant Messaging",
	"XEP-0380": "Explicit Message Encryption",
	"XEP-0384": "OMEMO Encryption",
	"XEP-0391": "Jingle Encrypted Transports",
	"XEP-0393": "Message Styling",
	"XEP-0396": "Jingle Encrypted Transports - OMEMO",
	"XEP-0398": "User Avatar to vCard-Based Avatars Conversion",
	"XEP-0402": "PEP Native Bookmarks",
	"XEP-0420": "Stanza Content Encryption",
	"XEP-0410": "MUC Self-Ping",
	"XEP-0421": "Occupant identifiers for semi-anonymous MUCs",
	"XEP-0424": "Message Retraction",
	"XEP-0425": "Moderated Message Retraction",
	"XEP-0426": "Character counting in message bodies",
	"XEP-0428": "Fallback Indication",
	"XEP-0444": "Message Reactions",
	"XEP-0453": "DOAP usage in XMPP",
	"XEP-0454": "OMEMO Media sharing",
	"XEP-0461": "Message Replies",
	"XEP-0478": "Stream Limits Advertisement",
}

// specs reads src's kage.doap.
func specs(src string) ([]Spec, error) {
	raw, err := os.ReadFile(filepath.Join(src, "kage.doap"))
	if err != nil {
		return nil, err
	}
	list, err := doap.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("kage.doap: %w", err)
	}
	out := make([]Spec, len(list))
	for i, s := range list {
		title, ok := specTitles[s.ID]
		if !ok {
			return nil, fmt.Errorf("kage.doap: no title for %s in site's specTitles", s.ID)
		}
		out[i] = Spec{Spec: s, Title: title}
	}
	return out, nil
}
