package ui

import (
	"bytes"
	"image"
	"image/color"
	"image/gif"
	"os"
	"path/filepath"
	"testing"
)

// gifOf is a GIF of n frames of w x h, the first black, then white and black
// in turn.
func gifOf(t testing.TB, n, w, h int) []byte {
	t.Helper()
	g := &gif.GIF{Config: image.Config{Width: w, Height: h}}
	for i := range n {
		p := image.NewPaletted(image.Rect(0, 0, w, h), color.Palette{color.Black, color.White})
		for j := range p.Pix {
			p.Pix[j] = uint8(i % 2)
		}
		g.Image = append(g.Image, p)
		g.Delay = append(g.Delay, 10)
	}
	var b bytes.Buffer
	if err := gif.EncodeAll(&b, g); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// withCanvas is the GIF data saying its canvas is w x h.
func withCanvas(data []byte, w, h int) []byte {
	data = bytes.Clone(data)
	data[6], data[7], data[8], data[9] = byte(w), byte(w>>8), byte(h), byte(h>>8)
	return data
}

func TestDecodeGIFFramesWithinLimits(t *testing.T) {
	data := gifOf(t, 5, 4, 4)
	for _, tc := range []struct {
		name                 string
		maxFrames, maxPixels int
		want                 int
	}{
		{"all", 10, 1000, 5},
		{"exactly all", 5, 5 * 16, 5},
		{"by frames", 3, 1000, 3},
		{"by pixels", 10, 2*16 + 15, 2},
		{"one at least", 10, 1, 1},
	} {
		g, err := decodeGIFFrames(bytes.NewReader(data), tc.maxFrames, tc.maxPixels)
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		if len(g.Image) != tc.want || len(g.Delay) != tc.want {
			t.Errorf("%s: %d frames, want %d", tc.name, len(g.Image), tc.want)
		}
	}
}

// FuzzDecodeGIFFrames: whatever a peer's GIF is made of, no more frames are
// decoded than asked for, and one within the limits decodes as it would
// without them.
func FuzzDecodeGIFFrames(f *testing.F) {
	const maxFrames = 2
	three := gifOf(f, 3, 4, 4)
	f.Add(three)
	f.Add(gifOf(f, 1, 4, 4))
	f.Add(three[:len(three)-1])
	frames := bytes.Index(three, []byte{gifExtension, 0xf9})
	for _, ext := range []string{
		"\x21\x01\x0c123456789012\x03abc\x00", // text
		"\x21\x01\x02ab\x00",                  // text with another header size
		"\x21\xfe\x03abc\x00",                 // comment
		"\x21\xff\x0aADOBE12345\x01x\x00",     // application
		"\x21\xf9\x05\x00\x00\x00\x00\x00",    // graphic control of another size
		"\x21\x77\x01x\x00",                   // unknown
	} {
		f.Add([]byte(string(three[:frames]) + ext + string(three[frames:])))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		if cfg, err := gif.DecodeConfig(bytes.NewReader(data)); err != nil || cfg.Width*cfg.Height > 1<<16 {
			return
		}
		all, allErr := gif.DecodeAll(bytes.NewReader(data))
		got, err := decodeGIFFrames(bytes.NewReader(data), maxFrames, 1<<20)
		if err == nil && len(got.Image) > maxFrames {
			t.Fatalf("%d frames decoded, over %d", len(got.Image), maxFrames)
		}
		if allErr == nil && (err != nil || len(got.Image) != min(maxFrames, len(all.Image))) {
			t.Fatalf("a GIF of %d frames: got %v, %v", len(all.Image), got, err)
		}
	})
}

// TestAvatarTooLargeToDecode: an avatar small to send and huge once decoded
// isn't, whichever its format, and doesn't keep the rest from loading.
func TestAvatarTooLargeToDecode(t *testing.T) {
	ClearAvatarImages()
	t.Cleanup(ClearAvatarImages)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a@x.test.gif"), withCanvas(gifOf(t, 1, 4, 4), 16000, 16000), 0o600); err != nil {
		t.Fatal(err)
	}
	writePNGFile(t, filepath.Join(dir, "b@x.test.png"),
		image.NewPaletted(image.Rect(0, 0, 5000, 5000), color.Palette{color.Black, color.White}))
	writePNG(t, filepath.Join(dir, "c@x.test.png"), color.RGBA{200, 40, 40, 255})

	n, err := LoadAvatarDir(dir, func(string, string) {})
	if n != 1 || err == nil {
		t.Errorf("loaded %d avatars, err %v; want 1 and what's wrong with the others", n, err)
	}
	for jid, want := range map[string]bool{"a@x.test": false, "b@x.test": false, "c@x.test": true} {
		if got := hasAvatarPicture(jid); got != want {
			t.Errorf("%s has a picture: %v, want %v", jid, got, want)
		}
	}
}

// TestAvatarUnshowableDropsTheOld: a contact who changes to an avatar that
// can't be shown doesn't keep the picture they took down.
func TestAvatarUnshowableDropsTheOld(t *testing.T) {
	ClearAvatarImages()
	t.Cleanup(ClearAvatarImages)
	path := filepath.Join(t.TempDir(), "a.png")
	writePNG(t, path, color.RGBA{200, 40, 40, 255})
	if err := LoadAvatarFile("a@x.test", path); err != nil || !hasAvatarPicture("a@x.test") {
		t.Fatalf("avatar not loaded: %v", err)
	}
	if err := os.WriteFile(path, withCanvas(gifOf(t, 1, 4, 4), 16000, 16000), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := LoadAvatarFile("a@x.test", path); err == nil {
		t.Error("no error for an avatar too large to decode")
	}
	if hasAvatarPicture("a@x.test") {
		t.Error("the old picture is still shown")
	}
}

// TestAvatarFormatByContent: a file's own bytes say what it is, whatever
// type it was published as (XEP-0153 §5).
func TestAvatarFormatByContent(t *testing.T) {
	dir := t.TempDir()
	animated := filepath.Join(dir, "a.png")
	if err := os.WriteFile(animated, gifOf(t, 2, 4, 4), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, frames, _, err := decodeAvatarFile(animated); err != nil || len(frames) != 2 {
		t.Errorf("a GIF named .png: %d frames, %v; want 2", len(frames), err)
	}
	still := filepath.Join(dir, "b.gif")
	writePNGFile(t, still, solidImage(8, 8, color.RGBA{200, 40, 40, 255}, 0))
	if img, _, _, err := decodeAvatarFile(still); err != nil || img == nil {
		t.Errorf("a PNG named .gif: %v", err)
	}
}
