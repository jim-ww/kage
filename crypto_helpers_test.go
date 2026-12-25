package main

import (
	"testing"

	"github.com/jim-ww/kage/xmpp"
	omemolib "github.com/jim-ww/omemo-go"
)

// TestLegacyOmemoBodyXMLChars: a legacy OMEMO payload, the body itself
// and never parsed as XML, keeps only what a <body> could hold.
func TestLegacyOmemoBodyXMLChars(t *testing.T) {
	content, err := omemoContent(omemolib.ProtocolV1, []byte("hi \x1b[31mred\x1b[m\x00\nnext\xff"), xmpp.EnvelopeCheck{})
	if err != nil {
		t.Fatal(err)
	}
	if want := "hi [31mred[m\nnext�"; content.Body != want {
		t.Fatalf("body = %q, want %q", content.Body, want)
	}
}
