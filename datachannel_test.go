package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/xml"
	"strings"
	"testing"
	"time"

	"github.com/jim-ww/kage/xmpp"
	"github.com/pion/webrtc/v4"
)

// overTheWire is tr as the peer reads it from a <content/>.
func overTheWire(t *testing.T, tr *xmpp.ICEUDPTransport) *xmpp.ICEUDPTransport {
	t.Helper()
	out, err := xml.Marshal(xmpp.JingleContent{Creator: "initiator", Name: "f", Transport: tr})
	if err != nil {
		t.Fatal(err)
	}
	var ct xmpp.JingleContent
	if err := xml.Unmarshal(out, &ct); err != nil {
		t.Fatal(err)
	}
	return ct.Transport
}

// TestDataChannelCarriesAFile: two ends, their transports and trickled
// candidates passed as Jingle would, connect over loopback, and what one
// sends the other gets whole.
func TestDataChannelCarriesAFile(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var a, b *dataChannelPeer
	var err error
	if a, err = newDataChannelPeer(nil, false, func(tr *xmpp.ICEUDPTransport) { b.addRemote(overTheWire(t, tr).Candidates) }); err != nil {
		t.Fatal(err)
	}
	defer a.close()
	if b, err = newDataChannelPeer(nil, false, func(tr *xmpp.ICEUDPTransport) { a.addRemote(overTheWire(t, tr).Candidates) }); err != nil {
		t.Fatal(err)
	}
	defer b.close()

	offered, err := a.offer("a-file-offer")
	if err != nil {
		t.Fatal(err)
	}
	if offered.SCTPMap == nil || offered.SCTPMap.Protocol != "webrtc-datachannel" || offered.Fingerprint == nil || offered.Fingerprint.Setup != "actpass" || len(offered.Candidates) == 0 {
		t.Fatalf("offered %+v", offered)
	}
	a.sentTransport()
	answer, err := b.answer("a-file-offer", overTheWire(t, offered), nil)
	if err != nil {
		t.Fatal(err)
	}
	b.sentTransport()
	if err := a.accepted(overTheWire(t, answer)); err != nil {
		t.Fatal(err)
	}

	data := make([]byte, 3*dataChannelHighWater+12345)
	rand.Read(data)
	got := make(chan []byte, 1)
	go func() {
		ch, err := b.channel(ctx, 15*time.Second)
		if err != nil {
			t.Error(err)
			got <- nil
			return
		}
		var buf bytes.Buffer
		if err := b.receive(ch, &buf, int64(len(data))); err != nil {
			t.Error(err)
		}
		got <- buf.Bytes()
	}()
	ch, err := a.channel(ctx, 15*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if ch.dc.Label() != "a-file-offer" || !ch.dc.Ordered() {
		t.Errorf("channel %q, ordered %v", ch.dc.Label(), ch.dc.Ordered())
	}
	var last int64
	if err := a.send(ctx, ch, bytes.NewReader(data), func(n int64) { last = n }); err != nil {
		t.Fatal(err)
	}
	if last != int64(len(data)) {
		t.Errorf("progress ended at %d of %d", last, len(data))
	}
	if r := <-got; !bytes.Equal(r, data) {
		t.Errorf("got %d bytes, sent %d", len(r), len(data))
	}
}

// TestDataChannelNoConnection: with no candidates of the peer's, the
// channel never opens, and waiting for it ends.
func TestDataChannelNoConnection(t *testing.T) {
	a, err := newDataChannelPeer(nil, false, func(*xmpp.ICEUDPTransport) {})
	if err != nil {
		t.Fatal(err)
	}
	defer a.close()
	b, err := newDataChannelPeer(nil, false, func(*xmpp.ICEUDPTransport) {})
	if err != nil {
		t.Fatal(err)
	}
	defer b.close()
	offered, err := a.offer("f")
	if err != nil {
		t.Fatal(err)
	}
	offered.Candidates = nil
	answer, err := b.answer("f", offered, nil)
	if err != nil {
		t.Fatal(err)
	}
	answer.Candidates = nil
	if err := a.accepted(answer); err != nil {
		t.Fatal(err)
	}
	if _, err := a.channel(context.Background(), 200*time.Millisecond); err != errNoDirectConnection {
		t.Errorf("err = %v, want %v", err, errNoDirectConnection)
	}
}

// TestDataChannelSDP: a peer's transport is read as an SDP data channel
// m-line, and one that isn't for data channels is refused.
func TestDataChannelSDP(t *testing.T) {
	tr := &xmpp.ICEUDPTransport{
		Ufrag: "8hhy", Pwd: "asd88fgpdd777uzjYhagZg",
		Fingerprint: &xmpp.DTLSFingerprint{Hash: "sha-256", Setup: "actpass", Value: "02:1A:CC:54"},
		SCTPMap:     &xmpp.SCTPMap{Number: 5000, Protocol: "webrtc-datachannel", Streams: 1024},
		Candidates: []xmpp.ICECandidate{{
			Component: 1, Foundation: "1", IP: "192.0.2.3", Port: 10000, Priority: 2130706431, Protocol: "udp", Type: "host",
		}},
	}
	desc, err := sdpFromDataChannelTransport("f", tr, webrtc.SDPTypeOffer)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"m=application 9 UDP/DTLS/SCTP webrtc-datachannel", "a=sctp-port:5000", "a=mid:f", "a=group:BUNDLE f",
		"a=fingerprint:sha-256 02:1A:CC:54", "a=setup:actpass", "a=candidate:1 1 UDP 2130706431 192.0.2.3 10000 typ host",
	} {
		if !strings.Contains(desc.SDP, want) {
			t.Errorf("sdp lacks %q:\n%s", want, desc.SDP)
		}
	}
	tr.SCTPMap.Protocol = "something-else"
	if _, err := sdpFromDataChannelTransport("f", tr, webrtc.SDPTypeOffer); err == nil {
		t.Error("an SCTP port for something else taken")
	}
	tr.SCTPMap = nil
	if _, err := sdpFromDataChannelTransport("f", tr, webrtc.SDPTypeOffer); err == nil {
		t.Error("a transport with no SCTP port taken")
	}
}
