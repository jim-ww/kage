package xmpp

import (
	"bytes"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

// XEP-0373 (OpenPGP for XMPP) with XEP-0374's IM profile: a message's
// content goes in a <signcrypt/> element, which is signed and encrypted
// and sent base64 encoded in an <openpgp/> element.
const (
	openPGPNS = pepOpenPGPNS
	// OpenPGPIMFeature is what a client that exchanges such messages
	// advertises (XEP-0374 §2.1).
	OpenPGPIMFeature = "urn:xmpp:openpgp:im:0"
	// openPGPFallbackBody is the body of an OpenPGP message for clients
	// that can't read it (XEP-0374 §3.2).
	openPGPFallbackBody = "This message is encrypted using OpenPGP for XMPP."
)

type openPGPElem struct {
	Data string `xml:",chardata"`
}

type signcryptElem struct {
	XMLName xml.Name      `xml:"urn:xmpp:openpgp:0 signcrypt"`
	To      []jidAttr     `xml:"urn:xmpp:openpgp:0 to"`
	Time    []stampAttr   `xml:"urn:xmpp:openpgp:0 time"`
	Rpad    *string       `xml:"urn:xmpp:openpgp:0 rpad"`
	Payload []payloadElem `xml:"urn:xmpp:openpgp:0 payload"`
}

type payloadElem struct {
	Body       *string        `xml:"jabber:client body"`
	ServerBody *string        `xml:"jabber:server body"`
	Reply      *replyElem     `xml:"urn:xmpp:reply:0 reply"`
	Fallbacks  []fallbackElem `xml:"urn:xmpp:fallback:0 fallback"`
	Replace    *replaceElem   `xml:"urn:xmpp:message-correct:0 replace"`
	Unstyled   *struct{}      `xml:"urn:xmpp:styling:0 unstyled"`
}

// SealSigncrypt is the <signcrypt/> a message to "to" signs and encrypts:
// content, to's bare JID, the time and random padding (XEP-0373 §3.1).
func SealSigncrypt(content EnvelopeContent, to string) ([]byte, error) {
	var p payloadElem
	if content.Body != "" {
		p.Body = &content.Body
	}
	if content.ReplyToID != "" {
		p.Reply = &replyElem{To: content.ReplyTo, ID: content.ReplyToID}
		if content.ReplyFallback > 0 {
			end := content.ReplyFallback
			p.Fallbacks = []fallbackElem{{For: replyNS, Bodies: []fallbackBodyElem{{End: &end}}}}
		}
	}
	if content.ReplaceID != "" {
		p.Replace = &replaceElem{ID: content.ReplaceID}
	}
	pad, err := randomPadding(len(content.Body))
	if err != nil {
		return nil, err
	}
	return xml.Marshal(signcryptElem{
		To:      []jidAttr{{JID: bare(to)}},
		Time:    []stampAttr{{Stamp: time.Now().UTC().Format(time.RFC3339)}},
		Rpad:    &pad,
		Payload: []payloadElem{p},
	})
}

// SigncryptCheck is what a received <signcrypt/> must agree with: the
// message's recipient, and when it says it was sent.
type SigncryptCheck struct {
	To     string
	SentAt time.Time
}

// OpenSigncrypt reads a verified and decrypted <signcrypt/>'s payload. An
// error is one that isn't a <signcrypt/> with one <time/> and <payload/>
// and at least one <to/> (XEP-0373 §3.1), or one not for the message's
// recipient, or whose time is far from when the message was sent (§3.2).
// Only what EnvelopeContent holds is read of the payload.
func OpenSigncrypt(data []byte, check SigncryptCheck) (EnvelopeContent, error) {
	var e signcryptElem
	d := xml.NewDecoder(bytes.NewReader(data))
	if err := d.Decode(&e); err != nil {
		return EnvelopeContent{}, fmt.Errorf("not a signcrypt element: %w", err)
	}
	for {
		tok, err := d.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return EnvelopeContent{}, fmt.Errorf("not a signcrypt element: %w", err)
		}
		if cd, ok := tok.(xml.CharData); !ok || len(bytes.TrimSpace(cd)) != 0 {
			return EnvelopeContent{}, errors.New("not a signcrypt element: something follows it")
		}
	}
	if len(e.Time) != 1 || len(e.Payload) != 1 || len(e.To) == 0 {
		return EnvelopeContent{}, errors.New("its signcrypt element needs one time, one payload and a to")
	}
	addressed := false
	for _, to := range e.To {
		addressed = addressed || sameBare(to.JID, check.To)
	}
	if !addressed {
		return EnvelopeContent{}, fmt.Errorf("it's signed for %s", e.To[0].JID)
	}
	stamp, err := time.Parse(time.RFC3339, e.Time[0].Stamp)
	if err != nil {
		return EnvelopeContent{}, fmt.Errorf("its signed time %q isn't a time", e.Time[0].Stamp)
	}
	if d := stamp.Sub(check.SentAt); d > envelopeTimeMargin || d < -envelopeTimeMargin {
		return EnvelopeContent{}, fmt.Errorf("its signed time %s isn't when it was sent", stamp.UTC().Format(time.RFC3339))
	}
	p := e.Payload[0]
	var content EnvelopeContent
	switch {
	case p.Body != nil:
		content.Body = *p.Body
	case p.ServerBody != nil:
		content.Body = *p.ServerBody
	}
	if r := p.Reply; r != nil && r.ID != "" {
		content.ReplyToID, content.ReplyTo = r.ID, r.To
		content.Body = stripReplyFallback(content.Body, p.Fallbacks)
	}
	if p.Replace != nil {
		content.ReplaceID = p.Replace.ID
	}
	content.Unstyled = p.Unstyled != nil
	return content, nil
}

// decodeOpenPGP is an <openpgp/> element's OpenPGP message, nil for none
// or one that isn't base64.
func decodeOpenPGP(e *openPGPElem) []byte {
	if e == nil {
		return nil
	}
	data, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(e.Data), ""))
	if err != nil || len(data) == 0 {
		return nil
	}
	return data
}
