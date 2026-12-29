package ui

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jim-ww/kage/ui/draw"
	"github.com/jim-ww/kage/ui/runtime"
)

// sixelWorld is a chat with Bob's downloaded picture, previews drawn in
// pixels on 10x20-pixel cells when on; no avatars in the chat list's rows,
// so the preview is the one picture.
func sixelWorld(on bool) func() goldenWorld {
	return with(chatWorld, bobMsgs(
		Message{ID: "i1", StoreID: 1, Author: "Bob", SentAt: ts(14, 9, 0), Content: imageURL, Attachments: []string{imageURL}},
		Message{ID: "i2", StoreID: 2, Author: "alice@example.test", IsMe: true, SentAt: ts(14, 9, 1), Content: "nice photo", ServerAcked: true},
	), withImage, func(w *goldenWorld) {
		w.display.SixelPreviews = on
		w.display.SixelCellWidth, w.display.SixelCellHeight = 10, 20
		w.display.AvatarsDisabled = true
	})
}

// frameImagesOf is the pictures m's next frame draws in pixels.
func frameImagesOf(d *driver) []runtime.Image {
	d.settleRender()
	app := NewApp(d.m)
	return app.Frame().Images
}

func startSixel(t *testing.T, on bool) *driver {
	t.Helper()
	t.Cleanup(func() { setSixelPreviews(false, 0, 0); setAvatarsEnabled(true) })
	return sixelWorld(on)().start(t, 80, 24)
}

func TestSixelPreviewPlaced(t *testing.T) {
	d := startSixel(t, true)
	imgs := frameImagesOf(d)
	if len(imgs) != 1 {
		t.Fatalf("%d pictures, want the preview", len(imgs))
	}
	img := imgs[0]
	g := d.m.Frame()
	for y := img.Y; y < img.Y+img.Rows; y++ {
		for x := img.X; x < img.X+img.Cols; x++ {
			if c := g.At(x, y); c.Text != upperHalfBlock {
				t.Fatalf("picture at %+v covers %q at (%d,%d)", img, c.Text, x, y)
			}
		}
	}
	// Above and to the left of it, not the preview.
	if c := g.At(img.X-1, img.Y); c.Text == upperHalfBlock {
		t.Errorf("the preview starts left of the picture")
	}
	// Decoded at the pixels the widest preview needs on these cells, not
	// at the half-blocks' resolution.
	if b := img.Src.Bounds(); max(b.Dx(), b.Dy()) <= img.Cols {
		t.Errorf("decoded at %v, too small for pixels", b)
	}
}

func TestSixelPreviewOff(t *testing.T) {
	d := startSixel(t, false)
	if imgs := frameImagesOf(d); len(imgs) != 0 {
		t.Errorf("sixel off drew %d pictures", len(imgs))
	}
	if strings.Contains(d.m.viewportFrame(), "#i") {
		t.Error("sixel off still marks previews")
	}
}

func TestSixelPreviewUnderScreen(t *testing.T) {
	d := startSixel(t, true)
	if len(frameImagesOf(d)) != 1 {
		t.Fatal("no picture to cover")
	}
	d.key("ctrl+h") // help: a screen over the messages
	if imgs := frameImagesOf(d); len(imgs) != 0 {
		t.Errorf("%d pictures drawn under the help screen", len(imgs))
	}
	d.key("esc")
	if len(frameImagesOf(d)) != 1 {
		t.Error("the picture didn't come back after the screen closed")
	}
}

