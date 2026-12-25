package xmpp

import (
	"bytes"
	"context"
	"encoding/xml"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"mellium.im/xmlstream"
	"mellium.im/xmpp/disco"
	"mellium.im/xmpp/disco/info"
	"mellium.im/xmpp/jid"
	"mellium.im/xmpp/stanza"
)

// servePresence runs handleStanza on an incoming <presence/> as alice's
// client would, returning the events it emitted.
func servePresence(t *testing.T, payload string) []Event {
	t.Helper()
	c := &Client{JID: jid.MustParse("alice@example.test/laptop")}
	c.evCond = sync.NewCond(&c.evMu)
	dec := xml.NewDecoder(strings.NewReader(payload))
	tok, err := dec.Token()
	if err != nil {
		t.Fatalf("reading payload start: %v", err)
	}
	start := tok.(xml.StartElement)
	var out bytes.Buffer
	c.handleStanza(iqStream{dec, xml.NewEncoder(&out)}, &start)
	return c.evBuf
}

// TestGroupchatMessage checks a message in a room comes out as one, from
// its occupant JID, with the room's stanza-id, and that its receipt request
// isn't answered: every occupant would (XEP-0184 §5.3).
func TestGroupchatMessage(t *testing.T) {
	reply, events := serveMessage(t, `<message xmlns="jabber:client" from="room@muc.example.test/bob" to="alice@example.test/laptop" type="groupchat" id="g1">
		<body>hi all</body>
		<request xmlns="urn:xmpp:receipts"/>
		<stanza-id xmlns="urn:xmpp:sid:0" id="arch1" by="room@muc.example.test"/>
	</message>`)
	if strings.Contains(reply, "receipts") {
		t.Errorf("receipt answered in a room: %q", reply)
	}
	msgs := messages(events)
	if len(msgs) != 1 {
		t.Fatalf("got %d messages, want 1", len(msgs))
	}
	m := msgs[0]
	if !m.Groupchat || m.From != "room@muc.example.test/bob" || m.Body != "hi all" || m.RoomStanzaID != "arch1" || m.ID != "g1" {
		t.Errorf("message = %+v", m)
	}
}

// TestGroupchatStanzaIDOnlyFromRoom checks a stanza-id the room didn't
// assign is ignored: anyone can put one in.
func TestGroupchatStanzaIDOnlyFromRoom(t *testing.T) {
	_, events := serveMessage(t, `<message xmlns="jabber:client" from="room@muc.example.test/bob" type="groupchat">
		<body>hi</body>
		<stanza-id xmlns="urn:xmpp:sid:0" id="forged" by="room@muc.example.test/bob"/>
	</message>`)
	msgs := messages(events)
	if len(msgs) != 1 || msgs[0].RoomStanzaID != "" || msgs[0].ID != "" {
		t.Errorf("messages = %+v", msgs)
	}
}

// TestGroupchatIDFallsBackToStanzaID checks a room message with no id of
// its own is known by the room's, so seeing it again on a rejoin dedupes.
func TestGroupchatIDFallsBackToStanzaID(t *testing.T) {
	_, events := serveMessage(t, `<message xmlns="jabber:client" from="room@muc.example.test/bob" type="groupchat">
		<body>hi</body>
		<stanza-id xmlns="urn:xmpp:sid:0" id="arch2" by="room@muc.example.test"/>
	</message>`)
	if msgs := messages(events); len(msgs) != 1 || msgs[0].ID != "arch2" {
		t.Errorf("messages = %+v", msgs)
	}
}

// TestMUCPrivateMessage checks an occupant's private message is marked so,
// not taken for a contact's.
func TestMUCPrivateMessage(t *testing.T) {
	_, events := serveMessage(t, `<message xmlns="jabber:client" from="room@muc.example.test/bob" type="chat" id="p1">
		<body>psst</body>
		<x xmlns="http://jabber.org/protocol/muc#user"/>
	</message>`)
	if msgs := messages(events); len(msgs) != 1 || !msgs[0].MUCPrivate || msgs[0].Groupchat {
		t.Errorf("messages = %+v", msgs)
	}
}

