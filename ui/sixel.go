package ui

import (
	"image"
	"strconv"
	"sync"
	"sync/atomic"

	"github.com/jim-ww/kage/ui/ansi"
	"github.com/jim-ww/kage/ui/draw"
	"github.com/jim-ww/kage/ui/runtime"
)

// Sixel previews: in a terminal that shows sixel graphics, a media or link
// preview is also drawn in pixels over its half-block cells (see
// runtime.Image). The half-blocks stay the preview's layout, and what
// shows wherever pixels can't be drawn: until the picture is encoded, when
// it's cut by the edge of the messages, or when something is drawn over
// it.
//
// A preview's text starts with an invisible marker (ansi.ImageMarker);
// drawing the messages reports where markers land, and once the frame is
// whole, a preview whose cells are all still its half-blocks is drawn.

// sixelOn is set when previews are drawn in pixels; see
// DisplayOptions.SixelPreviews.
var sixelOn atomic.Bool

// sixelCellW and sixelCellH are a cell's size in pixels as the terminal
// reported it at start (0 if it didn't), for a preview's shape in cells
// and the size it's decoded at.
var sixelCellW, sixelCellH atomic.Int32

// previewSize is the cells a picture srcW by srcH pixels takes, fitting
// maxCols by maxRows: avatarPreviewSize, for the terminal's cell shape
// where it reported it. avatarPreviewSize takes half a cell for a square,
// which a cell 12 by 26 pixels isn't: its picture would come out 8% too
// narrow.
func previewSize(srcW, srcH, maxCols, maxRows int) (cols, rows int) {
	if cw, ch := int(sixelCellW.Load()), int(sixelCellH.Load()); cw > 0 && ch > 0 {
		// In half-cells: a pixel is ch/(2cw) half-cells wide for each
		// one tall.
		srcW, srcH = srcW*ch, srcH*2*cw
	}
	return avatarPreviewSize(srcW, srcH, maxCols, maxRows)
}

// setSixelPreviews turns pixel previews on or off, with the cell size
// previews are decoded for (0 for unknown).
func setSixelPreviews(on bool, cellW, cellH int) {
	sixelOn.Store(on)
	sixelCellW.Store(int32(cellW))
	sixelCellH.Store(int32(cellH))
}

// sixelThumbCell is the cell size assumed for decoding when the terminal
// didn't say: a common one, and big enough that a smaller cell only
// scales the picture down.
const sixelThumbCellW, sixelThumbCellH = 12, 24

// sixelThumbEdge is the longest side a preview is decoded at for pixel
// drawing: the widest preview's width, or its height, in pixels.
func sixelThumbEdge() int {
	cw, ch := int(sixelCellW.Load()), int(sixelCellH.Load())
	if cw <= 0 || ch <= 0 {
		cw, ch = sixelThumbCellW, sixelThumbCellH
	}
	cols, rows := mediaPreviewMaxSize()
	return max(cols*cw, rows*ch)
}

// imageMark is a preview a marker stands for.
type imageMark struct {
	src        image.Image
	key        string
	cols, rows int
}

var (
	imageMarksMu sync.Mutex
	imageMarkIDs = map[mediaBlockKey]int{}
	imageMarks   []imageMark
)

// imageMarker is the marker for src drawn cols by rows under key, which
// names the picture.
func imageMarker(key string, src image.Image, cols, rows int) string {
	k := mediaBlockKey{path: key, cols: cols, rows: rows}
	imageMarksMu.Lock()
	defer imageMarksMu.Unlock()
	id, ok := imageMarkIDs[k]
	if !ok {
		id = len(imageMarks)
		imageMarkIDs[k] = id
		imageMarks = append(imageMarks, imageMark{src: src, key: key + "#" + strconv.Itoa(cols) + "x" + strconv.Itoa(rows), cols: cols, rows: rows})
	} else if imageMarks[id].src != src {
		// Decoded again (a better copy, or after the cache was cleared).
		imageMarks[id].src = src
	}
	return ansi.ImageMarker(id)
}

func lookupImageMark(id int) (imageMark, bool) {
	imageMarksMu.Lock()
	defer imageMarksMu.Unlock()
	if id < 0 || id >= len(imageMarks) {
		return imageMark{}, false
	}
	return imageMarks[id], true
}

// imageSpot is where a marker landed in the frame, inside the area it was
// drawn in.
type imageSpot struct {
	x, y, id int
	area     draw.Rect
}

// frameImages are the previews of frame g to draw in pixels: those whose
// marker landed with the whole preview inside its area, and whose cells
// are all still half-blocks, nothing drawn over them since.
func frameImages(g *draw.Grid, spots []imageSpot) []runtime.Image {
	var out []runtime.Image
	for _, s := range spots {
		mk, ok := lookupImageMark(s.id)
		if !ok || mk.src == nil {
			continue
		}
		r := draw.Rect{X: s.x, Y: s.y, W: mk.cols, H: mk.rows}
		if r.X < s.area.X || r.Y < s.area.Y || r.X+r.W > s.area.X+s.area.W || r.Y+r.H > s.area.Y+s.area.H ||
			r.X+r.W > g.W || r.Y+r.H > g.H {
			continue
		}
		if !allHalfBlocks(g, r) {
			continue
		}
		out = append(out, runtime.Image{X: r.X, Y: r.Y, Cols: r.W, Rows: r.H, Key: mk.key, Src: mk.src})
	}
	return out
}

// allHalfBlocks reports whether every cell of r in g is a half-block, as
// a preview draws them.
func allHalfBlocks(g *draw.Grid, r draw.Rect) bool {
	for y := r.Y; y < r.Y+r.H; y++ {
		for x := r.X; x < r.X+r.W; x++ {
			if c := g.At(x, y); c.Width != 1 || c.Text != upperHalfBlock {
				return false
			}
		}
	}
	return true
}