// TestFrameImagesChecked: a marker counts only with its whole preview in
// the area it was drawn in and every cell still a half-block.
func TestFrameImagesChecked(t *testing.T) {
	t.Cleanup(func() { setSixelPreviews(false, 0, 0) })
	src := image.NewRGBA(image.Rect(0, 0, 4, 4))
	id := markerID(t, imageMarker("test:pic", src, 3, 2))
	grid := func() *draw.Grid {
		g := draw.NewGrid(10, 6)
		for y := 1; y < 3; y++ {
			g.Region().Print(2, y, strings.Repeat(upperHalfBlock, 3), draw.Style{})
		}
		return g
	}
	area := draw.Rect{X: 0, Y: 0, W: 10, H: 5}
	if imgs := frameImages(grid(), []imageSpot{{x: 2, y: 1, id: id, area: area}}); len(imgs) != 1 || imgs[0].Cols != 3 || imgs[0].Rows != 2 {
		t.Errorf("whole preview: %+v", imgs)
	}
	if imgs := frameImages(grid(), []imageSpot{{x: 2, y: 1, id: id, area: draw.Rect{W: 10, H: 2}}}); len(imgs) != 0 {
		t.Errorf("preview cut by its area drawn: %+v", imgs)
	}
	covered := grid()
	covered.Region().Print(3, 2, "x", draw.Style{})
	if imgs := frameImages(covered, []imageSpot{{x: 2, y: 1, id: id, area: area}}); len(imgs) != 0 {
		t.Errorf("preview drawn over drawn: %+v", imgs)
	}
	if imgs := frameImages(grid(), []imageSpot{{x: 2, y: 1, id: id + 1000, area: area}}); len(imgs) != 0 {
		t.Errorf("unknown marker drawn: %+v", imgs)
	}
	if imgs := frameImages(grid(), []imageSpot{{x: 8, y: 1, id: id, area: area}}); len(imgs) != 0 {
		t.Errorf("preview past the grid drawn: %+v", imgs)
	}
}

// TestImageMarkPerPicture: a mark stands for the last picture drawn under
// its key, at its last size, and lets go of the ones before; each picture
// has a name of its own, also after its mark was forgotten.
func TestImageMarkPerPicture(t *testing.T) {
	t.Cleanup(func() { forgetImageMarks("test:one") })
	names := map[string]string{}
	mark := func(what string, src image.Image, cols int) int {
		t.Helper()
		id := markerID(t, imageMarker("test:one", src, cols, 2))
		mk, ok := lookupImageMark(id)
		if !ok || mk.src != src || mk.cols != cols {
			t.Fatalf("%s: the mark is for %+v", what, mk)
		}
		if was, ok := names[mk.key]; ok {
			t.Errorf("%s is named as %s was: %q", what, was, mk.key)
		}
		names[mk.key] = what
		return id
	}
	a, b := &blankPicture{4}, &blankPicture{5}
	before := len(imageMarks)
	first := mark("a picture", a, 3)
	mark("it resized", a, 4)
	mark("another", b, 4)
	if n := len(imageMarks) - before; n != 1 {
		t.Errorf("%d marks held for one key", n)
	}
	forgetImageMarks("test:one")
	if _, ok := lookupImageMark(first); ok || len(imageMarks) != before {
		t.Error("the mark is still there after it was forgotten")
	}
	if id := mark("one decoded again", b, 4); id == first {
		t.Error("the forgotten mark's id is used again")
	}
}

// markerID is the id marker marks, as drawing reports it.
func markerID(t *testing.T, marker string) int {
	t.Helper()
	var got []int
	draw.BlitMarked(draw.NewGrid(1, 1).Region(), marker+"x", func(_, _, id int) { got = append(got, id) })
	if len(got) != 1 {
		t.Fatalf("%q reported %v", marker, got)
	}
	return got[0]
}

// TestSixelPreviewUnderMenu: a menu opened on the picture (right-click)
// hides it while open: whatever pictures are drawn, none has a cell of the
// menu over it.
func TestSixelPreviewUnderMenu(t *testing.T) {
	d := startSixel(t, true)
	imgs := frameImagesOf(d)
	if len(imgs) != 1 {
		t.Fatal("no picture to open a menu on")
	}
	img := imgs[0]
	d.rightClick(img.X+1, img.Y+1)
	if !d.m.modals.Open() && !strings.Contains(plainText(d.m.View()), "Reply") {
		t.Fatal("no menu opened")
	}
	g := d.m.Frame()
	menuOver := !allHalfBlocks(g, draw.Rect{X: img.X, Y: img.Y, W: img.Cols, H: img.Rows})
	after := frameImagesOf(d)
	if menuOver && len(after) != 0 {
		t.Errorf("picture drawn with the menu over it: %+v", after)
	}
	if !menuOver {
		t.Logf("menu opened beside the picture: %d drawn", len(after))
	}
}

