package xmpp

import (
	"encoding/xml"
	"strings"
	"testing"
)

// TestInnerXML checks an element's content comes back whole, namespaces
// included, when decoded from a token stream.
func TestInnerXML(t *testing.T) {
	src := `<extensions xmlns="urn:xmpp:bookmarks:1"><state xmlns="urn:example:client" pinned="1"><note>hi</note></state><other xmlns="urn:example:other"/></extensions>`
	var got innerXML
	d := xml.NewTokenDecoder(xml.NewDecoder(strings.NewReader(src)))
	if err := d.Decode(&got); err != nil {
		t.Fatal(err)
	}
	var back struct {
		State struct {
			Pinned string `xml:"pinned,attr"`
			Note   string `xml:"urn:example:client note"`
		} `xml:"urn:example:client state"`
		Other *struct{} `xml:"urn:example:other other"`
	}
	if err := xml.Unmarshal([]byte("<x>"+string(got)+"</x>"), &back); err != nil {
		t.Fatalf("re-reading %q: %v", got, err)
	}
	if back.State.Pinned != "1" || back.State.Note != "hi" || back.Other == nil {
		t.Errorf("innerXML = %q", got)
	}
}
