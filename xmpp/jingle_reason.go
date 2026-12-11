package xmpp

import (
	"encoding/xml"
	"strings"
)

// XEP-0166 §7.4 reason conditions.
const (
	ReasonAlternativeSession     = "alternative-session"
	ReasonBusy                   = "busy"
	ReasonCancel                 = "cancel"
	ReasonConnectivityError      = "connectivity-error"
	ReasonDecline                = "decline"
	ReasonExpired                = "expired"
	ReasonFailedApplication      = "failed-application"
	ReasonFailedTransport        = "failed-transport"
	ReasonGeneralError           = "general-error"
	ReasonGone                   = "gone"
	ReasonIncompatibleParameters = "incompatible-parameters"
	ReasonMediaError             = "media-error"
	ReasonSecurityError          = "security-error"
	ReasonSuccess                = "success"
	ReasonTimeout                = "timeout"
	ReasonUnsupportedApps        = "unsupported-applications"
	ReasonUnsupportedTransports  = "unsupported-transports"
)

// JingleReason is a XEP-0166 <reason/>: why a session ended, or (XEP-0353)
// why a call was rejected, retracted or finished. Condition is one of the
// Reason* conditions; Text is optional human-readable detail.
type JingleReason struct {
	Condition string
	Text      string
}

// MarshalXML writes r as <reason><condition/><text/></reason>, its
// children in the reason's namespace.
func (r JingleReason) MarshalXML(e *xml.Encoder, start xml.StartElement) error {
	if err := e.EncodeToken(start); err != nil {
		return err
	}
	if r.Condition != "" {
		cond := xml.StartElement{Name: xml.Name{Local: r.Condition}}
		if err := e.EncodeToken(cond); err != nil {
			return err
		}
		if err := e.EncodeToken(cond.End()); err != nil {
			return err
		}
	}
	if r.Text != "" {
		if err := e.EncodeElement(r.Text, xml.StartElement{Name: xml.Name{Local: "text"}}); err != nil {
			return err
		}
	}
	return e.EncodeToken(start.End())
}

// UnmarshalXML reads a <reason/>: its first child other than <text/> is
// the condition. Anything else, like an application-specific condition,
// is skipped.
func (r *JingleReason) UnmarshalXML(d *xml.Decoder, start xml.StartElement) error {
	for {
		tok, err := d.Token()
		if err != nil {
			return err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch {
			case t.Name.Local == "text":
				var text string
				if err := d.DecodeElement(&text, &t); err != nil {
					return err
				}
				r.Text = strings.TrimSpace(text)
				continue
			case r.Condition == "" && (t.Name.Space == jingleNS || t.Name.Space == start.Name.Space):
				r.Condition = t.Name.Local
			}
			if err := d.Skip(); err != nil {
				return err
			}
		case xml.EndElement:
			return nil
		}
	}
}
