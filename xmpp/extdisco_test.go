package xmpp

import (
	"encoding/xml"
	"reflect"
	"testing"
)

func TestExtServicesICE(t *testing.T) {
	const reply = `<services xmlns='urn:xmpp:extdisco:2'>
		<service type='stun' host='stun.example.org' port='3478' transport='udp'/>
		<service type='turn' host='turn.example.org' port='3478' transport='udp' username='u' password='p' restricted='1'/>
		<service type='turns' host='2001:db8::1' port='5349' transport='tcp' restricted='true'/>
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
