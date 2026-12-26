package main

import (
	"encoding/xml"
	"slices"
	"strings"
	"testing"

	"github.com/jim-ww/kage/call"
	"github.com/jim-ww/kage/xmpp"
	"github.com/pion/webrtc/v4"
)

// pionOfferSDP is a real offer as produced by call.NewPeerConnection's
// CreateOffer (audio-only, one Opus track, trickle ICE). It's captured here
// rather than generated live so the translation is covered even in sandboxed
// environments where pion can't enumerate network interfaces at all.
const pionOfferSDP = `v=0
o=- 3948323618 1751403418 IN IP4 0.0.0.0
s=-
t=0 0
a=fingerprint:sha-256 F5:3C:1E:9A:44:2B:70:D8:6C:11:A0:5F:93:2E:88:47:6D:CA:31:05:9B:E2:74:AF:60:13:8C:29:B7:4E:D1:52
a=group:BUNDLE 0
m=audio 9 UDP/TLS/RTP/SAVPF 111
c=IN IP4 0.0.0.0
a=setup:actpass
a=mid:0
a=ice-ufrag:BCkjvJhCEcYkAWGP
a=ice-pwd:GVQhZbPTHmzDdWuJDeMdrHwYrEEJDMRF
a=rtcp-mux
a=rtcp-rsize
a=rtpmap:111 opus/48000/2
a=fmtp:111 minptime=10;useinbandfec=1
a=ssrc:1943397459 cname:kage
a=candidate:2718001543 1 udp 2130706431 192.168.1.5 51234 typ host generation 0
a=sendrecv
`

func TestJingleContentsFromSDP(t *testing.T) {
	contents, err := jingleContentsFromSDP(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: pionOfferSDP}, true)
	if err != nil {
		t.Fatalf("translating offer to jingle: %v", err)
	}
	if len(contents) != 1 {
		t.Fatalf("got %d jingle contents, want 1", len(contents))
	}
	c := contents[0]
	if c.Name != "0" || c.Creator != "initiator" {
		t.Errorf("content identified as %q/%q, want initiator/0", c.Creator, c.Name)
	}
	if c.Description == nil || c.Description.RTCPMux == nil {
		t.Fatalf("description lost rtcp-mux: %+v", c.Description)
	}
	if len(c.Description.PayloadTypes) != 1 {
		t.Fatalf("got %d payload types, want 1", len(c.Description.PayloadTypes))
	}
	pt := c.Description.PayloadTypes[0]
	if pt.ID != 111 || !strings.EqualFold(pt.Name, "opus") || pt.ClockRate != 48000 || pt.Channels != 2 {
		t.Errorf("opus payload type decoded as %+v", pt)
	}
	if len(pt.Parameters) != 2 || pt.Parameters[1].Name != "useinbandfec" || pt.Parameters[1].Value != "1" {
		t.Errorf("fmtp parameters decoded as %+v", pt.Parameters)
	}

	if c.Transport.Ufrag != "BCkjvJhCEcYkAWGP" || c.Transport.Pwd != "GVQhZbPTHmzDdWuJDeMdrHwYrEEJDMRF" {
		t.Errorf("ICE credentials decoded as %q/%q", c.Transport.Ufrag, c.Transport.Pwd)
	}
	// The fingerprint is session-level in this offer, not on the m-section:
	// finding it proves the session-level fallback works.
	if c.Transport.Fingerprint == nil || c.Transport.Fingerprint.Hash != "sha-256" || c.Transport.Fingerprint.Setup != "actpass" {
		t.Fatalf("fingerprint decoded as %+v", c.Transport.Fingerprint)
	}
	if len(c.Transport.Candidates) != 1 || c.Transport.Candidates[0].IP != "192.168.1.5" {
		t.Fatalf("candidates decoded as %+v", c.Transport.Candidates)
	}
}

// TestJingleSDPRoundTrip translates an SDP offer to Jingle and back, then
// re-reads the result: everything a WebRTC negotiation depends on has to
// survive both directions unchanged.
func TestJingleSDPRoundTrip(t *testing.T) {
	contents, err := jingleContentsFromSDP(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: pionOfferSDP}, true)
	if err != nil {
		t.Fatalf("translating offer to jingle: %v", err)
	}

	rebuilt, err := sdpFromJingleContents(contents, webrtc.SDPTypeOffer, true)
	if err != nil {
		t.Fatalf("translating jingle back to sdp: %v", err)
	}
	for _, want := range []string{
		"m=audio 9 UDP/TLS/RTP/SAVPF 111",
		"a=rtcp-mux",
		"a=ice-ufrag:BCkjvJhCEcYkAWGP",
		"a=setup:actpass",
		"a=rtpmap:111 opus/48000/2",
		"a=fmtp:111 minptime=10;useinbandfec=1",
		"a=group:BUNDLE 0",
		"a=mid:0",
		"a=candidate:2718001543 1 UDP 2130706431 192.168.1.5 51234 typ host generation 0",
	} {
		if !strings.Contains(rebuilt.SDP, want) {
			t.Errorf("rebuilt sdp is missing %q:\n%s", want, rebuilt.SDP)
		}
	}

	again, err := jingleContentsFromSDP(rebuilt, true)
	if err != nil {
		t.Fatalf("re-reading rebuilt sdp: %v", err)
	}
	if got, want := again[0].Transport.Fingerprint.Value, contents[0].Transport.Fingerprint.Value; got != want {
		t.Errorf("fingerprint changed across the round trip: %q vs %q", got, want)
	}
	if len(again[0].Description.PayloadTypes) != len(contents[0].Description.PayloadTypes) {
		t.Errorf("payload types changed across the round trip: %+v", again[0].Description.PayloadTypes)
	}
}

