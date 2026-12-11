package xmpp

import (
	"bytes"
	"encoding/xml"
	"reflect"
	"strings"
	"testing"
	"time"

	"mellium.im/xmpp/jid"
	"mellium.im/xmpp/stanza"
)

func TestExtServicesICE(t *testing.T) {
	const reply = `<services xmlns='urn:xmpp:extdisco:2'>
		<service type='stun' host='stun.example.org' port='3478' transport='udp'/>
		<service type='turn' host='turn.example.org' port='3478' transport='udp' username='u' password='p' restricted='1'/>
		<service type='turns' host='2001:db8::1' port='5349' transport='TCP' restricted='true'/>
		<service type='ftp' host='ftp.example.org' port='21'/>
		<service type='turn' host='' port='3478'/>
		<service type='turn' host='bad.example.org' port='x'/>
		<service type='stun' host='noport.example.org'/>
	</services>`
	var s extServices
	if err := xml.Unmarshal([]byte(reply), &s); err != nil {
		t.Fatal(err)
	}
	var got []ExternalService
	var restricted []string
	for _, svc := range s.Services {
		ice, ok := svc.iceService()
		if !ok {
			continue
		}
		got = append(got, ice)
		if svc.restricted() {
			restricted = append(restricted, svc.Host)
		}
	}
	want := []ExternalService{
		{Type: "stun", Host: "stun.example.org", Port: 3478, Transport: "udp"},
		{Type: "turn", Host: "turn.example.org", Port: 3478, Transport: "udp", Username: "u", Password: "p"},
		{Type: "turns", Host: "2001:db8::1", Port: 5349, Transport: "tcp"},
		{Type: "stun", Host: "noport.example.org"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("services:\n got %+v\nwant %+v", got, want)
	}
	// The listed turn service came with its credentials; only the turns
	// one has to ask for them.
	if !reflect.DeepEqual(restricted, []string{"2001:db8::1"}) {
		t.Errorf("restricted without credentials = %v, want [2001:db8::1]", restricted)
	}
}

func TestServicesPushAcknowledged(t *testing.T) {
	c := &Client{JID: jid.MustParse("alice@example.test/kage")}
	for _, tc := range []struct {
		from string
		want string
	}{
		{"example.test", `type="result"`},
		{"", `type="result"`},
		{"alice@example.test", `type="result"`},
		{"eve@evil.test", "service-unavailable"},
	} {
		dec := xml.NewDecoder(strings.NewReader(`<services xmlns="urn:xmpp:extdisco:2"><service action="add" type="turn" host="turn.example.test"/></services>`))
		tok, _ := dec.Token()
		start := tok.(xml.StartElement)
		var out bytes.Buffer
		enc := xml.NewEncoder(&out)
		iq := stanza.IQ{ID: "1", Type: stanza.SetIQ}
		if tc.from != "" {
			iq.From = jid.MustParse(tc.from)
		}
		if err := c.handleServicesPush(iq, iqStream{dec, enc}, &start); err != nil {
			t.Fatal(err)
		}
		enc.Flush()
		if !strings.Contains(out.String(), tc.want) {
			t.Errorf("push from %q: reply %s, want %s", tc.from, out.String(), tc.want)
		}
	}
}

func TestExtServiceExpired(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		expires string
		want    bool
	}{
		{"", false},
		{"2026-01-01T11:59:00Z", true},
		{"2026-01-01T12:00:00Z", true},
		{"2026-01-01T13:00:00Z", false},
		{"garbage", false},
	} {
		if got := (extService{Expires: tc.expires}).expired(now); got != tc.want {
			t.Errorf("expires %q: %v, want %v", tc.expires, got, tc.want)
		}
	}
}
