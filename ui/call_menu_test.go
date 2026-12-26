package ui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/jim-ww/kage/ui/draw"

	"github.com/jim-ww/kage/ui/sty"
)

// fakeCallController records every Daemon call as a string, e.g.
// "share true camera".
type fakeCallController struct {
	stubDaemon
	calls []string
}

func (f *fakeCallController) record(format string, args ...any) Msg {
	f.calls = append(f.calls, fmt.Sprintf(format, args...))
	return nil
}

func (f *fakeCallController) SaveState(change StateChange) error {
	switch c := change.(type) {
	case DesktopAudioVolume:
		f.record("volume %d", int(c))
	case DesktopAudio:
		f.record("desktopaudio %v", bool(c))
	case VideoQuality:
		f.record("videoquality %s", string(c))
	}
	return nil
}

func (f *fakeCallController) CallAction(_ int, action CallAction) Msg {
	switch a := action.(type) {
	case CallStart:
		if a.Video {
			return f.record("startvideo %s camera=%v", a.To, a.UseCamera)
		}
		return f.record("start %s", a.To)
	case CallMute:
		return f.record("mute %v", a.Muted)
	case CallShareVideo:
		return f.record("share %v camera=%v", a.Sharing, a.UseCamera)
	case CallReopenVideo:
		return f.record("reopen")
	}
	return f.record("%s", action.callAction())
}

// callTestModel is a model with one open chat with bob and ctrl wired up.
func callTestModel(ctrl Daemon) Model {
	m := newTestModelWithSender(&fakeSuccessSender{}, nil)
	m.daemon = ctrl
	chat := Chat{Name: "Bob", Address: "bob@example.test"}
	m.accounts = []Account{{Chats: []Chat{chat}, Messages: map[int][]Message{}}}
	m.chats.SetItems(chatItems(m.accounts[0].Chats))
	m.chats.Select(0)
	m.selectedView = viewChat
	return m
}

// press sends key through Update and runs whatever command came back, so
// the fake controller sees the RPC the key triggered.
func press(t *testing.T, m Model, key keyEvent) Model {
	t.Helper()
	next, cmd := m.Update(key)
	nonIdleCmd(cmd)
	return next.(Model)
}

var (
	ctrlG = evKey("ctrl+g")
	ctrlH = evKey("ctrl+h")
)

func letter(r rune) keyEvent { return evText(string(r)) }

func callMenuLabels(m Model) []string {
	if menuOf(m) == nil {
		return nil
	}
	var out []string
	for _, it := range menuOf(m).items {
		out = append(out, it.label)
	}
	return out
}

func TestCallMenuPlacesCalls(t *testing.T) {
	for _, tc := range []struct {
		key  rune
		want string
	}{
		{'v', "start bob@example.test"},
		{'c', "startvideo bob@example.test camera=true"},
		{'s', "startvideo bob@example.test camera=false"},
	} {
		ctrl := &fakeCallController{}
		m := press(t, callTestModel(ctrl), ctrlG)
		if menuOf(m) == nil || menuTitle(m) != "Call Bob" {
			t.Fatalf("ctrl+g opened %+v", menuOf(m))
		}
		m = press(t, m, letter(tc.key))
		if len(ctrl.calls) != 1 || ctrl.calls[0] != tc.want {
			t.Fatalf("%c: calls %v, want [%s]", tc.key, ctrl.calls, tc.want)
		}
		if menuOf(m) != nil {
			t.Fatalf("%c: menu still open", tc.key)
		}
	}
}

// TestCallMenuEnterPlacesVoiceCall checks the quickest path, ctrl+g enter,
// is a plain voice call.
func TestCallMenuEnterPlacesVoiceCall(t *testing.T) {
	ctrl := &fakeCallController{}
	m := press(t, callTestModel(ctrl), ctrlG)
	press(t, m, evKey("enter"))
	if len(ctrl.calls) != 1 || ctrl.calls[0] != "start bob@example.test" {
		t.Fatalf("calls %v", ctrl.calls)
	}
}