func TestRoomSubject(t *testing.T) {
	for payload, want := range map[string]string{
		`<message xmlns="jabber:client" from="room@muc.example.test/bob" type="groupchat"><subject>plans</subject></message>`: "plans",
		`<message xmlns="jabber:client" from="room@muc.example.test" type="groupchat"><subject/></message>`:                   "",
	} {
		_, events := serveMessage(t, payload)
		if len(events) != 1 {
			t.Fatalf("%s: events = %+v", payload, events)
		}
		ev, ok := events[0].(RoomSubjectEvent)
		if !ok || ev.Room != "room@muc.example.test" || ev.Subject != want {
			t.Errorf("%s: event = %+v, want subject %q", payload, events[0], want)
		}
	}
}

// TestRoomSubjectWithThread checks a message with a subject and a thread is
// no subject change (XEP-0045 §8.1).
func TestRoomSubjectWithThread(t *testing.T) {
	_, events := serveMessage(t, `<message xmlns="jabber:client" from="room@muc.example.test/bob" type="groupchat"><subject>plans</subject><thread>t1</thread></message>`)
	for _, ev := range events {
		if _, ok := ev.(RoomSubjectEvent); ok {
			t.Errorf("events = %+v", events)
		}
	}
}

func TestRoomInvites(t *testing.T) {
	for name, payload := range map[string]string{
		"mediated": `<message xmlns="jabber:client" from="room@muc.example.test" to="alice@example.test">
			<x xmlns="http://jabber.org/protocol/muc#user"><invite from="bob@example.test/pc"><reason>join us</reason></invite><password>pw</password></x>
		</message>`,
		"direct": `<message xmlns="jabber:client" from="bob@example.test/pc" to="alice@example.test">
			<x xmlns="jabber:x:conference" jid="room@muc.example.test" reason="join us" password="pw"/>
		</message>`,
	} {
		_, events := serveMessage(t, payload)
		want := RoomInviteEvent{Room: "room@muc.example.test", From: "bob@example.test", Sender: "bob@example.test/pc", Reason: "join us", Password: "pw"}
		if name == "mediated" {
			want.Sender, want.Mediated = "room@muc.example.test", true
		}
		if len(events) != 1 || events[0] != want {
			t.Errorf("%s: events = %+v, want %+v", name, events, want)
		}
	}
}

// TestRoomInviteDeclined checks a room relaying a decline of our
// invitation (XEP-0045 §7.8.2) is one, not an invitation or a message.
func TestRoomInviteDeclined(t *testing.T) {
	_, events := serveMessage(t, `<message xmlns="jabber:client" from="room@muc.example.test" to="alice@example.test">
		<x xmlns="http://jabber.org/protocol/muc#user"><decline from="bob@example.test/pc"><reason>busy</reason></decline></x>
	</message>`)
	want := RoomInviteDeclinedEvent{Room: "room@muc.example.test", From: "bob@example.test", Reason: "busy"}
	if len(events) != 1 || events[0] != want {
		t.Errorf("events = %+v, want %+v", events, want)
	}
}

// TestVoiceRequest checks a room asking its moderators to let someone speak
// (XEP-0045 §8.6) is a voice request, not a message.
func TestVoiceRequest(t *testing.T) {
	_, events := serveMessage(t, `<message xmlns="jabber:client" from="room@muc.example.test" to="alice@example.test">
		<x xmlns="jabber:x:data" type="form">
			<title>Voice request</title>
			<field var="FORM_TYPE" type="hidden"><value>http://jabber.org/protocol/muc#request</value></field>
			<field var="muc#role" type="list-single"><value>participant</value></field>
			<field var="muc#jid" type="jid-single"><value>bob@example.test/pc</value></field>
			<field var="muc#roomnick" type="text-single"><value>bob</value></field>
			<field var="muc#request_allow" type="boolean"><value>false</value></field>
		</x>
	</message>`)
	want := VoiceRequestEvent{Room: "room@muc.example.test", Nick: "bob", JID: "bob@example.test"}
	if len(events) != 1 || events[0] != want {
		t.Errorf("events = %+v, want %+v", events, want)
	}
}

