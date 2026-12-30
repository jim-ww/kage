package runtime

import (
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"runtime/debug"
	"syscall"
	"time"
)

// panicMsg is a panic off the loop, for the loop to go on with: only there
// is the terminal given back, and the caller's own deferred work done.
type panicMsg string

// Guard is cmd's message, or if it panics one that has the program panic.
func Guard(cmd Cmd) (msg Msg) {
	defer func() {
		if r := recover(); r != nil {
			msg = panicMsg(fmt.Sprintf("%v\n\n%s", r, debug.Stack()))
		}
	}()
	return cmd()
}

// Go runs f off the loop, a panic in it being the program's.
func (p *Program) Go(f func()) {
	p.run(func() Msg {
		f()
		return nil
	})
}

// quitWait is how long quitting on a signal may take, saving included: a
// daemon that hangs would hold it up for good.
var quitWait = 15 * time.Second

// quitOnSignal has the program quit, rather than be killed, once its
// terminal is closed or it's told to end. For as long as the process lives:
// a shell passes on the hangup the terminal sends too, and the caller saves
// after Run. A second SIGTERM kills it.
func (p *Program) quitOnSignal() {
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGHUP, syscall.SIGTERM)
	go func() {
		<-signals
		signal.Reset(syscall.SIGTERM)
		time.AfterFunc(quitWait, func() {
			slog.Error("quitting took too long; exiting", "after", quitWait)
			os.Exit(1)
		})
		p.Send(Quit())
	}()
}
