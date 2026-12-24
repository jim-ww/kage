package ui

import (
	"hash/fnv"
	"image"
	"image/color"
	"image/draw"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"unicode"

	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

// The chat list's avatars are round unless turned off: the picture's
// middle square, its corners transparent, which shows the terminal's
// background behind them (cells under a picture are blank). The info
// screen and the avatar menu show the picture whole.

// roundAvatars is the config's setting; see
// DisplayOptions.RoundAvatarsDisabled.
var roundAvatars atomic.Bool

func init() { roundAvatars.Store(true) }

func setRoundAvatars(on bool) { roundAvatars.Store(on) }

// circleCacheMax bounds the round copies kept; past it they're made
// again, as a new picture to encode.
const circleCacheMax = 64

var (
	circleMu    sync.Mutex
	circleCache = map[image.Image]image.Image{}
)

// circleAvatar is src cut to a circle, the same copy for the same src (a
// mark's picture is told apart by identity, see imageMarker); src itself
// with round avatars off.
func circleAvatar(src image.Image) image.Image {
	if src == nil || !roundAvatars.Load() {
		return src
	}
	circleMu.Lock()
	defer circleMu.Unlock()
	if c, ok := circleCache[src]; ok {
		return c
	}
	if len(circleCache) >= circleCacheMax {
		clear(circleCache)
	}
	c := cutCircle(src)
	circleCache[src] = c
	return c
}

// cutCircle is the circle inscribed in src's middle square, transparent
// around it.
func cutCircle(src image.Image) *image.NRGBA {
	b := src.Bounds()
	side := min(b.Dx(), b.Dy())
	dst := image.NewNRGBA(image.Rect(0, 0, side, side))
	at := image.Pt(b.Min.X+(b.Dx()-side)/2, b.Min.Y+(b.Dy()-side)/2)
	draw.Draw(dst, dst.Bounds(), src, at, draw.Src)
	maskCircle(dst)
	return dst
}

// maskCircle clears the pixels of img outside the circle inscribed in it.
// Hard-edged: sixel has no partial transparency.
func maskCircle(img *image.NRGBA) {
	side := img.Rect.Dx()
	r := float64(side) / 2
	for y := range side {
		dy := float64(y) + 0.5 - r
		row := img.Pix[y*img.Stride:]
		for x := range side {
			dx := float64(x) + 0.5 - r
			if dx*dx+dy*dy > r*r {
				copy(row[x*4:x*4+4], []byte{0, 0, 0, 0})
			}
		}
	}
}

// Contacts without an avatar get one in pixels: their initial on a round
// patch of their color - the tint configured for them, else one picked
// from their address, so it's the same each time.

var (
	placeholderMu    sync.Mutex
	placeholderCache = map[placeholderKey]image.Image{}
	placeholderFont  *opentype.Font
	placeholderErr   error
	placeholderOnce  sync.Once
)

type placeholderKey struct {
	initial rune
	color   avatarColor
	side    int
	round   bool
}

// placeholderAvatar is the round initial of the contact named name at
// address, side pixels wide; the same picture each time it's asked the
// same.
func placeholderAvatar(name, address string, side int) image.Image {
	side = max(8, side)
	k := placeholderKey{initial: avatarInitial(name, address), color: placeholderColor(address), side: side, round: roundAvatars.Load()}
	placeholderMu.Lock()
	defer placeholderMu.Unlock()
	if img, ok := placeholderCache[k]; ok {
		return img
	}
	if len(placeholderCache) >= 256 {
		clear(placeholderCache)
	}
	img := drawPlaceholder(k)
	placeholderCache[k] = img
	return img
}

// avatarInitial is the first letter or digit of name, else of address,
// in capitals; '?' with neither.
func avatarInitial(name, address string) rune {
	for _, s := range []string{name, address} {
		for _, r := range s {
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				return unicode.ToUpper(r)
			}
		}
	}
	return '?'
}

// placeholderColor is address's configured tint, else a muted color from
// a hash of the address.
func placeholderColor(address string) avatarColor {
	if c, ok := contactColor(address); ok {
		return c
	}
	h := fnv.New32a()
	h.Write([]byte(strings.ToLower(address)))
	return hsvColor(float64(h.Sum32()%360), 0.45, 0.62)
}

// hsvColor is hue (degrees), saturation and value (0 to 1) as RGB.
func hsvColor(hue, s, v float64) avatarColor {
	c := v * s
	hp := hue / 60
	x := c * (1 - math.Abs(math.Mod(hp, 2)-1))
	var r, g, b float64
	switch int(hp) % 6 {
	case 0:
		r, g = c, x
	case 1:
		r, g = x, c
	case 2:
		g, b = c, x
	case 3:
		g, b = x, c
	case 4:
		r, b = x, c
	default:
		r, b = c, x
	}
	m := v - c
	to8 := func(f float64) uint8 { return uint8((f+m)*255 + 0.5) }
	return avatarColor{R: to8(r), G: to8(g), B: to8(b)}
}

// drawPlaceholder draws k: the patch, then the initial centred on it, in
// white or, on a light patch, near black.
func drawPlaceholder(k placeholderKey) image.Image {
	img := image.NewNRGBA(image.Rect(0, 0, k.side, k.side))
	bg := color.NRGBA{R: k.color.R, G: k.color.G, B: k.color.B, A: 255}
	draw.Draw(img, img.Bounds(), image.NewUniform(bg), image.Point{}, draw.Src)
	if face := placeholderFace(float64(k.side) * 0.5); face != nil {
		ink := color.Color(color.White)
		if luminance(k.color) > 0.6 {
			ink = color.NRGBA{R: 0x1a, G: 0x1a, B: 0x1a, A: 255}
		}
		text := string(k.initial)
		bounds, _ := font.BoundString(face, text)
		// The glyph's ink centred, bounds being it relative to the dot.
		size := bounds.Max.Sub(bounds.Min)
		d := font.Drawer{Dst: img, Src: image.NewUniform(ink), Face: face}
		d.Dot = fixed.Point26_6{
			X: (fixed.I(k.side)-size.X)/2 - bounds.Min.X,
			Y: (fixed.I(k.side)-size.Y)/2 - bounds.Min.Y,
		}
		d.DrawString(text)
		face.Close()
	}
	if k.round {
		maskCircle(img)
	}
	return img
}

// placeholderFace is the initials' font at size pixels; nil if it can't
// be loaded.
func placeholderFace(size float64) font.Face {
	placeholderOnce.Do(func() { placeholderFont, placeholderErr = opentype.Parse(gobold.TTF) })
	if placeholderErr != nil {
		return nil
	}
	face, err := opentype.NewFace(placeholderFont, &opentype.FaceOptions{Size: size, DPI: 72, Hinting: font.HintingFull})
	if err != nil {
		return nil
	}
	return face
}

// luminance is c's relative brightness, 0 to 1.
func luminance(c avatarColor) float64 {
	return (0.2126*float64(c.R) + 0.7152*float64(c.G) + 0.0722*float64(c.B)) / 255
}
