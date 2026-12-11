package xmpp

import (
	"bytes"
	"encoding/xml"
	"testing"

	"mellium.im/xmlstream"
)

func TestVisibilityCommand(t *testing.T) {
	var buf bytes.Buffer
	e := xml.NewEncoder(&buf)
	r := visibilityCommand("invisible", []xml.Attr{{Name: xml.Name{Local: "probe"}, Value: "true"}})
	if _, err := xmlstream.Copy(e, r); err != nil {
		t.Fatal(err)
	}
	if err := e.Flush(); err != nil {
		t.Fatal(err)
	}
	if got, want := buf.String(), `<invisible xmlns="urn:xmpp:invisible:1" probe="true"></invisible>`; got != want {
		t.Errorf("command = %s, want %s", got, want)
	}
}