// TestJingleSDPAgainstPion feeds the reconstructed SDP to a real pion peer
// connection - the only way to know WebRTC actually accepts what we built,
// rather than just that it looks right. Skips where pion can't open a
// network (sandboxes without netlink), same as the live-server tests skip
// without devtest/prosody.
func TestJingleSDPAgainstPion(t *testing.T) {
	callee, err := call.NewPeerConnection(nil, nil)
	if err != nil {
		t.Skipf("no usable pion peer connection here: %v", err)
	}
	defer callee.Close()
	if _, err := callee.CreateOffer(); err != nil {
		t.Skipf("no usable pion peer connection here: %v", err)
	}

	contents, err := jingleContentsFromSDP(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: pionOfferSDP}, true)
	if err != nil {
		t.Fatalf("translating offer to jingle: %v", err)
	}
	rebuilt, err := sdpFromJingleContents(contents, webrtc.SDPTypeOffer, true)
	if err != nil {
		t.Fatalf("translating jingle back to sdp: %v", err)
	}

	answerer, err := call.NewPeerConnection(nil, nil)
	if err != nil {
		t.Fatalf("creating answerer: %v", err)
	}
	defer answerer.Close()

	if err := answerer.SetRemoteDescription(rebuilt); err != nil {
		t.Fatalf("pion rejected the rebuilt offer: %v\n%s", err, rebuilt.SDP)
	}
	answer, err := answerer.CreateAnswer()
	if err != nil {
		t.Fatalf("creating answer: %v", err)
	}
	answerContents, err := jingleContentsFromSDP(answer, true)
	if err != nil {
		t.Fatalf("translating answer to jingle: %v", err)
	}
	if _, err := sdpFromJingleContents(answerContents, webrtc.SDPTypeAnswer, true); err != nil {
		t.Fatalf("translating jingle answer back to sdp: %v", err)
	}
}

// TestSSRCRoundTrip confirms the a=ssrc:<id> cname:<value> line pion emits
// on its generated offer survives translation to Jingle <source/> and back
// out to SDP unchanged.
func TestSSRCRoundTrip(t *testing.T) {
	contents, err := jingleContentsFromSDP(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: pionOfferSDP}, true)
	if err != nil {
		t.Fatalf("translating offer to jingle: %v", err)
	}
	if len(contents) != 1 {
		t.Fatalf("got %d jingle contents, want 1", len(contents))
	}
	sources := contents[0].Description.Sources
	if len(sources) != 1 || sources[0].SSRC != 1943397459 {
		t.Fatalf("sources decoded as %+v, want ssrc 1943397459", sources)
	}
	if len(sources[0].Parameters) != 1 || sources[0].Parameters[0].Name != "cname" || sources[0].Parameters[0].Value != "kage" {
		t.Fatalf("source parameters decoded as %+v, want cname=kage", sources[0].Parameters)
	}

	rebuilt, err := sdpFromJingleContents(contents, webrtc.SDPTypeOffer, true)
	if err != nil {
		t.Fatalf("translating jingle back to sdp: %v", err)
	}
	if !strings.Contains(rebuilt.SDP, "a=ssrc:1943397459 cname:kage") {
		t.Errorf("rebuilt sdp is missing the ssrc line:\n%s", rebuilt.SDP)
	}

	again, err := jingleContentsFromSDP(rebuilt, true)
	if err != nil {
		t.Fatalf("re-reading rebuilt sdp: %v", err)
	}
	if len(again[0].Description.Sources) != 1 || again[0].Description.Sources[0].SSRC != 1943397459 {
		t.Errorf("ssrc changed across the round trip: %+v", again[0].Description.Sources)
	}
}

