//go:build !unix

package termbg

import (
	"errors"
	"image/color"
	"os"
)

// Background isn't asked outside Unix terminals.
func Background(in, out *os.File) (color.Color, error) {
	return nil, errors.New("termbg: unsupported")
}