// TestPreviewSizeCellShape: with the terminal's cell size known, a
// preview has its picture's shape in those cells.
func TestPreviewSizeCellShape(t *testing.T) {
	t.Cleanup(func() { setSixelPreviews(false, 0, 0) })
	// 3:2, at most 40x10 cells.
	setSixelPreviews(false, 0, 0)
	if c, r := previewSize(300, 200, 40, 10); c != 30 || r != 10 {
		t.Errorf("unknown cells: %dx%d, want 30x10 (half a cell square)", c, r)
	}
	setSixelPreviews(false, 10, 20)
	if c, r := previewSize(300, 200, 40, 10); c != 30 || r != 10 {
		t.Errorf("10x20 cells: %dx%d, want 30x10", c, r)
	}
	// 12x26: 10 rows are 260 pixels, so 390 wide: 32 cells.
	setSixelPreviews(true, 12, 26)
	if c, r := previewSize(300, 200, 40, 10); c != 32 || r != 10 {
		t.Errorf("12x26 cells: %dx%d, want 32x10", c, r)
	}
}

// avatarFile writes img as a PNG for jid's avatar and loads it, as the
// daemon's cached file is.
func avatarFile(t testing.TB, jid string, img image.Image) {
	t.Helper()
	path := filepath.Join(t.TempDir(), jid+".png")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
	f.Close()
	if err := LoadAvatarFile(jid, path); err != nil {
		t.Fatal(err)
	}
}

// startSixelAvatar is a chat with Bob, whose avatar is a 256-pixel file.
func startSixelAvatar(t *testing.T, on bool) *driver {
	t.Helper()
	t.Cleanup(func() { setSixelPreviews(false, 0, 0); setAvatarsAnimated(true) })
	w := with(chatWorld, func(w *goldenWorld) {
		w.before = func(t testing.TB) { avatarFile(t, "bob@example.test", goldenImage(256, 256)) }
		w.display.SixelPreviews = on
		w.display.SixelCellWidth, w.display.SixelCellHeight = 10, 20
	})
	d := w().start(t, 100, 40)
	// What Update asked for, decoded.
	d.key("ctrl+l")
	d.settleRender()
	return d
}

func TestSixelAvatarsOff(t *testing.T) {
	d := startSixelAvatar(t, false)
	if imgs := frameImagesOf(d); len(imgs) != 0 {
		t.Errorf("sixel off drew %d pictures", len(imgs))
	}
}

// TestSixelRowAvatarChanged: a new avatar is another picture in its row,
// under another key.
func TestSixelRowAvatarChanged(t *testing.T) {
	d := startSixelAvatar(t, true)
	first, ok := imageKeyed(frameImagesOf(d), "avatar-row:bob")
	if !ok {
		t.Fatal("no avatar picture")
	}
	SetAvatarImage("bob@example.test", goldenImage(64, 32))
	d.key("ctrl+l")
	d.settleRender()
	after, ok := imageKeyed(frameImagesOf(d), "avatar-row:bob")
	if !ok || after.Key == first.Key || after.Src == first.Src {
		t.Errorf("new avatar drawn as %+v, was %+v", after, first)
	}
}

