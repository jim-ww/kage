package photometa

import (
	"bytes"
	"encoding/binary"
)

// JPEG markers.
const (
	jpegTEM   = 0x01
	jpegRST0  = 0xd0
	jpegRST7  = 0xd7
	jpegSOI   = 0xd8
	jpegEOI   = 0xd9
	jpegSOS   = 0xda
	jpegAPP0  = 0xe0
	jpegAPP1  = 0xe1
	jpegAPP2  = 0xe2
	jpegAPP14 = 0xee
	jpegAPP15 = 0xef
	jpegCOM   = 0xfe
)

// stripJPEG keeps b's picture and the application segments drawing it
// needs. What follows the picture (previews, depth maps, a motion photo's
// video, each with metadata of its own) goes too.
func stripJPEG(b []byte) ([]byte, error) {
	var head, body []byte // the segments kept before the picture's, and its own
	var turned uint16
	for at := 2; ; {
		if at >= len(b) || b[at] != 0xff {
			return nil, errMalformed
		}
		for at < len(b) && b[at] == 0xff { // fill bytes may precede a marker
			at++
		}
		if at >= len(b) {
			return nil, errMalformed
		}
		marker := b[at]
		at++
		switch {
		case marker == jpegEOI:
			if len(body) == 0 {
				return nil, errMalformed
			}
			out := append([]byte{0xff, jpegSOI}, head...)
			if turned != 0 {
				out = appendSegment(out, jpegAPP1, append([]byte("Exif\x00\x00"), orientationOnly(turned)...))
			}
			out = append(out, body...)
			return append(out, 0xff, jpegEOI), nil
		case marker == jpegTEM || marker >= jpegRST0 && marker <= jpegRST7:
			continue
		case marker == 0 || marker == jpegSOI:
			return nil, errMalformed
		}
		if at+2 > len(b) {
			return nil, errMalformed
		}
		size := int(binary.BigEndian.Uint16(b[at:]))
		if size < 2 || at+size > len(b) {
			return nil, errMalformed
		}
		data := b[at+2 : at+size]
		at += size
		switch {
		case marker == jpegAPP1:
			if turned == 0 && bytes.HasPrefix(data, []byte("Exif\x00")) {
				turned = orientation(data)
			}
		case marker == jpegAPP0 && bytes.HasPrefix(data, []byte("JFIF\x00")) && len(data) >= 14:
			// Its fields, without the thumbnail after them.
			jfif := append(bytes.Clone(data[:12]), 0, 0)
			head = appendSegment(head, marker, jfif)
		case marker == jpegAPP2 && bytes.HasPrefix(data, []byte("ICC_PROFILE\x00")),
			marker == jpegAPP14 && bytes.HasPrefix(data, []byte("Adobe")):
			body = appendSegment(body, marker, data)
		case marker >= jpegAPP0 && marker <= jpegAPP15, marker == jpegCOM:
		case marker == jpegSOS:
			body = appendSegment(body, marker, data)
			end := scanEnd(b, at)
			body = append(body, b[at:end]...)
			at = end
		default:
			body = appendSegment(body, marker, data)
		}
	}
}

func appendSegment(b []byte, marker byte, data []byte) []byte {
	b = append(b, 0xff, marker)
	b = binary.BigEndian.AppendUint16(b, uint16(len(data)+2))
	return append(b, data...)
}

// scanEnd is where the scan data at b[at:] ends: at the next marker that
// isn't part of it.
func scanEnd(b []byte, at int) int {
	for ; at+1 < len(b); at++ {
		if b[at] != 0xff {
			continue
		}
		if next := b[at+1]; next != 0 && next != 0xff && (next < jpegRST0 || next > jpegRST7) {
			return at
		}
	}
	return len(b)
}
