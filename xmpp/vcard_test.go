package xmpp

import (
	"encoding/xml"
	"reflect"
	"testing"
)

func TestVCardCard(t *testing.T) {
	for name, tc := range map[string]struct {
		in   string
		want VCard
	}{
		"empty": {in: `<vCard xmlns="vcard-temp"/>`},
		"full": {
			in: `<vCard xmlns="vcard-temp">
				<FN> Peter Saint-Andre </FN>
				<N><FAMILY>Saint-Andre</FAMILY><GIVEN>Peter</GIVEN></N>
				<NICKNAME>stpeter</NICKNAME>
				<BDAY>1966-08-06</BDAY>
				<EMAIL><INTERNET/><PREF/><USERID>stpeter@jabber.org</USERID></EMAIL>
				<EMAIL><USERID> </USERID></EMAIL>
				<TEL><VOICE/><WORK/><NUMBER>303-308-3282</NUMBER></TEL>
				<TEL><FAX/><NUMBER/></TEL>
				<URL>https://stpeter.im/</URL>
				<ORG><ORGNAME>XMPP Standards Foundation</ORGNAME><ORGUNIT>Editor</ORGUNIT></ORG>
				<TITLE>Executive Director</TITLE>
				<ROLE>Patron Saint</ROLE>
				<ADR><WORK/><STREET/><LOCALITY/></ADR>
				<ADR><HOME/><LOCALITY>Denver</LOCALITY><REGION>CO</REGION><CTRY>USA</CTRY></ADR>
				<TZ>America/Denver</TZ>
				<DESC>More information about me
is on my personal website.</DESC>
			</vCard>`,
			want: VCard{
				FullName:     "Peter Saint-Andre",
				Nickname:     "stpeter",
				Birthday:     "1966-08-06",
				Emails:       []string{"stpeter@jabber.org"},
				Phones:       []string{"303-308-3282"},
				URLs:         []string{"https://stpeter.im/"},
				Organization: "XMPP Standards Foundation, Editor",
				Title:        "Executive Director",
				Role:         "Patron Saint",
				Address:      "Denver, CO, USA",
				TimeZone:     "America/Denver",
				Description:  "More information about me\nis on my personal website.",
			},
		},
		"name from parts": {
			in:   `<vCard xmlns="vcard-temp"><N><PREFIX>Dr</PREFIX><GIVEN>Ann</GIVEN><FAMILY>Lee</FAMILY></N></vCard>`,
			want: VCard{FullName: "Dr Ann Lee"},
		},
	} {
		var v vcardXML
		if err := xml.Unmarshal([]byte(tc.in), &v); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := v.card(); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: card() = %+v, want %+v", name, got, tc.want)
		}
	}
}
