package ui

import (
	"bytes"
	"image"
	"image/color"
	"image/color/palette"
	"image/gif"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jim-ww/kage/ui/modal"
)

// writeGIF writes a two-frame 4x4 GIF: red, then a green 2x2 corner
// disposed of per disposal, then shown for 30 and 50 hundredths.
func writeGIF(t *testing.T, disposal byte) string {
	t.Helper()
	red := image.NewPaletted(image.Rect(0, 0, 4, 4), palette.Plan9)
	for i := range red.Pix {
		red.Pix[i] = uint8(red.Palette.Index(color.RGBA{255, 0, 0, 255}))
	}
	green := image.NewPaletted(image.Rect(0, 0, 2, 2), palette.Plan9)
	for i := range green.Pix {
		green.Pix[i] = uint8(green.Palette.Index(color.RGBA{0, 255, 0, 255}))
	}
	var b bytes.Buffer
	g := &gif.GIF{
		Image:    []*image.Paletted{red, green},
		Delay:    []int{30, 50},
		Disposal: []byte{disposal, disposal},
		Config:   image.Config{Width: 4, Height: 4, ColorModel: color.Palette(palette.Plan9)},
	}
	if err := gif.EncodeAll(&b, g); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "bob@example.test.gif")
	if err := os.WriteFile(path, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestDecodeAnimatedAvatar(t *testing.T) {
	_, frames, delays, err := decodeAvatarFile(writeGIF(t, gif.DisposalNone))
	if err != nil || len(frames) != 2 {
		t.Fatalf("frames = %d, %v", len(frames), err)
	}
	if delays[0] != 300*time.Millisecond || delays[1] != 500*time.Millisecond {
		t.Errorf("delays = %v", delays)
	}
	// Each frame as it was: a GIF this small isn't downscaled, so not the
	// canvas the next one is drawn on.
	if first := frames[0]; first.At(0, 0) == frames[1].At(0, 0) {
		t.Errorf("first frame's corner = %v, the second's", first.At(0, 0))
	}
	// The second frame covers a corner only: the first shows through.
	second := frames[1]
	b := second.Bounds()
	if r, g, _, _ := second.At(b.Min.X, b.Min.Y).RGBA(); g>>8 < 200 || r>>8 > 50 {
		t.Errorf("corner = %v, want green", second.At(b.Min.X, b.Min.Y))
	}
	if r, g, _, _ := second.At(b.Max.X-1, b.Max.Y-1).RGBA(); r>>8 < 200 || g>>8 > 50 {
		t.Errorf("far corner = %v, want the red beneath", second.At(b.Max.X-1, b.Max.Y-1))
	}
}

func TestAdvanceAvatars(t *testing.T) {
	ClearAvatarImages()
	t.Cleanup(ClearAvatarImages)
	if err := LoadAvatarFile("bob@example.test", writeGIF(t, gif.DisposalNone)); err != nil {
		t.Fatal(err)
	}
	avatarMu.Lock()
	a := avatarAnims["bob@example.test"]
	start := a.start
	avatarMu.Unlock()

	if _, ok := advanceAvatars([]string{"alice@example.test"}, start); ok {
		t.Error("an address without an animated avatar is animating")
	}
	next, ok := advanceAvatars([]string{"bob@example.test"}, start.Add(100*time.Millisecond))
	if !ok || next != 200*time.Millisecond {
		t.Errorf("first frame: next = %v, %v", next, ok)
	}
	gen := avatarGeneration()
	next, _ = advanceAvatars([]string{"Bob@example.test"}, start.Add(400*time.Millisecond))
	if next != 400*time.Millisecond || avatarGeneration() == gen {
		t.Errorf("second frame: next = %v, generation bumped = %v", next, avatarGeneration() != gen)
	}
	if img, _ := avatarPicture("bob@example.test"); img != a.frames[1] {
		t.Error("the second frame isn't the picture")
	}
	advanceAvatars([]string{"bob@example.test"}, start.Add(850*time.Millisecond)) // looped
	if img, _ := avatarPicture("bob@example.test"); img != a.frames[0] {
		t.Error("the animation didn't loop")
	}

	SetAvatarImage("bob@example.test", image.NewRGBA(image.Rect(0, 0, 1, 1)))
	if _, ok := advanceAvatars([]string{"bob@example.test"}, start); ok {
		t.Error("a still avatar replacing an animated one still animates")
	}
}

func TestAnimateAvatarsOnlyWhenOn(t *testing.T) {
	ClearAvatarImages()
	t.Cleanup(ClearAvatarImages)
	t.Cleanup(func() { setAvatarsAnimated(true) })
	if err := LoadAvatarFile("bob@example.test", writeGIF(t, gif.DisposalNone)); err != nil {
		t.Fatal(err)
	}
	m := newTestModel(nil)
	setAvatarsAnimated(false)
	m.focused = true
	m.openModal(&modal.Modal[*Model]{ID: chatInfoModalID, Body: &chatInfoBody{Text: modal.NewText(), address: "bob@example.test"}})
	if m.animateAvatars() != nil {
		t.Error("animating with avatars_animation_disabled")
	}
	setAvatarsAnimated(true)
	if m.animateAvatars() == nil || !m.avatarTicking {
		t.Fatal("not animating the info screen's avatar")
	}
	if m.animateAvatars() != nil {
		t.Error("a second tick while one is pending")
	}
	m.avatarTicking, m.focused = false, false
	if m.animateAvatars() != nil {
		t.Error("animating without focus")
	}
}
