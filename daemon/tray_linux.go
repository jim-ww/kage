package daemon

import (
	"bytes"
	"context"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"fyne.io/systray"
	"github.com/jim-ww/kage/config"
	"github.com/jim-ww/kage/icon"
	"github.com/jim-ww/kage/version"
)

// Backend is implemented by package main: it owns every XMPP connection,
// storage, and the ipc socket clients attach to, once this package's
// process-level plumbing (single-instance lock, SIGHUP, tray) is ready to
// hand off control.
type Backend interface {
	Start(ctx context.Context, cfg config.Config)
	Reload(cfg config.Config)
	Shutdown()
}

// Run is the --background entry point: acquires the single-instance lock,
// brings up a tray icon, and hands off to backend for the real work (XMPP
// connections, storage, the ipc socket). Blocks until the tray is quit (via
// the menu, or the OS signaling the session is ending); returns nil if
// another instance already holds the lock, so callers can always invoke
// this unconditionally in --background mode.
func Run(cfg config.Config, backend Backend) error {
	lockPath, err := config.File("daemon.lock")
	if err != nil {
		return err
	}
	lockFile, ok, err := acquireLock(lockPath)
	if err != nil {
		return err
	}
	if !ok {
		log.Println("kage background service: another instance is already running, exiting")
		return nil
	}
	defer func() {
		syscall.Flock(int(lockFile.Fd()), syscall.LOCK_UN)
		lockFile.Close()
	}()

	// Record our PID in the (still-held) lock file so kage's SignalReload
	// can find us later - the flock above is what actually enforces
	// single-instance, this is just a lookup aid piggybacking on the same
	// file.
	if err := lockFile.Truncate(0); err == nil {
		lockFile.WriteAt([]byte(strconv.Itoa(os.Getpid())), 0)
	}

	log.Printf("kage background service: starting version=%s for %d account(s)", version.Version, len(cfg.Accounts))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	sighup := make(chan os.Signal, 1)
	signal.Notify(sighup, syscall.SIGHUP)
	defer signal.Stop(sighup)
	sigterm := make(chan os.Signal, 1)
	signal.Notify(sigterm, syscall.SIGTERM)
	defer signal.Stop(sigterm)
	go func() {
		for {
			select {
			case <-sighup:
				if c, err := config.Load(cfg.Path); err != nil {
					log.Printf("kage background service: reload: loading config: %v", err)
				} else {
					log.Printf("kage background service: reload: re-read config (%d accounts)", len(c.Accounts))
					tray.setMono(c.TrayMono)
					backend.Reload(c)
				}
			case <-sigterm:
				log.Println("kage background service: SIGTERM received, shutting down")
				backend.Shutdown()
				cancel()
				systray.Quit()
				return
			case <-ctx.Done():
				return
			}
		}
	}()

	tray.setMono(cfg.TrayMono)

	onReady := func() {
		systray.SetTitle("")
		// Applies whatever SetUnread recorded before the tray existed, and
		// the plain icon otherwise.
		tray.markReady()
		quit := systray.AddMenuItem("Quit Kage", "Stop the kage background service")
		go func() {
			<-quit.ClickedCh
			log.Println("kage background service: quit requested from tray")
			backend.Shutdown()
			cancel()
			systray.Quit()
		}()
		backend.Start(ctx, cfg)
	}
	onExit := func() {
		tray.markGone()
		log.Println("kage background service: exiting")
	}

	// Set before Run: systray derives ItemIsMenu from it once, concurrently
	// with onReady, and if it is unset then hosts open the menu on LMB.
	systray.SetOnTapped(func() {
		launchTerminal(cfg.TerminalCmd)
	})
	tray.preset()
	systray.Run(onReady, onExit)
	return nil
}

// tray holds the tray icon's current state so SetUnread can be called from
// anywhere in the daemon (and from the TUI process, where there is no tray at
// all) without caring whether systray is up yet.
var tray trayState

