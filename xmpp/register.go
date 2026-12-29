package xmpp

import (
	"context"
	"crypto/tls"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"

	"mellium.im/xmlstream"
	"mellium.im/xmpp"
	"mellium.im/xmpp/jid"
	"mellium.im/xmpp/stanza"
	"mellium.im/xmpp/stream"
)

// registerFeatureNS is XEP-0077's stream feature, advertised by a server
// pre-authentication to signal that in-band registration (registerNS) is
// allowed on this stream.
const (
	registerFeatureNS = "http://jabber.org/features/iq-register"
	registerNS        = "jabber:iq:register"
)

// Register creates an account on address's server via XEP-0077 in-band
// registration, then closes the connection — it does not log in. Callers
// should Dial with the same credentials afterward. tlsConfig is optional,
// same as Dial's.
//
// address is a bare or full JID; only its domain and localpart are used (the
// localpart becomes the registered username).
func Register(ctx context.Context, address, password string, tlsConfig *tls.Config) error {
	j, err := jid.Parse(address)
	if err != nil {
		return fmt.Errorf("parsing jid %q: %w", address, err)
	}
	username := j.Localpart()
	if username == "" {
		return fmt.Errorf("jid %q has no localpart to register", address)
	}

	if tlsConfig == nil {
		tlsConfig = &tls.Config{ServerName: j.Domain().String()}
	}

	var regErr error
	var offered bool
	conn, _, err := dialStream(ctx, j, tlsConfig)
	if err != nil {
		return fmt.Errorf("dialing %s: %w", j, err)
	}
	ctx, registered := limitLogin(ctx, conn)
	features := []xmpp.StreamFeature{
		requiredStartTLS(tlsConfig),
		registerFeature(username, password, &regErr, &offered),
	}
	session, err := xmpp.NewSession(ctx, j.Domain(), j, conn, 0, xmpp.NewNegotiator(func(*xmpp.Session, *xmpp.StreamConfig) xmpp.StreamConfig {
		return xmpp.StreamConfig{Features: features}
	}))
	if err != nil {
		conn.Close()
		return fmt.Errorf("dialing %s: %w", j, registered(err))
	}
	closeErr := session.Close()
	if err := registered(regErr); err != nil {
		return err
	}
	// A server that doesn't offer in-band registration simply never
	// advertises the stream feature, so Negotiate never runs and regErr stays
	// nil - which used to be reported as success. The account doesn't exist,
	// so the caller's very next Dial fails with "not-authorized" and nothing
	// points at registration as the cause.
	if !offered {
		return fmt.Errorf("%s does not offer in-band registration (XEP-0077); the account was not created", j.Domain())
	}
	if closeErr != nil {
		return fmt.Errorf("closing registration session: %w", closeErr)
	}
	return nil
}

// registerIQ mirrors mellium's own (unexported) legacy-IQ stream features
// (see bind.go): resource binding and in-band registration are both
// negotiated as a plain get/set IQ round trip before normal stanza handling
// begins, rather than through SASL-style challenge/response.
type registerIQ struct {
	stanza.IQ

	Query registerInfo `xml:"jabber:iq:register query"`
	Err   *stanzaError `xml:"error,omitempty"`
}

// registerInfo is what the server asks for to register (XEP-0077 §3.1).
type registerInfo struct {
	Instructions string        `xml:"instructions"`
	Form         *registerForm `xml:"jabber:x:data x"`
	URL          string        `xml:"jabber:x:oob x>url"`
	Fields       []struct {
		XMLName xml.Name
	} `xml:",any"`
}

type registerForm struct {
	Fields []struct {
		Var      string    `xml:"var,attr"`
		Type     string    `xml:"type,attr"`
		Values   []string  `xml:"jabber:x:data value"`
		Required *struct{} `xml:"jabber:x:data required"`
	} `xml:"jabber:x:data field"`
}

// errRegisterNeedsMore is a server asking more than a username and a
// password to register.
var errRegisterNeedsMore = errors.New("the server asks for more than a username and a password")

// registerSubmission is the registration info answers: its data form
// filled in where it has one (§8), else its fields. Either may ask only
// for a username and a password, hidden fields aside.
func registerSubmission(info registerInfo, username, password string) (xml.TokenReader, error) {
	needsMore := func() error {
		err := errRegisterNeedsMore
		for _, s := range []string{strings.TrimSpace(info.Instructions), info.URL} {
			if s != "" {
				err = fmt.Errorf("%w: %s", err, s)
			}
		}
		return err
	}
	given := map[string]string{"username": username, "password": password}
	if info.Form != nil {
		q, ok := info.Form.submit(given)
		if !ok {
			return nil, needsMore()
		}
		return q, nil
	}
	for _, f := range info.Fields {
		if _, ok := given[f.XMLName.Local]; f.XMLName.Space == registerNS && !ok && f.XMLName.Local != "registered" {
			return nil, needsMore()
		}
	}
	return xmlstream.Wrap(
		xmlstream.MultiReader(
			xmlstream.Wrap(xmlstream.Token(xml.CharData(username)), xml.StartElement{Name: xml.Name{Local: "username"}}),
			xmlstream.Wrap(xmlstream.Token(xml.CharData(password)), xml.StartElement{Name: xml.Name{Local: "password"}}),
		),
		xml.StartElement{Name: xml.Name{Space: registerNS, Local: "query"}},
	), nil
}

