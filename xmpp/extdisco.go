package xmpp

import (
	"context"
	"encoding/xml"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"mellium.im/xmlstream"
	"mellium.im/xmpp/jid"
	"mellium.im/xmpp/stanza"
)

// extdiscoNS is XEP-0215 External Service Discovery.
const extdiscoNS = "urn:xmpp:extdisco:2"

// ExternalService is a STUN or TURN server the account's server offers
// (XEP-0215), with the credentials to use it, if it needs any.
type ExternalService struct {
	// Type is "stun", "stuns", "turn" or "turns".
	Type string
	Host string
	// Port is 0 when the server doesn't say: the type's default port.
	Port int
	// Transport is "udp" or "tcp", "" when the server doesn't say. Servers
	// may write it in capitals ("typically either TCP or UDP").
	Transport string
	Username  string
	Password  string
}

// extService is a <service/> of a XEP-0215 <services/> or <credentials/>.
type extService struct {
	Type       string `xml:"type,attr"`
	Host       string `xml:"host,attr"`
	Port       string `xml:"port,attr"`
	Transport  string `xml:"transport,attr"`
	Username   string `xml:"username,attr"`
	Password   string `xml:"password,attr"`
	Restricted string `xml:"restricted,attr"`
	// Expires is when Username and Password stop working.
	Expires string `xml:"expires,attr"`
}

type extServices struct {
	Services []extService `xml:"service"`
}

// servicesName is a XEP-0215 <services/>, which a server also pushes when
// its services change (§4.2).
var servicesName = xml.Name{Space: extdiscoNS, Local: "services"}

// handleServicesPush acknowledges our server's push of changed services.
// Nothing is kept to update: services are asked for per call. From anyone
// else it's refused as if unknown.
func (c *Client) handleServicesPush(iq stanza.IQ, t xmlstream.TokenReadEncoder, start *xml.StartElement) error {
	var reply xml.TokenReader = iq.Result(nil)
	if from := iq.From; !from.Equal(jid.JID{}) && !from.Equal(c.JID.Domain()) && !from.Equal(c.JID.Bare()) {
		slog.Warn("ignoring services push from unauthorized sender", "from", from.String())
		reply = jingleErrorReply(iq, stanza.Cancel, stanza.ServiceUnavailable, "")
	}
	_, err := xmlstream.Copy(t, reply)
	return err
}

// restricted is whether the service takes credentials the listing didn't
// give.
func (s extService) restricted() bool {
	return (s.Restricted == "true" || s.Restricted == "1") && s.Username == ""
}

// expired reports whether s's credentials have stopped working by now.
func (s extService) expired(now time.Time) bool {
	t, ok := parseStamp(s.Expires)
	return ok && !t.After(now)
}

// iceService is s as an ExternalService, false when it isn't a STUN or TURN
// server.
func (s extService) iceService() (ExternalService, bool) {
	switch s.Type {
	case "stun", "stuns", "turn", "turns":
	default:
		return ExternalService{}, false
	}
	if s.Host == "" {
		return ExternalService{}, false
	}
	port, err := strconv.Atoi(s.Port)
	if s.Port != "" && (err != nil || port <= 0 || port > 65535) {
		return ExternalService{}, false
	}
	return ExternalService{
		Type:      s.Type,
		Host:      s.Host,
		Port:      port,
		Transport: strings.ToLower(s.Transport),
		Username:  s.Username,
		Password:  s.Password,
	}, true
}

// ICEServices lists the STUN and TURN servers the account's server offers
// (XEP-0215), asking for the credentials of those that need them. Credentials
// are short-lived, so they are asked for per call, not kept.
func (c *Client) ICEServices(ctx context.Context) ([]ExternalService, error) {
	ctx, cancel := c.bound(ctx)
	defer cancel()
	var reply extServices
	query := xmlstream.Wrap(nil, xml.StartElement{Name: servicesName})
	if err := c.session.UnmarshalIQElement(ctx, query, stanza.IQ{Type: stanza.GetIQ, To: c.JID.Domain()}, &reply); err != nil {
		return nil, fmt.Errorf("asking %s for STUN/TURN services: %w", c.JID.Domain(), err)
	}
	var out []ExternalService
	now := c.Now()
	for _, s := range reply.Services {
		if _, ok := s.iceService(); !ok {
			continue
		}
		if s.restricted() || s.expired(now) {
			cred, err := c.extCredentials(ctx, s)
			if err == nil && cred.expired(now) {
				err = fmt.Errorf("credentials expired at %s", cred.Expires)
			}
			if err != nil {
				slog.Warn("no credentials for TURN/STUN service", "host", s.Host, "type", s.Type, "err", err)
				continue
			}
			s.Username, s.Password = cred.Username, cred.Password
		}
		if svc, ok := s.iceService(); ok {
			out = append(out, svc)
		}
	}
	return out, nil
}

// extCredentials asks the server for the credentials of restricted service
// s (XEP-0215's <credentials/>).
func (c *Client) extCredentials(ctx context.Context, s extService) (extService, error) {
	attrs := []xml.Attr{
		{Name: xml.Name{Local: "host"}, Value: s.Host},
		{Name: xml.Name{Local: "type"}, Value: s.Type},
	}
	if s.Port != "" {
		attrs = append(attrs, xml.Attr{Name: xml.Name{Local: "port"}, Value: s.Port})
	}
	query := xmlstream.Wrap(
		xmlstream.Wrap(nil, xml.StartElement{Name: xml.Name{Local: "service"}, Attr: attrs}),
		xml.StartElement{Name: xml.Name{Space: extdiscoNS, Local: "credentials"}},
	)
	var reply extServices
	if err := c.session.UnmarshalIQElement(ctx, query, stanza.IQ{Type: stanza.GetIQ, To: c.JID.Domain()}, &reply); err != nil {
		return extService{}, err
	}
	for _, r := range reply.Services {
		if r.Host == s.Host && r.Type == s.Type && r.Username != "" {
			return r, nil
		}
	}
	return extService{}, fmt.Errorf("no credentials in the reply")
}
