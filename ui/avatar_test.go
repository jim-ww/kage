package ui

import (
	"image"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// solidImage paints a w*h image in bg, then overwrites the left `greyCols`
// columns with a neutral grey.
func solidImage(w, h int, bg color.RGBA, greyCols int) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := bg
			if x < greyCols {
				c = color.RGBA{128, 128, 128, 255}
			}
			img.Set(x, y, c)
		}
	}
	return img
}

func TestChatTitleTintsOnlyConfiguredContacts(t *testing.T) {
	ClearAvatarImages()
	t.Cleanup(func() {
		ClearAvatarImages()
		SetContactColors(nil)
	})
	if err := SetContactColors(map[string]string{"alice@localhost": "#7f9cf5"}); err != nil {
		t.Fatalf("SetContactColors: %v", err)
	}

	tinted := Chat{Name: "alice", Address: "alice@localhost", Presence: PresenceOnline}.Title()
	plainContact := Chat{Name: "alice", Address: "alice@example.com", Presence: PresenceOnline}.Title()

	if plain := plainText(tinted); plain != "● alice" {
		t.Errorf("Title() = %q, want %q — tinting must not add columns", plain, "● alice")
	}
	if !strings.Contains(tinted, "127;156;245") {
		t.Errorf("Title() = %q, missing the configured tint", tinted)
	}
	// A contact with no configured color is left alone: opt-in is the whole
	// point, since tinting everybody stops any one row standing out.
	if strings.Contains(plainContact, "\x1b[38;2;") {
		t.Errorf("Title() = %q for an unconfigured contact, want the name untinted", plainContact)
	}
	if textWidth(tinted) != textWidth(plainText(tinted)) {
		t.Errorf("Title() measures %d columns but prints %d", textWidth(tinted), textWidth(plainText(tinted)))
	}
}

func TestParseHexColor(t *testing.T) {
	tests := []struct {
		in     string
		want   avatarColor
		wantOK bool
	}{
		{"#7f9cf5", avatarColor{0x7f, 0x9c, 0xf5}, true},
		{"7f9cf5", avatarColor{0x7f, 0x9c, 0xf5}, true},
		{"#7F9CF5", avatarColor{0x7f, 0x9c, 0xf5}, true},
		{"  #7f9cf5  ", avatarColor{0x7f, 0x9c, 0xf5}, true},
		{"#abc", avatarColor{0xaa, 0xbb, 0xcc}, true}, // doubled, not zero-padded
		{"#000", avatarColor{0, 0, 0}, true},
		{"#fff", avatarColor{255, 255, 255}, true},
		{"", avatarColor{}, false},
		{"#", avatarColor{}, false},
		{"#12345", avatarColor{}, false},
		{"#1234567", avatarColor{}, false},
		{"#gggggg", avatarColor{}, false},
		{"rebeccapurple", avatarColor{}, false},
	}
	for _, tt := range tests {
		got, ok := parseHexColor(tt.in)
		if ok != tt.wantOK || got != tt.want {
			t.Errorf("parseHexColor(%q) = (%v, %v), want (%v, %v)", tt.in, got, ok, tt.want, tt.wantOK)
		}
	}
}

// A typo in one entry must be reported, not silently drop that contact's
// color, and must not take the valid entries down with it.
func TestSetContactColorsReportsBadValues(t *testing.T) {
	t.Cleanup(func() { SetContactColors(nil) })

	err := SetContactColors(map[string]string{
		"alice@localhost": "#7f9cf5",
		"bob@localhost":   "not-a-color",
		"carol@localhost": "#12345",
	})
	if err == nil {
		t.Fatal("SetContactColors accepted invalid colors")
	}
	for _, want := range []string{"bob@localhost", "carol@localhost"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not name %s", err, want)
		}
	}
	if strings.Contains(err.Error(), "alice@localhost") {
		t.Errorf("error %q names the valid entry", err)
	}
	if _, ok := contactColor("alice@localhost"); !ok {
		t.Error("a valid entry was dropped along with the invalid ones")
	}
	if _, ok := contactColor("bob@localhost"); ok {
		t.Error("an invalid entry was kept")
	}
}

