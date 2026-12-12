package xmpp

import (
	"encoding/xml"
	"strings"
	"testing"
)

// TestFileOfferDecoded: a file offer's description and in-band transport
// are read, and it's a well-formed session-initiate.
func TestFileOfferDecoded(t *testing.T) {
	reply, ev := serveJingleIQ(t, `<jingle xmlns="urn:xmpp:jingle:1" action="session-initiate" initiator="peer@example.test/phone" sid="s1">
		<content creator="initiator" name="a-file-offer" senders="initiator">
			<description xmlns="urn:xmpp:jingle:apps:file-transfer:5">
				<file>
					<date>1969-07-21T02:56:15Z</date>
					<media-type>text/plain</media-type>
					<name>test.txt</name>
					<range/>
					<size>6144</size>
					<hash xmlns="urn:xmpp:hashes:2" algo="sha-1">w0mcJylzCn+AfvuGdqkty2+KP48=</hash>
				</file>
			</description>
			<transport xmlns="urn:xmpp:jingle:transports:ibb:1" block-size="4096" sid="ch3d9s71"/>
		</content>
	</jingle>`)
	if !strings.Contains(reply, `type="result"`) {
		t.Fatalf("reply = %s", reply)
	}
	ct := ev.(JingleEvent).Jingle.Contents[0]
	if ct.FileTransfer == nil || ct.IBB == nil || ct.Description != nil {
		t.Fatalf("content = %+v", ct)
	}
	f := ct.FileTransfer.File
	if f.Name != "test.txt" || f.Size != 6144 || f.MediaType != "text/plain" || f.Range == nil ||
		len(f.Hashes) != 1 || f.Hashes[0].Algo != "sha-1" || f.Hashes[0].Value != "w0mcJylzCn+AfvuGdqkty2+KP48=" {
		t.Errorf("file = %+v", f)
	}
	if ct.IBB.BlockSize != 4096 || ct.IBB.SID != "ch3d9s71" {
		t.Errorf("transport = %+v", ct.IBB)
	}
}

// TestFileSessionInfo: <received/> and <checksum/> are understood, not
// refused as unsupported-info.
func TestFileSessionInfo(t *testing.T) {
	reply, ev := serveJingleIQ(t, `<jingle xmlns="urn:xmpp:jingle:1" action="session-info" sid="s1">
		<received xmlns="urn:xmpp:jingle:apps:file-transfer:5" creator="initiator" name="a-file-offer"/>
	</jingle>`)
	if !strings.Contains(reply, `type="result"`) {
		t.Fatalf("reply = %s", reply)
	}
	if r := ev.(JingleEvent).Jingle.Received; r == nil || r.Name != "a-file-offer" || r.Creator != "initiator" {
		t.Errorf("received = %+v", r)
	}
	reply, ev = serveJingleIQ(t, `<jingle xmlns="urn:xmpp:jingle:1" action="session-info" sid="s1">
		<checksum xmlns="urn:xmpp:jingle:apps:file-transfer:5" creator="initiator" name="a-file-offer">
			<file><hash xmlns="urn:xmpp:hashes:2" algo="sha-256">abc=</hash></file>
		</checksum>
	</jingle>`)
	if !strings.Contains(reply, `type="result"`) {
		t.Fatalf("reply = %s", reply)
	}
	if c := ev.(JingleEvent).Jingle.Checksum; c == nil || len(c.File.Hashes) != 1 || c.File.Hashes[0].Value != "abc=" {
		t.Errorf("checksum = %+v", c)
	}
}