// TestSixelRowAvatarAnimationChanged: the frames of a new animated avatar
// are other pictures than the last one's, drawn under other keys.
func TestSixelRowAvatarAnimationChanged(t *testing.T) {
	d := startSixelAvatar(t, true)
	drawn := func(frames ...image.Image) runtime.Image {
		t.Helper()
		setAvatarFrames("bob@example.test", frames, []time.Duration{time.Hour, time.Hour})
		d.key("ctrl+l")
		img, ok := imageKeyed(frameImagesOf(d), "avatar-row:bob")
		if !ok {
			t.Fatal("no avatar picture")
		}
		return img
	}
	first := drawn(goldenImage(64, 64), goldenImage(32, 32))
	after := drawn(goldenImage(32, 32), goldenImage(64, 64))
	if after.Src == first.Src || after.Key == first.Key {
		t.Errorf("the new avatar's frame is drawn as %q, as the last one's was", after.Key)
	}
}

// TestSixelAvatarAnimated: an animated avatar plays on the chat list's
// selected row while the list has focus, and shows its first frame
// otherwise; the info screen shows it still in pixels.
func TestSixelAvatarAnimated(t *testing.T) {
	d := startSixelAvatar(t, true)
	setAvatarFrames("bob@example.test", []image.Image{goldenImage(64, 64), goldenImage(32, 32)}, []time.Duration{100 * time.Millisecond, 100 * time.Millisecond})
	rowFrame := func() string {
		t.Helper()
		img, ok := imageKeyed(frameImagesOf(d), "avatar-row:bob")
		if !ok {
			t.Fatalf("no row avatar for Bob: %+v", frameImagesOf(d))
		}
		return img.Key[strings.LastIndex(img.Key, "@"):]
	}

	// The chat has focus: still.
	d.key("ctrl+l")
	d.wait(150 * time.Millisecond)
	if f := rowFrame(); f != "@f0" {
		t.Errorf("row avatar played without the list's focus: %s", f)
	}

	// The list, Bob selected: it plays, round after round.
	d.do(func(m *Model) Cmd {
		m.selectedView = viewChats
		for i, it := range m.chats.Items() {
			if c, ok := it.(Chat); ok && c.Address == "bob@example.test" {
				m.chats.Select(i)
			}
		}
		return nil
	})
	d.key("ctrl+l")
	seen := map[string]int{}
	for range 5 {
		d.wait(130 * time.Millisecond)
		seen[rowFrame()]++
	}
	if seen["@f0"] == 0 || seen["@f1"] == 0 {
		t.Errorf("row frames while selected: %v", seen)
	}

	d.do(func(m *Model) Cmd { return m.actionChatInfo() })
	d.key("ctrl+l")
	if _, ok := imageKeyed(frameImagesOf(d), "avatar-info"); !ok {
		t.Errorf("animated avatar not drawn in pixels on the info screen: %+v", frameImagesOf(d))
	}
}

// imageKeyed is the picture whose key starts with prefix.
func imageKeyed(imgs []runtime.Image, prefix string) (runtime.Image, bool) {
	for _, img := range imgs {
		if strings.HasPrefix(img.Key, prefix) {
			return img, true
		}
	}
	return runtime.Image{}, false
}

// TestSixelChatInfoAvatar: the chat's info screen draws the avatar in
// pixels, from its file at full size.
func TestSixelChatInfoAvatar(t *testing.T) {
	d := startSixelAvatar(t, true)
	d.do(func(m *Model) Cmd { return m.actionChatInfo() })
	d.key("ctrl+l")
	d.settleRender()
	img, ok := imageKeyed(frameImagesOf(d), "avatar-info")
	if !ok {
		t.Fatalf("no avatar picture on the info screen: %+v", frameImagesOf(d))
	}
	if b := img.Src.Bounds(); b.Dx() <= avatarStoredSize {
		t.Errorf("drawn from a %v picture, not the file at full size", b)
	}
	// Square, unlike the chat list's.
	if alpha(img.Src.At(img.Src.Bounds().Min.X, img.Src.Bounds().Min.Y)) == 0 {
		t.Error("info screen's avatar cut to a circle")
	}
	g := d.m.Frame()
	if !allHalfBlocks(g, draw.Rect{X: img.X, Y: img.Y, W: img.Cols, H: img.Rows}) {
		t.Errorf("picture at %+v isn't over the avatar's cells", img)
	}
}

