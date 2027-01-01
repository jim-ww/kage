package xmpp

import (
	"context"
	"encoding/xml"
	"maps"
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
	if f := registerFeature(&registration{}); f.Necessary&xmpp.Secure == 0 {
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

// answer is what registering with the server asking info sends, after asking
// the user form.
func answer(info registerInfo, answers map[string]string) (form SignupForm, needed bool, submit xml.TokenReader, err error) {
	if form, needed, err = signupForm(info); err != nil {
		return form, needed, nil, err
	}
	given := map[string]string{"username": "u", "password": "p"}
	maps.Copy(given, answers)
	submit, ok := registerSubmission(info, given)
	if !ok {
		err = needsMore(info)
	}
	return form, needed, submit, err
}

// TestRegisterSubmission checks registration answers what the server asks:
// its form where it sends one, hidden fields kept, asking the user for what
// isn't a username or a password, and refuses what can't be answered.
func TestRegisterSubmission(t *testing.T) {
	const (
		x     = `<query xmlns='jabber:iq:register'><instructions>Old client</instructions><x xmlns='jabber:x:data' type='form'>`
		who   = `<field var='username'><required/></field><field var='password'><required/></field>`
		media = `<media xmlns='urn:xmpp:media-element'><uri type='image/png'> https://example.test/c.png </uri><uri type='image/png'>cid:sha1+1@bob.xmpp.org</uri></media>`
		bob   = `<data xmlns='urn:xmpp:bob' cid='sha1+1@bob.xmpp.org' max-age='0' type='image/png'>cGlj
IQ==</data>`
		oob    = `<x xmlns='jabber:x:oob'><url>https://example.test/register</url></x>`
		begin  = `<query xmlns="jabber:iq:register"><x xmlns="jabber:x:data" type="submit">`
		sentUP = `<field var="username"><value>u</value></field><field var="password"><value>p</value></field>`
	)
	for _, tc := range []struct {
		name, query string
		answers     map[string]string
		// asked is the form's fields, those required with a *, and then
		// its instructions, picture and link to one.
		asked, want, wantErr string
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
		want: begin + `<field var="FORM_TYPE"><value>jabber:iq:register</value></field>` + sentUP + `</x></query>`,
	}, {
		name:    "email asked",
		query:   `<query xmlns='jabber:iq:register'><instructions>Fill in</instructions><username/><key>k</key><password/><email/></query>`,
		answers: map[string]string{"email": "a@b"},
		asked:   "Email*|Fill in||",
		want:    `<query xmlns="jabber:iq:register"><username>u</username><password>p</password><key>k</key><email>a@b</email></query>`,
	}, {
		name:    "only on a page",
		query:   `<query xmlns='jabber:iq:register'><instructions>Visit us</instructions>` + oob + `</query>`,
		wantErr: "the server asks for more than a username and a password: Visit us: https://example.test/register",
	}, {
		name: "captcha",
		query: x + `<instructions>Choose</instructions><field type='hidden' var='challenge'><value>c1</value></field>` + who +
			`<field var='captcha-fallback-text' type='fixed'><value>Visit the page</value></field>
			<field var='captcha-fallback-url' type='text-single'><value>https://example.test/c/image</value></field>
			<field var='ocr' label='Text'>` + media + `</field><field var='SHA-256' label='93C7A'/></x>` + bob + `</query>`,
		answers: map[string]string{"ocr": "7nHL3"},
		asked:   "Text*|Choose|pic!|",
		want: begin + `<field var="challenge"><value>c1</value></field>` + sentUP +
			`<field var="captcha-fallback-url"><value>https://example.test/c/image</value></field><field var="ocr"><value>7nHL3</value></field></x></query>`,
	}, {
		name:    "captcha elsewhere, a choice of two",
		query:   x + who + `<field var='ocr'>` + media + `</field><field var='qa' label='2+2?'/><field var='audio_recog'/></x></query>`,
		answers: map[string]string{"qa": "4"},
		asked:   "Enter the text you see,2+2?|Old client||https://example.test/c.png",
		want:    begin + sentUP + `<field var="qa"><value>4</value></field></x></query>`,
	}, {
		name:    "captcha by link only",
		query:   x + who + `<field var='ocr'/><field var='url'><value>https://example.test/c</value></field></x></query>`,
		answers: map[string]string{"ocr": "a"},
		asked:   "Enter the text you see*|Old client||https://example.test/c",
		want:    begin + sentUP + `<field var="ocr"><value>a</value></field><field var="url"><value>https://example.test/c</value></field></x></query>`,
	}, {
		name:    "more captchas than can be answered",
		query:   x + `<field type='hidden' var='answers'><value>2</value></field>` + who + `<field var='qa'/><field var='SHA-256'/></x>` + oob + `</query>`,
		wantErr: "the server asks for more than a username and a password: Old client: https://example.test/register",
	}, {
		name:    "computation only, and an email",
		query:   x + who + `<field var='email'><required/></field><field var='SHA-256'/></x></query>`,
		wantErr: "the server asks for more than a username and a password: Old client",
	}, {
		name:    "a link that isn't to the web",
		query:   x + who + `<field var='ocr'><required/><media xmlns='urn:xmpp:media-element'><uri type='image/png'>file:///etc/passwd</uri></media></field></x></query>`,
		wantErr: "the server asks for more than a username and a password: Old client",
	}} {
		t.Run(tc.name, func(t *testing.T) {
			form, needed, r, err := answer(registerInfoOf(t, tc.query), tc.answers)
			if tc.wantErr != "" {
				if err == nil || err.Error() != tc.wantErr {
					t.Fatalf("err = %v, want %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if needed != (tc.asked != "") {
				t.Errorf("asks the user: %v", needed)
			} else if needed {
				var labels []string
				for _, f := range form.Fields {
					if f.Required != nil {
						f.Label += "*"
					}
					labels = append(labels, f.Label)
				}
				if got := strings.Join([]string{strings.Join(labels, ","), form.Instructions, string(form.Picture), form.PictureURL}, "|"); got != tc.asked {
					t.Errorf("asks %q, want %q", got, tc.asked)
				}
			}
			if got := encodeString(t, r); got != tc.want {
				t.Errorf("submission =\n%s\nwant\n%s", got, tc.want)
			}
		})
	}
}
