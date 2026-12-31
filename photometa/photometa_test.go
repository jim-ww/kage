package photometa

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"

	"golang.org/x/image/webp"
)

const secret = "GPS 52.5200N 13.4050E"

// exif is EXIF data with orientation o (0 for none) and the secret.
func exif(o uint16) []byte {
	b := []byte("II*\x00\x08\x00\x00\x00")
	le := binary.LittleEndian
	entry := func(tag, kind uint16, count, value uint32) {
		b = le.AppendUint16(b, tag)
		b = le.AppendUint16(b, kind)
		b = le.AppendUint32(b, count)
		b = le.AppendUint32(b, value)
	}
	b = le.AppendUint16(b, 2)
	entry(0x010e, 2, uint32(len(secret)), 38)
	entry(orientationTag, 3, 1, uint32(o))
	b = le.AppendUint32(b, 0)
	return append(b, secret...)
}

func picture() image.Image {
	img := image.NewRGBA(image.Rect(0, 0, 40, 24))
	for y := range 24 {
		for x := range 40 {
			img.Set(x, y, color.RGBA{uint8(x * 6), uint8(y * 10), uint8(x * y), 255})
		}
	}
	return img
}

func samePicture(t *testing.T, before, after []byte, decode func([]byte) (image.Image, error)) {
	t.Helper()
	want, err := decode(before)
	if err != nil {
		t.Fatal("decoding the original:", err)
	}
	got, err := decode(after)
	if err != nil {
		t.Fatal("decoding the stripped picture:", err)
	}
	if got.Bounds() != want.Bounds() {
		t.Fatalf("bounds %v, want %v", got.Bounds(), want.Bounds())
	}
	for y := range want.Bounds().Dy() {
		for x := range want.Bounds().Dx() {
			if got.At(x, y) != want.At(x, y) {
				t.Fatalf("pixel %d,%d changed", x, y)
			}
		}
	}
}

// strip strips b, checking the secret is gone, b is left as it was and a
// second pass changes nothing.
func strip(t *testing.T, b []byte) []byte {
	t.Helper()
	if Sniff(b[:SniffLen]) != Strippable {
		t.Fatal("not taken for a photo")
	}
	if !bytes.Contains(b, []byte(secret)) {
		t.Fatal("no metadata to strip")
	}
	was := bytes.Clone(b)
	out, err := Strip(b)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(b, was) {
		t.Error("the original was changed")
	}
	if bytes.Contains(out, []byte(secret)) {
		t.Error("metadata is still there")
	}
	again, err := Strip(out)
	if err != nil || !bytes.Equal(again, out) {
		t.Errorf("stripped again it changes (err %v)", err)
	}
	return out
}

func testJPEG(t *testing.T, o uint16) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, picture(), nil); err != nil {
		t.Fatal(err)
	}
	b := []byte{0xff, jpegSOI}
	b = appendSegment(b, jpegAPP0, append([]byte("JFIF\x00\x01\x01\x00\x00\x01\x00\x01\x01\x01"), "rgb"...))
	b = appendSegment(b, jpegAPP1, append([]byte("Exif\x00\x00"), exif(o)...))
	b = appendSegment(b, jpegAPP1, []byte("http://ns.adobe.com/xap/1.0/\x00"+secret))
	b = appendSegment(b, jpegAPP2, []byte("ICC_PROFILE\x00\x01\x01the profile"))
	b = appendSegment(b, jpegAPP2, []byte("MPF\x00"+secret))
	b = appendSegment(b, 0xed, []byte("Photoshop 3.0\x00"+secret))
	b = appendSegment(b, jpegCOM, []byte(secret))
	b = append(b, buf.Bytes()[2:]...)
	return append(b, "trailing video "+secret...)
}

func TestStripJPEG(t *testing.T) {
	for _, o := range []uint16{0, 1, 6} {
		b := testJPEG(t, o)
		out := strip(t, b)
		samePicture(t, b, out, func(b []byte) (image.Image, error) { return jpeg.Decode(bytes.NewReader(b)) })
		if !bytes.Contains(out, []byte("ICC_PROFILE\x00\x01\x01the profile")) {
			t.Error("the colour profile is gone")
		}
		at := bytes.Index(out, []byte("Exif\x00\x00"))
		if o != 6 {
			if at >= 0 {
				t.Errorf("orientation %d: EXIF left", o)
			}
			continue
		}
		if at < 0 || orientation(out[at:]) != o {
			t.Errorf("orientation %d is gone", o)
		}
	}
}

