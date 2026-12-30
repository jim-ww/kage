package ui

import (
	"testing"
	"time"

	"github.com/jim-ww/kage/ui/uitest/grid"
)

// bobOnPhone is defaultWorld with bob online on a phone.
func bobOnPhone() goldenWorld {
	return with(defaultWorld, bobChat(func(c *Chat) {
		c.Resources = []ResourcePresence{{Resource: "phone", Presence: PresenceOnline, Name: "Conversations"}}
	}))()
}

// TestNothingHoveredOnceUnfocused: the pointer may have left the window as
// it loses focus, so nothing is drawn hovered, wherever it was, until it
// moves over the window again.
func TestNothingHoveredOnceUnfocused(t *testing.T) {
	still := chatWorld()
	still.display.HoverSelectDisabled = true // the selection stays put
	for _, tc := range []struct {
		name  string
		world goldenWorld
		open  func(d *driver)
		hover func(d *driver)
	}{
		{name: "chat list", world: defaultWorld(), hover: func(d *driver) { d.hoverZone(zoneChatItem(1)) }},
		{name: "a chat's devices", world: bobOnPhone(), hover: func(d *driver) {
			d.hoverZone(zoneChatItem(1))
			d.wait(1200 * time.Millisecond)
		}},
		{name: "message", world: still, hover: func(d *driver) { d.hoverZone(zoneMessage(len(d.m.currentMessages()) - 2)) }},
		{name: "button", world: defaultWorld(), hover: func(d *driver) { d.hoverZone(zoneAccountBarName) }},
		{name: "menu", world: defaultWorld(), open: inBobMenu, hover: func(d *driver) { d.hoverText("Pin chat") }},
		{name: "settings", world: chatWorld(), open: func(d *driver) {
			d.do(func(m *Model) Cmd { return m.openSettings(0) })
		}, hover: func(d *driver) { d.hoverText("Change password") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := tc.world.start(t, 120, 40)
			if tc.open != nil {
				tc.open(d)
			}
			before := d.screen()
			tc.hover(d)
			hovered := d.screen()
			if grid.Diff(before, hovered) == "" {
				t.Fatal("hovering shows nothing")
			}
			d.send(BlurMsg{})
			if diff := grid.Diff(before, d.screen()); diff != "" {
				t.Errorf("still drawn hovered:\n%s", diff)
			}
			d.send(FocusMsg{})
			tc.hover(d)
			if diff := grid.Diff(hovered, d.screen()); diff != "" {
				t.Errorf("not hovered as the pointer moves there again:\n%s", diff)
			}
		})
	}
}

// TestDevicesNotShownOnceUnfocused: a chat's devices don't show up after the
// pointer is gone, having been over it for a moment.
func TestDevicesNotShownOnceUnfocused(t *testing.T) {
	d := bobOnPhone().start(t, 120, 40)
	before := d.screen()
	d.hoverZone(zoneChatItem(1))
	d.send(BlurMsg{})
	d.wait(1200 * time.Millisecond)
	if diff := grid.Diff(before, d.screen()); diff != "" {
		t.Errorf("something still shows as hovered:\n%s", diff)
	}
}

// TestSelectionStaysOnceUnfocused: the message hovering selected stays so.
func TestSelectionStaysOnceUnfocused(t *testing.T) {
	d := chatWorld().start(t, 120, 40)
	d.screen()
	want := len(d.m.currentMessages()) - 2
	d.hoverZone(zoneMessage(want))
	if d.m.selectedMsg != want {
		t.Fatalf("hovering message %d selected %d", want, d.m.selectedMsg)
	}
	d.send(BlurMsg{})
	if d.m.selectedMsg != want || d.m.selectedView != viewChat {
		t.Errorf("message %d selected in view %v, want %d in the chat", d.m.selectedMsg, d.m.selectedView, want)
	}
}
