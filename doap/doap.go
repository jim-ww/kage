// Package doap reads kage.doap, the list of specs kage implements in the
// format of XEP-0453 (DOAP usage in XMPP).
package doap

import (
	"encoding/xml"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Spec is one RFC or XEP kage.doap lists.
type Spec struct {
	// ID is "XEP-0030" or "RFC 6120".
	ID  string
	URL string
	// Status is XEP-0453's: complete, partial, planned, deprecated,
	// removed or wontfix. "" for an RFC: DOAP lists those without one.
	Status string
	// Version is the spec version it was audited against, "" if it hasn't
	// been.
	Version string
	Note    string
}

// IsXEP reports whether s is a XEP, not an RFC.
func (s Spec) IsXEP() bool { return strings.HasPrefix(s.ID, "XEP-") }

// Number is s's number without its prefix: "0030", "6120".
func (s Spec) Number() string {
	_, n, _ := strings.Cut(s.ID, " ")
	if s.IsXEP() {
		n = strings.TrimPrefix(s.ID, "XEP-")
	}
	return n
}

type resource struct {
	URL string `xml:"http://www.w3.org/1999/02/22-rdf-syntax-ns# resource,attr"`
}

type file struct {
	Project struct {
		Implements []struct {
			resource
			XEP *struct {
				XEP     resource `xml:"https://linkmauve.fr/ns/xmpp-doap# xep"`
				Status  string   `xml:"https://linkmauve.fr/ns/xmpp-doap# status"`
				Version string   `xml:"https://linkmauve.fr/ns/xmpp-doap# version"`
				Note    string   `xml:"https://linkmauve.fr/ns/xmpp-doap# note"`
			} `xml:"https://linkmauve.fr/ns/xmpp-doap# SupportedXep"`
		} `xml:"http://usefulinc.com/ns/doap# implements"`
	} `xml:"http://usefulinc.com/ns/doap# Project"`
}

var (
	xepURL = regexp.MustCompile(`^https://xmpp\.org/extensions/xep-(\d{4})\.html$`)
	rfcURL = regexp.MustCompile(`^https://xmpp\.org/rfcs/rfc(\d+)\.html$`)
)

// statuses are XEP-0453's.
var statuses = []string{"complete", "partial", "planned", "deprecated", "removed", "wontfix"}

// Parse reads a DOAP file's specs, in its order. It fails on an entry it
// can't place, an unknown status or a spec listed twice.
func Parse(raw []byte) ([]Spec, error) {
	var f file
	if err := xml.Unmarshal(raw, &f); err != nil {
		return nil, err
	}
	var specs []Spec
	seen := map[string]bool{}
	for _, im := range f.Project.Implements {
		var s Spec
		switch {
		case im.XEP != nil:
			m := xepURL.FindStringSubmatch(im.XEP.XEP.URL)
			if m == nil {
				return nil, fmt.Errorf("not a XEP's URL: %q", im.XEP.XEP.URL)
			}
			s = Spec{ID: "XEP-" + m[1], URL: m[0], Status: im.XEP.Status, Version: im.XEP.Version, Note: strings.Join(strings.Fields(im.XEP.Note), " ")}
		case rfcURL.MatchString(im.URL):
			s = Spec{ID: "RFC " + rfcURL.FindStringSubmatch(im.URL)[1], URL: im.URL}
		default:
			return nil, fmt.Errorf("<implements> is neither an RFC nor a XEP: %q", im.URL)
		}
		if s.IsXEP() && !slices.Contains(statuses, s.Status) {
			return nil, fmt.Errorf("%s: unknown status %q", s.ID, s.Status)
		}
		if seen[s.ID] {
			return nil, fmt.Errorf("%s listed twice", s.ID)
		}
		seen[s.ID] = true
		specs = append(specs, s)
	}
	return specs, nil
}