// TestOwnInviteCarbon checks a direct invitation sent from another of our
// devices isn't taken as one to us.
func TestOwnInviteCarbon(t *testing.T) {
	_, events := serveMessage(t, `<message xmlns="jabber:client" from="alice@example.test" to="alice@example.test/laptop">
		<sent xmlns="urn:xmpp:carbons:2"><forwarded xmlns="urn:xmpp:forward:0">
			<message xmlns="jabber:client" from="alice@example.test/phone" to="bob@example.test">
				<x xmlns="jabber:x:conference" jid="room@muc.example.test"/>
			</message>
		</forwarded></sent>
	</message>`)
	if len(events) != 0 {
		t.Errorf("events = %+v, want none", events)
	}
}

// TestTakesDirectInvites checks a direct invitation goes to anyone unless
// every device of theirs online says it doesn't take one (XEP-0249 §4).
func TestTakesDirectInvites(t *testing.T) {
	verifiedCaps.Lock()
	verifiedCaps.m["sha-1 with="] = disco.Info{Features: []info.Feature{{Var: "jabber:x:conference"}}}
	verifiedCaps.m["sha-1 without="] = disco.Info{Features: []info.Feature{{Var: "urn:xmpp:jingle:1"}}}
	verifiedCaps.Unlock()
	t.Cleanup(func() {
		verifiedCaps.Lock()
		delete(verifiedCaps.m, "sha-1 with=")
		delete(verifiedCaps.m, "sha-1 without=")
		verifiedCaps.Unlock()
	})
	c := &Client{peerCaps: peerCaps{caps: map[string]capsElem{
		"bob@example.test/old":   {Hash: "sha-1", Node: "n", Ver: "without="},
		"carol@example.test/old": {Hash: "sha-1", Node: "n", Ver: "without="},
		"carol@example.test/new": {Hash: "sha-1", Node: "n", Ver: "with="},
	}}}
	for who, want := range map[string]bool{
		"bob@example.test":   false,
		"carol@example.test": true,
		"dave@example.test":  true,
	} {
		if got := c.TakesDirectInvites(context.Background(), who); got != want {
			t.Errorf("TakesDirectInvites(%s) = %v, want %v", who, got, want)
		}
	}
}

func TestRoomPresence(t *testing.T) {
	events := servePresence(t, `<presence xmlns="jabber:client" from="room@muc.example.test/alice" to="alice@example.test/laptop">
		<x xmlns="http://jabber.org/protocol/muc#user">
			<item affiliation="owner" role="moderator" jid="alice@example.test/laptop"/>
			<status code="110"/><status code="201"/>
		</x>
	</presence>`)
	if len(events) != 1 {
		t.Fatalf("events = %+v", events)
	}
	ev, ok := events[0].(RoomPresenceEvent)
	if !ok {
		t.Fatalf("event = %T", events[0])
	}
	if ev.Room != "room@muc.example.test" || ev.Nick != "alice" || ev.RealJID != "alice@example.test" ||
		ev.Affiliation != "owner" || ev.Role != "moderator" || !ev.Available ||
		!ev.Has(MUCStatusSelf) || !ev.Has(MUCStatusCreated) {
		t.Errorf("event = %+v", ev)
	}

	events = servePresence(t, `<presence xmlns="jabber:client" from="room@muc.example.test/bob" type="unavailable">
		<x xmlns="http://jabber.org/protocol/muc#user"><item affiliation="none" role="none" nick="robert"/><status code="303"/></x>
	</presence>`)
	ev, ok = events[0].(RoomPresenceEvent)
	if !ok || ev.Available || ev.NewNick != "robert" || !ev.Has(MUCStatusNickChanged) || ev.RealJID != "" {
		t.Errorf("nick change = %+v", events[0])
	}
}

