package xmpp

import (
	"bytes"
	"crypto/rand"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math/big"
	"strings"
	"time"

	"mellium.im/xmpp/jid"
)

// XEP-0420 (Stanza Content Encryption): what OMEMO 2 encrypts is an
// <envelope/> holding the message's content and affixes that tie it to its
// sender and recipient (XEP-0384 §5.5.1).
const sceNS = "urn:xmpp:sce:1"

const (
	// rpadMin is the length content and padding are brought up to before
	// rpadExtra more random characters at most are added (XEP-0420 §4).
	rpadMin   = 64
	rpadExtra = 200
	// envelopeTimeMargin is how far an envelope's <time/> may be from when
	// its message says it was sent, allowing for clocks that are off.
	envelopeTimeMargin = time.Hour
)

type envelopeElem struct {
	XMLName xml.Name `xml:"urn:xmpp:sce:1 envelope"`
	Content struct {
		Body      *string        `xml:"jabber:client body"`
		Reply     *replyElem     `xml:"urn:xmpp:reply:0 reply"`
		Fallbacks []fallbackElem `xml:"urn:xmpp:fallback:0 fallback"`
		Replace   *replaceElem   `xml:"urn:xmpp:message-correct:0 replace"`
		Unstyled  *struct{}      `xml:"urn:xmpp:styling:0 unstyled"`
		OptOut    *optOutElem    `xml:"urn:xmpp:omemo:2 opt-out"`
	} `xml:"urn:xmpp:sce:1 content"`
	Rpad string     `xml:"urn:xmpp:sce:1 rpad"`
	Time *stampAttr `xml:"urn:xmpp:sce:1 time"`
	From *jidAttr   `xml:"urn:xmpp:sce:1 from"`
	To   *jidAttr   `xml:"urn:xmpp:sce:1 to"`
}

// optOutElem is an OMEMO 2 sender asking to get plain text instead
// (XEP-0384 §5.7).
type optOutElem struct {
	Reason string `xml:"urn:xmpp:omemo:2 reason"`
}

type jidAttr struct {
	JID string `xml:"jid,attr"`
}

type stampAttr struct {
	Stamp string `xml:"stamp,attr"`
}

// EnvelopeContent is what kage puts in an envelope's content and reads
// out of it: the body and what's sensitive about it.
type EnvelopeContent struct {
	Body string
	// ReplyToID and ReplyTo are the message this replies to and its
	// sender (XEP-0461); ReplyFallback is how many code points of Body
	// quote it.
	ReplyToID, ReplyTo string
	ReplyFallback      int
	// ReplaceID is the message this corrects (XEP-0308).
	ReplaceID string
	// Unstyled is set when the sender asks for Body not to be styled
	// (XEP-0393 §7).
	Unstyled bool
	// OptOut is set when the sender asks to get plain text instead of
	// OMEMO messages, for OptOutReason, maybe empty (XEP-0384 §5.7).
	OptOut       bool
	OptOutReason string
}

// SealEnvelope is the envelope an OMEMO 2 message from from to to
// encrypts: content, padded with rpad, and from and to as affixes
// (XEP-0384 §5.5.1). Empty content makes an envelope with empty content.
func SealEnvelope(content EnvelopeContent, from, to string) ([]byte, error) {
	var e envelopeElem
	if content.Body != "" {
		e.Content.Body = &content.Body
	}
	if content.ReplyToID != "" {
		e.Content.Reply = &replyElem{To: content.ReplyTo, ID: content.ReplyToID}
		if content.ReplyFallback > 0 {
			end := content.ReplyFallback
			e.Content.Fallbacks = []fallbackElem{{For: replyNS, Bodies: []fallbackBodyElem{{End: &end}}}}
		}
	}
	if content.ReplaceID != "" {
		e.Content.Replace = &replaceElem{ID: content.ReplaceID}
	}
	if content.OptOut {
		e.Content.OptOut = &optOutElem{Reason: content.OptOutReason}
	}
	pad, err := randomPadding(len(content.Body))
	if err != nil {
		return nil, err
	}
	e.Rpad = pad
	e.From = &jidAttr{JID: bare(from)}
	e.To = &jidAttr{JID: bare(to)}
	return xml.Marshal(e)
}

