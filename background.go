package main

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"net"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jim-ww/kage/call"
	"github.com/jim-ww/kage/call/cmdline"
	"github.com/jim-ww/kage/config"
	"github.com/jim-ww/kage/ipc"
	"github.com/jim-ww/kage/storage"
	"github.com/jim-ww/kage/ui"
)

// chatStatesEnabled mirrors !cfg.ChatStatesDisabled for the chat states
// adapter.go sends - same reasoning as notifyEnabled below.
var chatStatesEnabled atomic.Bool

// notifyEnabled mirrors !cfg.NotificationsDisabled for handleIncomingMessage's
// notify-or-not check (events.go) — only meaningful in --background mode;
// the TUI process never reads it.
var notifyEnabled atomic.Bool

// hiddenChats/pinnedChats mirror cfg.State.HiddenChats/PinnedChats for the
// chat-list build (account.go), which has no other path back to the loaded
// state — same reasoning as notifyEnabled above. Both are local, reversible
// and invisible to the peer: the contact stays in the roster and messages
// keep arriving, the chat is just flagged so the TUI can keep it out of the
// list (hidden) or sort it to the top (pinned).
var (
	hiddenChats chatFlags
	pinnedChats chatFlags
	// mutedChats are chats whose messages raise no desktop notification
	// (handleIncomingMessage) - read here, daemon-side, since that's where
	// notifications fire.
	mutedChats chatFlags
	// localBlocks are contacts blocked by kage itself, the server having
	// no blocklist (see blocklist.go).
	localBlocks chatFlags

	chatFlagSets = map[ui.ChatSetting]*chatFlags{ui.ChatHidden: &hiddenChats, ui.ChatPinned: &pinnedChats, ui.ChatMuted: &mutedChats, ui.ChatBlockedLocally: &localBlocks}
)

// chatFlags is a per-account set of flagged chat addresses, keyed by account
// JID then lowercased bare JID.
type chatFlags struct {
	mu  sync.RWMutex
	set map[string]map[string]bool
}

// replace swaps the whole set in from the loaded state.
func (f *chatFlags) replace(state map[string][]string) {
	next := make(map[string]map[string]bool, len(state))
	for accountJID, addrs := range state {
		set := make(map[string]bool, len(addrs))
		for _, addr := range addrs {
			set[strings.ToLower(addr)] = true
		}
		next[accountJID] = set
	}
	f.mu.Lock()
	f.set = next
	f.mu.Unlock()
}

// flag records one chat's state, so a chat flagged this session keeps the
// flag for an account that reconnects without the daemon restarting.
func (f *chatFlags) flag(accountJID, chatAddress string, on bool) {
	key := strings.ToLower(chatAddress)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.set == nil {
		f.set = map[string]map[string]bool{}
	}
	if f.set[accountJID] == nil {
		f.set[accountJID] = map[string]bool{}
	}
	if on {
		f.set[accountJID][key] = true
		return
	}
	delete(f.set[accountJID], key)
}

func (f *chatFlags) has(accountJID, chatAddress string) bool {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return f.set[accountJID][strings.ToLower(chatAddress)]
}

// videoQuality mirrors cfg.VideoQuality for beginScreenShareCapture
// (callsession.go), which has no other path back to the loaded config —
// same reasoning as notifyEnabled above.
var videoQuality atomic.Int32

func currentVideoQuality() call.VideoQuality {
	return call.VideoQuality(videoQuality.Load())
}

// videoQualityInFile is cfg.VideoQuality as last loaded: a reload applies
// it only when the file changed it, so one picked in a call that config.toml
// couldn't take (managed by Nix, say) stays.
var videoQualityInFile struct {
	sync.Mutex
	loaded bool
	value  string
}

// applyVideoQualityFromFile takes cfg's video quality, if it changed in the
// file since it was last loaded.
func applyVideoQualityFromFile(cfg config.Config) {
	videoQualityInFile.Lock()
	defer videoQualityInFile.Unlock()
	if videoQualityInFile.loaded && videoQualityInFile.value == cfg.VideoQuality {
		return
	}
	videoQualityInFile.loaded, videoQualityInFile.value = true, cfg.VideoQuality
	videoQuality.Store(int32(call.VideoQualityFromString(cfg.VideoQuality)))
}

// screenRecorder mirrors cfg.ScreenRecorder for beginScreenShareCapture —
// same reasoning as videoQuality above.
var screenRecorder atomic.Int32

// videoArgs mirrors cfg.VideoArgs, parsed, for beginScreenShareCapture -
// same reasoning as videoQuality above.
var videoArgs atomic.Pointer[cmdline.Args]

