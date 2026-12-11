package xmpp

import (
	"strings"
	"testing"

	"mellium.im/xmpp/jid"
)

func TestPingAnswered(t *testing.T) {
	c := &Client{JID: jid.MustParse("alice@example.test/kage"), events: make(chan Event, 1)}
	c.SetReceiptPolicy(func(bare string) bool { return bare == "bob@example.test" })
	for _, tc := range []struct {
		from, want string
	}{
		{"example.test", `type="result"`},
		{"alice@example.test/phone", `type="result"`},
		{"bob@example.test/phone", `type="result"`},
		{"eve@example.test/x", "service-unavailable"},
	} {
		reply := serveMuxAs(t, c, `<iq xmlns="jabber:client" type="get" id="p" from="`+tc.from+`"><ping xmlns="urn:xmpp:ping"/></iq>`)
		if !strings.Contains(reply, tc.want) {
			t.Errorf("ping from %s: %s, want %s", tc.from, reply, tc.want)
		}
	}
}