// TestRoomRemovalReason checks why a room removed us comes out: the reason
// a kick gives, and a room destroyed (XEP-0045 §8.2, §10.9).
func TestRoomRemovalReason(t *testing.T) {
	for _, tc := range []struct {
		name, x   string
		destroyed bool
		reason    string
	}{
		{"kick", `<item affiliation="none" role="none"><reason>spam</reason></item><status code="110"/><status code="307"/>`, false, "spam"},
		{"destroyed", `<item affiliation="none" role="none"/><destroy jid="new@muc.example.test"><reason>moved</reason></destroy>`, true, "moved"},
		{"destroyed, no reason", `<item affiliation="none" role="none"/><destroy/>`, true, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			events := servePresence(t, `<presence xmlns="jabber:client" from="room@muc.example.test/alice" type="unavailable"><x xmlns="http://jabber.org/protocol/muc#user">`+tc.x+`</x></presence>`)
			ev, ok := events[0].(RoomPresenceEvent)
			if !ok || ev.Destroyed != tc.destroyed || ev.Reason != tc.reason {
				t.Errorf("event = %+v", events[0])
			}
		})
	}
}

func TestPresenceError(t *testing.T) {
	events := servePresence(t, `<presence xmlns="jabber:client" from="room@muc.example.test/alice" type="error">
		<x xmlns="http://jabber.org/protocol/muc"/>
		<error type="cancel"><conflict xmlns="urn:ietf:params:xml:ns:xmpp-stanzas"/></error>
	</presence>`)
	if len(events) != 1 {
		t.Fatalf("events = %+v", events)
	}
	ev, ok := events[0].(PresenceErrorEvent)
	if !ok || ev.From != "room@muc.example.test/alice" || ev.Condition != "conflict" {
		t.Errorf("event = %+v", events[0])
	}
}

func TestBookmarksPushOnlyFromOwnAccount(t *testing.T) {
	push := func(from string) string {
		return `<message xmlns="jabber:client" from="` + from + `" to="alice@example.test/laptop">
			<event xmlns="http://jabber.org/protocol/pubsub#event"><items node="urn:xmpp:bookmarks:1"><item id="room@muc.example.test"/></items></event>
		</message>`
	}
	if _, events := serveMessage(t, push("alice@example.test")); len(events) != 1 || events[0] != (BookmarksChangedEvent{}) {
		t.Errorf("own push: events = %+v", events)
	}
	if _, events := serveMessage(t, push("mallory@example.test")); len(events) != 0 {
		t.Errorf("someone else's push: events = %+v", events)
	}
}

// TestPEPNotificationOnlyFromBareJID: a pubsub event from a full JID, or
// inside a carbon, isn't a PEP notification (XEP-0163 §4.3.1).
func TestPEPNotificationOnlyFromBareJID(t *testing.T) {
	event := `<event xmlns="http://jabber.org/protocol/pubsub#event"><items node="urn:xmpp:avatar:metadata"><item id="x"/></items></event>`
	if _, events := serveMessage(t, `<message xmlns="jabber:client" from="bob@example.test" to="alice@example.test/laptop">`+event+`</message>`); len(events) != 1 || events[0] != (AvatarChangedEvent{From: "bob@example.test"}) {
		t.Errorf("from a bare JID: events = %+v", events)
	}
	if _, events := serveMessage(t, `<message xmlns="jabber:client" from="bob@example.test/phone" to="alice@example.test/laptop">`+event+`</message>`); len(events) != 0 {
		t.Errorf("from a full JID: events = %+v", events)
	}
	carbon := `<message xmlns="jabber:client" from="alice@example.test" to="alice@example.test/laptop"><received xmlns="urn:xmpp:carbons:2"><forwarded xmlns="urn:xmpp:forward:0">` +
		`<message xmlns="jabber:client" from="bob@example.test" to="alice@example.test/phone">` + event + `</message></forwarded></received></message>`
	if _, events := serveMessage(t, carbon); len(events) != 0 {
		t.Errorf("in a carbon: events = %+v", events)
	}
}

