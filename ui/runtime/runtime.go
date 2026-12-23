// Package runtime is what the UI runs on: messages, the commands that
// produce them, and running a model. For now these are Bubble Tea's, under
// the UI's own names, so what's underneath can change without the UI
// noticing.
package runtime

import (
	"os/exec"
	"time"

	tea "charm.land/bubbletea/v2"
)

// Msg is anything that happened: an event, a daemon push, a timer.
type Msg = tea.Msg

// Cmd does work off the update loop and reports back as a Msg.
type Cmd = tea.Cmd

// BatchMsg is what Batch's command returns: commands to run concurrently.
type BatchMsg = tea.BatchMsg

// QuitMsg ends the program.
type QuitMsg = tea.QuitMsg

// Batch runs cmds concurrently, nil ones skipped.
func Batch(cmds ...Cmd) Cmd { return tea.Batch(cmds...) }

// Sequence runs cmds one after another, in order.
func Sequence(cmds ...Cmd) Cmd { return tea.Sequence(cmds...) }

// Tick is a command that waits d, then reports fn's message.
func Tick(d time.Duration, fn func(time.Time) Msg) Cmd { return tea.Tick(d, fn) }

// Quit is a command ending the program.
func Quit() Msg { return tea.Quit() }

// ExecCallback is told how a command run by Exec ended.
type ExecCallback func(error) Msg

// Exec runs c with the terminal handed over to it, then reports fn's
// message.
func Exec(c *exec.Cmd, fn ExecCallback) Cmd {
	return func() Msg { return execMsg{cmd: c, fn: fn} }
}
