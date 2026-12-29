package xmpp

import (
	"encoding/xml"
	"log/slog"
	"sync"
	"time"

	"mellium.im/xmlstream"
	"mellium.im/xmpp/stanza"
)

// jingleErrorsNS is XEP-0166's namespace for Jingle-specific error
// conditions.
const jingleErrorsNS = "urn:xmpp:jingle:errors:1"

// rtpInfoNS is XEP-0167's session-info payloads.
const rtpInfoNS = "urn:xmpp:jingle:apps:rtp:info:1"

// knownRTPInfo are the XEP-0167 informational messages a session-info can
// carry that we understand (even if all some of them need is an ack).
var knownRTPInfo = map[string]bool{"active": true, "hold": true, "unhold": true, "mute": true, "unmute": true, "ringing": true}

// JingleVerdict is how an incoming Jingle IQ is answered (XEP-0166 §10).
type JingleVerdict int

const (
	// JingleOK acknowledges it and hands it on as a JingleEvent.
	JingleOK JingleVerdict = iota
	// JingleUnknownSession: no session of that sid with that sender.
	JingleUnknownSession
	// JingleOutOfOrder: the action can't happen at this point of the
	// session.
	JingleOutOfOrder
	// JingleServiceUnavailable: a session-initiate we won't take from its
	// sender, refused as if there were no Jingle here (XEP-0166 §6.3.2),
	// which keeps from telling them we're online.
	JingleServiceUnavailable
	// JingleBadRequest: it contradicts the session, such as a content-add
	// of a content the session has already (XEP-0338 §2.1).
	JingleBadRequest
	// JingleTieBreak: a session-initiate that crossed ours, which stands
	// (XEP-0166 §7.2.16).
	JingleTieBreak
)

// SetJingleCheck sets what decides how each incoming Jingle IQ is answered,
// before anything acts on it; unset, every one is acknowledged. It runs on
// the stream's read loop, so must not block.
func (c *Client) SetJingleCheck(check func(from string, jingle JingleIQ) JingleVerdict) {
	c.jingleMu.Lock()
	c.jingleCheck = check
	c.jingleMu.Unlock()
}

func (c *Client) jingleVerdict(from string, jingle JingleIQ) JingleVerdict {
	c.jingleMu.Lock()
	check := c.jingleCheck
	c.jingleMu.Unlock()
	if check == nil {
		return JingleOK
	}
	return check(from, jingle)
}

// unsupportedInfo reports whether a session-info carries a payload we
// don't understand. One with none is a ping, acknowledged.
func unsupportedInfo(jingle JingleIQ) bool {
	for _, o := range jingle.Other {
		if o.XMLName.Space != rtpInfoNS || !knownRTPInfo[o.XMLName.Local] {
			return true
		}
	}
	return false
}

// jingleErrorReply is iq's error answer: a stanza error condition, plus a
// XEP-0166 one if jingleCond isn't "".
func jingleErrorReply(iq stanza.IQ, typ stanza.ErrorType, cond stanza.Condition, jingleCond string) xml.TokenReader {
	var app xml.TokenReader
	if jingleCond != "" {
		app = xmlstream.Wrap(nil, xml.StartElement{Name: xml.Name{Space: jingleErrorsNS, Local: jingleCond}})
	}
	iq.Type = stanza.ErrorIQ
	iq.From, iq.To = iq.To, iq.From
	return iq.Wrap(stanza.Error{Type: typ, Condition: cond}.Wrap(app))
}

// JingleErrorEvent is an error answer to a Jingle IQ we sent: the peer (or
// its server) refused it. Condition is the stanza error condition,
// JingleCondition XEP-0166's, if it gave one (e.g. "unknown-session").
type JingleErrorEvent struct {
	From            string
	SID             string
	Action          string
	Condition       string
	JingleCondition string
}

func (JingleErrorEvent) isEvent() {}

// sentJingle is a Jingle IQ we sent, awaiting its answer.
type sentJingle struct {
	to, sid, action string
	at              time.Time
}

// sentJingleTTL is how long an unanswered Jingle IQ is remembered.
const sentJingleTTL = 2 * time.Minute

// jingleState is the Client's Jingle bookkeeping, jingleMu guarding the
// rest.
type jingleState struct {
	jingleMu    sync.Mutex
	jingleCheck func(from string, jingle JingleIQ) JingleVerdict
	jingleSent  map[string]sentJingle
}

// rememberJingle records the Jingle IQ id sent, so its answer can be told
// apart, and forgets those long unanswered.
func (c *Client) rememberJingle(id, to string, jingle JingleIQ) {
	now := time.Now()
	c.jingleMu.Lock()
	defer c.jingleMu.Unlock()
	if c.jingleSent == nil {
		c.jingleSent = map[string]sentJingle{}
	}
	for k, s := range c.jingleSent {
		if now.Sub(s.at) > sentJingleTTL {
			delete(c.jingleSent, k)
		}
	}
	c.jingleSent[id] = sentJingle{to: to, sid: jingle.SID, action: jingle.Action, at: now}
}

// iqErrorElem is an error IQ's <error/>, conditions as found.
type iqErrorElem struct {
	Error struct {
		Conditions []struct {
			XMLName xml.Name
		} `xml:",any"`
	} `xml:"error"`
}

// jingleReply takes the answer to a Jingle IQ we sent, reporting whether
// iq was one: a result is just forgotten, an error becomes a
// JingleErrorEvent.
func (c *Client) jingleReply(t xml.TokenReader, start *xml.StartElement) bool {
	iq, err := stanza.NewIQ(*start)
	if err != nil || (iq.Type != stanza.ResultIQ && iq.Type != stanza.ErrorIQ) {
		return false
	}
	c.jingleMu.Lock()
	sent, ok := c.jingleSent[iq.ID]
	// Only the addressee (or its server, in its name) answers it.
	ok = ok && iq.From.String() == sent.to
	if ok {
		delete(c.jingleSent, iq.ID)
	}
	c.jingleMu.Unlock()
	if !ok {
		return false
	}
	if iq.Type == stanza.ResultIQ {
		return true
	}
	var e iqErrorElem
	_ = xml.NewTokenDecoder(t).DecodeElement(&e, start)
	ev := JingleErrorEvent{From: sent.to, SID: sent.sid, Action: sent.action}
	for _, cond := range e.Error.Conditions {
		switch cond.XMLName.Space {
		case stanza.NSError:
			if cond.XMLName.Local != "text" {
				ev.Condition = cond.XMLName.Local
			}
		case jingleErrorsNS:
			ev.JingleCondition = cond.XMLName.Local
		}
	}
	slog.Info("jingle iq refused", "action", ev.Action, "sid", ev.SID, "from", ev.From, "condition", ev.Condition, "jingle_condition", ev.JingleCondition)
	c.enqueue(ev)
	return true
}