func TestLoadAvatarDir(t *testing.T) {
	ClearAvatarImages()
	t.Cleanup(ClearAvatarImages)

	dir := t.TempDir()
	writePNG(t, filepath.Join(dir, "alice@localhost.png"), color.RGBA{200, 40, 40, 255})
	writePNG(t, filepath.Join(dir, "notes.txt"), color.RGBA{})
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("ignore me"), 0o644); err != nil {
		t.Fatal(err)
	}

	var told []string
	n, err := LoadAvatarDir(dir, func(jid, _ string) { told = append(told, jid) })
	if err != nil {
		t.Fatalf("LoadAvatarDir: %v", err)
	}
	if n != 1 || len(told) != 1 || told[0] != "alice@localhost" {
		t.Errorf("loaded %d avatars, told of %q; want Alice's (non-image files skipped)", n, told)
	}
	if !hasAvatarPicture("alice@localhost") {
		t.Error("alice@localhost.png was not loaded as her avatar")
	}
}

// TestAvatarChangedWhileLoading: an avatar that changes while the ones on
// disk are loaded ends up as it was changed to.
func TestAvatarChangedWhileLoading(t *testing.T) {
	const bob = "bob@localhost"
	newer := color.RGBA{40, 120, 200, 255}
	for name, tc := range map[string]struct {
		change func(t *testing.T, dir string)
		want   bool // a picture, the newer one
	}{
		"another format": {func(t *testing.T, dir string) {
			writePNG(t, filepath.Join(dir, "new.png"), newer)
			os.Remove(filepath.Join(dir, bob+".png"))
			if err := LoadAvatarFile(bob, filepath.Join(dir, "new.png")); err != nil {
				t.Error(err)
			}
		}, true},
		"removed": {func(_ *testing.T, dir string) {
			os.Remove(filepath.Join(dir, bob+".png"))
			RemoveAvatarImage(bob)
		}, false},
	} {
		t.Run(name, func(t *testing.T) {
			ClearAvatarImages()
			t.Cleanup(ClearAvatarImages)
			dir := t.TempDir()
			writePNG(t, filepath.Join(dir, "alice@localhost.png"), color.RGBA{A: 255})
			writePNG(t, filepath.Join(dir, bob+".png"), color.RGBA{200, 40, 40, 255})
			_, err := LoadAvatarDir(dir, func(jid, _ string) {
				if jid == "alice@localhost" {
					tc.change(t, dir)
				}
			})
			if err != nil {
				t.Error(err)
			}
			wantAvatarColor(t, bob, newer, tc.want)
		})
	}
}

// TestAvatarLoadsInOrder: an avatar loaded while an earlier, slower load of
// it goes on isn't overwritten by that; nor is one removed brought back.
func TestAvatarLoadsInOrder(t *testing.T) {
	const bob = "bob@localhost"
	dir := t.TempDir()
	slow, quick := filepath.Join(dir, bob+".png"), filepath.Join(dir, "quick.png")
	writePNGFile(t, slow, image.NewRGBA(image.Rect(0, 0, 2000, 2000)))
	newer := color.RGBA{40, 120, 200, 255}
	writePNG(t, quick, newer)
	for name, tc := range map[string]struct {
		change func() error
		want   bool
	}{
		"changed": {func() error { return LoadAvatarFile(bob, quick) }, true},
		"removed": {func() error { RemoveAvatarImage(bob); return nil }, false},
	} {
		t.Run(name, func(t *testing.T) {
			ClearAvatarImages()
			t.Cleanup(ClearAvatarImages)
			done := make(chan error)
			go func() { done <- LoadAvatarFile(bob, slow) }()
			for avatarLoadMu.TryLock() { // until the slow one is being read
				avatarLoadMu.Unlock()
				if hasAvatarPicture(bob) {
					t.Fatal("test setup: the slow load was over before it was seen going on")
				}
			}
			if err := tc.change(); err != nil {
				t.Error(err)
			}
			if err := <-done; err != nil {
				t.Error(err)
			}
			wantAvatarColor(t, bob, newer, tc.want)
		})
	}
}

// wantAvatarColor checks that jid's avatar is all c, or that it has none.
func wantAvatarColor(t *testing.T, jid string, c color.RGBA, want bool) {
	t.Helper()
	img, ok := avatarPicture(jid)
	if ok != want {
		t.Fatalf("has an avatar: %v, want %v", ok, want)
	}
	if !ok {
		return
	}
	if got := color.RGBAModel.Convert(img.At(img.Bounds().Min.X, img.Bounds().Min.Y)); got != c {
		t.Errorf("the avatar is %v, want the newer one, %v", got, c)
	}
}

func TestLoadAvatarDirMissingIsNotAnError(t *testing.T) {
	n, err := LoadAvatarDir(filepath.Join(t.TempDir(), "nope"), func(string, string) {})
	if err != nil {
		t.Errorf("LoadAvatarDir on a missing directory: %v", err)
	}
	if n != 0 {
		t.Errorf("loaded %d avatars from a missing directory", n)
	}
}