type trayState struct {
	mu     sync.Mutex
	up     bool // systray's onReady has run and onExit hasn't
	unread bool
	mono   bool // use the monochrome icon variant (config.TrayMono)
}

// setMono switches icon palettes, so a config edit plus SIGHUP changes the
// icon on a running daemon rather than needing a restart.
func (t *trayState) setMono(mono bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.mono == mono {
		return
	}
	t.mono = mono
	t.applyLocked()
}

// preset hands systray the icon and tooltip before it runs, for the item it
// exports to carry them: onReady runs alongside that export, and an icon
// set between systray reading it and publishing the item is kept but never
// shown, leaving the panel's generic icon.
func (t *trayState) preset() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.showLocked()
}

func (t *trayState) markReady() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.up = true
	t.applyLocked()
}

func (t *trayState) markGone() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.up = false
}

// SetUnread overlays a bright dot on the tray icon while any account has
// unread messages, and takes it back off when none do. Idempotent and safe to
// call before (or without) a tray: the state is recorded and applied once the
// tray comes up.
func SetUnread(unread bool) {
	tray.mu.Lock()
	defer tray.mu.Unlock()
	if tray.unread == unread {
		return
	}
	tray.unread = unread
	tray.applyLocked()
}

// Unread reports the dot's current state, whether or not a tray is up.
func Unread() bool {
	tray.mu.Lock()
	defer tray.mu.Unlock()
	return tray.unread
}

func (t *trayState) applyLocked() {
	if !t.up {
		return
	}
	t.showLocked()
}

func (t *trayState) showLocked() {
	systray.SetIcon(icon.Tray(t.mono, t.unread))
	if t.unread {
		systray.SetTooltip("Kage — unread messages")
		return
	}
	systray.SetTooltip("Kage")
}

// Notify shows a desktop notification via notify-send (org.freedesktop.
// Notifications under the hood on every common Linux desktop). Best-effort:
// a missing notify-send binary just means no popup, not a daemon crash.
//
// The daemon is long-lived and detached (Setsid, spawn_linux.go) — it can
// outlive the login session whose DBUS_SESSION_BUS_ADDRESS it inherited at
// spawn time (relogin, session restart, a NixOS rebuild that respawns the
// bus). Rather than trust that possibly-stale inherited env, always point
// at the current user's session bus socket directly, which systemd/dbus
// place at this fixed path independent of any particular login session.
//
// It returns at once: the title and body come from other people, and
// notify-send may be slow, so it runs in the background with a timeout.
func Notify(title, body string) {
	go notify(title, body)
}

// notifyTimeout bounds one notify-send run.
const notifyTimeout = 5 * time.Second

func notify(title, body string) {
	busAddr := sessionBusAddress()
	log.Printf("kage background service: notify-send invoked (title=%q bodyLen=%d bus=%s)", title, len(body), busAddr)
	ctx, cancel := context.WithTimeout(context.Background(), notifyTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "notify-send", notifyArgs(title, body)...)
	cmd.Env = append(os.Environ(), "DBUS_SESSION_BUS_ADDRESS="+busAddr)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		log.Printf("kage background service: notify-send failed: %v: %s", err, bytes.TrimSpace(stderr.Bytes()))
	}
}

// notifyArgs is notify-send's arguments: title and body after "--", so
// neither is read as an option, and the body's markup escaped: servers
// with the "body-markup" capability (most) read it as markup (Desktop
// Notifications Specification, "Markup"), where someone else's "<a>" or
// "<img>" would act, and a stray "&" break it. The title is plain text.
func notifyArgs(title, body string) []string {
	return []string{"-a", "kage", "--", title, markupEscaper.Replace(body)}
}

// markupEscaper escapes what the notification body markup gives meaning.
var markupEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")

func sessionBusAddress() string {
	return "unix:path=/run/user/" + strconv.Itoa(os.Getuid()) + "/bus"
}
