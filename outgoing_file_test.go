package main

import (
	"bytes"
	"image"
	"image/jpeg"
	"io"
	"os"
	"path/filepath"
	"testing"
)

// TestOpenOutgoing checks photos are sent without their metadata unless
// it's turned off, and everything else as it is.
func TestOpenOutgoing(t *testing.T) {
	const secret = "taken at home"
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewGray(image.Rect(0, 0, 8, 8)), nil); err != nil {
		t.Fatal(err)
	}
	comment := append([]byte{0xff, 0xfe, 0, byte(len(secret) + 2)}, secret...)
	photo := append(append([]byte{0xff, 0xd8}, comment...), buf.Bytes()[2:]...)

	for _, tc := range []struct {
		name           string
		data           []byte
		off            bool
		stripped, kept bool
	}{
		{name: "photo.jpg", data: photo, stripped: true},
		{name: "misnamed.txt", data: photo, stripped: true},
		{name: "photo.jpg", data: photo, off: true},
		{name: "broken.jpg", data: photo[:len(photo)/2], kept: true},
		{name: "video.mp4", data: []byte("\x00\x00\x00\x18ftypisom" + secret), kept: true},
		{name: "video.mp4", data: []byte("\x00\x00\x00\x18ftypisom" + secret), off: true},
		{name: "notes.txt", data: []byte(secret)},
		{name: "empty", data: nil},
	} {
		stripPhotoMetadata.Store(!tc.off)
		t.Cleanup(func() { stripPhotoMetadata.Store(true) })
		path := filepath.Join(t.TempDir(), tc.name)
		if err := os.WriteFile(path, tc.data, 0o600); err != nil {
			t.Fatal(err)
		}
		f, err := openOutgoing(path)
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		got, err := io.ReadAll(f)
		f.Close()
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
		}
		if f.name != tc.name || f.size != int64(len(got)) || f.metadataKept != tc.kept {
			t.Errorf("%s: name %q, size %d of %d, metadata kept %v", tc.name, f.name, f.size, len(got), f.metadataKept)
		}
		if tc.stripped {
			if bytes.Contains(got, []byte(secret)) || !f.modTime.IsZero() {
				t.Errorf("%s: sent with its metadata, or date %v", tc.name, f.modTime)
			}
			if _, err := jpeg.Decode(bytes.NewReader(got)); err != nil {
				t.Errorf("%s: %v", tc.name, err)
			}
		} else if !bytes.Equal(got, tc.data) || f.modTime.IsZero() {
			t.Errorf("%s (off: %v): not sent as it is", tc.name, tc.off)
		}
		if own, _ := os.ReadFile(path); !bytes.Equal(own, tc.data) {
			t.Errorf("%s: the user's own copy changed", tc.name)
		}
	}
	if _, err := openOutgoing(t.TempDir()); err == nil {
		t.Error("a directory was opened to be sent")
	}
}
