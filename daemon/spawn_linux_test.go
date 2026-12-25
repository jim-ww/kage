package daemon

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
)

// TestStopLeavesStalePIDAlone: once the service has exited, the PID left
// in its lock file may be another program's; neither stop nor reload
// signals it.
func TestStopLeavesStalePIDAlone(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	other := exec.Command("sleep", "30")
	if err := other.Start(); err != nil {
		t.Skip("no sleep binary:", err)
	}
	t.Cleanup(func() { other.Process.Kill(); other.Wait() })
	lockPath := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "kage", "daemon.lock")
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lockPath, []byte(strconv.Itoa(other.Process.Pid)), 0o600); err != nil {
		t.Fatal(err)
	}

	if ok, err := Stop(); ok || err != nil {
		t.Fatalf("Stop() = %v, %v with no service running", ok, err)
	}
	if err := SignalReload(); err != nil {
		t.Fatal(err)
	}
	if err := other.Process.Signal(syscall.Signal(0)); err != nil {
		t.Fatalf("stale PID's process was signalled: %v", err)
	}

	// Held, the lock's PID is the service's.
	f, ok, err := acquireLock(lockPath)
	if err != nil || !ok {
		t.Fatalf("acquireLock = %v, %v", ok, err)
	}
	defer f.Close()
	if pid, ok := runningPID(); !ok || pid != other.Process.Pid {
		t.Fatalf("runningPID() = %d, %v with the lock held", pid, ok)
	}
}