func currentVideoArgs() cmdline.Args {
	if a := videoArgs.Load(); a != nil {
		return *a
	}
	return nil
}

// iceServers mirrors cfg.ICEServers for a call's peer connection
// (ice_servers.go) - same reasoning as videoQuality above.
var iceServers atomic.Pointer[[]config.ICEServer]

func configuredICEServers() []config.ICEServer {
	if s := iceServers.Load(); s != nil {
		return *s
	}
	return nil
}

func currentScreenRecorder() call.ScreenRecorder {
	return call.ScreenRecorder(screenRecorder.Load())
}

// audioDevices mirrors state.toml's audio_input/audio_output for the call
// code: the devices every new call (and ring tone) opens, "" for the
// system default. Changed at runtime by adapter.SaveState, which also
// moves any call in progress over.
var audioDevices struct {
	sync.Mutex
	input, output string
}

func currentAudioDevices() (input, output string) {
	audioDevices.Lock()
	defer audioDevices.Unlock()
	return audioDevices.input, audioDevices.output
}

func setAudioDevices(input, output string) {
	audioDevices.Lock()
	audioDevices.input, audioDevices.output = input, output
	audioDevices.Unlock()
}

// desktopAudioEnabled mirrors !state.toml's screen_share_audio_disabled:
// whether sharing the screen also sends other applications' audio (see
// callSession.syncDesktopAudio). Changed at runtime by
// adapter.SaveState.
var desktopAudioEnabled atomic.Bool

// desktopAudioVolume mirrors state.toml's screen_share_audio_volume: the
// gain, in percent, applied to desktop audio before it's mixed in (see
// callSession.pumpMic). Changed at runtime by adapter.SaveState.
var desktopAudioVolume atomic.Int32

// Desktop audio volume bounds, in percent. No 0: silencing it is what
// turning desktop audio off is for, and a stored 0 means "unset" (100).
const (
	minDesktopAudioVolume = 10
	maxDesktopAudioVolume = 200
)

// clampDesktopAudioVolume brings percent into range, reading 0 (unset)
// as the default 100.
func clampDesktopAudioVolume(percent int) int {
	if percent == 0 {
		return 100
	}
	return max(minDesktopAudioVolume, min(maxDesktopAudioVolume, percent))
}

// defaultEncryptionMode mirrors cfg.DefaultEncryptionMode for
// resolveEncryptionMode (crypto_helpers.go) and account.go's chat-list
// fallback, which have no other path back to the loaded config — same
// reasoning as notifyEnabled above.
var defaultEncryptionMode atomic.Value // string

// omemoTrust mirrors cfg.Trust for the OMEMO trust resolver
// (omemoTrustResolver), the same way.
var omemoTrust atomic.Value // string

func currentOmemoTrust() string {
	policy, _ := omemoTrust.Load().(string)
	if policy == "" {
		return config.TrustBTBV
	}
	return policy
}

func currentDefaultEncryptionMode() string {
	mode, _ := defaultEncryptionMode.Load().(string)
	if mode == "" {
		return config.DefaultEncryptionMode
	}
	return mode
}

// clientFocus mirrors each attached TUI client's window focus and
// currently-open chat (see adapter.SetFocusState), read by
// handleIncomingMessage (events.go) to suppress a desktop notification for a
// message that's already visible on screen. Per client, not one global pair:
// with several TUIs attached, whichever reported last would otherwise speak
// for all of them, and a client quitting would leave its chat looking open
// (silently swallowing that chat's notifications) until the last one detached.
var clientFocus = newFocusRegistry()

// focusState is one client's last reported focus: whether its terminal has OS
// focus, and the focusedChatKey of the chat it has open ("" if none).
type focusState struct {
	focused bool
	chatKey string
}

type focusRegistry struct {
	mu     sync.Mutex
	states map[ipc.ClientID]focusState
}

func newFocusRegistry() *focusRegistry {
	return &focusRegistry{states: make(map[ipc.ClientID]focusState)}
}

// set records a client's state, returning the chat it had before.
func (r *focusRegistry) set(client ipc.ClientID, st focusState) (prevChat string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	prevChat = r.states[client].chatKey
	r.states[client] = st
	return prevChat
}

// forget drops a client's reported state, called as its connection goes
// away, returning the chat it had.
func (r *focusRegistry) forget(client ipc.ClientID) (prevChat string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	prevChat = r.states[client].chatKey
	delete(r.states, client)
	return prevChat
}

