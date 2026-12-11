package xmpp

import (
	"encoding/base64"
	"encoding/xml"
	"strings"
	"testing"
	"time"
)

func TestSigncryptRoundTrip(t *testing.T) {
	content := EnvelopeContent{Body: "> hi\nhello <you>", ReplyToID: "m1", ReplyTo: "juliet@capulet.lit", ReplyFallback: 5, ReplaceID: "m2"}
	sealed, err := SealSigncrypt(content, "juliet@capulet.lit/balcony")
	if err != nil {
		t.Fatal(err)
	}
	var e signcryptElem
	if err := xml.Unmarshal(sealed, &e); err != nil {
		t.Fatal(err)
	}
	if len(e.To) != 1 || e.To[0].JID != "juliet@capulet.lit" || len(e.Time) != 1 || e.Rpad == nil || *e.Rpad == "" || len(e.Payload) != 1 {
		t.Fatalf("signcrypt = %s; want a bare to, a time, rpad and a payload", sealed)
	}
	got, err := OpenSigncrypt(sealed, SigncryptCheck{To: "juliet@capulet.lit/phone", SentAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	want := EnvelopeContent{Body: "hello <you>", ReplyToID: "m1", ReplyTo: "juliet@capulet.lit", ReplaceID: "m2"}
	if got != want {
		t.Errorf("content = %+v, want %+v", got, want)
	}
}

func TestSigncryptRejected(t *testing.T) {
	now := time.Now().UTC()
	stamp := now.Format(time.RFC3339)
	for _, tc := range []struct {
		name, xml string
	}{
		{"for someone else", `<signcrypt xmlns='urn:xmpp:openpgp:0'><to jid='mallory@evil.lit'/><time stamp='` + stamp + `'/><payload/></signcrypt>`},
		{"no to", `<signcrypt xmlns='urn:xmpp:openpgp:0'><time stamp='` + stamp + `'/><payload/></signcrypt>`},
		{"no time", `<signcrypt xmlns='urn:xmpp:openpgp:0'><to jid='juliet@capulet.lit'/><payload/></signcrypt>`},
		{"two times", `<signcrypt xmlns='urn:xmpp:openpgp:0'><to jid='juliet@capulet.lit'/><time stamp='` + stamp + `'/><time stamp='` + stamp + `'/><payload/></signcrypt>`},
		{"no payload", `<signcrypt xmlns='urn:xmpp:openpgp:0'><to jid='juliet@capulet.lit'/><time stamp='` + stamp + `'/></signcrypt>`},
		{"old", `<signcrypt xmlns='urn:xmpp:openpgp:0'><to jid='juliet@capulet.lit'/><time stamp='2014-07-10T17:06:00+02:00'/><payload/></signcrypt>`},
		{"crypt", `<crypt xmlns='urn:xmpp:openpgp:0'><to jid='juliet@capulet.lit'/><time stamp='` + stamp + `'/><payload/></crypt>`},
		{"trailing", `<signcrypt xmlns='urn:xmpp:openpgp:0'><to jid='juliet@capulet.lit'/><time stamp='` + stamp + `'/><payload/></signcrypt><x/>`},
	} {
		if _, err := OpenSigncrypt([]byte(tc.xml), SigncryptCheck{To: "juliet@capulet.lit", SentAt: now}); err == nil {
			t.Errorf("%s: accepted", tc.name)
		}
	}
}

func TestSigncryptAccepted(t *testing.T) {
	now := time.Now().UTC()
	// XEP-0374 §2.2: a body in jabber:server too; one of several to's.
	got, err := OpenSigncrypt([]byte(`<signcrypt xmlns='urn:xmpp:openpgp:0'><to jid='romeo@montague.lit'/><to jid='Juliet@capulet.lit'/><time stamp='`+now.Format(time.RFC3339)+`'/><payload><body xmlns='jabber:server'>hi</body></payload></signcrypt>`),
		SigncryptCheck{To: "juliet@capulet.lit", SentAt: now})
	if err != nil || got.Body != "hi" {
		t.Fatalf("content = %+v, %v", got, err)
	}
}

func TestOpenPGPMessage(t *testing.T) {
	msg, err := newMessage("bob@example.test", "secret", SendOptions{OpenPGP: []byte{1, 2, 3}, ReplyToID: "r", ReplaceID: "c"})
	if err != nil {
		t.Fatal(err)
	}
	out, err := xml.Marshal(msg)
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	for _, want := range []string{
		`<openpgp xmlns="urn:xmpp:openpgp:0">AQID</openpgp>`,
		`<body>` + openPGPFallbackBody + `</body>`,
		`<store xmlns="urn:xmpp:hints">`,
		`<encryption xmlns="urn:xmpp:eme:0" namespace="urn:xmpp:openpgp:0">`,
	} {
		if !strings.Contains(s, want) {
			t.Errorf("message lacks %s: %s", want, s)
		}
	}
	for _, leak := range []string{"secret", "reply", "replace"} {
		if strings.Contains(s, leak) {
			t.Errorf("message has %s beside the payload: %s", leak, s)
		}
	}

	data := base64.StdEncoding.EncodeToString([]byte("ciphertext"))
	_, events := serveMessage(t, `<message xmlns="jabber:client" from="bob@example.test/phone" to="alice@example.test/laptop" type="chat" id="m1">`+
		`<body>`+openPGPFallbackBody+`</body><encryption xmlns="urn:xmpp:eme:0" namespace="urn:xmpp:openpgp:0"/>`+
		`<replace xmlns="urn:xmpp:message-correct:0" id="spoofed"/>`+
		`<openpgp xmlns="urn:xmpp:openpgp:0">`+data[:4]+"\n"+data[4:]+`</openpgp></message>`)
	ms := messages(events)
	if len(ms) != 1 || string(ms[0].OpenPGP) != "ciphertext" || ms[0].Body != "" || ms[0].ReplaceID != "" || ms[0].Unreadable != "" {
		t.Fatalf("events = %+v; want the OpenPGP message alone", ms)
	}
}
