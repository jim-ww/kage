package ui

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"io"
	"math"
	"os"
	"time"

	"github.com/srwiley/oksvg"
	"github.com/srwiley/rasterx"
	"golang.org/x/image/math/fixed"
)

// svgMaxBytes caps an SVG read for a preview: past it, parsing alone costs
// more than a thumbnail is worth.
const svgMaxBytes = 4 << 20

// svgTimeout bounds one SVG's parsing and drawing, whose cost its size says
// little about: one short path can cross the page any number of times.
const svgTimeout = 3 * time.Second

// svgMaxDashes caps a dash pattern: a longer one is drawn solid, as every
// subpath walks the pattern anew.
const svgMaxDashes = 64

var errSVGTimeout = errors.New("takes too long to preview")

// svgThumb rasterizes path straight at thumbnail size over white, since
// most SVGs assume a light page and a transparent one would vanish into a
// dark terminal.
func svgThumb(path string) (mediaThumb, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return mediaThumb{}, err
	}
	thumb, err := renderSVG(data, time.Now().Add(svgTimeout))
	if err != nil {
		return mediaThumb{}, fmt.Errorf("svg %s: %w", path, err)
	}
	return thumb, nil
}

// renderSVG is svgThumb for a file's data, given until deadline. A panic in
// the parser, which a peer's file reaches, is returned as an error rather
// than taking the TUI down.
func renderSVG(data []byte, deadline time.Time) (thumb mediaThumb, err error) {
	defer func() {
		if r := recover(); r != nil {
			thumb, err = mediaThumb{}, fmt.Errorf("%v", r)
		}
	}()
	if len(data) > svgMaxBytes {
		return mediaThumb{}, fmt.Errorf("%d bytes is too large to preview", len(data))
	}
	if err := checkSVGUses(svgReader(data, deadline)); err != nil {
		return mediaThumb{}, err
	}
	icon, err := oksvg.ReadIconStream(svgReader(data, deadline), oksvg.IgnoreErrorMode)
	if err != nil {
		return mediaThumb{}, err
	}
	vw, vh := icon.ViewBox.W, icon.ViewBox.H
	if vw <= 0 || vh <= 0 {
		return mediaThumb{}, errors.New("no size")
	}
	for i := range icon.SVGPaths {
		p := &icon.SVGPaths[i]
		p.Dash, p.DashOffset = boundedDash(p.Dash, p.DashOffset)
	}
	edge := float64(2 * mediaThumbEdge())
	scale := edge / max(vw, vh)
	w, h := max(1, int(vw*scale)), max(1, int(vh*scale))
	icon.SetTarget(0, 0, float64(w), float64(h))
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(img, img.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	scanner := deadlineScanner{rasterx.NewScannerGV(w, h, img, img.Bounds()), deadline}
	icon.Draw(rasterx.NewDasher(w, h, scanner), 1)
	return mediaThumb{img: downscale(img, mediaThumbEdge()), width: int(vw), height: int(vh)}, nil
}

// boundedDash is a dash pattern and its offset that rasterx starts in a few
// steps: it walks the offset dash by dash, so one that skips whole rounds of
// the pattern is cut to what's left of the last.
func boundedDash(dash []float64, offset float64) ([]float64, float64) {
	if len(dash) > svgMaxDashes {
		return nil, 0
	}
	// Summed as rasterx rounds them, which may take a small one to 0.
	var sum float64
	for _, d := range dash {
		sum += max(0, float64(fixed.Int26_6(d*64))/64)
	}
	if sum <= 0 {
		return nil, 0
	}
	// Twice: an odd number of dashes swaps dashes and gaps every round.
	return dash, math.Mod(offset, 2*sum)
}

// deadlineReader fails reads past its deadline.
type deadlineReader struct {
	io.Reader
	deadline time.Time
}

func svgReader(data []byte, deadline time.Time) io.Reader {
	return deadlineReader{bytes.NewReader(data), deadline}
}

func (r deadlineReader) Read(p []byte) (int, error) {
	if time.Now().After(r.deadline) {
		return 0, errSVGTimeout
	}
	return r.Reader.Read(p)
}

// deadlineScanner panics past its deadline, as rasterx has no other way to
// be stopped while drawing.
type deadlineScanner struct {
	rasterx.Scanner
	deadline time.Time
}

func (s deadlineScanner) check() {
	if time.Now().After(s.deadline) {
		panic(errSVGTimeout)
	}
}

func (s deadlineScanner) Line(b fixed.Point26_6) {
	s.check()
	s.Scanner.Line(b)
}

func (s deadlineScanner) Draw() {
	s.check()
	s.Scanner.Draw()
}
