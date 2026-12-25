package xmpp

import (
	"encoding/xml"
	"strings"
	"testing"

	"mellium.im/xmpp/jid"
)

func TestMAMResultDecode(t *testing.T) {
	raw := `<message xmlns="jabber:client" from="mam.example.com" to="me@example.com/res" id="aeb213">
  <result xmlns="urn:xmpp:mam:2" queryid="f27" id="28482-98726-73623">
    <forwarded xmlns="urn:xmpp:forward:0">
      <delay xmlns="urn:xmpp:delay" stamp="2010-07-10T23:08:25Z"/>
      <message xmlns="jabber:client" from="juliet@capulet.lit/balcony" to="romeo@montague.lit" id="hgn27" type="chat">
        <body>Wherefore art thou, Romeo?</body>
      </message>
    </forwarded>
  </result>
</message>`

	d := xml.NewDecoder(strings.NewReader(raw))
	var msg messageBody
	tok, err := d.Token()
	if err != nil {
		t.Fatal(err)
	}
	start := tok.(xml.StartElement)
	if err := d.DecodeElement(&msg, &start); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if msg.MAMResult == nil {
		t.Fatal("MAMResult is nil")
	}
	if msg.MAMResult.ID != "28482-98726-73623" {
		t.Errorf("archive id = %q", msg.MAMResult.ID)
	}
	if msg.MAMResult.Forwarded.Delay.Stamp != "2010-07-10T23:08:25Z" {
		t.Errorf("delay stamp = %q", msg.MAMResult.Forwarded.Delay.Stamp)
	}
	inner := msg.MAMResult.Forwarded.Message
	if inner.From.String() != "juliet@capulet.lit/balcony" {
		t.Errorf("inner from = %q", inner.From.String())
	}
	if inner.Body != "Wherefore art thou, Romeo?" {
		t.Errorf("inner body = %q", inner.Body)
	}
	if inner.ID != "hgn27" {
		t.Errorf("inner id = %q", inner.ID)
	}
}

// TestDispatchArchiveResultChatState pins that a message carrying a chat
// state next to its content is kept, and a bare chat state is dropped.
func TestDispatchArchiveResultChatState(t *testing.T) {
	for _, tc := range []struct {
		name  string
		inner string
		want  bool
	}{
		{"body with active", `<body>hi</body><active xmlns="http://jabber.org/protocol/chatstates"/>`, true},
		{"omemo v1 with active", `<encrypted xmlns="eu.siacs.conversations.axolotl"><header sid="1"><iv>AA==</iv></header><payload>AA==</payload></encrypted><active xmlns="http://jabber.org/protocol/chatstates"/>`, true},
		{"bare composing", `<composing xmlns="http://jabber.org/protocol/chatstates"/>`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := `<message xmlns="jabber:client" to="me@example.com/res"><result xmlns="urn:xmpp:mam:2" queryid="q1" id="a1"><forwarded xmlns="urn:xmpp:forward:0"><delay xmlns="urn:xmpp:delay" stamp="2010-07-10T23:08:25Z"/><message xmlns="jabber:client" from="juliet@capulet.lit/balcony" to="me@example.com" id="m1" type="chat">` + tc.inner + `</message></forwarded></result></message>`
			d := xml.NewDecoder(strings.NewReader(raw))
			tok, err := d.Token()
			if err != nil {
				t.Fatal(err)
			}
			start := tok.(xml.StartElement)
			var msg messageBody
			if err := d.DecodeElement(&msg, &start); err != nil {
				t.Fatalf("decode: %v", err)
			}

			c := &Client{}
			ch := make(chan ArchivedMessage, 1)
			c.mamWaiters = map[string]mamWaiter{"q1": {ch: ch}}
			c.dispatchArchiveResult(msg.MAMResult, jid.JID{})

			select {
			case <-ch:
				if !tc.want {
					t.Fatal("bare chat state delivered")
				}
			default:
				if tc.want {
					t.Fatal("message with chat state dropped")
				}
			}
		})
	}
}