// TestSixelAvatarMenu: the avatar menu shows the account's own avatar in
// pixels.
func TestSixelAvatarMenu(t *testing.T) {
	d := startSixelAvatar(t, true)
	avatarFile(t, "alice@example.test", goldenImage(200, 200))
	d.do(func(m *Model) Cmd { return m.openAvatarMenu() })
	d.key("ctrl+l")
	d.settleRender()
	img, ok := imageKeyed(frameImagesOf(d), "avatar-menu")
	if !ok {
		t.Fatalf("no avatar picture in the avatar menu: %+v", frameImagesOf(d))
	}
	if b := img.Src.Bounds(); b.Dx() <= avatarStoredSize {
		t.Errorf("drawn from a %v picture, not the file at full size", b)
	}
	if alpha(img.Src.At(img.Src.Bounds().Min.X, img.Src.Bounds().Min.Y)) == 0 {
		t.Error("avatar menu's avatar cut to a circle")
	}
}

// TestSixelAvatarCandidate: a file picked to publish as the avatar is
// previewed in pixels, decoded big enough for them.
func TestSixelAvatarCandidate(t *testing.T) {
	d := startSixelAvatar(t, true)
	path := filepath.Join(t.TempDir(), "me.png")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, goldenImage(600, 400)); err != nil {
		t.Fatal(err)
	}
	f.Close()
	d.do(func(m *Model) Cmd { return m.startAvatarPreview(0, path) })
	d.settleRender()
	img, ok := imageKeyed(frameImagesOf(d), "avatar-candidate")
	if !ok {
		t.Fatalf("no picture in the avatar preview: %+v", frameImagesOf(d))
	}
	if b := img.Src.Bounds(); b.Dx() <= avatarPreviewMaxEdge {
		t.Errorf("decoded at %v, no more than for half-blocks", b)
	}
}

// TestSixelChatListAvatars: with pictures in pixels, a chat's row has its
// avatar, round, two rows tall and square in the terminal's cells, left
// of the name, and a chat without one its initial; without pixels, rows
// are as they were.
func TestSixelChatListAvatars(t *testing.T) {
	d := startSixelAvatar(t, true)
	img, ok := imageKeyed(frameImagesOf(d), "avatar-row:bob@example.test")
	if !ok {
		t.Fatalf("no avatar in Bob's row: %+v", frameImagesOf(d))
	}
	// 10x20 cells: two rows are 40 pixels, four columns.
	if img.Rows != 2 || img.Cols != 4 || img.X != 1 || img.X+img.Cols > d.m.sidebarWidth() {
		t.Errorf("row avatar at %+v", img)
	}
	// Bob's name starts after it and a gap.
	g := d.m.Frame()
	if c := g.At(img.X+img.Cols, img.Y); c.Text != " " {
		t.Errorf("no gap after the avatar: %q", c.Text)
	}
	if a := img.Src.At(0, 0); alpha(a) != 0 {
		t.Errorf("row avatar's corner drawn: %v", a)
	}
	carol, ok := imageKeyed(frameImagesOf(d), "avatar-row:carol")
	if !ok {
		t.Fatal("Carol, without an avatar, has no initial in her row")
	}
	if carol.X != img.X || carol.Cols != img.Cols {
		t.Errorf("Carol's initial at %+v, Bob's avatar at %+v", carol, img)
	}

	off := startSixelAvatar(t, false)
	if _, ok := imageKeyed(frameImagesOf(off), "avatar-row:"); ok {
		t.Error("row avatars without sixel")
	}
}