// chatVisible reports whether some attached, focused client has the chat
// identified by key on screen right now. An unreported or detached client
// counts for nothing: with nobody watching that chat, a notification is
// exactly what's wanted. Nor does any while kage is locked.
func (r *focusRegistry) chatVisible(key string) bool {
	if key == "" || screenLocked.Load() {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, st := range r.states {
		if st.focused && st.chatKey == key {
			return true
		}
	}
	return false
}

// anyFocused reports whether some attached client's window has focus:
// someone is looking at kage.
func (r *focusRegistry) anyFocused() bool {
	if screenLocked.Load() {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, st := range r.states {
		if st.focused {
			return true
		}
	}
	return false
}

// describe renders the registry for logging.
func (r *focusRegistry) describe() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.states) == 0 {
		return "none"
	}
	parts := make([]string, 0, len(r.states))
	for client, st := range r.states {
		parts = append(parts, fmt.Sprintf("%d:focused=%t,chat=%q", client, st.focused, st.chatKey))
	}
	sort.Strings(parts)
	return strings.Join(parts, " ")
}

// focusedChatKey packs an account JID and chat address into focusState's
// comparison key.
func focusedChatKey(accountJID, chatAddress string) string {
	if chatAddress == "" {
		return ""
	}
	return accountJID + "\x00" + chatAddress
}

// backend implements daemon.Backend: the daemon's real business logic —
// owning storage, every account's xmpp.Client (via adapter), and the ipc
// socket thin TUI clients attach to. daemon.Run constructs one, brings up
// the lock/tray/SIGHUP plumbing, then calls Start.
type backend struct {
	mu      sync.Mutex
	dbConn  *sql.DB
	adapter *adapter
	srv     *ipc.Server
	ln      net.Listener
}

func newBackend() *backend { return &backend{} }

func (b *backend) Start(ctx context.Context, cfg config.Config) {
	startupStart := time.Now()
	applyConfig(cfg)

	if !cfg.GPGDisabled {
		start := time.Now()
		ensureGPGKeys(&cfg)
		slog.Debug("background: ensureGPGKeys done", "elapsed", time.Since(start))
	}

	dbPath, err := config.File("kage.db")
	if err != nil {
		slog.Error("background: resolving db path", "err", err)
		return
	}
	start := time.Now()
	dbConn, queries, err := storage.Open(dbPath)
	if err != nil {
		slog.Error("background: opening storage", "err", err)
		return
	}
	slog.Debug("background: storage opened", "elapsed", time.Since(start))

	if !cfg.GPGDisabled {
		start = time.Now()
		primeGPGAgent(ctx, queries, cfg.Accounts)
		slog.Debug("background: primeGPGAgent done", "elapsed", time.Since(start))
	}

	start = time.Now()
	keys, err := openLocalKey(cfg.Storage, !cfg.KeyringDisabled, queries)
	if err != nil {
		slog.Error("background: deriving local key", "err", err)
		dbConn.Close()
		return
	}
	slog.Debug("background: local key derived", "elapsed", time.Since(start))
	startStorageJob(queries, keys, storagePasswordSaver(cfg.Path, !cfg.KeyringDisabled))

	srv := ipc.NewServer()
	a := &adapter{
		sessions:    make([]*accountSession, len(cfg.Accounts)),
		cfgAccounts: append([]config.Account(nil), cfg.Accounts...),
		cfgPath:     cfg.Path,
		queries:     queries,
		keys:        keys,
		useGPG:      !cfg.GPGDisabled,
		useKeyring:  !cfg.KeyringDisabled,
		srv:         srv,
	}
	srv.OnDisconnect = func(client ipc.ClientID) {
		// This TUI is gone: don't leave notifications suppressed for whatever
		// chat it had open/focused, and don't leave peers seeing a typing
		// indicator it never got around to clearing.
		a.clearTyping(client)
		a.tuiClosed(client)
		a.CancelSignUp(client)
		a.chatFocusChanged(clientFocus.forget(client))
		a.reportActivity()
	}
	a.wipe = a.wipeAndExit
	a.restoreLock(ctx, cfg.State.Locked)
	go a.lockWhenIdle(ctx)
	go a.followProxies(ctx)
	ds := &daemonServer{a: a, srv: srv}

	sockPath, err := config.File("kage.sock")
	if err != nil {
		slog.Error("background: resolving socket path", "err", err)
		dbConn.Close()
		return
	}
	ln, err := ipc.Listen(sockPath)
	if err != nil {
		slog.Error("background: listening on socket", "err", err)
		dbConn.Close()
		return
	}

	b.mu.Lock()
	b.dbConn = dbConn
	b.adapter = a
	b.srv = srv
	b.ln = ln
	b.mu.Unlock()

	go func() {
		if err := srv.Accept(ln, ds.serve); err != nil {
			slog.Debug("background: socket accept loop ended", "err", err)
		}
	}()

	slog.Debug("background: ready to accept connections", "elapsed", time.Since(startupStart))

	go pruneAvatarCache(ctx, queries, cfg.Accounts)
	for i, acct := range cfg.Accounts {
		go connectAndSuperviseAccount(ctx, srv, a, i, acct, queries, keys)
	}
}

