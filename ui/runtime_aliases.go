package ui

import (
	"os/exec"
	"time"

	"github.com/jim-ww/kage/ui/runtime"
)

// The runtime's names, as the UI and its daemon interface use them.
type (
	Msg           = runtime.Msg
	Cmd           = runtime.Cmd
	BatchMsg      = runtime.BatchMsg
	QuitMsg       = runtime.QuitMsg
	WindowSizeMsg = runtime.WindowSizeMsg
	FocusMsg      = runtime.FocusMsg
	BlurMsg       = runtime.BlurMsg
)

// Batch is runtime.Batch.
func Batch(cmds ...Cmd) Cmd { return runtime.Batch(cmds...) }

// Sequence is runtime.Sequence.
func Sequence(cmds ...Cmd) Cmd { return runtime.Sequence(cmds...) }

// Tick is runtime.Tick.
func Tick(d time.Duration, fn func(time.Time) Msg) Cmd { return runtime.Tick(d, fn) }

// Quit is runtime.Quit.
func Quit() Msg { return runtime.Quit() }

// execProcess is runtime.Exec.
func execProcess(c *exec.Cmd, fn runtime.ExecCallback) Cmd { return runtime.Exec(c, fn) }
