package ui

import (
	"image"
	"image/color"
	"testing"
)

// gradientImage is a stand-in for a real photograph: no two adjacent
// pixels alike, so the renderer's run-length SGR elision gets no help. A
// flat fixture would report times a real avatar never sees.
func gradientImage(size int) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			img.Set(x, y, color.RGBA{
				R: uint8(x * 255 / size),
				G: uint8(y * 255 / size),
				B: uint8((x*x + y*y) % 256),
				A: 255,
			})
		}
	}
	return img
}

// BenchmarkImageBlocks is a picture's half-blocks at a size never seen
// before, what a window-resize drag pays for each picture on screen per
// size message.
func BenchmarkImageBlocks(b *testing.B) {
	img := gradientImage(256)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		cols := 38 - 2*(i%2)
		renderImageBlocks(img, cols, cols/2)
	}
}