// Reload handles a SIGHUP: account add/remove/status changes are already
// applied live by the adapter methods that triggered them (AddAccount,
// RemoveAccount, SetAccountStatus all mutate sessions directly, in-process,
// since the RPC that changed them and the connections themselves now live
// in the same daemon) — this only needs to pick up config-level toggles
// like cfg.NotificationsDisabled.
func (b *backend) Reload(cfg config.Config) { applyConfig(cfg) }

// applyConfig hands cfg's settings to the daemon code that reads them from
// the globals above.
func applyConfig(cfg config.Config) {
	notifyEnabled.Store(!cfg.NotificationsDisabled)
	chatStatesEnabled.Store(!cfg.ChatStatesDisabled)
	autoDownloadEnabled.Store(cfg.AutoDownload != config.AutoDownloadOff)
	autoDownloadAll.Store(cfg.AutoDownload == config.AutoDownloadAll)
	stripPhotoMetadata.Store(!cfg.StripPhotoMetadataDisabled)
	httpAvatarsEnabled.Store(cfg.HTTPAvatars != config.HTTPAvatarsOff)
	httpAvatarsAll.Store(cfg.HTTPAvatars == config.HTTPAvatarsAll)
	autoDownloadMB := cfg.AutoDownloadMaxMB
	if autoDownloadMB <= 0 {
		autoDownloadMB = config.DefaultAutoDownloadMaxMB
	}
	autoDownloadMaxBytes.Store(int64(autoDownloadMB) << 20)
	hiddenChats.replace(cfg.State.HiddenChats)
	pinnedChats.replace(cfg.State.PinnedChats)
	mutedChats.replace(cfg.State.MutedChats)
	localBlocks.replace(cfg.State.LocallyBlockedChats)
	applyVideoQualityFromFile(cfg)
	screenRecorder.Store(int32(call.ScreenRecorderFromString(cfg.ScreenRecorder)))
	// Checked by config.Load already.
	if args, err := cmdline.Parse(cfg.VideoArgs); err == nil {
		videoArgs.Store(&args)
	}
	iceServers.Store(&cfg.ICEServers)
	callRelay.Store(cfg.Relay)
	lockAtStart.Store(cfg.LockAtStart)
	lockAfter.Store(int64(time.Duration(cfg.LockAfterMinutes) * time.Minute))
	setAudioDevices(cfg.State.AudioInput, cfg.State.AudioOutput)
	desktopAudioEnabled.Store(!cfg.State.ScreenShareAudioDisabled)
	desktopAudioVolume.Store(int32(clampDesktopAudioVolume(cfg.State.ScreenShareAudioVolume)))
	defaultEncryptionMode.Store(cfg.DefaultEncryptionMode)
	omemoTrust.Store(cfg.Trust)
}

func (b *backend) Shutdown() {
	b.mu.Lock()
	defer b.mu.Unlock()
	// Calls are hung up properly before anything is torn down - while the
	// connections can still carry the session-terminate (or retract), and
	// attached TUIs can still hear that the call ended. Just dropping the
	// connection leaves the peer ringing, or in a call with nobody on the
	// other end, until their side times out.
	if b.adapter != nil {
		b.adapter.hangupAllCalls(shutdownHangupTimeout)
	}
	if b.ln != nil {
		b.ln.Close()
	}
	if b.srv != nil {
		b.srv.Close()
	}
	if b.adapter != nil {
		b.adapter.mu.Lock()
		// With nothing new sent (the TUIs are gone), what was is confirmed
		// or marked failed, every account at once.
		var wg sync.WaitGroup
		for _, s := range b.adapter.sessions {
			if s != nil {
				wg.Go(func() { s.settle(nil) }) // the TUIs, gone, are told by storage
			}
		}
		wg.Wait()
		for _, s := range b.adapter.sessions {
			if s == nil {
				continue
			}
			if c := s.client.Load(); c != nil {
				c.Close()
			}
		}
		b.adapter.mu.Unlock()
	}
	if b.dbConn != nil {
		b.dbConn.Close()
	}
}
