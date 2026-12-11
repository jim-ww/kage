package main

import (
	"reflect"
	"testing"

	"github.com/jim-ww/kage/xmpp"
	"github.com/pion/sdp/v3"
	"github.com/pion/webrtc/v4"
)

func TestGroupAttributes(t *testing.T) {
	mids := []string{"0", "1"}
	for _, tc := range []struct {
		name  string
		group *xmpp.JingleGroup
		want  []sdp.Attribute
	}{
		{"none sent", nil, []sdp.Attribute{{Key: "group", Value: "BUNDLE 0 1"}}},
		{"bundle", bundleGroup([]string{"1", "0"}), []sdp.Attribute{{Key: "group", Value: "BUNDLE 1 0"}}},
		{"unknown names dropped", bundleGroup([]string{"0", "9"}), []sdp.Attribute{{Key: "group", Value: "BUNDLE 0"}}},
		{"nothing known", bundleGroup([]string{"9"}), nil},
	} {
		if got := groupAttributes(tc.group, mids); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

func TestGroupWith(t *testing.T) {
	if groupWith(nil, []xmpp.JingleContent{{Name: "1"}}) != nil {
		t.Error("extended a group the peer never sent")
	}
	g := bundleGroup([]string{"0"})
	got := groupWith(g, []xmpp.JingleContent{{Name: "0"}, {Name: "1"}})
	if want := bundleGroup([]string{"0", "1"}); !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
	if len(g.Contents) != 1 {
		t.Error("groupWith changed its argument")
	}
}

// TestSDPFromJingleUsesPeerGroup checks the peer's group, not an assumed
// BUNDLE of everything, makes the SDP's a=group.
func TestSDPFromJingleUsesPeerGroup(t *testing.T) {
	contents, err := jingleContentsFromSDP(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: pionTwoContentSDP}, true)
	if err != nil {
		t.Fatal(err)
	}
	names := contentNames(contents)
	if len(names) != 2 {
		t.Fatalf("contents %v, want two", names)
	}
	desc, err := sdpFromJingle(contents, bundleGroup(names[1:]), webrtc.SDPTypeOffer, true)
	if err != nil {
		t.Fatal(err)
	}
	var parsed sdp.SessionDescription
	if err := parsed.UnmarshalString(desc.SDP); err != nil {
		t.Fatal(err)
	}
	if v, _ := parsed.Attribute("group"); v != "BUNDLE "+names[1] {
		t.Errorf("a=group:%s, want BUNDLE %s", v, names[1])
	}
}
