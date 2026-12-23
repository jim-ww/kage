package runtime

import (
	"io"
	"sync/atomic"

	"github.com/gdamore/tcell/v3"
)

// teeTty is a terminal for tcell that also hands every byte read from it
// to input, for decoding the program's own way.
type teeTty struct {
	tcell.Tty
	input *io.PipeReader
	out   *io.PipeWriter
	// holdEnd drops tcell's end of synchronized output, for the program
	// to end it once it's written its pictures.
	holdEnd atomic.Bool
}

func (t *teeTty) holdSyncEnd(on bool) { t.holdEnd.Store(on) }

func (t *teeTty) Write(p []byte) (int, error) {
	if t.holdEnd.Load() && string(p) == syncEnd {
		return len(p), nil
	}
	return t.Tty.Write(p)
}

func newTeeTty(t tcell.Tty) *teeTty {
	r, w := io.Pipe()
	return &teeTty{Tty: t, input: r, out: w}
}

func (t *teeTty) Read(p []byte) (int, error) {
	n, err := t.Tty.Read(p)
	if n > 0 {
		// Copied: tcell reuses p.
		_, _ = t.out.Write(append([]byte(nil), p[:n]...))
	}
	return n, err
}

func (t *teeTty) Close() error {
	_ = t.out.Close()
	return t.Tty.Close()
}
