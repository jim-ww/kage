package xmpp

import (
	"context"
	"encoding/xml"
	"strings"
	"testing"

	"mellium.im/xmlstream"
	"mellium.im/xmpp"
)

// TestRegisterNeedsTLSFirst checks registration waits for TLS, and that
// STARTTLS counts as required, so negotiation goes on to the list after
// it where registration is offered.
func TestRegisterNeedsTLSFirst(t *testing.T) {
	d := xml.NewDecoder(strings.NewReader(`<starttls xmlns='urn:ietf:params:xml:ns:xmpp-tls'/>`))
	tok, err := d.Token()
	if err != nil {
		t.Fatal(err)
	}
	start := tok.(xml.StartElement)
	req, _, err := requiredStartTLS(nil).Parse(context.Background(), d, &start)
	if err != nil || !req {
		t.Errorf("optional STARTTLS parsed as required = %v, err %v", req, err)
	}
	var regErr error
	var offered bool
	if f := registerFeature("u", "p", &regErr, &offered); f.Necessary&xmpp.Secure == 0 {
		t.Error("registration doesn't need a secure stream")
	}
}

func registerInfoOf(t *testing.T, query string) registerInfo {
	t.Helper()
	var info registerInfo
	if err := xml.Unmarshal([]byte(query), &info); err != nil {
		t.Fatal(err)
	}
	return info
}

func encodeString(t *testing.T, r xml.TokenReader) string {
	t.Helper()
	var buf strings.Builder
	e := xml.NewEncoder(&buf)
	if _, err := xmlstream.Copy(e, r); err != nil {
		t.Fatal(err)
	}
	if err := e.Flush(); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

// TestRegisterSubmission checks registration answers what the server asks:
// its form where it sends one, hidden fields kept, and refuses when it
// asks for more than a username and a password.
func TestRegisterSubmission(t *testing.T) {
	for _, tc := range []struct {
		name, query, want, wantErr string
	}{{
		name:  "fields",
		query: `<query xmlns='jabber:iq:register'><instructions>Choose</instructions><username/><password/></query>`,
		want:  `<query xmlns="jabber:iq:register"><username>u</username><password>p</password></query>`,
	}, {
		name: "form over fields",
		query: `<query xmlns='jabber:iq:register'><username/><password/><x xmlns='jabber:x:data' type='form'>
			<field type='hidden' var='FORM_TYPE'><value>jabber:iq:register</value></field>
			<field type='fixed'><value>Choose</value></field>
			<field type='text-single' var='username'><required/></field>
			<field type='text-private' var='password'><required/></field>
			<field type='text-single' var='email'/></x></query>`,
		want: `<query xmlns="jabber:iq:register"><x xmlns="jabber:x:data" type="submit"><field var="FORM_TYPE"><value>jabber:iq:register</value></field><field var="username"><value>u</value></field><field var="password"><value>p</value></field></x></query>`,
	}, {
		name:    "email asked",
		query:   `<query xmlns='jabber:iq:register'><instructions>Fill in</instructions><username/><password/><email/></query>`,
		wantErr: "the server asks for more than a username and a password: Fill in",
	}, {
		name: "captcha",
		query: `<query xmlns='jabber:iq:register'><x xmlns='jabber:x:data' type='form'>
			<field var='username'><required/></field><field var='password'><required/></field>
			<field var='ocr'><required/></field></x><x xmlns='jabber:x:oob'><url>https://example.test/register</url></x></query>`,
		wantErr: "the server asks for more than a username and a password: https://example.test/register",
	}} {
		t.Run(tc.name, func(t *testing.T) {
			r, err := registerSubmission(registerInfoOf(t, tc.query), "u", "p")
			if tc.wantErr != "" {
				if err == nil || err.Error() != tc.wantErr {
					t.Fatalf("err = %v, want %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := encodeString(t, r); got != tc.want {
				t.Errorf("submission =\n%s\nwant\n%s", got, tc.want)
			}
		})
	}
}