// TestFileOfferEncoded: an offer is written in XEP-0234's namespaces.
func TestFileOfferEncoded(t *testing.T) {
	h := NewFileHash()
	h.Write([]byte("hi"))
	out, err := xml.Marshal(jingleStanza{Jingle: JingleIQ{Action: JingleActionSessionInitiate, SID: "s1", Contents: []JingleContent{{
		Creator: "initiator", Name: "f", Senders: "initiator",
		FileTransfer: &FileTransferDescription{File: JingleFile{Name: "a.txt", Size: 2, Hashes: []Hash{FileHash(h)}}},
		IBB:          &IBBTransport{BlockSize: IBBBlockSize, SID: "b1"},
	}}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`<description xmlns="urn:xmpp:jingle:apps:file-transfer:5"><file><name>a.txt</name><size>2</size><hash xmlns="urn:xmpp:hashes:2" algo="sha-256">j0NDRmSPa5bfid2pAcUXaxCm2Dlh3TwayItZstwyeqQ=</hash></file></description>`,
		`<transport xmlns="urn:xmpp:jingle:transports:ibb:1" block-size="4096" sid="b1"></transport>`,
	} {
		if !strings.Contains(string(out), want) {
			t.Errorf("got %s\nwant it to contain %s", out, want)
		}
	}
	if strings.Contains(string(out), "rtp") || strings.Contains(string(out), "ice-udp") {
		t.Errorf("call elements in a file offer: %s", out)
	}
}

// TestHashCheck: a file is checked against the strongest hash offered that
// kage computes.
func TestHashCheck(t *testing.T) {
	if NewHashCheck([]Hash{{Algo: "md5", Value: "x"}}) != nil {
		t.Error("checked against a hash kage doesn't compute")
	}
	offered := []Hash{
		{Algo: "sha-1", Value: "wrong"},
		{Algo: "sha-256", Value: "j0NDRmSPa5bfid2pAcUXaxCm2Dlh3TwayItZstwyeqQ="},
	}
	c := NewHashCheck(offered)
	c.Write([]byte("hi"))
	if ok, known := c.Matches(offered); !ok || !known {
		t.Error("SHA-256 of what was written doesn't match")
	}
	c = NewHashCheck(offered)
	c.Write([]byte("ho"))
	if ok, _ := c.Matches(offered); ok {
		t.Error("a different file matched")
	}

	// Only named in the offer, the digest coming in a <checksum/>.
	c = NewHashCheck([]Hash{{Algo: "sha-256"}})
	c.Write([]byte("hi"))
	if c.Comparable(nil) {
		t.Error("comparable with no digest")
	}
	if ok, known := c.Matches(offered[1:]); !ok || !known {
		t.Error("the checksum's digest doesn't match")
	}
}

// TestFileOfferSecurity: an encrypted offer's <security/> is read, its
// legacy OMEMO key transport taken in any spelling of the cipher, and
// written back as XEP-0396 has it.
func TestFileOfferSecurity(t *testing.T) {
	reply, ev := serveJingleIQ(t, `<jingle xmlns="urn:xmpp:jingle:1" action="session-initiate" initiator="peer@example.test/phone" sid="s1">
		<content creator="initiator" name="a-file-offer" senders="initiator">
			<description xmlns="urn:xmpp:jingle:apps:file-transfer:5"><file><name>a.txt</name><size>2</size></file></description>
			<transport xmlns="urn:xmpp:jingle:transports:ibb:1" block-size="4096" sid="b1"/>
			<security xmlns="urn:xmpp:jingle:jet:0" name="a-file-offer" cipher="urn:xmpp:ciphers:aes-128-gcm-nopadding" type="eu.siacs.conversations.axolotl">
				<encrypted xmlns="eu.siacs.conversations.axolotl">
					<header sid="27183"><key rid="31415">AAAA</key><iv>BBBB</iv></header>
				</encrypted>
			</security>
		</content>
	</jingle>`)
	if !strings.Contains(reply, `type="result"`) {
		t.Fatalf("reply = %s", reply)
	}
	sec := ev.(JingleEvent).Jingle.Contents[0].Security
	enc, ok := sec.OmemoKey()
	if !ok || enc.Header.IV != "BBBB" || len(enc.Header.Keys) != 1 {
		t.Fatalf("security = %+v", sec)
	}
	for _, cipher := range []string{"urn:xmpp:ciphers:aes-256-gcm-nopadding:0", "aes-128-cbc"} {
		if _, ok := (&JETSecurity{Cipher: cipher, Type: omemoV1NS, OmemoV1: enc}).OmemoKey(); ok {
			t.Errorf("cipher %s taken", cipher)
		}
	}
	if _, ok := (&JETSecurity{Cipher: JETCipher, Type: "urn:xmpp:omemo:2", OmemoV1: enc}).OmemoKey(); ok {
		t.Error("an OMEMO 2 key taken as legacy")
	}

	out, err := xml.Marshal(JingleContent{Creator: "initiator", Name: "f", Security: NewOmemoSecurity("f", enc)})
	if err != nil {
		t.Fatal(err)
	}
	want := `<security xmlns="urn:xmpp:jingle:jet:0" name="f" cipher="urn:xmpp:ciphers:aes-128-gcm-nopadding:0" type="eu.siacs.conversations.axolotl"><encrypted xmlns="eu.siacs.conversations.axolotl"><header xmlns="eu.siacs.conversations.axolotl" sid="27183">`
	if !strings.Contains(string(out), want) {
		t.Errorf("got %s\nwant it to contain %s", out, want)
	}
}

// TestFileOfferDataChannel: an offer over a WebRTC data channel, as
// XEP-0343's example has it, is read, and written back so.
func TestFileOfferDataChannel(t *testing.T) {
	reply, ev := serveJingleIQ(t, `<jingle xmlns="urn:xmpp:jingle:1" action="session-initiate" initiator="peer@example.test/phone" sid="s1">
		<content creator="initiator" name="file-552da749930852c69ae5d2141d3766b1">
			<description xmlns="urn:xmpp:jingle:apps:file-transfer:5"><file><name>test.txt</name><size>1022</size></file></description>
			<transport xmlns="urn:xmpp:jingle:transports:ice-udp:1" pwd="asd88fgpdd777uzjYhagZg" ufrag="8hhy">
				<sctpmap xmlns="urn:xmpp:jingle:transports:dtls-sctp:1" number="5000" protocol="webrtc-datachannel" streams="1024"/>
				<fingerprint xmlns="urn:xmpp:jingle:apps:dtls:0" hash="sha-256" setup="actpass">02:1A:CC:54:27:AB:EB:9C:53:3F:3E:4B:65:2E:7D:46:3F:54:42:CD:54:F1:7A:03:A2:7D:F9:B0:7F:46:19:B2</fingerprint>
				<candidate component="1" foundation="1" generation="0" id="el0747fg11" ip="10.0.1.1" network="1" port="8998" priority="2130706431" protocol="udp" type="host"/>
			</transport>
		</content>
	</jingle>`)
	if !strings.Contains(reply, `type="result"`) {
		t.Fatalf("reply = %s", reply)
	}
	tr := ev.(JingleEvent).Jingle.Contents[0].Transport
	if tr == nil || tr.SCTPMap == nil || *tr.SCTPMap != (SCTPMap{Number: 5000, Protocol: SCTPProtocolDataChannel, Streams: 1024}) ||
		tr.Fingerprint == nil || len(tr.Candidates) != 1 {
		t.Fatalf("transport = %+v", tr)
	}
	out, err := xml.Marshal(tr)
	if err != nil {
		t.Fatal(err)
	}
	if want := `<sctpmap xmlns="urn:xmpp:jingle:transports:dtls-sctp:1" number="5000" protocol="webrtc-datachannel" streams="1024"></sctpmap>`; !strings.Contains(string(out), want) {
		t.Errorf("got %s\nwant it to contain %s", out, want)
	}
}
