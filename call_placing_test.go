package main

import (
	"context"
	"encoding/xml"
	"fmt"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jim-ww/kage/call"
	"github.com/jim-ww/kage/ui"
	"github.com/jim-ww/kage/xmpp"
)

const carolPhone = carol + "/phone"

// callingCarol is fakeUser's account placing a call to carol, whose phone
// hasn't said yet what it supports: release lets it, as features.
type callingCarol struct {
	*onlineAccount
	s       *accountSession
	call    *callSession
	release chan struct{}
	placed  chan error // the CallStart's answer
}

// plainPhone is the features of a phone with Jingle alone.
var plainPhone = []string{"urn:xmpp:jingle:1", "urn:xmpp:jingle:apps:rtp:audio", "urn:xmpp:jingle:transports:ice-udp:1", "urn:xmpp:jingle:apps:dtls:0"}

func callCarol(t *testing.T, features ...string) *callingCarol {
	t.Helper()
	o := &callingCarol{onlineAccount: newOnlineAccount(t), release: make(chan struct{}), placed: make(chan error, 1)}
	info := `<query xmlns='http://jabber.org/protocol/disco#info'><identity category='client' type='phone'/>`
	for _, f := range features {
		info += `<feature var='` + f + `'/>`
	}
	// A STUN server that never answers, so candidates take long to gather.
	stun, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stun.Close() })
	o.srv.answer = func(iq fakeStanza) (string, bool) {
		if strings.Contains(iq.Inner, "urn:xmpp:extdisco:2") {
			return iq.result(fmt.Sprintf(`<services xmlns='urn:xmpp:extdisco:2'><service type='stun' host='127.0.0.1' port='%d'/></services>`,
				stun.LocalAddr().(*net.UDPAddr).Port)), true
		}
		if iq.To != carolPhone {
			return "", false
		}
		if strings.Contains(iq.Inner, "disco#info") {
			<-o.release
			return iq.result(info + `</query>`), true
		}
		return "", false
	}
	o.start(t)
	o.awaitOnline(t)
	o.srv.push(`<presence from='` + carolPhone + `' to='` + fakeUser + `/kage'/>`)
	o.s, _ = o.a.session(0)
	eventually(t, comeOnlineWait, "carol's phone is online", func() bool { return len(o.s.onlineResources(carol)) == 1 })
	go func() { o.placed <- o.a.CallAction(0, ui.CallStart{To: carol}) }()
	eventually(t, comeOnlineWait, "the call is being placed", func() bool { o.call = o.s.currentCall(); return o.call != nil })
	t.Cleanup(func() { _ = o.s.hangupCall(context.Background()) })
	return o
}

func (o *callingCarol) awaitPlaced(t *testing.T) {
	t.Helper()
	select {
	case err := <-o.placed:
		if err != nil {
			t.Errorf("placing the call: %v", err)
		}
	case <-time.After(comeOnlineWait):
		t.Fatal("the call is still being placed")
	}
}

// sentOfOurs is what carol was sent so far about the call we placed.
func (o *callingCarol) sentOfOurs(t *testing.T) []string {
	t.Helper()
	// After all there is to come.
	if _, err := o.a.Send(0, dave, "no more", ui.SendOptions{}); err != nil {
		t.Fatal(err)
	}
	var sent []string
	for {
		select {
		case m := <-o.srv.messages:
			if bareJID(m.To) == dave && strings.Contains(m.Inner, "no more") {
				return sent
			}
			if strings.Contains(m.Inner, o.call.sid) {
				sent = append(sent, m.Inner)
			}
		case <-time.After(comeOnlineWait):
			t.Fatal("the last message never came")
		}
	}
}

// TestCallGivesWayWhilePlaced: a contact calling us while we're placing a
// call to them is answered, and ours never proposed: they'd take it for the
// call moving, and end the one going on. Whichever session ID is lower.
func TestCallGivesWayWhilePlaced(t *testing.T) {
	for _, theirs := range []string{"!lowest", "~highest"} {
		t.Run(theirs, func(t *testing.T) {
			o := callCarol(t, "urn:xmpp:jingle-message:0")
			o.srv.push(`<message from='` + carolPhone + `' to='` + fakeUser + `' type='chat'><propose xmlns='urn:xmpp:jingle-message:0' id='` + theirs + `'>` +
				`<description xmlns='urn:xmpp:jingle:apps:rtp:1' media='audio'/></propose></message>`)
			o.awaitMessage(t, carol, "<proceed")
			close(o.release)
			o.awaitPlaced(t)
			if sent := o.sentOfOurs(t); len(sent) != 0 {
				t.Errorf("carol was sent %q about our call", sent)
			}
			if c := o.s.currentCall(); c == nil || c.sid != theirs || c.currentState() != callNegotiating {
				t.Errorf("the call is %+v, want carol's, answered", c)
			}
		})
	}
}