// TestDispatchArchiveResultReply pins that a XEP-0461 <reply/> on a
// backfilled message survives into ArchivedMessage.ReplyToID (and that the
// in-band fallback quote some peers send alongside it gets stripped from
// Body, same as the live path) - this used to be silently dropped, which
// made replies vanish for the recipient if the message only ever arrived via
// MAM (offline delivery, reconnect catch-up) and reappear reply-less for the
// sender too if their own copy was later resynced the same way.
func TestDispatchArchiveResultReply(t *testing.T) {
	raw := `<message xmlns="jabber:client" from="mam.example.com" to="me@example.com/res" id="aeb213">
  <result xmlns="urn:xmpp:mam:2" queryid="q1" id="28482-98726-73623">
    <forwarded xmlns="urn:xmpp:forward:0">
      <delay xmlns="urn:xmpp:delay" stamp="2010-07-10T23:08:25Z"/>
      <message xmlns="jabber:client" from="juliet@capulet.lit/balcony" to="romeo@montague.lit" id="hgn27" type="chat">
        <body>&gt; Art thou mad?
No, just late.</body>
        <reply xmlns="urn:xmpp:reply:0" id="orig1" to="romeo@montague.lit"/>
        <fallback xmlns="urn:xmpp:fallback:0" for="urn:xmpp:reply:0"><body start="0" end="16"/></fallback>
      </message>
    </forwarded>
  </result>
</message>`

	d := xml.NewDecoder(strings.NewReader(raw))
	var msg messageBody
	tok, err := d.Token()
	if err != nil {
		t.Fatal(err)
	}
	start := tok.(xml.StartElement)
	if err := d.DecodeElement(&msg, &start); err != nil {
		t.Fatalf("decode: %v", err)
	}
	r := msg.MAMResult

	c := &Client{}
	ch := make(chan ArchivedMessage, 1)
	c.mamWaiters = map[string]mamWaiter{"q1": {ch: ch}}
	c.dispatchArchiveResult(r, jid.JID{})

	select {
	case am := <-ch:
		if am.ReplyToID != "orig1" {
			t.Errorf("ReplyToID = %q, want %q", am.ReplyToID, "orig1")
		}
		if am.Body != "No, just late." {
			t.Errorf("Body = %q, want %q", am.Body, "No, just late.")
		}
	default:
		t.Fatal("dispatchArchiveResult did not deliver to waiter")
	}
}

// TestMAMFinCompleteDecode pins the shape decodeMAMFin has to cope with: the
// whole response <iq>, since that is what Session.SendIQ returns. Reading
// complete off that element directly (rather than the nested <fin>) silently
// yields false for every page any server ever sends, which left MAM paging
// running past the end of the archive into the empty-page recovery path on
// every single sync.
func TestMAMFinCompleteDecode(t *testing.T) {
	for _, tc := range []struct {
		name     string
		raw      string
		want     bool
		wantLast string
	}{
		{
			name: "complete",
			raw: `<iq xmlns="jabber:client" type="result" id="q1" from="me@example.com" to="me@example.com/res">
  <fin xmlns="urn:xmpp:mam:2" complete="true">
    <set xmlns="http://jabber.org/protocol/rsm"><first index="0">a1</first><last>a9</last></set>
  </fin>
</iq>`,
			want:     true,
			wantLast: "a9",
		},
		{
			name: "more pages to come",
			raw: `<iq xmlns="jabber:client" type="result" id="q2" from="me@example.com" to="me@example.com/res">
  <fin xmlns="urn:xmpp:mam:2">
    <set xmlns="http://jabber.org/protocol/rsm"><first index="0">b1</first><last>b9</last></set>
  </fin>
</iq>`,
			want:     false,
			wantLast: "b9",
		},
		{
			name:     "empty archive is still complete",
			raw:      `<iq xmlns="jabber:client" type="result" id="q3"><fin xmlns="urn:xmpp:mam:2" complete="true"><set xmlns="http://jabber.org/protocol/rsm"/></fin></iq>`,
			want:     true,
			wantLast: "",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := decodeMAMFin(xml.NewDecoder(strings.NewReader(tc.raw)))
			if err != nil {
				t.Fatalf("decodeMAMFin: %v", err)
			}
			if got.Complete != tc.want {
				t.Errorf("complete = %v, want %v", got.Complete, tc.want)
			}
			// Last is what the next page resumes after; it has to survive even
			// when every result on the page was filtered out of Items, which is
			// the case that used to strand a sync mid-archive.
			if got.Last != tc.wantLast {
				t.Errorf("last = %q, want %q", got.Last, tc.wantLast)
			}
		})
	}
}

