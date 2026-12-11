package xmpp

import (
	"path/filepath"
	"testing"

	"mellium.im/xmpp/disco"
	"mellium.im/xmpp/disco/info"
	"mellium.im/xmpp/jid"
)

func TestCapsMatch(t *testing.T) {
	ours := disco.Info{Identity: []info.Identity(discoIdentity), Features: discoFeatures.asFeatures()}
	caps := discoCaps()
	elem := capsElem{Hash: "sha-1", Node: caps.Node, Ver: caps.Ver}
	if !capsMatch(elem, ours) {
		t.Fatal("our own caps don't verify")
	}
	forged := ours
	forged.Features = ours.Features[:len(ours.Features)-1]
	if capsMatch(elem, forged) {
		t.Error("features other than the hashed ones verified")
	}
	if capsMatch(capsElem{Hash: "md5", Ver: caps.Ver}, ours) {
		t.Error("verified with a hash kage doesn't do")
	}
}

func TestNoteCaps(t *testing.T) {
	c := &Client{}
	bob := jid.MustParse("bob@example.test/phone")
	caps := &capsElem{Hash: "sha-1", Node: "https://example.test", Ver: "abc="}
	c.noteCaps(bob, true, caps)
	if got, ok := c.capsOf(bob); !ok || got != *caps {
		t.Fatalf("caps %+v %v", got, ok)
	}
	c.noteCaps(bob, true, nil)
	if _, ok := c.capsOf(bob); !ok {
		t.Error("a presence without caps forgot them")
	}
	c.noteCaps(bob, false, nil)
	if _, ok := c.capsOf(bob); ok {
		t.Error("caps kept after going unavailable")
	}
}

func TestCapsKeptAcrossRestarts(t *testing.T) {
	t.Cleanup(func() {
		capsFile.Lock()
		capsFile.path = ""
		capsFile.Unlock()
	})
	path := filepath.Join(t.TempDir(), "caps.json")
	if err := KeepCapsIn(path); err != nil {
		t.Fatal(err)
	}
	verifiedCaps.Lock()
	verifiedCaps.m["sha-1 test="] = disco.Info{Identity: []info.Identity{{Category: "client", Type: "phone", Name: "Test"}}, Features: []info.Feature{{Var: "urn:xmpp:jingle:1"}}}
	verifiedCaps.Unlock()
	saveCaps()

	verifiedCaps.Lock()
	delete(verifiedCaps.m, "sha-1 test=")
	verifiedCaps.Unlock()
	if err := KeepCapsIn(path); err != nil {
		t.Fatal(err)
	}
	verifiedCaps.Lock()
	got, ok := verifiedCaps.m["sha-1 test="]
	delete(verifiedCaps.m, "sha-1 test=")
	verifiedCaps.Unlock()
	if !ok || len(got.Identity) != 1 || got.Identity[0].Name != "Test" || len(got.Features) != 1 || got.Features[0].Var != "urn:xmpp:jingle:1" {
		t.Errorf("read back %+v %v", got, ok)
	}
}