// pionTwoContentSDP is a synthetic offer with two m-lines (audio + a fake
// VP8 video section) - nothing in this app produces video today, but this
// proves jingleContentsFromSDP/sdpFromJingleContents handle more than one
// content without another rewrite once a real video content exists.
const pionTwoContentSDP = `v=0
o=- 3948323618 1751403418 IN IP4 0.0.0.0
s=-
t=0 0
a=fingerprint:sha-256 F5:3C:1E:9A:44:2B:70:D8:6C:11:A0:5F:93:2E:88:47:6D:CA:31:05:9B:E2:74:AF:60:13:8C:29:B7:4E:D1:52
a=group:BUNDLE 0 1
m=audio 9 UDP/TLS/RTP/SAVPF 111
c=IN IP4 0.0.0.0
a=setup:actpass
a=mid:0
a=ice-ufrag:BCkjvJhCEcYkAWGP
a=ice-pwd:GVQhZbPTHmzDdWuJDeMdrHwYrEEJDMRF
a=rtcp-mux
a=rtpmap:111 opus/48000/2
a=fmtp:111 minptime=10;useinbandfec=1
a=ssrc:1943397459 cname:kage
a=sendrecv
m=video 9 UDP/TLS/RTP/SAVPF 96
c=IN IP4 0.0.0.0
a=setup:actpass
a=mid:1
a=ice-ufrag:BCkjvJhCEcYkAWGP
a=ice-pwd:GVQhZbPTHmzDdWuJDeMdrHwYrEEJDMRF
a=rtcp-mux
a=rtpmap:96 VP8/90000
a=ssrc:2718001543 cname:kage
a=sendrecv
`

func TestJingleSDPMultiContentRoundTrip(t *testing.T) {
	contents, err := jingleContentsFromSDP(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: pionTwoContentSDP}, true)
	if err != nil {
		t.Fatalf("translating two-content offer to jingle: %v", err)
	}
	if len(contents) != 2 {
		t.Fatalf("got %d jingle contents, want 2", len(contents))
	}
	if contents[0].Description.Media != "audio" || contents[1].Description.Media != "video" {
		t.Fatalf("content media kinds are %q/%q, want audio/video", contents[0].Description.Media, contents[1].Description.Media)
	}
	if contents[1].Description.PayloadTypes[0].Name != "VP8" {
		t.Fatalf("video payload type decoded as %+v", contents[1].Description.PayloadTypes)
	}
	if len(contents[1].Description.Sources) != 1 || contents[1].Description.Sources[0].SSRC != 2718001543 {
		t.Fatalf("video sources decoded as %+v", contents[1].Description.Sources)
	}

	rebuilt, err := sdpFromJingleContents(contents, webrtc.SDPTypeOffer, true)
	if err != nil {
		t.Fatalf("translating two-content jingle back to sdp: %v", err)
	}
	for _, want := range []string{
		"a=group:BUNDLE 0 1",
		"m=audio 9 UDP/TLS/RTP/SAVPF 111",
		"m=video 9 UDP/TLS/RTP/SAVPF 96",
		"a=rtpmap:96 VP8/90000",
		"a=ssrc:1943397459 cname:kage",
		"a=ssrc:2718001543 cname:kage",
	} {
		if !strings.Contains(rebuilt.SDP, want) {
			t.Errorf("rebuilt multi-content sdp is missing %q:\n%s", want, rebuilt.SDP)
		}
	}

	again, err := jingleContentsFromSDP(rebuilt, true)
	if err != nil {
		t.Fatalf("re-reading rebuilt multi-content sdp: %v", err)
	}
	if len(again) != 2 {
		t.Errorf("got %d contents after re-reading rebuilt sdp, want 2", len(again))
	}
}

// TestJingleSDPSingleContentUnaffected confirms today's audio-only path
// still produces exactly one content and one m-line after generalizing to
// support multiple - the regression case for the multi-content plumbing.
func TestJingleSDPSingleContentUnaffected(t *testing.T) {
	contents, err := jingleContentsFromSDP(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: pionOfferSDP}, true)
	if err != nil {
		t.Fatalf("translating offer to jingle: %v", err)
	}
	if len(contents) != 1 {
		t.Fatalf("got %d jingle contents, want 1", len(contents))
	}

	rebuilt, err := sdpFromJingleContents(contents, webrtc.SDPTypeOffer, true)
	if err != nil {
		t.Fatalf("translating jingle back to sdp: %v", err)
	}
	if strings.Count(rebuilt.SDP, "\nm=") != 1 {
		t.Errorf("rebuilt single-content sdp has more than one m-line:\n%s", rebuilt.SDP)
	}
	if !strings.Contains(rebuilt.SDP, "a=group:BUNDLE 0") || strings.Contains(rebuilt.SDP, "a=group:BUNDLE 0 ") {
		t.Errorf("rebuilt single-content bundle group is wrong:\n%s", rebuilt.SDP)
	}
}