// TestGroupchatSend checks a message to a room goes as groupchat, asking
// for no receipt and carrying <active/> (XEP-0085 §5.3), and a reply in it
// names the replied-to occupant.
func TestGroupchatSend(t *testing.T) {
	msg, err := newMessage("room@muc.example.test", "hi", SendOptions{
		Groupchat: true, ChatStateActive: true,
		ReplyToID: "g1", ReplyToJID: "room@muc.example.test/bob", QuotedAuthor: "bob", QuotedBody: "hi all",
	})
	if err != nil {
		t.Fatal(err)
	}
	if msg.Type != stanza.GroupChatMessage || msg.Request != nil || msg.Active == nil {
		t.Errorf("message = %+v", msg)
	}
	if msg.Reply == nil || msg.Reply.To != "room@muc.example.test/bob" {
		t.Errorf("reply = %+v", msg.Reply)
	}
}

func TestOccupantJID(t *testing.T) {
	if err := ValidRoomNick("room@muc.example.test", "alice"); err != nil {
		t.Errorf("valid nick: %v", err)
	}
	if err := ValidRoomNick("room@muc.example.test", ""); err == nil {
		t.Error("empty nick accepted")
	}
}

// TestMUCFeaturesAdvertised pins what tells others we do rooms: XEP-0045
// §6.1, XEP-0249 §2 and the bookmarks pushes XEP-0402 §3.1 subscribes to.
func TestMUCFeaturesAdvertised(t *testing.T) {
	for _, want := range []string{"http://jabber.org/protocol/muc", "jabber:x:conference", "urn:xmpp:bookmarks:1+notify"} {
		if !slices.Contains(discoFeatures, want) {
			t.Errorf("discoFeatures is missing %q", want)
		}
	}
}

func TestOccupantID(t *testing.T) {
	events := servePresence(t, `<presence xmlns="jabber:client" from="room@muc.example.test/bob">
		<x xmlns="http://jabber.org/protocol/muc#user"><item affiliation="member" role="participant"/></x>
		<occupant-id xmlns="urn:xmpp:occupant-id:0" id="occ-bob"/>
	</presence>`)
	if ev, ok := events[0].(RoomPresenceEvent); !ok || ev.OccupantID != "occ-bob" {
		t.Errorf("presence = %+v", events[0])
	}
	_, events = serveMessage(t, `<message xmlns="jabber:client" from="room@muc.example.test/bob" type="groupchat" id="g1">
		<body>hi</body><occupant-id xmlns="urn:xmpp:occupant-id:0" id="occ-bob"/>
	</message>`)
	if msgs := messages(events); len(msgs) != 1 || msgs[0].OccupantID != "occ-bob" {
		t.Errorf("messages = %+v", msgs)
	}
	_, events = serveMessage(t, `<message xmlns="jabber:client" from="bob@example.test/pc" type="chat" id="c1">
		<body>hi</body><occupant-id xmlns="urn:xmpp:occupant-id:0" id="forged"/>
	</message>`)
	if msgs := messages(events); len(msgs) != 1 || msgs[0].OccupantID != "" {
		t.Errorf("an occupant-id outside a room taken: %+v", msgs)
	}
}

func TestRoomConfigChanged(t *testing.T) {
	_, events := serveMessage(t, `<message xmlns="jabber:client" from="room@muc.example.test" type="groupchat">
		<x xmlns="http://jabber.org/protocol/muc#user"><status code="104"/></x>
	</message>`)
	if len(events) != 1 || events[0] != (RoomConfigChangedEvent{Room: "room@muc.example.test"}) {
		t.Errorf("events = %+v", events)
	}
}

// TestMUCPrivateSend checks a private message to an occupant goes as a
// chat message to their occupant JID, marked as one from a room.
func TestMUCPrivateSend(t *testing.T) {
	msg, err := newMessage("room@muc.example.test/bob", "psst", SendOptions{MUCPrivate: true})
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := xml.NewEncoder(&out).Encode(msg); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	for _, want := range []string{`to="room@muc.example.test/bob"`, `type="chat"`, `<x xmlns="http://jabber.org/protocol/muc#user"></x>`} {
		if !strings.Contains(got, want) {
			t.Errorf("stanza %s lacks %s", got, want)
		}
	}
}

