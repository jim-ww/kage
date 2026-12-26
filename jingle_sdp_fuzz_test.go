package main

import (
	"encoding/xml"
	"strings"
	"testing"

	"github.com/jim-ww/kage/xmpp"
	"github.com/pion/webrtc/v4"
)

// FuzzSDPFromJingle: whatever a peer's Jingle holds is turned into a session
// description or refused, and none of its values adds lines of its own to
// it, such as another fingerprint.
func FuzzSDPFromJingle(f *testing.F) {
	contents, err := jingleContentsFromSDP(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: pionTwoContentSDP}, true)
	if err != nil {
		f.Fatal(err)
	}
	seed, err := xml.Marshal(xmpp.JingleIQ{Action: xmpp.JingleActionSessionInitiate, SID: "s", Contents: contents, Group: bundleGroup(contentNames(contents))})
	if err != nil {
		f.Fatal(err)
	}
	f.Add(string(seed))
	f.Add(strings.ReplaceAll(string(seed), "opus", "opus&#13;&#10;a=fingerprint:sha-256 00"))
	f.Add(strings.ReplaceAll(string(seed), "BCkjvJhCEcYkAWGP", "x&#10;m=audio 9 RTP 0"))
	f.Fuzz(func(t *testing.T, stanza string) {
		var jingle xmpp.JingleIQ
		if xml.Unmarshal([]byte(stanza), &jingle) != nil {
			return
		}
		desc, err := sdpFromJingle(jingle.Contents, jingle.Group, webrtc.SDPTypeOffer, true)
		if err != nil {
			return
		}
		media, fingerprints := 0, 0
		for line := range strings.Lines(strings.ReplaceAll(desc.SDP, "\r", "\n")) {
			switch {
			case strings.HasPrefix(line, "m="):
				media++
			case strings.HasPrefix(line, "a=fingerprint:"):
				fingerprints++
			}
		}
		if n := len(contentsWithMedia(jingle.Contents)); media != n || fingerprints > n+1 {
			t.Errorf("%d contents made %d media sections with %d fingerprints:\n%s", n, media, fingerprints, desc.SDP)
		}
	})
}