// TestICECandidateRoundTrip checks the candidate translation both ways,
// including the reflexive candidate's related address (which XEP-0176 calls
// rel-addr/rel-port and SDP calls raddr/rport).
func TestICECandidateRoundTrip(t *testing.T) {
	const line = "1829696788 1 udp 2122260223 192.168.1.5 51234 typ srflx raddr 10.0.0.2 rport 51235 generation 0"

	cand, err := jingleCandidateFromSDPLine(line)
	if err != nil {
		t.Fatalf("parsing candidate: %v", err)
	}
	if cand.Foundation != "1829696788" || cand.Component != 1 || cand.Protocol != "udp" ||
		cand.Priority != 2122260223 || cand.IP != "192.168.1.5" || cand.Port != 51234 ||
		cand.Type != "srflx" || cand.RelAddr != "10.0.0.2" || cand.RelPort != 51235 {
		t.Fatalf("candidate decoded wrong: %+v", cand)
	}

	init := iceCandidateInit(cand, "audio")
	if init.SDPMid == nil || *init.SDPMid != "audio" {
		t.Fatalf("candidate init has wrong mid: %v", init.SDPMid)
	}
	want := "candidate:1829696788 1 UDP 2122260223 192.168.1.5 51234 typ srflx raddr 10.0.0.2 rport 51235 generation 0"
	if init.Candidate != want {
		t.Fatalf("candidate re-rendered as %q, want %q", init.Candidate, want)
	}
}

// TestSendersDirectionRoleAware guards against a regression where a
// unidirectional content's XEP-0166 "senders" attribute was computed
// without regard to which Jingle role (initiator/responder) the local peer
// actually holds - "sendonly" locally was always written out as
// senders="initiator" even when the local peer sending it was the
// responder, which would tell a spec-compliant peer the wrong party is
// sending (this is exactly what screen-share content-add hits: the sharer
// isn't always the session's initiator).
func TestSendersDirectionRoleAware(t *testing.T) {
	cases := []struct {
		direction   string
		isInitiator bool
		wantSenders string
	}{
		{"sendonly", true, "initiator"},
		{"sendonly", false, "responder"},
		{"recvonly", true, "responder"},
		{"recvonly", false, "initiator"},
		{"sendrecv", true, "both"},
		{"sendrecv", false, "both"},
	}
	for _, tc := range cases {
		if got := directionToSenders(tc.direction, tc.isInitiator); got != tc.wantSenders {
			t.Errorf("directionToSenders(%q, isInitiator=%v) = %q, want %q",
				tc.direction, tc.isInitiator, got, tc.wantSenders)
		}
		// sendersToDirection must invert directionToSenders for the same role.
		if got := sendersToDirection(tc.wantSenders, tc.isInitiator); got != tc.direction {
			t.Errorf("sendersToDirection(%q, isInitiator=%v) = %q, want %q",
				tc.wantSenders, tc.isInitiator, got, tc.direction)
		}
	}
}

// TestSDPFromJingleContentsSingleSSRCPerMid guards against a regression
// where a peer sending RTX/FEC (e.g. a phone camera's video track, which
// almost always advertises a repair SSRC alongside the primary one) caused
// incoming video calls to be rejected outright. We don't parse XEP-0339
// <ssrc-group/> (see JingleSource's doc), so multiple <source/> elements on
// one content used to all become ungrouped a=ssrc lines under the same mid;
// pion's Plan-B heuristic (trackDetailsFromSDP) treats an unlinked second
// SSRC on one mid as a second track and refuses to answer at all
// ("Expected UnifiedPlan, but RemoteDescription is PlanB"). Only the first
// (primary) source should ever reach the rebuilt SDP.
func TestSDPFromJingleContentsSingleSSRCPerMid(t *testing.T) {
	contents := []xmpp.JingleContent{{
		Creator: "initiator",
		Name:    "video",
		Senders: "initiator",
		Description: &xmpp.RTPDescription{
			Media: "video",
			PayloadTypes: []xmpp.RTPPayloadType{
				{ID: 96, Name: "H264", ClockRate: 90000},
			},
			Sources: []xmpp.JingleSource{
				{SSRC: 111, Parameters: []xmpp.JingleSourceParam{{Name: "cname", Value: "peer"}}},
				{SSRC: 222, Parameters: []xmpp.JingleSourceParam{{Name: "cname", Value: "peer"}}}, // RTX repair SSRC
			},
		},
		Transport: &xmpp.ICEUDPTransport{
			Ufrag: "ufrag",
			Pwd:   "pwd",
			Fingerprint: &xmpp.DTLSFingerprint{
				Hash: "sha-256", Setup: "actpass", Value: "AA:BB",
			},
		},
	}}

	sdpDesc, err := sdpFromJingleContents(contents, webrtc.SDPTypeOffer, true)
	if err != nil {
		t.Fatalf("building sdp: %v", err)
	}
	if n := strings.Count(sdpDesc.SDP, "a=ssrc:"); n != 1 {
		t.Fatalf("rebuilt sdp has %d a=ssrc lines, want 1 (multiple unlinked SSRCs on one mid trips pion's Plan-B check):\n%s", n, sdpDesc.SDP)
	}
	if !strings.Contains(sdpDesc.SDP, "a=ssrc:111 ") {
		t.Fatalf("rebuilt sdp dropped the primary ssrc:\n%s", sdpDesc.SDP)
	}
	if strings.Contains(sdpDesc.SDP, "a=ssrc:222 ") {
		t.Fatalf("rebuilt sdp kept the repair ssrc:\n%s", sdpDesc.SDP)
	}
}

