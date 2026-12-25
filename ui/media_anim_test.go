package ui

import (
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const gifURL = "https://upload.example.test/abc/dance.gif"

// redBlue is a 2-frame GIF, red then blue, 0.1 s each.
func redBlue(t testing.TB) *gif.GIF {
	return redBlueFor(t, 10, 10)
}

// redThenBlue is red for 0.3 s, then blue for 10: the frame on screen
// follows the wall clock, so a test finds the first frame however slowly
// it starts, and the second however late the tick is delivered.
func redThenBlue(t testing.TB) *gif.GIF {
	return redBlueFor(t, 30, 1000)
}

// redBlueFor is a 2-frame GIF, red then blue, each shown for its delay in
// hundredths of a second.
func redBlueFor(t testing.TB, red, blue int) *gif.GIF {
	t.Helper()
	frame := func(c color.Color) *image.Paletted {
		p := image.NewPaletted(image.Rect(0, 0, 40, 40), color.Palette{c})
		return p
	}
	return &gif.GIF{
		Image: []*image.Paletted{frame(color.RGBA{255, 0, 0, 255}), frame(color.RGBA{0, 0, 255, 255})},
		Delay: []int{red, blue},
	}
}

func downloadedGIF(t testing.TB, target, jid string, g *gif.GIF) {
	t.Helper()
	path := attachmentLocalPath(target, jid)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := gif.EncodeAll(f, g); err != nil {
		t.Fatal(err)
	}
}

// gifWorld is a chat whose last message, selected, is Bob's GIF, and an
// earlier one of text; drawn in pixels when sixel.
func startGIF(t *testing.T, sixel bool, g func(testing.TB) *gif.GIF) *driver {
	t.Helper()
	t.Cleanup(func() {
		setSixelPreviews(false, 0, 0)
		gifMu.Lock()
		gifPlaying, gifDecoding = nil, ""
		clear(gifFailed)
		gifMu.Unlock()
	})
	w := with(chatWorld, bobMsgs(
		Message{ID: "t1", StoreID: 1, Author: "Bob", SentAt: ts(14, 9, 0), Content: "look"},
		Message{ID: "g1", StoreID: 2, Author: "Bob", SentAt: ts(14, 9, 1), Content: gifURL, Attachments: []string{gifURL}},
	), func(w *goldenWorld) {
		w.before = func(t testing.TB) { downloadedGIF(t, gifURL, "bob@example.test", g(t)) }
		w.display.SixelPreviews = sixel
		w.display.SixelCellWidth, w.display.SixelCellHeight = 10, 20
		w.display.AvatarsDisabled = true
	})
	d := w().start(t, 80, 24)
	d.settleRender()
	d.key("ctrl+l")
	d.settleRender()
	return d
}

// TestGIFPlaysWhenSelected: the selected message's GIF goes through its
// frames, each a picture of its own in pixels; another message selected,
// it's back to its first frame.
func TestGIFPlaysWhenSelected(t *testing.T) {
	d := startGIF(t, true, redThenBlue)
	img, ok := imageKeyed(frameImagesOf(d), "gif:")
	if !ok {
		t.Fatalf("selected GIF not playing: %+v", frameImagesOf(d))
	}
	if !strings.HasSuffix(img.Key, "@f0") {
		t.Errorf("first frame drawn as %q", img.Key)
	}
	d.wait(time.Second) // the tick's due in 0.3 s; slack for a loaded machine
	next, ok := imageKeyed(frameImagesOf(d), "gif:")
	if !ok || !strings.HasSuffix(next.Key, "@f1") {
		t.Fatalf("second frame not shown: %+v", frameImagesOf(d))
	}
	if r, _, b, _ := next.Src.At(5, 5).RGBA(); b>>8 < 200 || r>>8 > 50 {
		t.Errorf("second frame isn't the blue one: %v", next.Src.At(5, 5))
	}

	d.key("up")
	d.settleRender()
	if img, ok := imageKeyed(frameImagesOf(d), "gif:"); ok {
		t.Errorf("GIF still playing, not selected: %+v", img)
	}
	if gifFrameShown() != -1 {
		t.Error("frames kept with the GIF not selected")
	}
}

// TestGIFPlaysInHalfBlocks: without pixels, the half-blocks go through
// the frames.
func TestGIFPlaysInHalfBlocks(t *testing.T) {
	d := startGIF(t, false, redThenBlue)
	if gifFrameShown() != 0 {
		t.Fatalf("selected GIF not playing (frame %d)", gifFrameShown())
	}
	first := d.m.View()
	if !strings.Contains(first, "255;0;0") {
		t.Fatal("first frame isn't the red one")
	}
	d.wait(time.Second)
	if got := d.m.View(); !strings.Contains(got, "0;0;255") {
		t.Error("second frame not drawn")
	}
}

// TestGIFPausedUnfocused: nothing plays while the terminal hasn't focus.
func TestGIFPausedUnfocused(t *testing.T) {
	d := startGIF(t, false, redBlue)
	d.do(func(m *Model) Cmd { m.focused = false; return nil })
	d.wait(150 * time.Millisecond)
	if f := gifFrameShown(); f != 0 {
		t.Errorf("frame %d shown while unfocused", f)
	}
}

// TestGIFLoops: a playing GIF keeps going round, past its last frame,
// its picture in pixels following.
func TestGIFLoops(t *testing.T) {
	d := startGIF(t, true, redBlue)
	drawn := map[string]int{}
	for range 8 {
		d.wait(130 * time.Millisecond)
		img, ok := imageKeyed(frameImagesOf(d), "gif:")
		if !ok {
			t.Fatalf("no GIF picture at frame %d", gifFrameShown())
		}
		if want := fmt.Sprintf("@f%d", gifFrameShown()); !strings.HasSuffix(img.Key, want) {
			t.Errorf("frame %d drawn as %q", gifFrameShown(), img.Key)
		}
		drawn[img.Key[strings.LastIndex(img.Key, "@"):]]++
	}
	if drawn["@f0"] < 2 || drawn["@f1"] < 2 {
		t.Errorf("frames drawn over 8 waits: %v", drawn)
	}
}
