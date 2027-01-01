package xmpp

import (
	"context"
	"crypto/tls"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"slices"
	"time"

	"github.com/jim-ww/kage/socks"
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

// AskSignup has the user fill in what a server asks for to register,
// returning their answers by field. An error ends the registration with it.
type AskSignup func(ctx context.Context, form SignupForm) (map[string]string, error)

// Register creates an account on address's server via XEP-0077 in-band
// registration, then closes the connection — it does not log in. Callers
// should Dial with the same credentials afterward. tlsConfig is optional,
// same as Dial's. via, if not nil, is the proxy it goes through.
//
// address is a bare or full JID; only its domain and localpart are used (the
// localpart becomes the registered username).
//
// A server asking for more than a username and a password (a CAPTCHA, an
// email) has ask called, again after each answer it refuses; with a nil ask,
// or what ask can't answer, it fails with a *SignupNeedsMoreError.
func Register(ctx context.Context, address, password string, tlsConfig *tls.Config, via *socks.Proxy, ask AskSignup) error {
	j, err := jid.Parse(address)
	if err != nil {
		return fmt.Errorf("parsing jid %q: %w", address, err)
	}
	if j.Localpart() == "" {
		return fmt.Errorf("jid %q has no localpart to register", address)
	}
	if tlsConfig == nil {
		tlsConfig = &tls.Config{ServerName: j.Domain().String()}
	}
	r := &registration{username: j.Localpart(), password: password, ask: ask}
	for {
		err := r.run(ctx, j, tlsConfig, via)
		if !r.dropped || ctx.Err() != nil {
			return err
		}
		// Gone while the user was answering: servers give a stream that
		// isn't logged in a minute or two. Asked again, on a new one.
		r.refusal = errSignupDropped
	}
}

var errSignupDropped = errors.New("the server closed the connection meanwhile, try again")

// registration is an account being registered.
type registration struct {
	username, password string
	ask                AskSignup

	// refusal is why the last answer wasn't taken, to ask again with.
	refusal error
	// limit ends a stream that the server leaves waiting for LoginTimeout;
	// it's stopped while the user is asked.
	limit *time.Timer

	// How the current stream went. offered is whether the server has
	// registration at all, to tell refused from never offered; dropped,
	// whether the connection was lost after the user was asked.
	offered, dropped bool
	err              error
}

// run registers on a stream of its own.
func (r *registration) run(ctx context.Context, j jid.JID, tlsConfig *tls.Config, via *socks.Proxy) error {
	r.offered, r.dropped, r.err = false, false, nil
	conn, _, err := dialStream(ctx, j, tlsConfig, via)
	if err != nil {
		return fmt.Errorf("dialing %s: %w", j, err)
	}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	r.limit = time.AfterFunc(LoginTimeout, func() { cancel(errNoAnswer) })
	defer r.limit.Stop()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	// cause is why the connection was closed on err, if it was by ctx.
	cause := func(err error) error {
		if stop() {
			return err
		}
		return context.Cause(ctx)
	}

	features := []xmpp.StreamFeature{requiredStartTLS(tlsConfig), registerFeature(r)}
	session, err := xmpp.NewSession(ctx, j.Domain(), j, conn, 0, xmpp.NewNegotiator(func(*xmpp.Session, *xmpp.StreamConfig) xmpp.StreamConfig {
		return xmpp.StreamConfig{Features: features}
	}))
	if err != nil {
		conn.Close()
		return fmt.Errorf("dialing %s: %w", j, cause(err))
	}
	if r.dropped {
		conn.Close()
		return cause(r.err)
	}
	closeErr := session.Close()
	if err := cause(r.err); err != nil {
		return err
	}
	// A server that doesn't offer in-band registration simply never
	// advertises the stream feature, so Negotiate never runs and r.err stays
	// nil - which used to be reported as success. The account doesn't exist,
	// so the caller's very next Dial fails with "not-authorized" and nothing
	// points at registration as the cause.
	if !r.offered {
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
	// Data is what the form's cid: URIs are of (XEP-0231).
	Data   []bitsOfBinary  `xml:"urn:xmpp:bob data"`
	Fields []registerField `xml:",any"`
}

// registerField is one of XEP-0077's own fields, asked for or filled in.
type registerField struct {
	XMLName xml.Name
	Value   string `xml:",chardata"`
}

type registerForm struct {
	Instructions []string            `xml:"jabber:x:data instructions"`
	Fields       []registerFormField `xml:"jabber:x:data field"`
}

type registerFormField struct {
	FormField
	// Media is what the question is about, a CAPTCHA's picture say
	// (XEP-0221).
	Media struct {
		URIs []mediaURI `xml:"urn:xmpp:media-element uri"`
	} `xml:"urn:xmpp:media-element media"`
}

// registerSubmission is the registration info answers, given by field: its
// data form filled in where it has one (§8), else its fields. false if it
// requires a field given lacks.
func registerSubmission(info registerInfo, given map[string]string) (xml.TokenReader, bool) {
	if info.Form != nil {
		return info.Form.submit(given)
	}
	element := func(name, value string) xml.TokenReader {
		return xmlstream.Wrap(xmlstream.Token(xml.CharData(value)), xml.StartElement{Name: xml.Name{Local: name}})
	}
	fields := []xml.TokenReader{element("username", given["username"]), element("password", given["password"])}
	for _, f := range info.Fields {
		name := f.XMLName.Local
		if f.XMLName.Space != registerNS || slices.Contains([]string{"username", "password", "registered"}, name) {
			continue
		}
		v, ok := given[name]
		if !ok && name == "key" {
			v, ok = f.Value, true
		}
		if !ok {
			return nil, false
		}
		fields = append(fields, element(name, v))
	}
	return xmlstream.Wrap(xmlstream.MultiReader(fields...), xml.StartElement{Name: xml.Name{Space: registerNS, Local: "query"}}), true
}

// submit is the query answering f with given values, by field, and its
// hidden fields as they came; false if it requires a field given lacks.
func (f *registerForm) submit(given map[string]string) (xml.TokenReader, bool) {
	var fields []xml.TokenReader
	for _, field := range f.Fields {
		switch v, ok := given[field.Var]; {
		case ok:
			fields = append(fields, formField(field.Var, v, ""))
		case field.Type == "hidden" || isCaptchaLink(field.Var):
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
// registration finishes (or fails). r gets the result, since a StreamFeature
// can't itself abort the negotiation short of returning a fatal error.
func registerFeature(r *registration) xmpp.StreamFeature {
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
			r.offered = true
			tr := session.TokenReader()
			defer tr.Close()
			w := session.TokenWriter()
			defer w.Close()
			r.err = r.negotiate(ctx, w, xml.NewTokenDecoder(tr))
			// Never negotiate further (no Authn/Ready mask, no stream restart) -
			// run closes the session right after this regardless of outcome.
			return 0, nil, nil
		},
	}
}

// negotiate asks the server what to send (§3.1) and sends it, once more for
// each answer of the user's that it refuses: a CAPTCHA is good for one.
func (r *registration) negotiate(ctx context.Context, w xmlstream.TokenWriteFlusher, d *xml.Decoder) error {
	asked := false
	roundTrip := func(typ stanza.IQType, payload xml.TokenReader) (registerInfo, error) {
		info, err := registerRoundTrip(w, d, typ, payload)
		r.dropped = asked && err != nil && !errors.As(err, new(stanza.Error))
		return info, err
	}
	for {
		info, err := roundTrip(stanza.GetIQ, xmlstream.Wrap(nil, xml.StartElement{Name: xml.Name{Space: registerNS, Local: "query"}}))
		if err != nil {
			if r.refusal != nil && !r.dropped {
				return r.refusal
			}
			return err
		}
		given := map[string]string{"username": r.username, "password": r.password}
		form, needed, err := signupForm(info)
		if err != nil {
			return err
		}
		if needed {
			if r.ask == nil {
				return needsMore(info)
			}
			if r.refusal != nil {
				form.Refusal = refusalText(r.refusal)
			}
			asked = true
			r.limit.Stop()
			answers, err := r.ask(ctx, form)
			if err != nil {
				return err
			}
			r.limit.Reset(LoginTimeout)
			for name, v := range answers {
				if name != "username" && name != "password" {
					given[name] = v
				}
			}
		}
		submit, ok := registerSubmission(info, given)
		if !ok {
			return needsMore(info)
		}
		_, err = roundTrip(stanza.SetIQ, submit)
		if err == nil || r.dropped || !needed || !worthAskingAgain(err) {
			return err
		}
		r.refusal = err
	}
}

// worthAskingAgain is whether another answer may be taken where one got err:
// not for a name that's taken, or a server that won't have us for now.
func worthAskingAgain(err error) bool {
	var se stanza.Error
	return errors.As(err, &se) && !slices.Contains([]stanza.Condition{
		stanza.Conflict, stanza.ResourceConstraint, stanza.Forbidden, stanza.JIDMalformed, stanza.InternalServerError,
	}, se.Condition)
}

// refusalText is err as the server worded it, if it did.
func refusalText(err error) string {
	var se stanza.Error
	if errors.As(err, &se) {
		for _, text := range se.Text {
			if text != "" {
				return text
			}
		}
		if se.Condition == stanza.NotAcceptable || se.Condition == stanza.NotAllowed {
			return "the server didn't accept that, try again"
		}
		return string(se.Condition)
	}
	return err.Error()
}