// TestJingleContentsFromSDPSingleSSRCPerContent is
// TestSDPFromJingleContentsSingleSSRCPerMid's counterpart for our own
// outgoing offers/answers: pion auto-negotiates RTX for a video track and
// so its generated SDP carries two a=ssrc lines under one m= section - a
// primary and a repair SSRC, both sharing the same msid/cname. Emitting the
// repair SSRC as an ordinary second <source/> left at least one real peer
// (Conversations) confused about which SSRC was the actual video and
// reporting zero frames received; it must go out as an FID <ssrc-group/>
// tying it to the primary, or not at all.
func TestJingleContentsFromSDPSingleSSRCPerContent(t *testing.T) {
	const offerWithRTX = `v=0
o=- 1 1 IN IP4 0.0.0.0
s=-
t=0 0
a=fingerprint:sha-256 F5:3C:1E:9A:44:2B:70:D8:6C:11:A0:5F:93:2E:88:47:6D:CA:31:05:9B:E2:74:AF:60:13:8C:29:B7:4E:D1:52
a=group:BUNDLE 0
m=video 9 UDP/TLS/RTP/SAVPF 96 97
c=IN IP4 0.0.0.0
a=setup:actpass
a=mid:0
a=ice-ufrag:BCkjvJhCEcYkAWGP
a=ice-pwd:GVQhZbPTHmzDdWuJDeMdrHwYrEEJDMRF
a=rtcp-mux
a=rtpmap:96 H264/90000
a=fmtp:96 level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=42e01f
a=rtpmap:97 rtx/90000
a=fmtp:97 apt=96
a=ssrc-group:FID 2399846864 3594954464
a=ssrc:2399846864 cname:kage
a=ssrc:2399846864 msid:kage video
a=ssrc:3594954464 cname:kage
a=ssrc:3594954464 msid:kage video
a=sendonly
`
	contents, err := jingleContentsFromSDP(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: offerWithRTX}, true)
	if err != nil {
		t.Fatalf("translating offer to jingle: %v", err)
	}
	if len(contents) != 1 {
		t.Fatalf("got %d contents, want 1", len(contents))
	}
	d := contents[0].Description
	if len(d.Sources) != 2 || d.Sources[0].SSRC != 2399846864 || d.Sources[1].SSRC != 3594954464 {
		t.Fatalf("sources %+v, want the primary 2399846864 then its RTX 3594954464", d.Sources)
	}
	want := []xmpp.JingleSourceGroup{{Semantics: "FID", Sources: []xmpp.JingleSourceRef{{SSRC: 2399846864}, {SSRC: 3594954464}}}}
	if !slices.EqualFunc(d.SourceGroups, want, func(a, b xmpp.JingleSourceGroup) bool {
		return a.Semantics == b.Semantics && slices.Equal(a.Sources, b.Sources)
	}) {
		t.Fatalf("source groups %+v, want %+v", d.SourceGroups, want)
	}

	ungrouped := strings.Replace(offerWithRTX, "a=ssrc-group:FID 2399846864 3594954464\n", "", 1)
	contents, err = jingleContentsFromSDP(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: ungrouped}, true)
	if err != nil {
		t.Fatalf("translating offer to jingle: %v", err)
	}
	if d := contents[0].Description; len(d.Sources) != 1 || d.SourceGroups != nil {
		t.Fatalf("ungrouped second ssrc kept: %+v / %+v", d.Sources, d.SourceGroups)
	}
}