// carolCalls has carol's phone call us with Jingle alone, as session sid.
func (o *callingCarol) carolCalls(t *testing.T, sid string) {
	t.Helper()
	o.carolCallsFrom(t, carolPhone, sid)
}

func (o *callingCarol) carolCallsFrom(t *testing.T, device, sid string) {
	t.Helper()
	pc, err := call.NewPeerConnection(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	offer, err := pc.CreateOffer()
	if err != nil {
		t.Fatal(err)
	}
	contents, err := jingleContentsFromSDP(offer, true)
	if err != nil {
		t.Fatal(err)
	}
	iq, err := xml.Marshal(struct {
		XMLName xml.Name      `xml:"iq"`
		Type    string        `xml:"type,attr"`
		ID      string        `xml:"id,attr"`
		From    string        `xml:"from,attr"`
		To      string        `xml:"to,attr"`
		Jingle  xmpp.JingleIQ `xml:"urn:xmpp:jingle:1 jingle"`
	}{
		Type: "set", ID: "carols", From: device, To: fakeUser + "/kage",
		Jingle: xmpp.JingleIQ{Action: xmpp.JingleActionSessionInitiate, SID: sid, Initiator: device, Contents: contents},
	})
	if err != nil {
		t.Fatal(err)
	}
	o.srv.push(string(iq))
}

// jingleSent is the Jingle IQs carol was sent, and the errors she got.
func (o *callingCarol) jingleSent() (sent, refusals []string) {
	o.srv.mu.Lock()
	defer o.srv.mu.Unlock()
	return slices.Clone(o.srv.jingle), slices.Clone(o.srv.refusals)
}

// awaitAnsweredInstead waits until carol's call sid is answered, ours gone
// with nothing logged of it.
func (o *callingCarol) awaitAnsweredInstead(t *testing.T, sid string) {
	t.Helper()
	eventually(t, comeOnlineWait, "carol's call is answered", func() bool {
		sent, _ := o.jingleSent()
		return slices.ContainsFunc(sent, func(iq string) bool {
			return strings.Contains(iq, "session-accept") && strings.Contains(iq, sid)
		})
	})
	if c := o.s.currentCall(); c == nil || c.sid != sid {
		t.Errorf("the call is %+v, want carol's", c)
	}
	if _, refusals := o.jingleSent(); len(refusals) > 0 {
		t.Errorf("carol was refused with %q", refusals)
	}
	if history := loadHistory(context.Background(), o.s, carol, carol); len(history) > 0 {
		t.Errorf("logged %+v", history)
	}
}

// TestSessionInitiatesCrossing: of two calls with Jingle alone begun at once,
// the lower session ID's goes on (XEP-0166 §7.2.16): carol's is refused with
// a tie-break and ours rings on, or ours is taken back and hers answered.
func TestSessionInitiatesCrossing(t *testing.T) {
	t.Cleanup(call.UseNullAudio())
	begin := func(t *testing.T) *callingCarol {
		o := callCarol(t, plainPhone...)
		close(o.release)
		o.awaitPlaced(t)
		return o
	}
	t.Run("ours stands", func(t *testing.T) {
		o := begin(t)
		o.carolCalls(t, "~highest")
		eventually(t, comeOnlineWait, "carol's call is refused", func() bool { _, refusals := o.jingleSent(); return len(refusals) > 0 })
		sent, refusals := o.jingleSent()
		if len(refusals) != 1 || !strings.Contains(refusals[0], "<conflict") || !strings.Contains(refusals[0], "<tie-break") {
			t.Errorf("carol was refused with %q, want a tie-break", refusals)
		}
		if len(sent) != 1 || !strings.Contains(sent[0], "session-initiate") {
			t.Errorf("carol was sent %q, want our call alone", sent)
		}
		if c := o.s.currentCall(); c != o.call || c.currentState() != callProposing {
			t.Errorf("the call is %+v, want ours going on", c)
		}
	})
	t.Run("theirs stands", func(t *testing.T) {
		o := begin(t)
		o.carolCalls(t, "!lowest")
		o.awaitAnsweredInstead(t, "!lowest")
		sent, _ := o.jingleSent()
		if len(sent) < 2 || !strings.Contains(sent[1], "session-terminate") || !strings.Contains(sent[1], o.call.sid) || !strings.Contains(sent[1], "<cancel") {
			t.Errorf("carol was sent %q, want our session ended", sent)
		}
	})
}

// TestPlainCallOverOneNotBegun: a call with Jingle alone from who we're
// calling is answered whichever session ID is lower, when they know of no
// session of ours: it's not placed yet, or proposed to a device that knows
// no proposes, still being put together, or with another device of theirs.
func TestPlainCallOverOneNotBegun(t *testing.T) {
	t.Cleanup(call.UseNullAudio())
	for _, theirs := range []string{"!lowest", "~highest"} {
		t.Run("not placed, "+theirs, func(t *testing.T) {
			o := callCarol(t, plainPhone...)
			o.carolCalls(t, theirs)
			o.awaitAnsweredInstead(t, theirs)
			close(o.release)
			o.awaitPlaced(t)
			if sent, _ := o.jingleSent(); slices.ContainsFunc(sent, func(iq string) bool { return strings.Contains(iq, o.call.sid) }) {
				t.Errorf("carol was sent %q, want nothing of our call", sent)
			}
		})
		t.Run("not sent, "+theirs, func(t *testing.T) {
			wait := gatherWait
			t.Cleanup(func() { gatherWait = wait })
			gatherWait = comeOnlineWait / 4 // carol's answer waits as long
			o := callCarol(t, plainPhone...)
			close(o.release)
			eventually(t, comeOnlineWait, "the offer is made", func() bool {
				o.call.mu.Lock()
				defer o.call.mu.Unlock()
				return o.call.localFingerprint != ""
			})
			o.carolCalls(t, theirs)
			o.awaitAnsweredInstead(t, theirs)
			o.awaitPlaced(t)
			if sent, _ := o.jingleSent(); slices.ContainsFunc(sent, func(iq string) bool { return strings.Contains(iq, o.call.sid) }) {
				t.Errorf("carol was sent %q, want nothing of our call", sent)
			}
		})
		t.Run("another device, "+theirs, func(t *testing.T) {
			o := callCarol(t, plainPhone...)
			close(o.release)
			o.awaitPlaced(t)
			o.carolCallsFrom(t, carol+"/tablet", theirs)
			eventually(t, comeOnlineWait, "the tablet's call is taken", func() bool { c := o.s.currentCall(); return c != nil && c.sid == theirs })
			if _, refusals := o.jingleSent(); len(refusals) > 0 {
				t.Errorf("carol was refused with %q", refusals)
			}
		})
		t.Run("proposed, "+theirs, func(t *testing.T) {
			o := callCarol(t, "urn:xmpp:jingle-message:0")
			close(o.release)
			o.awaitPlaced(t)
			o.carolCalls(t, theirs)
			o.awaitAnsweredInstead(t, theirs)
			if sent := o.sentOfOurs(t); len(sent) != 2 || !strings.Contains(sent[1], "<retract") {
				t.Errorf("carol was sent %q, want our call proposed, then retracted", sent)
			}
		})
	}
}

// TestProposeOverSessionInitiate: our call with Jingle alone, given up for
// one the peer proposes, has its session ended, not a retract.
func TestProposeOverSessionInitiate(t *testing.T) {
	o := callCarol(t, plainPhone...)
	close(o.release)
	o.awaitPlaced(t)
	o.srv.push(`<message from='` + carolPhone + `' to='` + fakeUser + `' type='chat'><propose xmlns='urn:xmpp:jingle-message:0' id='!lowest'>` +
		`<description xmlns='urn:xmpp:jingle:apps:rtp:1' media='audio'/></propose></message>`)
	o.awaitMessage(t, carol, "<proceed")
	eventually(t, comeOnlineWait, "our session is ended", func() bool { sent, _ := o.jingleSent(); return len(sent) > 1 })
	if sent, _ := o.jingleSent(); len(sent) != 2 || !strings.Contains(sent[1], "session-terminate") || !strings.Contains(sent[1], o.call.sid) {
		t.Errorf("carol was sent %q, want our session ended", sent)
	}
	if sent := o.sentOfOurs(t); len(sent) != 0 {
		t.Errorf("carol was sent %q", sent)
	}
}

// TestPlainCallFromAnotherWhileCalling: someone else's call is still met as
// busy, and missed.
func TestPlainCallFromAnotherWhileCalling(t *testing.T) {
	o := callCarol(t, plainPhone...)
	close(o.release)
	o.awaitPlaced(t)
	o.call.mu.Lock()
	o.call.peer = dave
	o.call.mu.Unlock()
	o.carolCalls(t, "!lowest")
	eventually(t, comeOnlineWait, "carol's call is ended", func() bool { sent, _ := o.jingleSent(); return len(sent) > 1 })
	if sent, _ := o.jingleSent(); !strings.Contains(sent[1], "<busy") || !strings.Contains(sent[1], "!lowest") {
		t.Errorf("carol was sent %q, want busy", sent)
	}
	if c := o.s.currentCall(); c != o.call {
		t.Errorf("the call is %+v, want ours going on", c)
	}
}

// TestHangUpWhilePlaced: a call hung up before it was proposed isn't.
func TestHangUpWhilePlaced(t *testing.T) {
	o := callCarol(t, "urn:xmpp:jingle-message:0")
	if err := o.a.CallAction(0, ui.CallHangup{}); err != nil {
		t.Fatal(err)
	}
	close(o.release)
	o.awaitPlaced(t)
	if sent := o.sentOfOurs(t); len(sent) != 0 {
		t.Errorf("carol was sent %q", sent)
	}
	if c := o.s.currentCall(); c != nil {
		t.Errorf("still in a call, %s", c.currentState())
	}
}

// TestCallProposedOncePlaced: left alone, the call is proposed.
func TestCallProposedOncePlaced(t *testing.T) {
	o := callCarol(t, "urn:xmpp:jingle-message:0")
	close(o.release)
	o.awaitPlaced(t)
	if sent := o.sentOfOurs(t); len(sent) != 1 || !strings.Contains(sent[0], "<propose") {
		t.Errorf("carol was sent %q, want a propose", sent)
	}
	if state := o.call.currentState(); state != callProposing {
		t.Errorf("the call is %s, want proposing", state)
	}
}

// TestHangUpWhileInitiating: a call with Jingle alone, hung up while its
// offer is put together, leaves no session ringing at the peer.
func TestHangUpWhileInitiating(t *testing.T) {
	wait := gatherWait
	t.Cleanup(func() { gatherWait = wait })
	gatherWait = comeOnlineWait
	o := callCarol(t, plainPhone...)
	close(o.release)
	eventually(t, comeOnlineWait, "the offer is made", func() bool {
		o.call.mu.Lock()
		defer o.call.mu.Unlock()
		return o.call.localFingerprint != ""
	})
	if err := o.a.CallAction(0, ui.CallHangup{}); err != nil {
		t.Fatal(err)
	}
	o.awaitPlaced(t)
	if sent := o.sentOfOurs(t); len(sent) != 0 {
		t.Errorf("carol was sent %q", sent)
	}
	o.srv.mu.Lock()
	defer o.srv.mu.Unlock()
	if len(o.srv.jingle) > 0 {
		t.Errorf("carol was sent %q", o.srv.jingle)
	}
}

// TestHangUpOnceInitiated: a call with Jingle alone, hung up while it rings
// at the peer, ends the session there too.
func TestHangUpOnceInitiated(t *testing.T) {
	o := callCarol(t, plainPhone...)
	close(o.release)
	sent := func() []string {
		o.srv.mu.Lock()
		defer o.srv.mu.Unlock()
		return slices.Clone(o.srv.jingle)
	}
	eventually(t, comeOnlineWait, "the session-initiate arrives", func() bool { return len(sent()) == 1 })
	if err := o.a.CallAction(0, ui.CallHangup{}); err != nil {
		t.Fatal(err)
	}
	o.awaitPlaced(t)
	eventually(t, comeOnlineWait, "the session is ended", func() bool { return len(sent()) > 1 })
	got := sent()
	if len(got) != 2 || !strings.Contains(got[0], "session-initiate") || !strings.Contains(got[1], "session-terminate") ||
		!strings.Contains(got[1], "<cancel") || !strings.Contains(got[1], o.call.sid) {
		t.Errorf("carol was sent %q, want the session begun, then cancelled", got)
	}
	if c := o.s.currentCall(); c != nil {
		t.Errorf("still in a call, %s", c.currentState())
	}
}
