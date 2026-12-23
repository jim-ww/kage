package xmpp

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"testing"
	"time"

	"mellium.im/xmpp"
	"mellium.im/xmpp/jid"
	"mellium.im/xmpp/stream"
)

// passwordForm is a server's password change form (XEP-0077 §3.3.2,
// Example 21), with extra as more fields.
const passwordForm = `<query xmlns='jabber:iq:register'><x xmlns='jabber:x:data' type='form'>` +
	`<title>Password Change</title>` +
	`<field type='hidden' var='FORM_TYPE'><value>jabber:iq:register:changepassword</value></field>` +
	`<field type='text-single' label='Username' var='username'><required/></field>` +
	`<field type='text-private' label='Old Password' var='old_password'><required/></field>` +
	`<field type='text-private' label='New Password' var='password'><required/></field>` +
	`%s</x></query><error code='401' type='modify'><not-authorized xmlns='urn:ietf:params:xml:ns:xmpp-stanzas'/></error>`

// changePasswordIQ is what a password change sends: plain fields or a
// submitted form.
type changePasswordIQ struct {
	ID    string `xml:"id,attr"`
	Query struct {
		Username string `xml:"username"`
		Password string `xml:"password"`
		Form     *struct {
			Type   string `xml:"type,attr"`
			Fields []struct {
				Var    string   `xml:"var,attr"`
				Values []string `xml:"value"`
			} `xml:"field"`
		} `xml:"jabber:x:data x"`
	} `xml:"jabber:iq:register query"`
}

// TestChangePasswordAnswersTheServersForm checks a server answering a
// password change with a form (XEP-0077 §3.3.2) gets it back filled in,
// the old password asked for only then, and one asking for more is
// refused without a submission.
func TestChangePasswordAnswersTheServersForm(t *testing.T) {
	for _, tc := range []struct {
		name, extra string
		formFirst   bool
		wantErr     error
	}{
		{name: "plain"},
		{name: "form", formFirst: true},
		{name: "form asking for more", formFirst: true, extra: `<field type='text-single' label='Email' var='email'><required/></field>`, wantErr: ErrPasswordFormNeedsMore},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			ours, theirs := net.Pipe()
			defer ours.Close()
			defer theirs.Close()
			me := jid.MustParse("me@example.test/laptop")
			ready := func(context.Context, *stream.Info, *stream.Info, *xmpp.Session, any) (xmpp.SessionState, io.ReadWriter, any, error) {
				return xmpp.Ready, nil, nil, nil
			}
			session, err := xmpp.NewSession(ctx, me.Domain(), me, ours, xmpp.Ready, ready)
			if err != nil {
				t.Fatal(err)
			}
			go session.Serve(nil)
			c := &Client{JID: me.Bare(), session: session}

			sent := make(chan changePasswordIQ, 2)
			go func() {
				dec := xml.NewDecoder(theirs)
				for n := 0; ; n++ {
					var iq changePasswordIQ
					tok, err := dec.Token()
					if err != nil {
						return
					}
					start, ok := tok.(xml.StartElement)
					if !ok || start.Name.Local != "iq" {
						continue
					}
					if err := dec.DecodeElement(&iq, &start); err != nil {
						return
					}
					sent <- iq
					reply := fmt.Sprintf(`<iq xmlns='jabber:client' type='result' id='%s'/>`, iq.ID)
					if n == 0 && tc.formFirst {
						reply = fmt.Sprintf(`<iq xmlns='jabber:client' type='error' id='%s'>`+passwordForm+`</iq>`, iq.ID, tc.extra)
					}
					io.WriteString(theirs, reply)
				}
			}()

			asked := false
			err = c.ChangePassword(ctx, "newpw", func() (string, error) { asked = true; return "oldpw", nil })
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if asked != tc.formFirst {
				t.Errorf("old password asked for: %v, want %v", asked, tc.formFirst)
			}
			first := <-sent
			if first.Query.Username != "me" || first.Query.Password != "newpw" {
				t.Errorf("first query = %+v", first.Query)
			}
			if !tc.formFirst || tc.wantErr != nil {
				select {
				case iq := <-sent:
					t.Errorf("sent another query: %+v", iq.Query)
				case <-time.After(50 * time.Millisecond):
				}
				return
			}
			second := <-sent
			got := map[string]string{}
			if second.Query.Form == nil || second.Query.Form.Type != "submit" {
				t.Fatalf("second query = %+v, want a submitted form", second.Query)
			}
			for _, f := range second.Query.Form.Fields {
				if len(f.Values) == 1 {
					got[f.Var] = f.Values[0]
				}
			}
			want := map[string]string{"FORM_TYPE": "jabber:iq:register:changepassword", "username": "me", "old_password": "oldpw", "password": "newpw"}
			if fmt.Sprint(got) != fmt.Sprint(want) {
				t.Errorf("submitted %v, want %v", got, want)
			}
		})
	}
}
