package runtime

import (
	"fmt"
	"os"
	"os/signal"
	"runtime/debug"
	"syscall"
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

// quitOnSignal has the program quit, rather than be killed, once its
// terminal is closed or it's told to end, until stop is called. A second
// signal kills it, should quitting hang.
func (p *Program) quitOnSignal() (stop func()) {
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGHUP, syscall.SIGTERM)
	done := make(chan struct{})
	go func() {
		select {
		case <-signals:
			signal.Stop(signals)
			p.Send(Quit())
		case <-done:
			signal.Stop(signals)
		}
	}()
	return func() { close(done) }
}
