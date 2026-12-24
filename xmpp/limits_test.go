package xmpp

import (
	"context"
	"encoding/xml"
	"errors"
	"strings"
	"testing"
)

// TestLimitsFeatureParse: the advertised limits are read, and nonsense
// ones taken as absent.
func TestLimitsFeatureParse(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want streamLimits
	}{
		{`<max-bytes>10000</max-bytes><idle-seconds>1800</idle-seconds>`, streamLimits{10000, 1800}},
		{`<max-bytes> 262144 </max-bytes>`, streamLimits{maxBytes: 262144}},
		{`<max-bytes>-5</max-bytes><idle-seconds>soon</idle-seconds>`, streamLimits{}},
		{``, streamLimits{}},
	} {
		d := xml.NewDecoder(strings.NewReader(`<limits xmlns='urn:xmpp:stream-limits:0'>` + tc.in + `</limits>`))
		tok, err := d.Token()
		if err != nil {
			t.Fatal(err)
		}
		start := tok.(xml.StartElement)
		_, data, err := limitsFeature.Parse(context.Background(), d, &start)
		if err != nil || data != tc.want {
			t.Errorf("%s: %+v, %v; want %+v", tc.in, data, err, tc.want)
		}
	}
}

// TestFits: a stanza larger than the server takes is refused, with its
// size; no limit refuses nothing.
func TestFits(t *testing.T) {
	msg := messageBody{Body: strings.Repeat("x", 20000)}
	var tooLarge StanzaTooLargeError
	if err := fits(msg, 10000); !errors.As(err, &tooLarge) || tooLarge.Max != 10000 || tooLarge.Size <= 20000 {
		t.Errorf("over the limit: %v", err)
	}
	if err := fits(msg, 30000); err != nil {
		t.Errorf("under the limit: %v", err)
	}
	if err := fits(msg, 0); err != nil {
		t.Errorf("no limit: %v", err)
	}
}