func TestCallMenuAnswerReject(t *testing.T) {
	for _, tc := range []struct {
		key  keyEvent
		want string
	}{
		{letter('y'), "answer"},
		{evKey("enter"), "answer"},
		{letter('n'), "reject"},
	} {
		ctrl := &fakeCallController{}
		m := callTestModel(ctrl)
		m, _ = m.handleIncomingCallMsg(IncomingCallMsg{From: "bob@example.test", SID: "s1"})
		m = press(t, m, ctrlG)
		if menuOf(m) == nil || menuTitle(m) != "Bob is calling" {
			t.Fatalf("menu while ringing: %+v", menuOf(m))
		}
		press(t, m, tc.key)
		if len(ctrl.calls) != 1 || ctrl.calls[0] != tc.want {
			t.Fatalf("%q: calls %v, want [%s]", tc.key.String(), ctrl.calls, tc.want)
		}
	}
}

// TestCallKeysDontShadowChatKeys checks that with a call up, keys the app
// binds elsewhere keep doing their own job and never reach the call: the
// old ctrl+h hang-up shadowed help, ctrl+r reply, ctrl+s save.
func TestCallKeysDontShadowChatKeys(t *testing.T) {
	ctrl := &fakeCallController{}
	m := callTestModel(ctrl)
	m, _ = m.handleCallStateMsg(CallStateMsg{Peer: "bob@example.test", SID: "s1", State: "connected"})

	for _, k := range []keyEvent{
		evKey("ctrl+r"), evKey("ctrl+s"), evKey("ctrl+m"),
		evKey("ctrl+v"), letter('y'), letter('h'), letter('m'),
	} {
		m = press(t, m, k)
	}
	if len(ctrl.calls) != 0 {
		t.Fatalf("chat keys reached the call controller: %v", ctrl.calls)
	}
	m = press(t, m, ctrlH)
	if modalTitle(m) != "Help" {
		t.Fatal("ctrl+h during a call didn't open help")
	}
}

func TestCallMenuConnectedVideoLabels(t *testing.T) {
	cases := []struct {
		video      string
		wantCamera string
		wantScreen string
		key        rune
		wantCall   string
	}{
		{"", "Start camera", "Share screen", 'c', "share true camera=true"},
		{"camera", "Stop camera", "Switch to screen", 'c', "share false camera=true"},
		{"camera", "Stop camera", "Switch to screen", 's', "share true camera=false"},
		{"screen", "Switch to camera", "Stop sharing screen", 's', "share false camera=false"},
	}
	for _, tc := range cases {
		ctrl := &fakeCallController{}
		m := callTestModel(ctrl)
		m, _ = m.handleCallStateMsg(CallStateMsg{Peer: "bob@example.test", SID: "s1", State: "connected", Video: tc.video, Sharing: tc.video != ""})
		m = press(t, m, ctrlG)
		labels := strings.Join(callMenuLabels(m), "|")
		if !strings.Contains(labels, tc.wantCamera) || !strings.Contains(labels, tc.wantScreen) {
			t.Fatalf("video=%q: menu %s", tc.video, labels)
		}
		press(t, m, letter(tc.key))
		if len(ctrl.calls) != 1 || ctrl.calls[0] != tc.wantCall {
			t.Fatalf("video=%q key %c: calls %v, want [%s]", tc.video, tc.key, ctrl.calls, tc.wantCall)
		}
	}
}

func TestCallMenuShowTheirVideoOnlyWhenHidden(t *testing.T) {
	m := callTestModel(&fakeCallController{})
	m, _ = m.handleCallStateMsg(CallStateMsg{Peer: "bob@example.test", SID: "s1", State: "connected", RemoteVideo: true, ViewerOpen: true})
	m = press(t, m, ctrlG)
	if strings.Contains(strings.Join(callMenuLabels(m), "|"), "Show their video") {
		t.Fatal("offered to show their video while its window is open")
	}
	m, _ = m.handleCallStateMsg(CallStateMsg{Peer: "bob@example.test", SID: "s1", State: "connected", RemoteVideo: true})
	if !strings.Contains(strings.Join(callMenuLabels(m), "|"), "Show their video") {
		t.Fatalf("open menu didn't pick up the closed viewer: %v", callMenuLabels(m))
	}
}

// TestCallMenuFollowsCallState checks an open menu is rebuilt as the call
// moves on, so its actions never target a state that's gone.
func TestCallMenuFollowsCallState(t *testing.T) {
	m := callTestModel(&fakeCallController{})
	m, _ = m.handleIncomingCallMsg(IncomingCallMsg{From: "bob@example.test", SID: "s1"})
	m = press(t, m, ctrlG)
	m, _ = m.handleCallStateMsg(CallStateMsg{Peer: "bob@example.test", SID: "s1", State: "connected"})
	if got := callMenuLabels(m); len(got) == 0 || got[0] != "Mute" {
		t.Fatalf("after connecting: %v", got)
	}
	m, _ = m.handleCallStateMsg(CallStateMsg{Peer: "bob@example.test", SID: "s1", State: "ended"})
	if got := callMenuLabels(m); len(got) == 0 || got[0] != "Voice call" {
		t.Fatalf("after ending: %v", got)
	}
}

