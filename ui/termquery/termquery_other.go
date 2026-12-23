//go:build !unix

package termquery

import (
	"errors"
	"os"
)

// Ask isn't asked outside Unix terminals.
func Ask(in, out *os.File) (Info, error) {
	return Info{}, errors.New("termquery: unsupported")
}
