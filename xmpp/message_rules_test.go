package xmpp

import (
	"bytes"
	"encoding/xml"
	"slices"
	"strings"
	"sync"
	"testing"

	"mellium.im/xmpp/jid"
)

// serveMessage runs handleStanza on an incoming <message/> as alice's
// client would, returning what it wrote back and the events it emitted.
func serveMessage(t *testing.T, payload string) (reply string, events []Event) {
	t.Helper()
	return serveMessageTo(t, &Client{JID: jid.MustParse("alice@example.test/laptop")}, payload)
}

// serveMessageTo is serveMessage on c.
func serveMessageTo(t *testing.T, c *Client, payload string) (reply string, events []Event) {
	t.Helper()
	if c.evCond == nil {
		c.evCond = sync.NewCond(&c.evMu)
	}
	before := len(c.evBuf)
	dec := xml.NewDecoder(strings.NewReader(payload))
	tok, err := dec.Token()
	if err != nil {
		t.Fatalf("reading payload start: %v", err)
	}
	start := tok.(xml.StartElement)
	var out bytes.Buffer
	enc := xml.NewEncoder(&out)
	c.handleStanza(iqStream{dec, enc}, &start)
	if err := enc.Flush(); err != nil {
		t.Fatal(err)
	}
	return out.String(), c.evBuf[before:]
}

func messages(events []Event) []MessageEvent {
	var out []MessageEvent
	for _, ev := range events {
		if me, ok := ev.(MessageEvent); ok {
			out = append(out, me)
		}
	}
	return out
}

// sentCarbon is a carbon of a message alice sent bob from another device,
// forwarded by wrapperFrom.
func sentCarbon(wrapperFrom string) string {
	from := ""
	if wrapperFrom != "" {
		from = ` from="` + wrapperFrom + `"`
	}
	return `<message xmlns="jabber:client"` + from + ` to="alice@example.test/laptop">
		<sent xmlns="urn:xmpp:carbons:2"><forwarded xmlns="urn:xmpp:forward:0">
			<message xmlns="jabber:client" from="alice@example.test/phone" to="bob@example.test" type="chat" id="m1">
				<body>hi bob</body>
				<request xmlns="urn:xmpp:receipts"/>
			</message>
		</forwarded></sent>
	</message>`
}

// TestCarbonsOnlyFromOwnAccount checks a carbon is taken in only from our
// own bare JID (or the server, sending with no from): from anyone else it
// would let them put words in someone's mouth (XEP-0280 §11).
func TestCarbonsOnlyFromOwnAccount(t *testing.T) {
	for _, from := range []string{"alice@example.test", ""} {
		if _, events := serveMessage(t, sentCarbon(from)); len(messages(events)) != 1 {
			t.Errorf("carbon from %q: %d messages, want it taken in", from, len(messages(events)))
		}
	}
	for _, from := range []string{"mallory@example.test", "mallory@example.test/x", "alice@example.test/phone", "example.test"} {
		if _, events := serveMessage(t, sentCarbon(from)); len(messages(events)) != 0 {
			t.Errorf("carbon from %q taken in: %+v", from, messages(events))
		}
	}
}

// TestReceiptsNotForCarbons checks a receipt request is answered on a
// message delivered to us, and on no carbon of one: a received carbon's
// device answers it, and a sent carbon is ours (XEP-0280 §10.4).
func TestReceiptsNotForCarbons(t *testing.T) {
	direct := `<message xmlns="jabber:client" from="bob@example.test/pc" to="alice@example.test/laptop" type="chat" id="m2">
		<body>hi alice</body><request xmlns="urn:xmpp:receipts"/>
	</message>`
	if reply, _ := serveMessage(t, direct); !strings.Contains(reply, `<received xmlns="urn:xmpp:receipts" id="m2">`) {
		t.Errorf("no receipt for a message to us: %q", reply)
	}

	received := `<message xmlns="jabber:client" from="alice@example.test" to="alice@example.test/laptop">
		<received xmlns="urn:xmpp:carbons:2"><forwarded xmlns="urn:xmpp:forward:0">
			` + direct + `
		</forwarded></received>
	</message>`
	for name, payload := range map[string]string{"received": received, "sent": sentCarbon("alice@example.test")} {
		if reply, _ := serveMessage(t, payload); strings.Contains(reply, "receipts") {
			t.Errorf("receipt sent for a %s carbon: %q", name, reply)
		}
	}
}