// TestMUCPrivateCarbon checks a private message our other device sent is
// marked private too, not taken for one to a contact.
func TestMUCPrivateCarbon(t *testing.T) {
	_, events := serveMessage(t, `<message xmlns="jabber:client" from="alice@example.test" to="alice@example.test/laptop">
		<sent xmlns="urn:xmpp:carbons:2"><forwarded xmlns="urn:xmpp:forward:0">
			<message xmlns="jabber:client" from="alice@example.test/phone" to="room@muc.example.test/bob" type="chat" id="p1">
				<body>psst</body><x xmlns="http://jabber.org/protocol/muc#user"/>
			</message>
		</forwarded></sent>
	</message>`)
	if msgs := messages(events); len(msgs) != 1 || !msgs[0].MUCPrivate || !msgs[0].Outgoing || msgs[0].To != "room@muc.example.test/bob" {
		t.Errorf("messages = %+v", msgs)
	}
}

func TestSelfPingResult(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want SelfPingResult
	}{
		{nil, StillJoined},
		{stanza.Error{Condition: stanza.ServiceUnavailable}, StillJoined},
		{stanza.Error{Condition: stanza.FeatureNotImplemented}, StillJoined},
		{stanza.Error{Condition: stanza.NotAcceptable}, NotJoined},
		// Another of our clients just changed the nick.
		{stanza.Error{Condition: stanza.ItemNotFound}, StillJoined},
		{stanza.Error{Condition: stanza.NotAllowed}, NotJoined},
		{stanza.Error{Condition: stanza.BadRequest}, NotJoined},
		{stanza.Error{Condition: stanza.RemoteServerNotFound}, PingUnknown},
		{stanza.Error{Condition: stanza.RemoteServerTimeout}, PingUnknown},
		{context.DeadlineExceeded, PingUnknown},
	} {
		if got := selfPingResult(tc.err); got != tc.want {
			t.Errorf("selfPingResult(%v) = %v, want %v", tc.err, got, tc.want)
		}
	}
}

// TestRoomArchiveResultsOnlyFromTheRoom checks a room's archive result is
// taken from that room alone, with who sent it.
func TestRoomArchiveResultsOnlyFromTheRoom(t *testing.T) {
	result := func(from string) string {
		return `<message xmlns="jabber:client" from="` + from + `" to="alice@example.test/laptop">
			<result xmlns="urn:xmpp:mam:2" queryid="q1" id="arch1"><forwarded xmlns="urn:xmpp:forward:0">
				<delay xmlns="urn:xmpp:delay" stamp="2026-01-01T10:00:00Z"/>
				<message xmlns="jabber:client" from="room@muc.example.test/bob" type="groupchat" id="g1">
					<body>hi</body>
					<occupant-id xmlns="urn:xmpp:occupant-id:0" id="occ-bob"/>
					<x xmlns="http://jabber.org/protocol/muc#user"><item jid="bob@example.test/pc"/></x>
				</message>
			</forwarded></result>
		</message>`
	}
	for from, want := range map[string]bool{
		"room@muc.example.test":  true,
		"other@muc.example.test": false,
		"alice@example.test":     false,
	} {
		ch := make(chan ArchivedMessage, 1)
		c := &Client{JID: jid.MustParse("alice@example.test/laptop"), mamWaiters: map[string]mamWaiter{"q1": {ch: ch, archive: "room@muc.example.test"}}}
		serveMessageTo(t, c, result(from))
		select {
		case am := <-ch:
			if !want {
				t.Errorf("result from %s taken", from)
			}
			if am.From != "room@muc.example.test/bob" || am.OccupantID != "occ-bob" || am.RealJID != "bob@example.test" || am.ArchiveID != "arch1" {
				t.Errorf("archived = %+v", am)
			}
		default:
			if want {
				t.Errorf("result from %s dropped", from)
			}
		}
	}
}

