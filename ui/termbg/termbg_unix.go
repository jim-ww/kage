//go:build unix

package termbg

import (
	"errors"
	"image/color"
	"os"
	"time"

	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

// Background asks the terminal on in and out for its background colour,
// trying each as both ends as lipgloss did (one of them must be a tty).
func Background(in, out *os.File) (color.Color, error) {
	if !term.IsTerminal(int(in.Fd())) || !term.IsTerminal(int(out.Fd())) {
		return nil, errors.New("termbg: not a terminal")
	}
	var err error
	for _, f := range []*os.File{in, out} {
		var c color.Color
		if c, err = ask(f); err == nil {
			return c, nil
		}
	}
	return nil, err
}

// ask writes the query to f in raw mode and reads the replies until the
// device attributes come back or the time's up.
func ask(f *os.File) (color.Color, error) {
	fd := int(f.Fd())
	state, err := term.MakeRaw(fd)
	if err != nil {
		return nil, err
	}
	defer term.Restore(fd, state) //nolint:errcheck
	if _, err := f.WriteString(query); err != nil {
		return nil, err
	}
	deadline := time.Now().Add(timeout)
	var replies []byte
	buf := make([]byte, 256)
	for {
		left := time.Until(deadline)
		if left <= 0 {
			return nil, errNoAnswer
		}
		// Polled, never read blind: a read left waiting would take the
		// UI's first key press.
		fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
		n, err := unix.Poll(fds, int(left/time.Millisecond)+1)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if n == 0 {
			return nil, errNoAnswer
		}
		r, err := unix.Read(fd, buf)
		if err != nil {
			return nil, err
		}
		replies = append(replies, buf[:r]...)
		if c, done := parse(string(replies)); done {
			if c == nil {
				return nil, errNoAnswer
			}
			return c, nil
		}
	}
}
