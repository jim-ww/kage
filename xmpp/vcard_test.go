package xmpp

import (
	"encoding/base64"
	"encoding/xml"
	"reflect"
	"strings"
	"testing"

	"mellium.im/xmlstream"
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
	// As an IQ's payload is read: a token stream, not bytes.
	var current vcardNodes
	if err := xml.NewTokenDecoder(xml.NewDecoder(strings.NewReader(in))).Decode(&current); err != nil {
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
		`<EMAIL><HOME></HOME><USERID>new@example.org</USERID></EMAIL><EMAIL><WORK></WORK><USERID>work@example.org</USERID></EMAIL>` +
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

// TestPresenceVCardPhoto: a presence's vCard photo hash is read, an empty
// <photo/> as none, and an <x/> without one as not saying (XEP-0153 §3.2).
func TestPresenceVCardPhoto(t *testing.T) {
	for x, want := range map[string]PresenceEvent{
		``:                                 {},
		`<x xmlns="vcard-temp:x:update"/>`: {},
		`<x xmlns="vcard-temp:x:update"><photo/></x>`:                                                  {VCardPhotoKnown: true},
		`<x xmlns="vcard-temp:x:update"><photo> 01B87FCD030B72895FF8E88DB57EC525450F000D </photo></x>`: {VCardPhoto: "01b87fcd030b72895ff8e88db57ec525450f000d", VCardPhotoKnown: true},
	} {
		events := servePresence(t, `<presence xmlns="jabber:client" from="bob@example.test/phone">`+x+`</presence>`)
		ev, ok := events[0].(PresenceEvent)
		if !ok || ev.VCardPhoto != want.VCardPhoto || ev.VCardPhotoKnown != want.VCardPhotoKnown {
			t.Errorf("%s: event = %+v", x, events[0])
		}
	}
}

func TestDecodeVCardPhoto(t *testing.T) {
	png := "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"
	encoded := base64.StdEncoding.EncodeToString([]byte(png))
	data, mediaType, err := decodeVCardPhoto(encoded[:8]+"\n  "+encoded[8:], "bob@example.test")
	if err != nil || string(data) != png || mediaType != "image/png" {
		t.Errorf("wrapped PNG = %q, %q, %v", data, mediaType, err)
	}
	if data, _, err := decodeVCardPhoto(" \n", "bob@example.test"); data != nil || err != nil {
		t.Errorf("empty BINVAL = %q, %v", data, err)
	}
	if _, mediaType, err := decodeVCardPhoto(base64.StdEncoding.EncodeToString([]byte("GIF89a\x01\x00\x01\x00")), "bob@example.test"); err != nil || mediaType != "image/gif" {
		t.Errorf("GIF = %q, %v", mediaType, err)
	}
	if _, _, err := decodeVCardPhoto(base64.StdEncoding.EncodeToString([]byte("<svg/>")), "bob@example.test"); err == nil {
		t.Error("a photo that isn't a PNG, JPEG or GIF was let through")
	}
}

// TestPhotoUpdate: our presence's <x/> is empty until we know our photo,
// then carries its hash, an empty <photo/> for none (XEP-0153 §4.1).
func TestPhotoUpdate(t *testing.T) {
	render := func(c *Client) string {
		var b strings.Builder
		e := xml.NewEncoder(&b)
		if _, err := xmlstream.Copy(e, c.photoUpdate()); err != nil {
			t.Fatal(err)
		}
		_ = e.Flush()
		return b.String()
	}
	c := &Client{}
	if got := render(c); got != `<x xmlns="vcard-temp:x:update"></x>` {
		t.Errorf("unknown: %s", got)
	}
	none := ""
	c.ownPhoto = &none
	if got := render(c); got != `<x xmlns="vcard-temp:x:update"><photo></photo></x>` {
		t.Errorf("none: %s", got)
	}
	hash := "01b87fcd030b72895ff8e88db57ec525450f000d"
	c.ownPhoto = &hash
	if got := render(c); got != `<x xmlns="vcard-temp:x:update"><photo>`+hash+`</photo></x>` {
		t.Errorf("known: %s", got)
	}
}
