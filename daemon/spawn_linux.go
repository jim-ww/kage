// Package daemon implements kage's background service: the one process per
// user session that owns every configured account's XMPP connection,
// storage, and decryption (GPG/OMEMO). The TUI is a thin client that talks
// to it over a Unix socket (see the ipc package), auto-spawning it if it
// isn't already running. It also drives the tray icon and fires desktop
// notifications on decrypted incoming messages.
//
// Linux-only: the tray icon (fyne.io/systray) and the flock-based
// single-instance check both use APIs this package only implements for
// linux (see the _linux.go files); other platforms get the no-op stub in
// spawn_other.go so kage still builds elsewhere, just without the daemon.
package daemon

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jim-ww/kage/config"
	"github.com/jim-ww/kage/ipc"
)

// detachedSysProcAttr puts the spawned daemon in its own session (Setsid),
// so it isn't in kage's process group and a terminal hangup / kage exiting
// doesn't send it a signal along the way.
func detachedSysProcAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setsid: true}
}

// acquireLock takes a non-blocking exclusive flock on path. ok is false
// (with a nil error) if some other process already holds it — that's the
// expected "already running" case, not a failure.
func acquireLock(path string) (f *os.File, ok bool, err error) {
	f, err = os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, false, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, false, nil
	}
	return f, true, nil
}

// ErrRunning is the background service running where it mustn't.
var ErrRunning = errors.New("kage's background service is running: stop it first with: kage daemon stop")

// KeepStopped holds the lock the background service runs under, so none
// starts until release; ErrRunning if one runs. For what writes the
// database outside it.
func KeepStopped() (release func(), err error) {
	lockPath, err := config.File("daemon.lock")
	if err != nil {
		return nil, err
	}
	f, ok, err := acquireLock(lockPath)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrRunning
	}
	return func() {
		syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		f.Close()
	}, nil
}

// SignalReload sends SIGHUP to the currently running daemon (identified by
// the PID Run recorded in its lock file when it started), asking it to
// re-read config.toml and adjust which accounts it's watching accordingly -
// see daemon_linux.go's sighup handling. A no-op (nil error) if no daemon
// is running, or its recorded PID is stale.
func SignalReload() error {
	lockPath, err := config.File("daemon.lock")
	if err != nil {
		return err
	}
	if _, err := os.Stat(lockPath); os.IsNotExist(err) {
		return nil
	}
	pid, ok := runningPID()
	if !ok {
		return nil
	}
	if err := syscall.Kill(pid, syscall.SIGHUP); err != nil {
		if err == syscall.ESRCH {
			return nil // stale pid, process is gone
		}
		return err
	}
	return nil
}

// probeSocket reports whether something is actually listening (and
// accepting) on the daemon's ipc socket right now.
func probeSocket(sockPath string) bool {
	c, err := ipc.DialTimeout(sockPath, 200*time.Millisecond)
	if err != nil {
		return false
	}
	c.Close()
	return true
}

// EnsureRunning makes sure a kage background service is listening on the
// ipc socket for cfgPath's config, spawning one (detached, own session,
// stdio redirected to debug.log) if none answers yet, and returns once
// it's confirmed reachable or a short retry budget is exhausted.
// Best-effort: any failure here is logged by the caller, never fatal to
// starting the TUI.
func EnsureRunning(cfgPath string, debug bool, debugXML bool) error {
	sockPath, err := config.File("kage.sock")
	if err != nil {
		return fmt.Errorf("locating kage service socket: %w", err)
	}
	if probeSocket(sockPath) {
		return nil // already running
	}
	// Checked here too: what's wrong with it would only be in the log.
	if _, err := config.Load(cfgPath); err != nil {
		return err
	}

	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("locating kage binary: %w", err)
	}

	logPath, err := config.File("debug.log")
	if err != nil {
		return fmt.Errorf("locating log file: %w", err)
	}
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return fmt.Errorf("opening %s: %w", logPath, err)
	}
	defer logFile.Close()

	args := []string{"daemon", "run"}
	if cfgPath != "" {
		args = append(args, "-c", cfgPath)
	}
	if debug {
		args = append(args, "--debug")
	}
	if debugXML {
		args = append(args, "--debug-xml")
	}
	cmd := exec.Command(exe, args...)
	cmd.Stdin = nil
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.SysProcAttr = detachedSysProcAttr()

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("starting kage background service: %w", err)
	}
	// Detach fully: don't hold onto the child, and don't leave it as a
	// zombie waiting on us — once started it's independent.
	if err := cmd.Process.Release(); err != nil {
		return fmt.Errorf("detaching kage background service: %w", err)
	}

	backoff := 25 * time.Millisecond
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if probeSocket(sockPath) {
			return nil
		}
		time.Sleep(backoff)
		if backoff < 500*time.Millisecond {
			backoff *= 2
		}
	}

	if pid, ok := stalePID(); ok {
		return fmt.Errorf("a kage background service (pid %d) appears to hold the startup lock but isn't answering on %s — it may be a stale pre-upgrade instance; you may need to stop it manually (kill %d) and try again", pid, sockPath, pid)
	}
	return fmt.Errorf("kage background service did not come up on %s within 5s", sockPath)
}

// runningPID is the PID of the background service holding the lock right
// now. The lock file keeps the PID after the service exits, when another
// process may come to have it, so it's trusted only while the lock is held.
func runningPID() (int, bool) {
	lockPath, err := config.File("daemon.lock")
	if err != nil {
		return 0, false
	}
	f, ok, err := acquireLock(lockPath)
	if err != nil {
		return 0, false
	}
	if ok {
		// Nobody holds it: no service runs.
		syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		f.Close()
		return 0, false
	}
	return stalePID()
}

// stalePID reads the PID the (possibly stale) lock file's holder recorded
// when it started, for EnsureRunning's error message.
func stalePID() (int, bool) {
	lockPath, err := config.File("daemon.lock")
	if err != nil {
		return 0, false
	}
	data, err := os.ReadFile(lockPath)
	if err != nil {
		return 0, false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || pid <= 0 {
		return 0, false
	}
	return pid, true
}

// Status reports whether a kage background service is currently reachable
// on the ipc socket, and its PID while it holds the lock.
func Status() (running bool, pid int) {
	sockPath, err := config.File("kage.sock")
	if err != nil {
		return false, 0
	}
	running = probeSocket(sockPath)
	pid, _ = runningPID()
	return running, pid
}

// Stop asks the running kage background service (identified by the PID
// recorded in its lock file) to shut down gracefully via SIGTERM — see
// tray_linux.go's signal handling, which treats SIGTERM the same as "Quit"
// from the tray menu. Returns ok=false (no error) if no daemon appears to
// be running.
func Stop() (ok bool, err error) {
	pid, has := runningPID()
	if !has {
		return false, nil
	}
	if err := syscall.Kill(pid, syscall.SIGTERM); err != nil {
		if err == syscall.ESRCH {
			return false, nil
		}
		return false, err
	}

	sockPath, err := config.File("kage.sock")
	if err != nil {
		return true, nil
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if !probeSocket(sockPath) {
			return true, nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return true, fmt.Errorf("service (pid %d) did not stop within 5s", pid)
}