// TestSixelChatListAvatarsDisabled: avatars_disabled leaves rows as they
// were; the info screen still shows the avatar, in pixels.
func TestSixelChatListAvatarsDisabled(t *testing.T) {
	t.Cleanup(func() { setSixelPreviews(false, 0, 0); setAvatarsEnabled(true) })
	w := with(chatWorld, func(w *goldenWorld) {
		w.before = func(t testing.TB) { avatarFile(t, "bob@example.test", goldenImage(256, 256)) }
		w.display.SixelPreviews = true
		w.display.SixelCellWidth, w.display.SixelCellHeight = 10, 20
		w.display.AvatarsDisabled = true
	})
	d := w().start(t, 100, 40)
	d.settleRender()
	if img, ok := imageKeyed(frameImagesOf(d), "avatar-row:"); ok {
		t.Errorf("row avatar drawn while disabled: %+v", img)
	}
	d.do(func(m *Model) Cmd { return m.actionChatInfo() })
	d.key("ctrl+l")
	d.settleRender()
	if _, ok := imageKeyed(frameImagesOf(d), "avatar-info"); !ok {
		t.Error("no avatar on the info screen with avatars disabled")
	}
}

// TestChatInfoAvatarWithAvatarsDisabled: without sixel, the info screen
// still shows the avatar in half-blocks with avatars disabled.
func TestChatInfoAvatarWithAvatarsDisabled(t *testing.T) {
	t.Cleanup(func() { setAvatarsEnabled(true) })
	w := with(chatWorld, func(w *goldenWorld) {
		w.before = func(t testing.TB) { avatarFile(t, "bob@example.test", goldenImage(256, 256)) }
		w.display.AvatarsDisabled = true
	})
	d := w().start(t, 100, 40)
	d.do(func(m *Model) Cmd { return m.actionChatInfo() })
	d.settleRender()
	if !strings.Contains(d.m.View(), upperHalfBlock) {
		t.Error("no avatar on the info screen with avatars disabled")
	}
}

// TestSquareAvatars: round_avatars_disabled keeps avatars and initials
// square.
func TestSquareAvatars(t *testing.T) {
	setRoundAvatars(false)
	t.Cleanup(func() { setRoundAvatars(true) })
	src := goldenImage(64, 32)
	if circleAvatar(src) != src {
		t.Error("avatar cut while round avatars are off")
	}
	if a := placeholderAvatar("Dave", "dave@example.test", 40); alpha(a.At(0, 0)) != 0xffff {
		t.Error("initial's corner cut while round avatars are off")
	}
}

func alpha(c color.Color) uint32 { _, _, _, a := c.RGBA(); return a }

// TestCircleAvatar: the middle square, transparent outside its circle;
// the same copy for the same picture.
func TestCircleAvatar(t *testing.T) {
	src := goldenImage(64, 32)
	c := circleAvatar(src)
	if b := c.Bounds(); b.Dx() != 32 || b.Dy() != 32 {
		t.Fatalf("cut to %v", b)
	}
	if alpha(c.At(0, 0)) != 0 || alpha(c.At(31, 31)) != 0 {
		t.Error("corners drawn")
	}
	if alpha(c.At(16, 16)) != 0xffff || alpha(c.At(16, 0)) != 0xffff {
		t.Error("inside the circle not drawn")
	}
	if circleAvatar(src) != c {
		t.Error("a new copy for the same picture")
	}
}

// TestPlaceholderAvatar: the initial of the name, else the address; the
// same picture for the same contact, a configured tint as its color.
func TestPlaceholderAvatar(t *testing.T) {
	for _, tc := range []struct {
		name, address string
		want          rune
	}{
		{"carol", "c@x", 'C'},
		{"  élan", "e@x", 'É'},
		{"", "dave@example.test", 'D'},
		{"!!", "@@", '?'},
	} {
		if got := avatarInitial(tc.name, tc.address); got != tc.want {
			t.Errorf("avatarInitial(%q, %q) = %q, want %q", tc.name, tc.address, got, tc.want)
		}
	}
	a := placeholderAvatar("Carol", "carol@example.test", 40)
	if placeholderAvatar("Carol", "carol@example.test", 40) != a {
		t.Error("a new picture for the same contact")
	}
	if b := a.Bounds(); b.Dx() != 40 || b.Dy() != 40 {
		t.Errorf("sized %v", b)
	}
	if alpha(a.At(0, 0)) != 0 {
		t.Error("placeholder's corner drawn")
	}
	if placeholderColor("carol@example.test") != placeholderColor("CAROL@example.test") {
		t.Error("color depends on the address's case")
	}
	t.Cleanup(func() { _ = SetContactColors(nil) })
	if err := SetContactColors(map[string]string{"carol@example.test": "#102030"}); err != nil {
		t.Fatal(err)
	}
	if c := placeholderColor("carol@example.test"); c != (avatarColor{R: 0x10, G: 0x20, B: 0x30}) {
		t.Errorf("tint not used: %v", c)
	}
}

