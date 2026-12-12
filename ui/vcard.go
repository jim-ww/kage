package ui

import (
	"strings"

	"github.com/jim-ww/kage/ui/modal"
)

// VCard is what a contact's vCard says about them (XEP-0054). An empty one
// is a contact without one.
type VCard struct {
	FullName     string
	Nickname     string
	Birthday     string
	Emails       []string
	Phones       []string
	URLs         []string
	Organization string
	Title        string
	Role         string
	Address      string
	TimeZone     string
	Description  string
}

// VCardMsg reports the result of Daemon.ContactVCard.
type VCardMsg struct {
	AccountIdx int
	JID        string
	Card       VCard
	Err        error
}

// VCardSavedMsg reports the result of Daemon.SaveVCard.
type VCardSavedMsg struct {
	AccountIdx int
	Err        error
}

// vcardLines are the info screen lines for card; emails, phones and links
// copy themselves.
func vcardLines(card VCard) []modal.Line {
	var lines []modal.Line
	add := func(label, value string) {
		if value != "" {
			lines = append(lines, modal.Line{Text: label + ": " + value})
		}
	}
	addEach := func(label string, values []string) {
		for _, v := range values {
			lines = append(lines, modal.Line{Text: label + ": " + v, Value: v})
		}
	}
	add("Name", card.FullName)
	add("Nickname", card.Nickname)
	add("Birthday", card.Birthday)
	addEach("Email", card.Emails)
	addEach("Phone", card.Phones)
	addEach("Link", card.URLs)
	add("Organization", card.Organization)
	add("Title", card.Title)
	add("Role", card.Role)
	add("Location", card.Address)
	add("Time zone", card.TimeZone)
	if card.Description != "" {
		lines = append(lines, modal.Line{Text: "About:"})
		for l := range strings.SplitSeq(card.Description, "\n") {
			lines = append(lines, modal.Line{Text: "  " + strings.TrimRight(l, " \t\r")})
		}
	}
	return lines
}
