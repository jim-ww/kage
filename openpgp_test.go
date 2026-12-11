package main

import "testing"

func TestHasXMPPUserID(t *testing.T) {
	uids := []string{"Juliet <juliet@example.org>", "xmpp:Juliet@Example.ORG"}
	if !hasXMPPUserID(uids, "juliet@example.org/balcony") {
		t.Error("a User ID with the address differently cased wasn't found")
	}
	if hasXMPPUserID(uids, "romeo@example.org") || hasXMPPUserID([]string{"juliet@example.org"}, "juliet@example.org") {
		t.Error("a User ID without the xmpp: address was taken for it")
	}
}
