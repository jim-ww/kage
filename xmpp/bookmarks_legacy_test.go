package xmpp

import (
	"encoding/xml"
	"slices"
	"strings"
	"testing"
)

const legacySample = `<storage xmlns='storage:bookmarks'>
<conference name='Council' autojoin='true' jid='council@chat.example.org/x'><nick>me</nick><password>pw</password></conference>
<conference jid='quiet@chat.example.org' autojoin='0'/>
<url name='Site' url='https://example.org'/>
</storage>`

func TestLegacyBookmarks(t *testing.T) {
	var s legacyStorage
	if err := xml.Unmarshal([]byte(legacySample), &s); err != nil {
		t.Fatal(err)
	}
	want := []Bookmark{
		{Room: "council@chat.example.org", Name: "Council", Nick: "me", Password: "pw", Autojoin: true},
		{Room: "quiet@chat.example.org"},
	}
	if got := legacyBookmarks(s); !slices.Equal(got, want) {
		t.Fatalf("bookmarks = %+v", got)
	}

	// Dropping one keeps the rest, the url bookmark too.
	s.Elements = slices.DeleteFunc(s.Elements, func(e legacyElem) bool { return e.conferenceRoom() == "council@chat.example.org" })
	raw, err := xml.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	var back legacyStorage
	if err := xml.Unmarshal(raw, &back); err != nil {
		t.Fatalf("written storage %s: %v", raw, err)
	}
	if got := legacyBookmarks(back); !slices.Equal(got, want[1:]) {
		t.Errorf("after removal %+v", got)
	}
	if !strings.Contains(string(raw), "https://example.org") {
		t.Errorf("url bookmark lost: %s", raw)
	}
}

// TestLegacyForeignElements checks what other clients put in the storage
// is written back well-formed: no namespace declared twice.
func TestLegacyForeignElements(t *testing.T) {
	in := `<storage xmlns='storage:bookmarks'><conference jid='a@b' xml:lang='en'><x xmlns='urn:foo' a='1'>t<y/></x></conference><p:q xmlns:p='urn:bar' p:z='2'/></storage>`
	var s legacyStorage
	if err := xml.Unmarshal([]byte(in), &s); err != nil {
		t.Fatal(err)
	}
	raw, err := xml.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	d := xml.NewDecoder(strings.NewReader(string(raw)))
	for {
		tok, err := d.Token()
		if err != nil {
			break
		}
		start, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		seen := map[xml.Name]bool{}
		for _, a := range start.Attr {
			if seen[a.Name] {
				t.Errorf("%s has %s twice: %s", start.Name.Local, a.Name.Local, raw)
			}
			seen[a.Name] = true
		}
		if start.Name.Local == "q" && (start.Name.Space != "urn:bar" || len(start.Attr) == 0) {
			t.Errorf("q lost its namespace or attribute: %s", raw)
		}
	}
	for _, want := range []string{`xml:lang="en"`, `a="1"`, ">t<"} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("%s lost: %s", want, raw)
		}
	}
}
