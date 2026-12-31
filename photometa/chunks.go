package photometa

import (
	"encoding/binary"
	"hash/crc32"
	"slices"
)

// pngKept are the optional chunks drawing the picture uses: transparency,
// colour and animation. The ones it can't do without are named in upper
// case.
var pngKept = []string{
	"tRNS", "gAMA", "cHRM", "sRGB", "iCCP", "cICP", "mDCV", "cLLI",
	"sBIT", "bKGD", "pHYs", "sPLT", "hIST", "acTL", "fcTL", "fdAT",
}

// stripPNG keeps b's chunks that draw the picture; what follows its end
// goes too.
func stripPNG(b []byte) ([]byte, error) {
	out := []byte(pngSignature)
	for at := len(pngSignature); ; {
		if len(b)-at < 12 {
			return nil, errMalformed
		}
		size := uint64(binary.BigEndian.Uint32(b[at:]))
		if size > uint64(len(b)-at-12) {
			return nil, errMalformed
		}
		end := at + 12 + int(size)
		name, data := string(b[at+4:at+8]), b[at+8:end-4]
		switch {
		case name == "eXIf":
			if o := orientation(data); o != 0 {
				out = appendPNGChunk(out, name, orientationOnly(o))
			}
		case name[0] >= 'A' && name[0] <= 'Z', slices.Contains(pngKept, name):
			out = append(out, b[at:end]...)
		}
		if name == "IEND" {
			return out, nil
		}
		at = end
	}
}

func appendPNGChunk(b []byte, name string, data []byte) []byte {
	b = binary.BigEndian.AppendUint32(b, uint32(len(data)))
	start := len(b)
	b = append(append(b, name...), data...)
	return binary.BigEndian.AppendUint32(b, crc32.ChecksumIEEE(b[start:]))
}

// webpKept are the chunks that draw the picture.
var webpKept = []string{"VP8 ", "VP8L", "VP8X", "ALPH", "ANIM", "ANMF", "ICCP"}

// VP8X's flags for metadata chunks.
const (
	webpHasXMP  = 0x04
	webpHasEXIF = 0x08
)

// stripWebP keeps b's chunks that draw the picture; what follows its end
// goes too.
func stripWebP(b []byte) ([]byte, error) {
	riff := uint64(binary.LittleEndian.Uint32(b[4:])) + 8
	if riff < 12 || riff > uint64(len(b)) {
		return nil, errMalformed
	}
	b = b[:riff]
	out := []byte("RIFF\x00\x00\x00\x00WEBP")
	flags := -1 // where VP8X's are in out
	var turned uint16
	for at := 12; at < len(b); {
		if len(b)-at < 8 {
			return nil, errMalformed
		}
		name, size := string(b[at:at+4]), uint64(binary.LittleEndian.Uint32(b[at+4:]))
		if size > uint64(len(b)-at-8) {
			return nil, errMalformed
		}
		data := b[at+8 : at+8+int(size)]
		at += 8 + int(size+size%2)
		switch {
		case name == "EXIF":
			turned = orientation(data)
		case slices.Contains(webpKept, name):
			if name == "VP8X" && size > 0 {
				flags = len(out) + 8
			}
			out = appendWebPChunk(out, name, data)
		}
	}
	if len(out) == 12 {
		return nil, errMalformed
	}
	if flags >= 0 {
		out[flags] &^= webpHasXMP | webpHasEXIF
		if turned != 0 {
			out[flags] |= webpHasEXIF
			out = appendWebPChunk(out, "EXIF", orientationOnly(turned))
		}
	}
	binary.LittleEndian.PutUint32(out[4:], uint32(len(out)-8))
	return out, nil
}

func appendWebPChunk(b []byte, name string, data []byte) []byte {
	b = append(b, name...)
	b = binary.LittleEndian.AppendUint32(b, uint32(len(data)))
	b = append(b, data...)
	if len(data)%2 == 1 {
		b = append(b, 0)
	}
	return b
}
