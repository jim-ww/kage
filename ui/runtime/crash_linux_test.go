package runtime

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// crashDirEnv has the test binary be the program under test instead (see
// TestMain), leaving its marks in the folder named; crashHowEnv says where
// it panics, if it does.
const (
	crashDirEnv = "KAGE_TEST_CRASH_DIR"
	crashHowEnv = "KAGE_TEST_CRASH_HOW"
)

func TestMain(m *testing.M) {
	if dir := os.Getenv(crashDirEnv); dir != "" {
		runMarked(dir, os.Getenv(crashHowEnv))
		return
	}
	os.Exit(m.Run())
}

// markedApp marks the folder dir once it's running, then panics as how has it.
type markedApp struct{ dir, how string }

type crashNow struct{}

func (a markedApp) Init() Cmd { return func() Msg { return crashNow{} } }

func (a markedApp) Update(msg Msg) Cmd {
	if _, ok := msg.(crashNow); !ok {
		return nil
	}
	mark(a.dir, "running")
	crash := func() Msg { panic("crashed on purpose") }
	return map[string]func() Cmd{
		"":         func() Cmd { return nil },
		"saves":    func() Cmd { return nil },
		"hangs":    func() Cmd { select {} },
		"update":   func() Cmd { crash(); return nil },
		"command":  func() Cmd { return crash },
		"batch":    func() Cmd { return Batch(crash, crash) },
		"sequence": func() Cmd { return Sequence(crash, Quit) },
	}[a.how]()
}

func (a markedApp) Frame() Frame { return Frame{} }

// runMarked runs a markedApp, marking dir once it's over however it ends:
// what a caller defers for then. With how "saves" that takes a while, and with
// "hangs" the program never quits.
func runMarked(dir, how string) {
	defer mark(dir, "over")
	switch how {
	case "saves":
		defer func() {
			mark(dir, "saving")
			time.Sleep(300 * time.Millisecond)
		}()
	case "hangs":
		quitWait = 200 * time.Millisecond
	}
	_ = NewProgram(markedApp{dir, how}).Run()
}

func mark(dir, name string) { _ = os.WriteFile(filepath.Join(dir, name), nil, 0o600) }

// onTerminal is a markedApp's process on a terminal of its own.
type onTerminal struct {
	cmd    *exec.Cmd
	dir    string
	master *os.File
	stderr strings.Builder
	exited chan struct{}
}

func startOnTerminal(t *testing.T, how string) *onTerminal {
	t.Helper()
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Skipf("no pseudo-terminals here: %v", err)
	}
	t.Cleanup(func() { master.Close() })
	// Not by Fd, which makes reads block and Close wait for them.
	raw, err := master.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	var n int
	var numErr, lockErr, sizeErr error
	if err := raw.Control(func(fd uintptr) {
		n, numErr = unix.IoctlGetInt(int(fd), unix.TIOCGPTN)
		lockErr = unix.IoctlSetPointerInt(int(fd), unix.TIOCSPTLCK, 0)
		sizeErr = unix.IoctlSetWinsize(int(fd), unix.TIOCSWINSZ, &unix.Winsize{Row: 24, Col: 80})
	}); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(numErr, lockErr, sizeErr); err != nil {
		t.Fatal(err)
	}
	tty, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer tty.Close()

	o := &onTerminal{cmd: exec.Command(os.Args[0]), dir: t.TempDir(), master: master, exited: make(chan struct{})}
	o.cmd.Env = append(os.Environ(), crashDirEnv+"="+o.dir, crashHowEnv+"="+how, "TERM=xterm-256color")
	o.cmd.Stdin, o.cmd.Stdout, o.cmd.Stderr = tty, tty, &o.stderr
	o.cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	if err := o.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() { _, _ = io.Copy(io.Discard, master) }()
	go func() {
		_ = o.cmd.Wait()
		close(o.exited)
	}()
	t.Cleanup(func() {
		_ = o.cmd.Process.Kill()
		<-o.exited
	})
	return o
}

func (o *onTerminal) marked(name string) bool {
	_, err := os.Stat(filepath.Join(o.dir, name))
	return err == nil
}

func (o *onTerminal) awaitRunning(t *testing.T) {
	t.Helper()
	o.awaitMarked(t, "running")
}

func (o *onTerminal) awaitMarked(t *testing.T, name string) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !o.marked(name); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the program isn't %s", name)
		}
	}
}

func (o *onTerminal) awaitOver(t *testing.T) {
	t.Helper()
	select {
	case <-o.exited:
	case <-time.After(10 * time.Second):
		t.Fatal("the program goes on")
	}
	if !o.marked("over") {
		t.Errorf("it was killed with nothing deferred done; %s", o.stderr.String())
	}
}

// TestEndedFromOutside: a program whose terminal is closed, or that's told
// to end, quits, its caller having the time to save.
func TestEndedFromOutside(t *testing.T) {
	for name, end := range map[string]func(o *onTerminal) error{
		"terminal closed": func(o *onTerminal) error { return o.master.Close() },
		"SIGHUP":          func(o *onTerminal) error { return o.cmd.Process.Signal(syscall.SIGHUP) },
		"SIGTERM":         func(o *onTerminal) error { return o.cmd.Process.Signal(syscall.SIGTERM) },
	} {
		t.Run(name, func(t *testing.T) {
			o := startOnTerminal(t, "")
			o.awaitRunning(t)
			if err := end(o); err != nil {
				t.Fatal(err)
			}
			o.awaitOver(t)
		})
	}
}

// TestHungUpTwice: a shell passes on the hangup its terminal sends too; the
// second one doesn't cut the saving short.
func TestHungUpTwice(t *testing.T) {
	o := startOnTerminal(t, "saves")
	o.awaitRunning(t)
	for _, before := range []string{"running", "saving"} {
		o.awaitMarked(t, before)
		if err := o.cmd.Process.Signal(syscall.SIGHUP); err != nil {
			t.Fatal(err)
		}
	}
	o.awaitOver(t)
}

// TestHangingEndedFromOutside: a program that can't quit doesn't outlive its
// terminal.
func TestHangingEndedFromOutside(t *testing.T) {
	o := startOnTerminal(t, "hangs")
	o.awaitRunning(t)
	if err := o.master.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-o.exited:
	case <-time.After(10 * time.Second):
		t.Fatal("the program goes on")
	}
}

// TestPanicLeavesDeferredWork: a panic, on the loop or in a command off it,
// ends the program as one in its caller, and says where it was.
func TestPanicLeavesDeferredWork(t *testing.T) {
	for _, how := range []string{"update", "command", "batch", "sequence"} {
		t.Run(how, func(t *testing.T) {
			o := startOnTerminal(t, how)
			o.awaitOver(t)
			if out := o.stderr.String(); !strings.Contains(out, "crashed on purpose") || !strings.Contains(out, "markedApp.Update.func") {
				t.Errorf("it says %q, want the panic and where it was", out)
			}
			if code := o.cmd.ProcessState.ExitCode(); code != 2 {
				t.Errorf("exit code %d, want a panic's", code)
			}
		})
	}
}