// TestFeedbackAndExtensionsRoundTrip checks RTCP feedback (XEP-0293),
// header extensions (XEP-0294) and an RTX FID group (XEP-0339) survive SDP
// -> Jingle -> SDP, which is what lets NACK, keyframe requests and
// congestion control feedback be negotiated at all.
func TestFeedbackAndExtensionsRoundTrip(t *testing.T) {
	const offer = `v=0
o=- 1 1 IN IP4 0.0.0.0
s=-
t=0 0
a=fingerprint:sha-256 F5:3C:1E:9A:44:2B:70:D8:6C:11:A0:5F:93:2E:88:47:6D:CA:31:05:9B:E2:74:AF:60:13:8C:29:B7:4E:D1:52
a=extmap-allow-mixed
a=group:BUNDLE 0
m=video 9 UDP/TLS/RTP/SAVPF 96 97
c=IN IP4 0.0.0.0
a=setup:actpass
a=mid:0
a=ice-ufrag:BCkjvJhCEcYkAWGP
a=ice-pwd:GVQhZbPTHmzDdWuJDeMdrHwYrEEJDMRF
a=rtcp-mux
a=rtpmap:96 VP8/90000
a=rtcp-fb:96 nack
a=rtcp-fb:96 nack pli
a=rtcp-fb:96 transport-cc
a=rtcp-fb:* ccm fir
a=rtpmap:97 rtx/90000
a=fmtp:97 apt=96
a=extmap:4 http://www.ietf.org/id/draft-holmer-rmcat-transport-wide-cc-extensions-01
a=extmap:5/sendonly urn:3gpp:video-orientation
a=ssrc-group:FID 111 222
a=ssrc:111 cname:kage
a=ssrc:222 cname:kage
a=sendonly
`
	contents, err := jingleContentsFromSDP(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: offer}, true)
	if err != nil {
		t.Fatalf("translating offer to jingle: %v", err)
	}
	d := contents[0].Description
	if ext := d.HeaderExtensions; len(ext) != 2 || ext[0].Senders != "" || ext[1].Senders != "initiator" {
		t.Errorf("header extensions %+v, want TWCC for both and orientation sent by us, the initiator", ext)
	}
	if len(d.Feedback) != 1 || d.ExtmapAllowMixed == nil {
		t.Errorf("wildcard feedback %+v, extmap-allow-mixed %v", d.Feedback, d.ExtmapAllowMixed != nil)
	}

	// Read back as the peer: they're not the initiator.
	rebuilt, err := sdpFromJingleContents(contents, webrtc.SDPTypeOffer, true)
	if err != nil {
		t.Fatalf("translating jingle back to sdp: %v", err)
	}
	for _, want := range []string{
		"a=rtcp-fb:96 nack\r\n", "a=rtcp-fb:96 nack pli\r\n", "a=rtcp-fb:96 transport-cc\r\n",
		"a=rtcp-fb:96 ccm fir\r\n", "a=rtcp-fb:97 ccm fir\r\n",
		"a=extmap:4 http://www.ietf.org/id/draft-holmer-rmcat-transport-wide-cc-extensions-01\r\n",
		"a=extmap:5/sendonly urn:3gpp:video-orientation\r\n",
		"a=extmap-allow-mixed\r\n",
		"a=ssrc-group:FID 111 222\r\n", "a=ssrc:111 cname:kage\r\n", "a=ssrc:222 cname:kage\r\n",
	} {
		if !strings.Contains(rebuilt.SDP, want) {
			t.Errorf("rebuilt sdp lacks %q:\n%s", want, rebuilt.SDP)
		}
	}
}

// TestFeedbackNegotiatedWithPion checks what a peer offering feedback gets
// from pion through the Jingle translation: NACK, keyframe requests and
// transport-wide congestion control feedback, answered and so in use - and
// that a peer offering none of it gets none of it, rather than feedback it
// never asked for.
func TestFeedbackNegotiatedWithPion(t *testing.T) {
	offerer, err := call.NewPeerConnection(nil, nil)
	if err != nil {
		t.Skipf("no usable pion peer connection here: %v", err)
	}
	defer offerer.Close()
	if err := offerer.AddVideoTrack(); err != nil {
		t.Fatal(err)
	}
	offer, err := offerer.CreateOffer()
	if err != nil {
		t.Skipf("no usable pion peer connection here: %v", err)
	}
	contents, err := jingleContentsFromSDP(offer, true)
	if err != nil {
		t.Fatalf("translating offer to jingle: %v", err)
	}

	answer := func(contents []xmpp.JingleContent) string {
		t.Helper()
		rebuilt, err := sdpFromJingleContents(contents, webrtc.SDPTypeOffer, true)
		if err != nil {
			t.Fatalf("translating jingle back to sdp: %v", err)
		}
		answerer, err := call.NewPeerConnection(nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer answerer.Close()
		if err := answerer.SetRemoteDescription(rebuilt); err != nil {
			t.Fatalf("pion rejected the rebuilt offer: %v\n%s", err, rebuilt.SDP)
		}
		a, err := answerer.CreateAnswer()
		if err != nil {
			t.Fatalf("creating answer: %v", err)
		}
		return a.SDP
	}

	got := answer(contents)
	for _, want := range []string{" nack\r\n", " nack pli\r\n", " transport-cc\r\n", "transport-wide-cc-extensions"} {
		if !strings.Contains(got, want) {
			t.Errorf("answer lacks %q, so it isn't in use:\n%s", strings.TrimSpace(want), got)
		}
	}

	// A client without XEP-0293/0294 sends none of it.
	for i := range contents {
		d := contents[i].Description
		d.Feedback, d.HeaderExtensions, d.ExtmapAllowMixed = nil, nil, nil
		for j := range d.PayloadTypes {
			d.PayloadTypes[j].Feedback = nil
		}
	}
	got = answer(contents)
	for _, unwanted := range []string{"a=rtcp-fb:", "a=extmap:"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("answer to a peer offering no feedback has %q:\n%s", unwanted, got)
		}
	}
}