// TestMessageFeaturesAdvertised pins the message extensions kage handles
// coming in, each of whose XEPs has an entity supporting it advertise so
// (0184 §6, 0308 §2, 0424 §2, 0444 §2.1, 0461 §2, 0066 §4, 0393 §5; 0428 §2.1 makes
// it optional): clients that check before sending won't otherwise.
func TestMessageFeaturesAdvertised(t *testing.T) {
	for _, want := range []string{
		"http://jabber.org/protocol/chatstates",
		"urn:xmpp:receipts",
		"urn:xmpp:message-correct:0",
		"urn:xmpp:message-retract:1",
		"urn:xmpp:reactions:0",
		"urn:xmpp:reply:0",
		"urn:xmpp:fallback:0",
		"jabber:x:oob",
		"urn:xmpp:styling:0",
	} {
		if !slices.Contains(discoFeatures, want) {
			t.Errorf("discoFeatures is missing %q", want)
		}
	}
}

// TestStoreHints checks reactions, retractions and OMEMO 2 messages ask to
// be archived, a server otherwise free to skip a message with no body
// (XEP-0444 §4, XEP-0420 §7) or only a fallback one (XEP-0424 §3), and
// plain messages don't need to.
func TestStoreHints(t *testing.T) {
	for name, tc := range map[string]struct {
		opts  SendOptions
		store bool
	}{
		"reaction":   {SendOptions{ReactionTargetID: "m1", Reactions: []string{"👍"}}, true},
		"retraction": {SendOptions{RetractID: "m1"}, true},
		"message":    {SendOptions{}, false},
		"omemo 2":    {SendOptions{Encrypted: &OmemoEncryptedElem{}}, true},
	} {
		msg, err := newMessage("bob@example.test", "", tc.opts)
		if err != nil {
			t.Fatal(err)
		}
		out, err := xml.Marshal(msg)
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(string(out), `<store xmlns="urn:xmpp:hints">`); got != tc.store {
			t.Errorf("%s: store hint %v, want %v:\n%s", name, got, tc.store, out)
		}
	}
}

// TestReceiptPolicy checks a receipt goes only to a sender the policy lets
// have one, judged by bare JID, the message itself still taken in.
func TestReceiptPolicy(t *testing.T) {
	c := &Client{JID: jid.MustParse("alice@example.test/laptop")}
	var asked []string
	c.SetReceiptPolicy(func(bareJID string) bool {
		asked = append(asked, bareJID)
		return bareJID == "bob@example.test"
	})
	msg := func(from string) string {
		return `<message xmlns="jabber:client" from="` + from + `" to="alice@example.test/laptop" type="chat" id="m3">
			<body>hi</body><request xmlns="urn:xmpp:receipts"/>
		</message>`
	}
	if reply, _ := serveMessageTo(t, c, msg("bob@example.test/pc")); !strings.Contains(reply, "urn:xmpp:receipts") {
		t.Errorf("no receipt for an allowed sender: %q", reply)
	}
	reply, events := serveMessageTo(t, c, msg("stranger@example.test/pc"))
	if strings.Contains(reply, "urn:xmpp:receipts") {
		t.Errorf("receipt for a sender the policy refuses: %q", reply)
	}
	if len(messages(events)) != 1 {
		t.Errorf("the refused sender's message itself wasn't taken in")
	}
	if !slices.Equal(asked, []string{"bob@example.test", "stranger@example.test"}) {
		t.Errorf("policy asked about %q, want the senders' bare JIDs", asked)
	}
}

// TestChatStateActiveOnContentMessages checks ChatStateActive puts
// <active/> on a content message, and on no reaction or retraction.
func TestChatStateActiveOnContentMessages(t *testing.T) {
	for name, tc := range map[string]struct {
		body   string
		opts   SendOptions
		active bool
	}{
		"message":    {"hi", SendOptions{ChatStateActive: true}, true},
		"not asked":  {"hi", SendOptions{}, false},
		"reaction":   {"", SendOptions{ChatStateActive: true, ReactionTargetID: "m1", Reactions: []string{"👍"}}, false},
		"retraction": {"", SendOptions{ChatStateActive: true, RetractID: "m1"}, false},
		"correction": {"fixed", SendOptions{ChatStateActive: true, ReplaceID: "m1"}, true},
		"encrypted":  {"", SendOptions{ChatStateActive: true, Encrypted: &OmemoEncryptedElem{}}, true},
	} {
		msg, err := newMessage("bob@example.test", tc.body, tc.opts)
		if err != nil {
			t.Fatal(err)
		}
		out, _ := xml.Marshal(msg)
		if got := strings.Contains(string(out), `<active xmlns="http://jabber.org/protocol/chatstates">`); got != tc.active {
			t.Errorf("%s: <active/> %v, want %v:\n%s", name, got, tc.active, out)
		}
	}
}