func TestDecodeMAMFinStable(t *testing.T) {
	for raw, want := range map[string]bool{
		`<iq xmlns="jabber:client" type="result" id="q"><fin xmlns="urn:xmpp:mam:2" stable="false"/></iq>`: true,
		`<iq xmlns="jabber:client" type="result" id="q"><fin xmlns="urn:xmpp:mam:2" stable="true"/></iq>`:  false,
		`<iq xmlns="jabber:client" type="result" id="q"><fin xmlns="urn:xmpp:mam:2"/></iq>`:                false,
	} {
		got, err := decodeMAMFin(xml.NewDecoder(strings.NewReader(raw)))
		if err != nil {
			t.Fatal(err)
		}
		if got.Unstable != want {
			t.Errorf("%s: unstable %v, want %v", raw, got.Unstable, want)
		}
	}
}

// TestMAMErrorReply: an archive query's error reply is its error, not an
// empty page - item-not-found, for an archive ID the server doesn't know
// (XEP-0313 §5.1.2), told apart by ArchiveIDUnknown.
func TestMAMErrorReply(t *testing.T) {
	raw := `<iq xmlns="jabber:client" type="error" id="q4"><error type="cancel"><item-not-found xmlns="urn:ietf:params:xml:ns:xmpp-stanzas"/></error></iq>`
	_, err := decodeMAMFin(xml.NewDecoder(strings.NewReader(raw)))
	if !ArchiveIDUnknown(err) {
		t.Fatalf("item-not-found reply: %v", err)
	}
	raw = `<iq xmlns="jabber:client" type="error" id="q5"><error type="cancel"><feature-not-implemented xmlns="urn:ietf:params:xml:ns:xmpp-stanzas"/></error></iq>`
	if _, err := decodeMAMFin(xml.NewDecoder(strings.NewReader(raw))); err == nil || ArchiveIDUnknown(err) {
		t.Fatalf("feature-not-implemented reply: %v", err)
	}
}

// TestRoomArchiveOnlyHasItsRoom: a room's archive can't bring messages of
// another room.
func TestRoomArchiveOnlyHasItsRoom(t *testing.T) {
	room := jid.MustParse("trap@muc.evil.example")
	for from, want := range map[string]int{
		"trap@muc.evil.example/bob":     1,
		"trap@muc.evil.example":         1,
		"work@muc.corp.example/boss":    0,
		"trap@muc.evil.example.org/bob": 0,
	} {
		c := &Client{}
		ch := make(chan ArchivedMessage, 1)
		c.mamWaiters = map[string]mamWaiter{"q1": {ch: ch, archive: room.String()}}
		r := &mamResultElem{QueryID: "q1", ID: "a1"}
		r.Forwarded.Message.From = jid.MustParse(from)
		r.Forwarded.Message.Body = "hi"
		c.dispatchArchiveResult(r, room)
		if len(ch) != want {
			t.Errorf("message from %s: %d delivered, want %d", from, len(ch), want)
		}
	}
}
