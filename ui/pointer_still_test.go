package ui

import (
	"fmt"
	"testing"

	"github.com/jim-ww/kage/ui/event"
)

// longWorld is chatWorld with more chats and messages than fit.
func longWorld() goldenWorld {
	w := chatWorld()
	acct := &w.accounts[0]
	for i := range 40 {
		acct.Chats = append(acct.Chats, Chat{Address: fmt.Sprintf("p%d@example.test", i), Name: fmt.Sprintf("Person %d", i)})
	}
	for idx, c := range acct.Chats {
		if c.Address != w.openChat {
			continue
		}
		for i := range 40 {
			acct.Messages[idx] = append(acct.Messages[idx], Message{ID: fmt.Sprintf("long%d", i), Author: c.Address, Content: fmt.Sprintf("line %d", i), SentAt: goldenNow})
		}
	}
	return w
}

// TestHoverFollowsWhatMoves: with the pointer still, it's what's under it
// now that is drawn hovered as the content moves, not what was.
func TestHoverFollowsWhatMoves(t *testing.T) {
	for _, tc := range []struct {
		name        string
		start, move func(d *driver)
	}{
		{"chat wheel", func(d *driver) { d.hoverZone(zoneMessage(len(d.m.currentMessages()) - 3)) }, func(d *driver) {
			d.wheel(false, d.m.hover.x, d.m.hover.y)
		}},
		{"chat list end", func(d *driver) { d.hoverZone(zoneChatItem(2)) }, func(d *driver) { d.key("end") }},
		{"menu closed", func(d *driver) { d.hoverZone(zoneChatItem(2)) }, func(d *driver) {
			d.rightClickZone(zoneChatItem(2))
			d.screen()
			d.hover(d.zoneAt(zoneChatItem(4)))
			d.key("esc")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := longWorld().start(t, 120, 40)
			d.screen()
			tc.start(d)
			d.screen()
			was, selected, chat := d.m.hover.id, d.m.selectedMsg, d.m.currentChatIndex()
			tc.move(d)
			d.screen()
			under := d.m.zoneUnderMouse(event.MouseMotion{X: d.m.hover.x, Y: d.m.hover.y})
			if under == was {
				t.Fatalf("%q is still under the pointer", was)
			}
			if d.m.hover.id != under {
				t.Errorf("%q is drawn hovered, %q is under the pointer", d.m.hover.id, under)
			}
			if d.m.selectedMsg != selected && d.m.currentChatIndex() == chat {
				t.Errorf("message %d got selected, was %d", d.m.selectedMsg, selected)
			}
		})
	}
}

// TestKeyboardLeavesNothingHovered: selecting messages by keyboard, the
// pointer still over one, doesn't have that one hovered again.
func TestKeyboardLeavesNothingHovered(t *testing.T) {
	d := longWorld().start(t, 120, 40)
	d.screen()
	d.hoverZone(zoneMessage(len(d.m.currentMessages()) - 3))
	d.screen()
	d.key("up")
	d.screen()
	if d.m.hover.id != "" {
		t.Errorf("%q is hovered", d.m.hover.id)
	}
}

// TestDragEndsWithNoButtonHeld: a drag whose release never arrived is over
// once the pointer moves with no button held, where it was let go.
func TestDragEndsWithNoButtonHeld(t *testing.T) {
	held := func(x, y int) event.Mouse { return event.Mouse{X: x, Y: y, Button: event.MouseLeft} }
	for _, tc := range []struct {
		name string
		grab func(d *driver) (x, y int)
		by   event.Mouse
		at   func(d *driver) int
	}{
		{"sidebar border", func(d *driver) (int, int) {
			z := d.m.zone.Get(zonePaneSidebar)
			return z.EndX, z.StartY + 5
		}, event.Mouse{X: 6}, func(d *driver) int { return d.m.sidebarWidth() }},
		{"compose box border", func(d *driver) (int, int) {
			z := d.m.zone.Get(zonePaneInput)
			return z.StartX + 10, z.StartY
		}, event.Mouse{Y: -5}, func(d *driver) int { return d.m.inputHeightOverride }},
		{"chat scrollbar", func(d *driver) (int, int) {
			x, y, height, _ := d.m.scrollbarTrack()
			return x, y + height - 1
		}, event.Mouse{Y: -10}, func(d *driver) int { return d.m.viewport.YOffset() }},
		{"chat list scrollbar", func(d *driver) (int, int) {
			z := d.m.zone.Get(zoneChatListScrollbar)
			return z.StartX, z.StartY
		}, event.Mouse{Y: 16}, func(d *driver) int { return d.m.chats.Index() }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := longWorld().start(t, 120, 40)
			d.screen()
			x, y := tc.grab(d)
			before := tc.at(d)
			d.mouse(held(x, y), "press")
			if !d.m.dragging() {
				t.Fatal("not dragging")
			}
			x, y = x+tc.by.X, y+tc.by.Y
			d.mouse(held(x, y), "motion")
			d.screen()
			let := tc.at(d)
			if let == before {
				t.Fatal("dragging changed nothing")
			}
			d.hover(x+2*tc.by.X, y+tc.by.Y/2)
			d.screen()
			if d.m.dragging() {
				t.Error("still dragging")
			}
			if got := tc.at(d); got != let {
				t.Errorf("moved to %d with no button held, let go at %d", got, let)
			}
		})
	}
}

// TestDragEndsWithAnotherPress: a drag whose release never arrived doesn't go
// on with the next press, somewhere else.
func TestDragEndsWithAnotherPress(t *testing.T) {
	held := func(x, y int) event.Mouse { return event.Mouse{X: x, Y: y, Button: event.MouseLeft} }
	d := longWorld().start(t, 120, 40)
	d.screen()
	z := d.m.zone.Get(zonePaneSidebar)
	d.mouse(held(z.EndX, z.StartY+5), "press")
	d.mouse(held(z.EndX+4, z.StartY+5), "motion")
	d.screen()
	width := d.m.sidebarWidth()
	x := z.EndX + 30
	d.mouse(held(x, z.StartY+5), "press")
	d.mouse(held(x+1, z.StartY+5), "motion")
	if got := d.m.sidebarWidth(); d.m.dragging() || got != width {
		t.Errorf("dragging: %v, the sidebar is %d wide, want %d still", d.m.dragging(), got, width)
	}
}

// TestReactionStaysUnderPointer: a message's keys, shown once it's hovered,
// leave its reactions where they were, for the click to land on.
func TestReactionStaysUnderPointer(t *testing.T) {
	const msg = 5
	d := chatWorld().start(t, 120, 40)
	d.screen()
	for i := range d.m.currentMessages()[msg].Reactions {
		d.hoverZone(zoneMessage(0))
		d.screen()
		x, y := d.zoneAt(zoneMessageReaction(msg, i))
		d.hover(x, y)
		d.screen()
		if d.m.zone.Get(zoneMessageReactKey(msg)).IsZero() {
			t.Fatal("the message's keys aren't shown")
		}
		if !d.m.isReactionHovered(msg, i) {
			t.Errorf("reaction %d moved from under the pointer", i)
		}
	}
}
