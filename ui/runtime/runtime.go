// Package runtime runs the UI: its messages, the commands that produce
// them, and the loop that feeds them to it and shows its frames.
package runtime

import (
	"os/exec"
	"time"
)

// Msg is anything that happened: an event, a daemon push, a timer.
type Msg = any

// Cmd does work off the update loop and reports back as a Msg (nil for
// nothing).
type Cmd = func() Msg

// BatchMsg is what Batch's command returns: commands to run concurrently,
// each message delivered as it comes.
type BatchMsg []Cmd

// sequenceMsg is what Sequence's command returns: commands to run one
// after another.
type sequenceMsg []Cmd

// QuitMsg ends the program.
type QuitMsg struct{}

// WindowSizeMsg is the terminal's size, at start and on every change.
type WindowSizeMsg struct{ Width, Height int }

// FocusMsg and BlurMsg are the terminal window gaining and losing focus.
type (
	FocusMsg struct{}
	BlurMsg  struct{}
)

// valid is cmds without the nil ones.
func valid(cmds []Cmd) []Cmd {
	var out []Cmd
	for _, c := range cmds {
		if c != nil {
			out = append(out, c)
		}
	}
	return out
}

// Batch runs cmds concurrently. It's nil if they all are.
func Batch(cmds ...Cmd) Cmd {
	cmds = valid(cmds)
	switch len(cmds) {
	case 0:
		return nil
	case 1:
		return cmds[0]
	}
	return func() Msg { return BatchMsg(cmds) }
}

// Sequence runs cmds one after another, in order. It's nil if they all
// are.
func Sequence(cmds ...Cmd) Cmd {
	cmds = valid(cmds)
	switch len(cmds) {
	case 0:
		return nil
	case 1:
		return cmds[0]
	}
	return func() Msg { return sequenceMsg(cmds) }
}

// SequenceOf is the commands of a Sequence's message.
func SequenceOf(msg Msg) ([]Cmd, bool) {
	s, ok := msg.(sequenceMsg)
	return s, ok
}

// Tick delivers fn's message once d has passed. Never inlined: its
// command keeps one name, by which tests tell timers apart.
//
//go:noinline
func Tick(d time.Duration, fn func(time.Time) Msg) Cmd {
	return func() Msg {
		t := time.NewTimer(d)
		return fn(<-t.C)
	}
}

// Quit is a command ending the program.
func Quit() Msg { return QuitMsg{} }

// ExecCallback gets the error an Exec'd process ended with.
type ExecCallback func(error) Msg

// Exec runs c with the terminal handed over to it, then fn's message.
func Exec(c *exec.Cmd, fn ExecCallback) Cmd {
	return func() Msg { return execMsg{cmd: c, fn: fn} }
}