func TestTelephoneEventRoundTrip(t *testing.T) {
	offer := strings.Replace(pionOfferSDP, "m=audio 9 UDP/TLS/RTP/SAVPF 111", "m=audio 9 UDP/TLS/RTP/SAVPF 111 126", 1)
	offer = strings.Replace(offer, "a=ssrc:", "a=rtpmap:126 telephone-event/48000\na=fmtp:126 0-15\na=ssrc:", 1)
	contents, err := jingleContentsFromSDP(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: offer}, true)
	if err != nil {
		t.Fatal(err)
	}
	rebuilt, err := sdpFromJingleContents(contents, webrtc.SDPTypeOffer, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"a=rtpmap:126 telephone-event/48000", "a=fmtp:126 0-15\r\n"} {
		if !strings.Contains(rebuilt.SDP, want) {
			t.Errorf("rebuilt sdp lacks %q:\n%s", want, rebuilt.SDP)
		}
	}
}

func TestWithTransportRestart(t *testing.T) {
	contents, err := jingleContentsFromSDP(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: pionOfferSDP}, true)
	if err != nil {
		t.Fatal(err)
	}
	// A transport-replace as XEP-0166 has it: one content, a transport, no
	// description, here no fingerprint either.
	update := []xmpp.JingleContent{{Creator: "initiator", Name: "0", Transport: &xmpp.ICEUDPTransport{Ufrag: "newufrag", Pwd: "newpwdnewpwdnewpwdnewpwd"}}}
	merged := withTransport(contents, update)
	if len(merged) != len(contents) || merged[0].Description == nil {
		t.Fatalf("merged %+v", merged)
	}
	if merged[0].Transport.Fingerprint == nil {
		t.Error("lost the DTLS fingerprint")
	}
	offer, err := sdpFromJingle(merged, nil, webrtc.SDPTypeOffer, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"a=ice-ufrag:newufrag", "a=rtpmap:111 opus/48000/2", "a=fingerprint:sha-256 F5:3C"} {
		if !strings.Contains(offer.SDP, want) {
			t.Errorf("restart offer lacks %q:\n%s", want, offer.SDP)
		}
	}
	if contents[0].Transport.Ufrag == "newufrag" {
		t.Error("changed the contents it was given")
	}
}

func TestTrrIntRoundTrip(t *testing.T) {
	offer := strings.Replace(pionOfferSDP, "a=ssrc:", "a=rtcp-fb:111 trr-int 100\na=rtcp-fb:111 nack\na=ssrc:", 1)
	contents, err := jingleContentsFromSDP(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: offer}, true)
	if err != nil {
		t.Fatal(err)
	}
	pt := contents[0].Description.PayloadTypes[0]
	if pt.TrrInt == nil || pt.TrrInt.Value != 100 {
		t.Errorf("trr-int %+v, want 100", pt.TrrInt)
	}
	for _, fb := range pt.Feedback {
		if fb.Type == "trr-int" {
			t.Errorf("trr-int taken as a feedback type: %+v", pt.Feedback)
		}
	}
	rebuilt, err := sdpFromJingleContents(contents, webrtc.SDPTypeOffer, true)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(rebuilt.SDP, "a=rtcp-fb:111 trr-int 100") {
		t.Errorf("rebuilt sdp lacks trr-int:\n%s", rebuilt.SDP)
	}
}

func TestAnswerOffered(t *testing.T) {
	nack, pli, tcc := xmpp.RTCPFeedback{Type: "nack"}, xmpp.RTCPFeedback{Type: "nack", Subtype: "pli"}, xmpp.RTCPFeedback{Type: "transport-cc"}
	offer := []xmpp.JingleContent{{Name: "a", Description: &xmpp.RTPDescription{
		Media: "video",
		PayloadTypes: []xmpp.RTPPayloadType{
			{ID: 96, Name: "VP8", Feedback: []xmpp.RTCPFeedback{nack, pli}},
			{ID: 97, Name: "H264", Feedback: []xmpp.RTCPFeedback{{Type: "goog-remb"}}, TrrInt: &xmpp.RTCPTrrInt{Value: 50}},
		},
		HeaderExtensions: []xmpp.RTPHeaderExtension{{ID: 3, URI: "urn:twcc"}, {ID: 4, URI: "urn:abs", Senders: "initiator"}},
	}}}
	answer := []xmpp.JingleContent{{Name: "a", Description: &xmpp.RTPDescription{
		Media: "video",
		PayloadTypes: []xmpp.RTPPayloadType{
			{ID: 96, Name: "VP8", Feedback: []xmpp.RTCPFeedback{nack, pli, tcc}},
			{ID: 97, Name: "H264", Feedback: []xmpp.RTCPFeedback{tcc}},
		},
		HeaderExtensions: []xmpp.RTPHeaderExtension{{ID: 3, URI: "urn:twcc", Senders: "responder"}, {ID: 4, URI: "urn:abs"}, {ID: 5, URI: "urn:ours"}},
	}}}
	got := answerOffered(answer, offer)[0].Description
	if fb := got.PayloadTypes[0].Feedback; len(fb) != 2 || slices.Contains(fb, tcc) {
		t.Errorf("VP8 feedback %+v, want nack and pli only", fb)
	}
	if pt := got.PayloadTypes[1]; len(pt.Feedback) != 0 || pt.TrrInt == nil || pt.TrrInt.Value != 50 {
		t.Errorf("H264 %+v, want no feedback and trr-int 50", pt)
	}
	want := []xmpp.RTPHeaderExtension{{ID: 3, URI: "urn:twcc", Senders: "responder"}, {ID: 4, URI: "urn:abs", Senders: "initiator"}}
	if !slices.Equal(got.HeaderExtensions, want) {
		t.Errorf("extensions %+v, want %+v", got.HeaderExtensions, want)
	}
	if len(answer[0].Description.PayloadTypes[0].Feedback) != 3 {
		t.Error("changed the answer it was given")
	}
}