// TestCallBarIsOneRow checks the bar never wraps, whatever the state or
// width - it has exactly one row reserved in the layout.
func TestCallBarIsOneRow(t *testing.T) {
	states := []CallStateMsg{
		{Peer: "bob@example.test", SID: "s1", State: "ringing-remote"},
		{Peer: "bob@example.test", SID: "s1", State: "negotiating", SAS: "2345 6789 ABCD EFGH", FingerprintChanged: true},
		{Peer: "bob@example.test", SID: "s1", State: "connected", Muted: true, Video: "screen", RemoteVideo: true, Quality: "poor", SAS: "2345 6789 ABCD EFGH", FingerprintChanged: true},
		{Peer: "bob@example.test", SID: "s1", State: "failed", Reason: strings.Repeat("very long reason ", 10)},
	}
	for _, st := range states {
		for _, w := range []int{8, 20, 40, 60, 80, 200} {
			m := callTestModel(&fakeCallController{})
			m, _ = m.handleCallStateMsg(st)
			bar := callBarText(m, w)
			if h := sty.Height(bar); h != 1 {
				t.Fatalf("%s at width %d: %d rows\n%s", st.State, w, h, bar)
			}
			if got := textWidth(bar); got != w {
				t.Fatalf("%s at width %d: rendered %d wide", st.State, w, got)
			}
		}
	}
}

func TestCallBarButtons(t *testing.T) {
	m := callTestModel(&fakeCallController{})
	m, _ = m.handleIncomingCallMsg(IncomingCallMsg{From: "bob@example.test", SID: "s1"})
	bar := callBarText(m, 100)
	for _, want := range []string{"Bob is calling", "[^G y answer]", "[^G n reject]", "[^G menu]"} {
		if !strings.Contains(bar, want) {
			t.Fatalf("ringing bar missing %q:\n%s", want, bar)
		}
	}
	// Narrow: only the menu button survives.
	bar = callBarText(m, 16)
	if strings.Contains(bar, "answer") || !strings.Contains(bar, "[^G menu]") {
		t.Fatalf("narrow ringing bar:\n%s", bar)
	}
	// In between: the lowest-priority button (reject) goes first.
	bar = callBarText(m, textWidth("[^G y answer] [^G menu]")+4)
	if !strings.Contains(bar, "[^G y answer]") || strings.Contains(bar, "reject") {
		t.Fatalf("medium ringing bar:\n%s", bar)
	}
}

func TestCallMenuDesktopAudioToggle(t *testing.T) {
	ctrl := &fakeCallController{}
	m := callTestModel(ctrl)
	m, _ = m.handleCallStateMsg(CallStateMsg{Peer: "bob@example.test", SID: "s1", State: "connected", Video: "screen", Sharing: true, DesktopAudio: true, DesktopAudioEnabled: true})
	if bar := callBarText(m, 200); !strings.Contains(bar, "[^G v 🔊 100%]") {
		t.Fatalf("bar:\n%s", bar)
	}
	m = press(t, m, ctrlG)
	if !strings.Contains(strings.Join(callMenuLabels(m), "|"), "Stop desktop audio") {
		t.Fatalf("menu: %v", callMenuLabels(m))
	}
	press(t, m, letter('a'))
	if len(ctrl.calls) != 1 || ctrl.calls[0] != "desktopaudio false" {
		t.Fatalf("calls %v", ctrl.calls)
	}

	// Not offered for the camera: there's no desktop to hear.
	m, _ = m.handleCallStateMsg(CallStateMsg{Peer: "bob@example.test", SID: "s1", State: "connected", Video: "camera", Sharing: true, DesktopAudioEnabled: true})
	m = press(t, m, ctrlG)
	if strings.Contains(strings.Join(callMenuLabels(m), "|"), "desktop audio") {
		t.Fatalf("desktop audio offered for the camera: %v", callMenuLabels(m))
	}
}