func writePNG(t *testing.T, path string, c color.RGBA) {
	t.Helper()
	if filepath.Ext(path) != ".png" {
		return
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := encodePNG(f, solidImage(8, 8, c, 0)); err != nil {
		t.Fatal(err)
	}
}

// Callers lay the block out against the size they asked for, so the
// rendered result has to be exactly that many rows of exactly that many
// columns.
func TestRenderImageBlocksDimensions(t *testing.T) {
	block := renderImageBlocks(solidImage(64, 64, color.RGBA{200, 40, 40, 255}, 32), 8, 4)
	lines := strings.Split(block, "\n")
	if len(lines) != 4 {
		t.Fatalf("got %d rows, want 4", len(lines))
	}
	for i, line := range lines {
		if got := textWidth(line); got != 8 {
			t.Errorf("row %d width = %d, want 8", i, got)
		}
	}
}

// The left half of the fixture is grey and the right half red; the rendered
// block must preserve that split rather than smearing one color across.
func TestRenderImageBlocksCarriesTheImage(t *testing.T) {
	block := renderImageBlocks(solidImage(64, 64, color.RGBA{220, 30, 30, 255}, 32), 4, 1)
	if !strings.Contains(block, "128;128;128") {
		t.Errorf("block %q lost the grey half of the image", block)
	}
	if !strings.Contains(block, "220;30;30") {
		t.Errorf("block %q lost the red half of the image", block)
	}
}

func TestAvatarPictureWithoutImage(t *testing.T) {
	ClearAvatarImages()
	t.Cleanup(ClearAvatarImages)

	if hasAvatarPicture("nobody@localhost") {
		t.Error("hasAvatarPicture = true for a contact with no image")
	}
}

func TestRenderImageBlocksZeroSize(t *testing.T) {
	img := solidImage(8, 8, color.RGBA{200, 40, 40, 255}, 0)
	if got := renderImageBlocks(img, 0, 3); got != "" {
		t.Error("renderImageBlocks drew zero columns")
	}
	if got := renderImageBlocks(img, 6, 0); got != "" {
		t.Error("renderImageBlocks drew zero rows")
	}
}

func TestDownscaleBounds(t *testing.T) {
	small := solidImage(8, 8, color.RGBA{200, 40, 40, 255}, 0)
	if got := downscale(small, avatarStoredSize); got != small {
		t.Error("downscale copied an image already within the bound")
	}
	wide := downscale(solidImage(400, 200, color.RGBA{200, 40, 40, 255}, 0), 64)
	if b := wide.Bounds(); b.Dx() != 64 || b.Dy() != 32 {
		t.Errorf("downscale(400x200) = %dx%d, want 64x32 (aspect preserved)", b.Dx(), b.Dy())
	}
	tall := downscale(solidImage(200, 400, color.RGBA{200, 40, 40, 255}, 0), 64)
	if b := tall.Bounds(); b.Dx() != 32 || b.Dy() != 64 {
		t.Errorf("downscale(200x400) = %dx%d, want 32x64 (aspect preserved)", b.Dx(), b.Dy())
	}
}

// A contact who publishes no avatar gets the monogram, not somebody
// else's picture — see LoadAvatarDir on why there is no shared fallback.
func TestContactWithoutAvatarHasNoPicture(t *testing.T) {
	ClearAvatarImages()
	t.Cleanup(ClearAvatarImages)

	SetAvatarImage("alice@localhost", solidImage(32, 32, color.RGBA{220, 30, 30, 255}, 0))
	if hasAvatarPicture("stranger@example.com") {
		t.Error("a contact with no avatar of their own was given a picture")
	}
}

// "default.png" used to be a magic name for a shared fallback; it is now
// just a contact like any other, so nothing inherits it.
func TestLoadAvatarDirHasNoMagicNames(t *testing.T) {
	ClearAvatarImages()
	t.Cleanup(ClearAvatarImages)

	dir := t.TempDir()
	writePNG(t, filepath.Join(dir, "default.png"), color.RGBA{40, 120, 200, 255})
	writePNG(t, filepath.Join(dir, "alice@localhost.png"), color.RGBA{220, 30, 30, 255})

	n, err := LoadAvatarDir(dir, func(string, string) {})
	if err != nil {
		t.Fatalf("LoadAvatarDir: %v", err)
	}
	if n != 2 {
		t.Errorf("loaded %d avatars, want 2", n)
	}
	if hasAvatarPicture("stranger@example.com") {
		t.Error("a contact inherited default.png")
	}
	if !hasAvatarPicture("default") {
		t.Error("default.png was not loaded as its own contact")
	}
}