func TestSourceParameterWithoutValue(t *testing.T) {
	offer := strings.Replace(pionOfferSDP, "a=ssrc:1943397459 cname:kage", "a=ssrc:1943397459 cname:kage\na=ssrc:1943397459 x-flag", 1)
	contents, err := jingleContentsFromSDP(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: offer}, true)
	if err != nil {
		t.Fatal(err)
	}
	params := contents[0].Description.Sources[0].Parameters
	if !slices.Contains(params, xmpp.JingleSourceParam{Name: "x-flag"}) {
		t.Fatalf("parameters %+v lack the value-less x-flag", params)
	}
	out, _ := xml.Marshal(params[len(params)-1])
	if strings.Contains(string(out), "value") {
		t.Errorf("value-less parameter marshaled as %s", out)
	}
	rebuilt, err := sdpFromJingleContents(contents, webrtc.SDPTypeOffer, true)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(rebuilt.SDP, "a=ssrc:1943397459 x-flag\r\n") {
		t.Errorf("rebuilt sdp:\n%s", rebuilt.SDP)
	}
}

// TestConnectedFingerprint: the fingerprint shown and pinned is the one the
// connection is checked against, whichever others a peer's contents name, and
// a line break can't smuggle one in.
func TestConnectedFingerprint(t *testing.T) {
	content := func(name, fp string) xmpp.JingleContent {
		return xmpp.JingleContent{
			Creator: "initiator", Name: name,
			Description: &xmpp.RTPDescription{Media: "audio", PayloadTypes: []xmpp.RTPPayloadType{{ID: 111, Name: "opus", ClockRate: 48000, Channels: 2}}},
			Transport:   &xmpp.ICEUDPTransport{Ufrag: "u", Pwd: "p", Fingerprint: &xmpp.DTLSFingerprint{Hash: "sha-256", Setup: "actpass", Value: fp}},
		}
	}
	bare := func(name, fp string) xmpp.JingleContent {
		c := content(name, fp)
		c.Description = nil
		return c
	}
	renamedPT := content("0", "AA:BB")
	renamedPT.Description.PayloadTypes[0].Name = "opus\r\na=fingerprint:sha-256 CC:DD"
	for _, tc := range []struct {
		name     string
		contents []xmpp.JingleContent
		group    *xmpp.JingleGroup
		want     string // "" if refused
	}{
		{"one", []xmpp.JingleContent{content("0", "\n  AA:BB\n")}, nil, "AA:BB"},
		{"same, written differently", []xmpp.JingleContent{content("0", "AA:BB"), content("1", " aa:bb\n")}, nil, "AA:BB"},
		{"different", []xmpp.JingleContent{content("0", "AA:BB"), content("1", "CC:DD")}, nil, "AA:BB"},
		{"different, the second the group's first", []xmpp.JingleContent{content("0", "AA:BB"), content("1", "CC:DD")}, bundleGroup([]string{"1", "0"}), "CC:DD"},
		{"different, no bundle", []xmpp.JingleContent{content("0", "AA:BB"), content("1", "CC:DD")}, &xmpp.JingleGroup{Semantics: "LS", Contents: []xmpp.JingleGroupContent{{Name: "1"}}}, "AA:BB"},
		{"different, on one with no media", []xmpp.JingleContent{bare("x", "CC:DD"), content("0", "AA:BB")}, nil, "AA:BB"},
		{"in the group's semantics", []xmpp.JingleContent{content("0", "AA:BB")},
			&xmpp.JingleGroup{Semantics: "BUNDLE 0\na=fingerprint:sha-256 CC:DD\na=x", Contents: []xmpp.JingleGroupContent{{Name: "0"}}}, ""},
		{"in a codec's name", []xmpp.JingleContent{renamedPT}, nil, ""},
		{"in a content's name", []xmpp.JingleContent{content("0\na=fingerprint:sha-256 CC:DD", "AA:BB")}, nil, ""},
	} {
		desc, err := sdpFromJingle(tc.contents, tc.group, webrtc.SDPTypeOffer, true)
		if got := connectedFingerprint(desc); got != tc.want || (err == nil) != (tc.want != "") {
			t.Errorf("%s: fingerprint = %q, err = %v, want %q", tc.name, got, err, tc.want)
		}
	}
}
