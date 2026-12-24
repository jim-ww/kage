package ui

import (
	"image"
	"image/draw"
	"sync"
)

// Avatars drawn in pixels are round: the picture's middle square, its
// corners transparent, which shows the terminal's background behind them
// (cells under a picture are blank).

// circleCacheMax bounds the round copies kept; past it they're made
// again, as a new picture to encode.
const circleCacheMax = 64

var (
	circleMu    sync.Mutex
	circleCache = map[image.Image]image.Image{}
)

// circleAvatar is src cut to a circle, the same copy for the same src (a
// mark's picture is told apart by identity, see imageMarker).
func circleAvatar(src image.Image) image.Image {
	if src == nil {
		return nil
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
