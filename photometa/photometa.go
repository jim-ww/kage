// Package photometa takes out of photos what they say beyond the picture
// (EXIF, XMP, IPTC, comments: where and when it was taken, with what), the
// picture itself untouched. What's needed to show it right stays: its
// orientation and colour profile.
package photometa

import (
	"bytes"
	"encoding/binary"
	"errors"
)

// Kind is what can be done about a file's metadata.
type Kind int

const (
	// Other isn't known to carry any that matters.
	Other Kind = iota
	// Strippable is a photo Strip takes: JPEG, PNG or WebP.
	Strippable
	// Kept is a format that often says where it was recorded, which Strip
	// can't take out: HEIC, AVIF, TIFF (most raw photos too), MP4, MOV.
	Kept
)

// SniffLen is how much of a file's start Sniff needs.
const SniffLen = 12

const pngSignature = "\x89PNG\r\n\x1a\n"

// Sniff is the Kind of the file starting with head.
func Sniff(head []byte) Kind {
	has := func(at int, s string) bool { return len(head) >= at+len(s) && string(head[at:at+len(s)]) == s }
	switch {
	case has(0, "\xff\xd8\xff"), has(0, pngSignature), has(0, "RIFF") && has(8, "WEBP"):
		return Strippable
	case has(4, "ftyp"):
		if has(8, "M4A") || has(8, "M4B") {
			return Other
		}
		return Kept
	case has(0, "II*\x00"), has(0, "MM\x00*"):
		return Kept
	}
	return Other
}

var errMalformed = errors.New("malformed image")

// Strip is the photo b (see Strippable) without its metadata. b isn't
// changed.
func Strip(b []byte) ([]byte, error) {
	switch {
	case bytes.HasPrefix(b, []byte("\xff\xd8")):
		return stripJPEG(b)
	case bytes.HasPrefix(b, []byte(pngSignature)):
		return stripPNG(b)
	case len(b) >= 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WEBP":
		return stripWebP(b)
	}
	return nil, errors.New("not a JPEG, PNG or WebP image")
}

const orientationTag = 0x0112

// orientation is the orientation (2 to 8) in the EXIF data tiff, or 0 when
// it has none or it's the default.
func orientation(tiff []byte) uint16 {
	tiff = bytes.TrimPrefix(tiff, []byte("Exif\x00\x00"))
	if len(tiff) < 8 {
		return 0
	}
	var order binary.ByteOrder
	switch string(tiff[:4]) {
	case "II*\x00":
		order = binary.LittleEndian
	case "MM\x00*":
		order = binary.BigEndian
	default:
		return 0
	}
	at := uint64(order.Uint32(tiff[4:]))
	if at+2 > uint64(len(tiff)) {
		return 0
	}
	entries := tiff[at+2:]
	for range order.Uint16(tiff[at:]) {
		if len(entries) < 12 {
			return 0
		}
		if order.Uint16(entries) == orientationTag {
			if o := order.Uint16(entries[8:]); o >= 2 && o <= 8 {
				return o
			}
			return 0
		}
		entries = entries[12:]
	}
	return 0
}

// orientationOnly is EXIF data saying nothing but orientation o.
func orientationOnly(o uint16) []byte {
	b := []byte("MM\x00*\x00\x00\x00\x08")  // the directory is at 8
	b = binary.BigEndian.AppendUint16(b, 1) // entries
	b = binary.BigEndian.AppendUint16(b, orientationTag)
	b = binary.BigEndian.AppendUint16(b, 3) // SHORT
	b = binary.BigEndian.AppendUint32(b, 1) // count
	b = binary.BigEndian.AppendUint16(b, o)
	b = binary.BigEndian.AppendUint16(b, 0)
	return binary.BigEndian.AppendUint32(b, 0) // no next directory
}
