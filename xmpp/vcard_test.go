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

func TestEditVCard(t *testing.T) {
	const in = `<vCard xmlns="vcard-temp">
		<FN>Old Name</FN>
		<PHOTO><TYPE>image/png</TYPE><BINVAL>aGk=</BINVAL></PHOTO>
		<EMAIL><HOME/><USERID>old@example.org</USERID></EMAIL>
		<EMAIL><WORK/><USERID>work@example.org</USERID></EMAIL>
		<NICKNAME>nick</NICKNAME>
		<TEL xmlns="vcard-temp" xml:lang="en"><CELL/><NUMBER>123</NUMBER></TEL>
	</vCard>`
	var current vcardNodes
	if err := xml.Unmarshal([]byte(in), &current); err != nil {
		t.Fatal(err)
	}
	edited, err := editVCard(current.Children, map[string]string{
		"FN":       "New <Name>",
		"EMAIL":    "new@example.org",
		"NICKNAME": "",
		"TEL":      "123",
		"URL":      "https://example.org/",
	})
	if err != nil {
		t.Fatal(err)
	}
	raw := vcardXMLOf(edited)
	want := `<vCard xmlns="vcard-temp"><FN>New &lt;Name&gt;</FN><PHOTO><TYPE>image/png</TYPE><BINVAL>aGk=</BINVAL></PHOTO>` +
		`<EMAIL><HOME></HOME><USERID>new@example.org</USERID></EMAIL><EMAIL><WORK/><USERID>work@example.org</USERID></EMAIL>` +
		`<TEL xml:lang="en"><CELL></CELL><NUMBER>123</NUMBER></TEL><URL>https://example.org/</URL></vCard>`
	if string(raw) != want {
		t.Errorf("edited vCard =\n%s\nwant\n%s", raw, want)
	}
	var back vcardXML
	if err := xml.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	if got := back.card(); got.FullName != "New <Name>" || got.Nickname != "" || len(got.Emails) != 2 {
		t.Errorf("edited vCard reads back as %+v", got)
	}

	if _, err := editVCard(nil, map[string]string{"PHOTO": "x"}); err == nil {
		t.Error("editing a PHOTO was let through")
	}
}