func TestCallMenuVideoQuality(t *testing.T) {
	ctrl := &fakeCallController{}
	m := callTestModel(ctrl)
	m, _ = m.handleCallStateMsg(CallStateMsg{Peer: "bob@example.test", SID: "s1", State: "connected", Video: "camera", Sharing: true, VideoQuality: "medium"})
	m = press(t, m, ctrlG)
	if !strings.Contains(strings.Join(callMenuLabels(m), "|"), "Video quality (medium)") {
		t.Fatalf("menu: %v", callMenuLabels(m))
	}
	m = press(t, m, letter('q'))
	if got := strings.Join(callMenuLabels(m), "|"); got != "very low|low|✓ medium|high" {
		t.Fatalf("picker: %s", got)
	}
	press(t, m, letter('l'))
	if len(ctrl.calls) != 1 || ctrl.calls[0] != "videoquality low" {
		t.Fatalf("calls %v", ctrl.calls)
	}
}

// TestCallBarShowsWhatWeSend checks the mic and whatever we're sending show
// as buttons that switch them off, with their keys on them.
func TestCallBarShowsWhatWeSend(t *testing.T) {
	ctrl := &fakeCallController{}
	m := callTestModel(ctrl)
	m, _ = m.handleCallStateMsg(CallStateMsg{Peer: "bob@example.test", SID: "s1", State: "connected", Video: "screen", Sharing: true})
	bar := callBarText(m, 200)
	for _, want := range []string{"[^G m 🎤 on]", "[^G s 🖥 sharing ✕]", "[^G v 🔇 no desktop audio]", "[^G h hang up]"} {
		if !strings.Contains(bar, want) {
			t.Fatalf("bar missing %q:\n%s", want, bar)
		}
	}
	m, cmd := clickZone(t, m, zoneCallStopScreen)
	nonIdleCmd(cmd)
	if len(ctrl.calls) != 1 || ctrl.calls[0] != "share false camera=false" {
		t.Fatalf("clicking the screen button: %v", ctrl.calls)
	}

	m, _ = m.handleCallStateMsg(CallStateMsg{Peer: "bob@example.test", SID: "s1", State: "connected", Muted: true, Video: "camera", Sharing: true})
	bar = callBarText(m, 200)
	if !strings.Contains(bar, "[^G m 🔇 muted]") || !strings.Contains(bar, "[^G c 📷 on ✕]") || strings.Contains(bar, "desktop audio") {
		t.Fatalf("muted, camera bar:\n%s", bar)
	}
}

// TestCallMenuOverOpenScreen checks the call bar's ^G keys work with a
// screen open, as the bar showing them over it promises, and ^G again
// closes the call menu instead of stacking another.
func TestCallMenuOverOpenScreen(t *testing.T) {
	ctrl := &fakeCallController{}
	m := callTestModel(ctrl)
	m, _ = m.handleCallStateMsg(CallStateMsg{Peer: "bob@example.test", SID: "s1", State: "connected"})
	m.openHelp()
	if !m.modals.Open() {
		t.Fatal("help didn't open")
	}
	m = press(t, m, ctrlG)
	if menuTitle(m) != "Call with Bob" {
		t.Fatalf("ctrl+g over help opened %q", menuTitle(m))
	}
	if again := press(t, m, ctrlG); menuOf(again) != nil {
		t.Fatal("ctrl+g again didn't close the call menu")
	}
	press(t, m, letter('h'))
	if len(ctrl.calls) != 1 || ctrl.calls[0] != "hangup" {
		t.Fatalf("calls %v, want [hangup]", ctrl.calls)
	}
}

// callBarText is the call bar drawn w columns wide, as plain text.
func callBarText(m Model, w int) string {
	g := draw.NewGrid(w, 1)
	m.drawCallBar(g.Region())
	var sb strings.Builder
	for x := 0; x < w; x++ {
		if c := g.At(x, 0); c.Width > 0 {
			sb.WriteString(c.Text)
		}
	}
	return sb.String()
}

// TestCallMenuShowsCode checks the code to compare is in a connected call's
// menu, once there is one.
func TestCallMenuShowsCode(t *testing.T) {
	m := callTestModel(&fakeCallController{})
	for _, sas := range []string{"", "2345 6789 ABCD EFGH"} {
		m, _ = m.handleCallStateMsg(CallStateMsg{Peer: "bob@example.test", SID: "s1", State: "connected", SAS: sas})
		if menuOf(m) == nil {
			m.openCallMenu()
		}
		if got := strings.Contains(strings.Join(callMenuLabels(m), "|"), "Code: "+sas); got != (sas != "") {
			t.Errorf("code %q in the menu: %v", sas, got)
		}
	}
}