func TestStripPNG(t *testing.T) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, picture()); err != nil {
		t.Fatal(err)
	}
	const headEnd = 8 + 25 // the signature and IHDR
	b := bytes.Clone(buf.Bytes()[:headEnd])
	b = appendPNGChunk(b, "gAMA", []byte{0, 0, 0xb1, 0x8f})
	b = appendPNGChunk(b, "eXIf", exif(8))
	b = appendPNGChunk(b, "tEXt", []byte("Comment\x00"+secret))
	b = appendPNGChunk(b, "iTXt", []byte("XML:com.adobe.xmp\x00\x00\x00\x00\x00"+secret))
	b = append(b, buf.Bytes()[headEnd:]...)
	b = append(b, secret...)

	out := strip(t, b)
	samePicture(t, b, out, func(b []byte) (image.Image, error) { return png.Decode(bytes.NewReader(b)) })
	if !bytes.Contains(out, []byte("gAMA")) {
		t.Error("the gamma is gone")
	}
	at := bytes.Index(out, []byte("eXIf"))
	if at < 0 || orientation(out[at+4:]) != 8 {
		t.Error("the orientation is gone")
	}
}

func TestStripWebP(t *testing.T) {
	// A 1x1 lossless picture.
	simple, err := base64.StdEncoding.DecodeString("UklGRhoAAABXRUJQVlA4TA0AAAAvAAAAEAcQERGIiP4HAA==")
	if err != nil {
		t.Fatal(err)
	}
	if out, err := Strip(simple); err != nil || !bytes.Equal(out, simple) {
		t.Errorf("one without metadata changed (err %v)", err)
	}
	b := []byte("RIFF\x00\x00\x00\x00WEBP")
	b = appendWebPChunk(b, "VP8X", []byte{webpHasEXIF | webpHasXMP, 0, 0, 0, 0, 0, 0, 0, 0, 0})
	b = append(b, simple[12:]...)
	b = appendWebPChunk(b, "EXIF", exif(3))
	b = appendWebPChunk(b, "XMP ", []byte(secret))
	binary.LittleEndian.PutUint32(b[4:], uint32(len(b)-8))

	out := strip(t, b)
	samePicture(t, b, out, func(b []byte) (image.Image, error) { return webp.Decode(bytes.NewReader(b)) })
	if out[20] != webpHasEXIF {
		t.Errorf("flags %#x, want EXIF only", out[20])
	}
	at := bytes.Index(out, []byte("EXIF"))
	if at < 0 || orientation(out[at+8:]) != 3 {
		t.Error("the orientation is gone")
	}
	if got := binary.LittleEndian.Uint32(out[4:]); int(got) != len(out)-8 {
		t.Errorf("RIFF size %d of %d bytes", got, len(out))
	}
}

func TestStripMalformed(t *testing.T) {
	for _, b := range []string{"", "\xff\xd8", "\xff\xd8\xff\xe1\xff\xff", "\xff\xd8\xff\xd9", pngSignature, pngSignature + "\xff\xff\xff\xffIHDR....", "RIFF\xff\xff\xff\xffWEBP", "RIFF\x04\x00\x00\x00WEBP", "GIF89a"} {
		if out, err := Strip([]byte(b)); err == nil {
			t.Errorf("%q stripped to %q, want an error", b, out)
		}
	}
}

func FuzzStrip(f *testing.F) {
	f.Add([]byte("\xff\xd8\xff\xe1\x00\x04ab\xff\xda\x00\x02data\xff\xd9"))
	f.Add([]byte(pngSignature + "\x00\x00\x00\x00IEND...."))
	f.Add([]byte("RIFF\x0c\x00\x00\x00WEBPVP8 \x00\x00\x00\x00"))
	f.Add(exif(6))
	f.Fuzz(func(t *testing.T, b []byte) {
		Sniff(b)
		orientation(b)
		if out, err := Strip(b); err == nil {
			if _, err := Strip(out); err != nil {
				t.Errorf("stripped, it can't be read again: %v", err)
			}
		}
	})
}

func TestSniff(t *testing.T) {
	for head, want := range map[string]Kind{
		"\x00\x00\x00\x18ftypheic": Kept,
		"\x00\x00\x00\x18ftypisom": Kept,
		"\x00\x00\x00\x18ftypqt  ": Kept,
		"\x00\x00\x00\x18ftypM4A ": Other,
		"II*\x00\x08\x00\x00\x00":  Kept,
		"GIF89a":                   Other,
		"%PDF-1.7":                 Other,
		"RIFF\x00\x00\x00\x00WAVE": Other,
		"":                         Other,
	} {
		if got := Sniff([]byte(head)); got != want {
			t.Errorf("Sniff(%q) = %d, want %d", head, got, want)
		}
	}
}
