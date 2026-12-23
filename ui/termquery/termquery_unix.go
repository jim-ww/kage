//go:build unix

package termquery

import (
	"errors"
	"os"
	"time"

	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

// Ask asks the terminal on in and out what it is, trying each as both
// ends (one of them must be a tty).
func Ask(in, out *os.File) (Info, error) {
	if !term.IsTerminal(int(in.Fd())) || !term.IsTerminal(int(out.Fd())) {
		return Info{}, errors.New("termquery: not a terminal")
	}
	var err error
	for _, f := range []*os.File{in, out} {
		var info Info
		if info, err = ask(f); err == nil {
			return info, nil
		}
	}
	return Info{}, err
}

// ask writes the query to f in raw mode and reads the replies until the
// device attributes come back or the time's up.
func ask(f *os.File) (Info, error) {
	fd := int(f.Fd())
	state, err := term.MakeRaw(fd)
	if err != nil {
		return Info{}, err
	}
	defer term.Restore(fd, state) //nolint:errcheck
	if _, err := f.WriteString(query); err != nil {
		return Info{}, err
	}
	deadline := time.Now().Add(timeout)
	var replies []byte
	buf := make([]byte, 256)
	for {
		left := time.Until(deadline)
		if left <= 0 {
			return Info{}, errNoAnswer
		}
		// Polled, never read blind: a read left waiting would take the
		// UI's first key press.
		fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
		n, err := unix.Poll(fds, int(left/time.Millisecond)+1)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			return Info{}, err
		}
		if n == 0 {
			return Info{}, errNoAnswer
		}
		r, err := unix.Read(fd, buf)
		if err != nil {
			return Info{}, err
		}
		replies = append(replies, buf[:r]...)
		if info, done := parse(string(replies)); done {
			return info, nil
		}
	}
}