// submit is the query answering f with given values, by field, and its
// hidden fields as they came; false if it requires a field given lacks.
func (f *registerForm) submit(given map[string]string) (xml.TokenReader, bool) {
	var fields []xml.TokenReader
	for _, field := range f.Fields {
		switch v, ok := given[field.Var]; {
		case ok:
			fields = append(fields, formField(field.Var, v, ""))
		case field.Type == "hidden":
			fields = append(fields, formFieldValues(field.Var, field.Values))
		case field.Type == "fixed" || field.Required == nil:
		default:
			return nil, false
		}
	}
	return xmlstream.Wrap(
		xmlstream.Wrap(xmlstream.MultiReader(fields...), xml.StartElement{
			Name: xml.Name{Space: "jabber:x:data", Local: "x"},
			Attr: []xml.Attr{{Name: xml.Name{Local: "type"}, Value: "submit"}},
		}),
		xml.StartElement{Name: xml.Name{Space: registerNS, Local: "query"}},
	), true
}

// formFieldValues is a data form field with values as they came.
func formFieldValues(name string, values []string) xml.TokenReader {
	var vs []xml.TokenReader
	for _, v := range values {
		vs = append(vs, xmlstream.Wrap(xmlstream.Token(xml.CharData(v)), xml.StartElement{Name: xml.Name{Local: "value"}}))
	}
	return xmlstream.Wrap(xmlstream.MultiReader(vs...), xml.StartElement{
		Name: xml.Name{Local: "field"},
		Attr: []xml.Attr{{Name: xml.Name{Local: "var"}, Value: name}},
	})
}

// registerRoundTrip sends an IQ of typ with payload over a stream being
// negotiated, and reads its answer.
func registerRoundTrip(w xmlstream.TokenWriteFlusher, d *xml.Decoder, typ stanza.IQType, payload xml.TokenReader) (registerInfo, error) {
	reqID := randomID()
	iq := stanza.IQ{XMLName: xml.Name{Space: stanza.NSClient, Local: "iq"}, ID: reqID, Type: typ}
	if _, err := xmlstream.Copy(w, iq.Wrap(payload)); err != nil {
		return registerInfo{}, err
	}
	if err := w.Flush(); err != nil {
		return registerInfo{}, err
	}
	tok, err := d.Token()
	if err != nil {
		return registerInfo{}, err
	}
	start, ok := tok.(xml.StartElement)
	if !ok || start.Name != (xml.Name{Space: stanza.NSClient, Local: "iq"}) {
		return registerInfo{}, fmt.Errorf("registering: %w", stream.BadFormat)
	}
	var resp registerIQ
	if err := d.DecodeElement(&resp, &start); err != nil {
		return registerInfo{}, err
	}
	switch {
	case resp.ID != reqID:
		return registerInfo{}, fmt.Errorf("registering: %w", stream.UndefinedCondition)
	case resp.Type == stanza.ResultIQ:
		return resp.Query, nil
	case resp.Type == stanza.ErrorIQ && resp.Err != nil:
		return registerInfo{}, fmt.Errorf("registering: %w", resp.Err.Error)
	}
	return registerInfo{}, fmt.Errorf("registering: unexpected response type %q", resp.Type)
}

// requiredStartTLS is StartTLS taken as required whether or not the server
// says so: negotiation ends after a list with nothing required, so with
// STARTTLS optional the stream would stop at TLS, before the register
// feature the next list offers. Registration itself needs Secure, never
// sending the password in the clear.
func requiredStartTLS(cfg *tls.Config) xmpp.StreamFeature {
	f := xmpp.StartTLS(cfg)
	parse := f.Parse
	f.Parse = func(ctx context.Context, d *xml.Decoder, start *xml.StartElement) (bool, interface{}, error) {
		_, data, err := parse(ctx, d, start)
		return true, data, err
	}
	return f
}

// registerFeature performs XEP-0077 registration as a stream feature
// negotiation: it's advertised only pre-authentication (Prohibited: Authn),
// so selecting it lets us send the registration IQs before SASL is even in
// play — SASL is deliberately absent from Register's declared feature list,
// so it's never selected and the stream is simply left unauthenticated once
// registration finishes (or fails); *outErr receives the registration
// result, since a StreamFeature can't itself abort DialClientSession short
// of returning a fatal error (which Register turns into a hard error anyway
// via regErr). *offered records whether the server advertised the feature
// at all, so Register can tell "registration refused" apart from "this
// server never offered registration".
func registerFeature(username, password string, outErr *error, offered *bool) xmpp.StreamFeature {
	return xmpp.StreamFeature{
		Name:       xml.Name{Space: registerFeatureNS, Local: "register"},
		Necessary:  xmpp.Secure,
		Prohibited: xmpp.Authn,
		Parse: func(ctx context.Context, d *xml.Decoder, start *xml.StartElement) (bool, interface{}, error) {
			parsed := struct {
				XMLName xml.Name `xml:"http://jabber.org/features/iq-register register"`
			}{}
			return false, nil, d.DecodeElement(&parsed, start)
		},
		Negotiate: func(ctx context.Context, session *xmpp.Session, data interface{}) (xmpp.SessionState, io.ReadWriter, error) {
			*offered = true
			var mask xmpp.SessionState
			r := session.TokenReader()
			defer r.Close()
			d := xml.NewTokenDecoder(r)
			w := session.TokenWriter()
			defer w.Close()

			// Asked first what to send (§3.1), then sent it.
			info, err := registerRoundTrip(w, d, stanza.GetIQ, xmlstream.Wrap(nil, xml.StartElement{Name: xml.Name{Space: registerNS, Local: "query"}}))
			if err == nil {
				var submit xml.TokenReader
				if submit, err = registerSubmission(info, username, password); err == nil {
					_, err = registerRoundTrip(w, d, stanza.SetIQ, submit)
				}
			}
			*outErr = err
			// Never negotiate further (no Authn/Ready mask, no stream restart) -
			// Register closes the session right after this regardless of outcome.
			return mask, nil, nil
		},
	}
}