// TestSixelAccountSwitcherAvatars: the account switcher's rows have the
// accounts' avatars as the chat list's have the chats', an initial for one
// without; without pixels, rows are as they were.
func TestSixelAccountSwitcherAvatars(t *testing.T) {
	d := startSixelAvatar(t, true)
	avatarFile(t, "alice@example.test", goldenImage(200, 200))
	d.do(func(m *Model) Cmd { m.setSelectedView(viewAccounts); return nil })
	d.settleRender()
	alice, ok := imageKeyed(frameImagesOf(d), "avatar-row:alice@example.test")
	if !ok {
		t.Fatalf("no avatar in Alice's row: %+v", frameImagesOf(d))
	}
	if alice.X != 1 || alice.Y != 1 || alice.Rows != 2 || alice.Cols != 4 {
		t.Errorf("row avatar at %+v", alice)
	}
	if alpha(alice.Src.At(0, 0)) != 0 {
		t.Error("row avatar isn't round")
	}
	work, ok := imageKeyed(frameImagesOf(d), "avatar-row:alice@work.example")
	if !ok || work.X != alice.X || work.Y != alice.Y+2 {
		t.Errorf("work's initial at %+v (%v)", work, ok)
	}
	// The status glyph, after the avatar and a gap.
	if c := d.m.Frame().At(alice.X+alice.Cols+1, alice.Y); c.Text != "●" {
		t.Errorf("%q after the avatar, want the status glyph", c.Text)
	}

	// Removed accounts take no row; the ones after move up.
	d.do(func(m *Model) Cmd { m.accounts[0].Removed = true; return nil })
	d.settleRender()
	if work, ok := imageKeyed(frameImagesOf(d), "avatar-row:alice@work.example"); !ok || work.Y != alice.Y {
		t.Errorf("after removing Alice, work's initial at %+v (%v)", work, ok)
	}

	off := startSixelAvatar(t, false)
	off.do(func(m *Model) Cmd { m.setSelectedView(viewAccounts); return nil })
	if _, ok := imageKeyed(frameImagesOf(off), "avatar-row:"); ok {
		t.Error("row avatars without sixel")
	}
}

// TestSixelAccountAvatarAnimated: an animated avatar plays on the
// switcher's highlighted row only.
func TestSixelAccountAvatarAnimated(t *testing.T) {
	d := startSixelAvatar(t, true)
	setAvatarFrames("alice@example.test", []image.Image{goldenImage(64, 64), goldenImage(32, 32)}, []time.Duration{100 * time.Millisecond, 100 * time.Millisecond})
	d.do(func(m *Model) Cmd { m.setSelectedView(viewAccounts); return nil })
	if got := d.m.shownAvatars(); len(got) != 1 || got[0] != "alice@example.test" {
		t.Errorf("highlighted: playing %v", got)
	}
	d.do(func(m *Model) Cmd { m.accountCursor = len(m.accounts); return nil })
	if got := d.m.shownAvatars(); len(got) != 0 {
		t.Errorf("on the add row: playing %v", got)
	}
	if img, ok := imageKeyed(frameImagesOf(d), "avatar-row:alice"); !ok || !strings.HasSuffix(img.Key, "@f0") {
		t.Errorf("not highlighted: %+v (%v), want the first frame", img, ok)
	}
}