func TestRoomConfigFormDecodes(t *testing.T) {
	const raw = `<query xmlns='http://jabber.org/protocol/muc#owner'><x xmlns='jabber:x:data' type='form'>
<field var='FORM_TYPE' type='hidden'><value>http://jabber.org/protocol/muc#roomconfig</value></field>
<field var='muc#roomconfig_roomname' type='text-single' label='Title'><desc>Shown to everyone</desc><required/><value>Tea</value></field>
<field var='muc#roomconfig_membersonly' type='boolean' label='Members only'><value>0</value></field>
<field var='muc#roomconfig_whois' type='list-single' label='Addresses'><value>moderators</value>
<option label='Moderators only'><value>moderators</value></option><option label='Anyone'><value>anyone</value></option></field>
</x></query>`
	var resp struct {
		Form struct {
			Fields []FormField `xml:"jabber:x:data field"`
		} `xml:"jabber:x:data x"`
	}
	if err := xml.Unmarshal([]byte(raw), &resp); err != nil {
		t.Fatal(err)
	}
	f := resp.Form.Fields
	if len(f) != 4 || f[1].Value() != "Tea" || f[1].Desc != "Shown to everyone" || f[1].Required == nil || f[2].Required != nil || f[2].Type != "boolean" || len(f[3].Options) != 2 || f[3].Options[1].Value != "anyone" || f[3].Options[0].Label != "Moderators only" {
		t.Fatalf("fields = %+v", f)
	}
}

func TestStanzaIDBy(t *testing.T) {
	m := messageBody{StanzaIDs: []stanzaIDElem{{ID: "a", By: "room@muc"}, {ID: "b", By: "me@x"}}}
	if got := m.stanzaIDBy("room@muc"); got != "a" {
		t.Errorf("by room: %q", got)
	}
	m.StanzaIDs = append(m.StanzaIDs, stanzaIDElem{ID: "c", By: "room@muc"})
	if got := m.stanzaIDBy("room@muc"); got != "" {
		t.Errorf("two by the room taken as %q", got)
	}
}

// TestHistoryElem checks a join asks for no history with maxchars="0", and
// for what was missed with since (XEP-0045 §7.2.14).
func TestHistoryElem(t *testing.T) {
	for _, tc := range []struct {
		name string
		opts JoinOptions
		want string
	}{
		{"default", JoinOptions{}, ``},
		{"none", JoinOptions{NoHistory: true, Since: time.Unix(1, 0)}, `<history maxchars="0"></history>`},
		{"since", JoinOptions{Since: time.Date(2026, 1, 2, 3, 4, 5, 0, time.FixedZone("x", 3600))}, `<history since="2026-01-02T02:04:05Z"></history>`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var b bytes.Buffer
			enc := xml.NewEncoder(&b)
			if r := historyElem(tc.opts); r != nil {
				if _, err := xmlstream.Copy(enc, r); err != nil {
					t.Fatal(err)
				}
			}
			if err := enc.Flush(); err != nil {
				t.Fatal(err)
			}
			if b.String() != tc.want {
				t.Errorf("got %q, want %q", b.String(), tc.want)
			}
		})
	}
}

// TestReservedNickOf checks the nick a room reserved for us is read from
// its x-roomuser-item node (XEP-0045 §7.12).
func TestReservedNickOf(t *testing.T) {
	for raw, want := range map[string]string{
		`<query xmlns="http://jabber.org/protocol/disco#info" node="x-roomuser-item"><identity category="conference" name="thirdwitch" type="text"/></query>`: "thirdwitch",
		`<query xmlns="http://jabber.org/protocol/disco#info" node="x-roomuser-item"/>`:                                                                       "",
	} {
		var info disco.Info
		if err := xml.Unmarshal([]byte(raw), &info); err != nil {
			t.Fatal(err)
		}
		if got := reservedNickOf(info); got != want {
			t.Errorf("reservedNickOf(%s) = %q, want %q", raw, got, want)
		}
	}
}