// EnvelopeCheck is what a received envelope's affixes must agree with:
// the message's sender, its recipient, whether it came through a room and
// when it says it was sent.
type EnvelopeCheck struct {
	From, To  string
	Groupchat bool
	SentAt    time.Time
}

// OpenEnvelope reads a decrypted OMEMO 2 payload's content, its body
// without a reply's fallback quote, "" for an envelope without one. An
// error is a payload that isn't an envelope, or one whose affixes don't
// agree with check: one sent through a room has to name it in <to/>
// (XEP-0384 §5.5.1, XEP-0420 §4). Only what EnvelopeContent holds is read
// of the content, so whatever a server should see (hints, stanza-ids,
// addresses) never comes out of it.
func OpenEnvelope(payload []byte, check EnvelopeCheck) (EnvelopeContent, error) {
	var e envelopeElem
	d := xml.NewDecoder(bytes.NewReader(payload))
	if err := d.Decode(&e); err != nil {
		return EnvelopeContent{}, fmt.Errorf("not an SCE envelope: %w", err)
	}
	for {
		tok, err := d.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return EnvelopeContent{}, fmt.Errorf("not an SCE envelope: %w", err)
		}
		if cd, ok := tok.(xml.CharData); !ok || len(bytes.TrimSpace(cd)) != 0 {
			return EnvelopeContent{}, errors.New("not an SCE envelope: something follows it")
		}
	}
	if e.From != nil && !sameBare(e.From.JID, check.From) {
		return EnvelopeContent{}, fmt.Errorf("its envelope says it's from %s", e.From.JID)
	}
	switch {
	case e.To != nil && !sameBare(e.To.JID, check.To):
		return EnvelopeContent{}, fmt.Errorf("its envelope says it's for %s", e.To.JID)
	case e.To == nil && check.Groupchat:
		return EnvelopeContent{}, errors.New("its envelope doesn't name the room")
	}
	if e.Time != nil {
		stamp, err := time.Parse(time.RFC3339, e.Time.Stamp)
		if err != nil {
			return EnvelopeContent{}, fmt.Errorf("its envelope's time %q isn't a time", e.Time.Stamp)
		}
		if d := stamp.Sub(check.SentAt); d > envelopeTimeMargin || d < -envelopeTimeMargin {
			return EnvelopeContent{}, fmt.Errorf("its envelope's time %s isn't when it was sent", stamp.UTC().Format(time.RFC3339))
		}
	}
	var content EnvelopeContent
	if e.Content.Body != nil {
		content.Body = *e.Content.Body
	}
	if r := e.Content.Reply; r != nil && r.ID != "" {
		content.ReplyToID, content.ReplyTo = r.ID, r.To
		content.Body = stripReplyFallback(content.Body, e.Content.Fallbacks)
	}
	if e.Content.Replace != nil {
		content.ReplaceID = e.Content.Replace.ID
	}
	content.Unstyled = e.Content.Unstyled != nil
	if o := e.Content.OptOut; o != nil {
		content.OptOut, content.OptOutReason = true, strings.Join(strings.Fields(o.Reason), " ")
	}
	return content, nil
}

// randomPadding is an rpad for content n bytes long.
func randomPadding(n int) (string, error) {
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"
	extra, err := rand.Int(rand.Reader, big.NewInt(rpadExtra+1))
	if err != nil {
		return "", err
	}
	size := max(rpadMin-n, 0) + int(extra.Int64())
	raw := make([]byte, size)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	for i, b := range raw {
		raw[i] = alphabet[int(b)%len(alphabet)]
	}
	return string(raw), nil
}

func bare(s string) string {
	j, err := jid.Parse(s)
	if err != nil {
		return s
	}
	return j.Bare().String()
}

func sameBare(a, b string) bool {
	ja, errA := jid.Parse(a)
	jb, errB := jid.Parse(b)
	return errA == nil && errB == nil && ja.Bare().Equal(jb.Bare())
}
