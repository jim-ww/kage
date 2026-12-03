package ui

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"os"

	"github.com/srwiley/oksvg"
	"github.com/srwiley/rasterx"
)

// svgMaxBytes caps an SVG read for a preview: past it, parsing alone costs
// more than a thumbnail is worth.
const svgMaxBytes = 4 << 20

// svgThumb rasterizes path straight at thumbnail size over white, since
// most SVGs assume a light page and a transparent one would vanish into a
// dark terminal. A panic in the parser, which a peer's file reaches, is
// returned as an error rather than taking the TUI down.
func svgThumb(path string) (thumb mediaThumb, err error) {
	defer func() {
		if r := recover(); r != nil {
			thumb, err = mediaThumb{}, fmt.Errorf("svg %s: %v", path, r)
		}
	}()
	data, err := os.ReadFile(path)
	if err != nil {
		return mediaThumb{}, err
	}
	if len(data) > svgMaxBytes {
		return mediaThumb{}, fmt.Errorf("%d bytes is too large to preview", len(data))
	}
	icon, err := oksvg.ReadIconStream(bytes.NewReader(data), oksvg.IgnoreErrorMode)
	if err != nil {
		return mediaThumb{}, err
	}
	vw, vh := icon.ViewBox.W, icon.ViewBox.H
	if vw <= 0 || vh <= 0 {
		return mediaThumb{}, fmt.Errorf("%s has no size", path)
	}
	edge := float64(2 * mediaThumbEdge())
	scale := edge / max(vw, vh)
	w, h := max(1, int(vw*scale)), max(1, int(vh*scale))
	icon.SetTarget(0, 0, float64(w), float64(h))
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(img, img.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	icon.Draw(rasterx.NewDasher(w, h, rasterx.NewScannerGV(w, h, img, img.Bounds())), 1)
	return mediaThumb{img: downscale(img, mediaThumbEdge()), width: int(vw), height: int(vh)}, nil
}