// TestMessageEventChatStates checks a content message says whether it
// carried a chat state - one without tells the contact doesn't do them.
func TestMessageEventChatStates(t *testing.T) {
	for payload, want := range map[string]bool{
		`<message xmlns="jabber:client" from="bob@example.test/pc" type="chat" id="a"><body>hi</body><active xmlns="http://jabber.org/protocol/chatstates"/></message>`: true,
		`<message xmlns="jabber:client" from="bob@example.test/pc" type="chat" id="b"><body>hi</body></message>`:                                                        false,
	} {
		_, events := serveMessage(t, payload)
		msgs := messages(events)
		if len(msgs) != 1 || msgs[0].ChatStates != want {
			t.Errorf("%s: messages %+v, want one with ChatStates %v", payload, msgs, want)
		}
	}
}

// TestArchiveResultsOnlyFromOwnAccount checks results for a query to our
// archive are taken only from our own account, like carbons.
func TestArchiveResultsOnlyFromOwnAccount(t *testing.T) {
	result := func(from string) string {
		return `<message xmlns="jabber:client" from="` + from + `" to="alice@example.test/laptop">
			<result xmlns="urn:xmpp:mam:2" queryid="q1" id="a1"><forwarded xmlns="urn:xmpp:forward:0">
				<message xmlns="jabber:client" from="bob@example.test/pc" to="alice@example.test" type="chat" id="m1"><body>archived</body></message>
			</forwarded></result>
		</message>`
	}
	for from, want := range map[string]bool{"alice@example.test": true, "mallory@example.test": false} {
		ch := make(chan ArchivedMessage, 1)
		c := &Client{JID: jid.MustParse("alice@example.test/laptop"), mamWaiters: map[string]mamWaiter{"q1": {ch: ch}}}
		serveMessageTo(t, c, result(from))
		if got := len(ch) == 1; got != want {
			t.Errorf("result from %s taken: %v, want %v", from, got, want)
		}
	}
}

// TestOmemo2NoFallbackBody checks an OMEMO 2 message carries no body
// beside its <encrypted/> (XEP-0420 §7).
func TestOmemo2NoFallbackBody(t *testing.T) {
	msg, err := newMessage("bob@example.test", "", SendOptions{Encrypted: &OmemoEncryptedElem{}})
	if err != nil {
		t.Fatal(err)
	}
	out, _ := xml.Marshal(msg)
	if strings.Contains(string(out), "<body") {
		t.Errorf("OMEMO 2 message has a body:\n%s", out)
	}
}

// TestUnstyled checks a sender asking for a message not to be styled is
// heard (XEP-0393 §7), on the message or in its envelope.
func TestUnstyled(t *testing.T) {
	_, events := serveMessage(t, `<message xmlns="jabber:client" from="bob@example.test/pc" type="chat" id="u1">
		<body>&gt; _ &lt;</body><unstyled xmlns="urn:xmpp:styling:0"/>
	</message>`)
	if msgs := messages(events); len(msgs) != 1 || !msgs[0].Unstyled {
		t.Errorf("messages = %+v", msgs)
	}
	_, events = serveMessage(t, `<message xmlns="jabber:client" from="bob@example.test/pc" type="chat" id="u2"><body>*hi*</body></message>`)
	if msgs := messages(events); len(msgs) != 1 || msgs[0].Unstyled {
		t.Errorf("messages = %+v", msgs)
	}
	got, err := OpenEnvelope([]byte(`<envelope xmlns="urn:xmpp:sce:1"><content><body xmlns="jabber:client">*hi*</body><unstyled xmlns="urn:xmpp:styling:0"/></content></envelope>`), EnvelopeCheck{From: "a@b", To: "c@d"})
	if err != nil || !got.Unstyled {
		t.Errorf("OpenEnvelope = %+v, %v", got, err)
	}
}

// TestModerationDecoded checks a room's announcement that a moderator
// retracted a message (XEP-0425 §3.1) is told from the sender's own
// retraction.
func TestModerationDecoded(t *testing.T) {
	for payload, want := range map[string]bool{
		`<message xmlns="jabber:client" from="room@muc.example.test" type="groupchat" id="m"><retract xmlns="urn:xmpp:message-retract:1" id="s1"><moderated xmlns="urn:xmpp:message-moderate:1" by="room@muc.example.test/macbeth"/><reason>spam</reason></retract></message>`: true,
		`<message xmlns="jabber:client" from="room@muc.example.test/bob" type="groupchat" id="r"><retract xmlns="urn:xmpp:message-retract:1" id="s1"/></message>`:                                                                                                              false,
	} {
		_, events := serveMessage(t, payload)
		msgs := messages(events)
		if len(msgs) != 1 || msgs[0].RetractID != "s1" || msgs[0].Moderated != want {
			t.Errorf("%s: messages %+v, want a retraction of s1 with Moderated %v", payload, msgs, want)
		}
	}
}
