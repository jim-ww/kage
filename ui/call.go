package ui

import (
	"fmt"
	"github.com/jim-ww/kage/ui/event"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/jim-ww/kage/ui/modal"
)

// callEndedDisplay is how long an ended call stays shown.
const callEndedDisplay = 3 * time.Second

// callUIState is a call as IncomingCallMsg/CallStateMsg report it. gen keeps
// an ended call's delayed clear from clearing the next call.
type callUIState struct {
	accountIdx int
	peer       string // bare JID
	sid        string
	state      string // "proposing", "ringing-remote", "ringing-local", "negotiating", "connected", "ended", "failed"
	reason     string
	gen        int

	muted     bool
	peerMuted bool
	held      bool
	quality   string    // "", "good", "fair", "poor"
	startedAt time.Time // set the first time state becomes "connected"
	ticking   bool      // a callTickMsg chain is redrawing the duration

	video        string // "camera"/"screen" while sending (or about to), else ""
	videoPending bool   // video requested, not flowing yet
	remoteVideo  bool   // the peer is streaming video to us
	viewerOpen   bool   // ...and its window is up

	desktopAudio        bool // other apps' audio is being sent
	desktopAudioEnabled bool // ...whenever the screen is shared
	desktopVolume       int  // ...at this volume, percent

	videoQuality string // picked for our video, see VideoQuality

	sas                string // short authentication string, "" until negotiated
	fingerprintChanged bool   // peer's DTLS fingerprint doesn't match the pinned one
}

// callClearMsg fires callEndedDisplay after a call reaches a terminal state.
// It only takes effect if gen still matches m.call.gen — otherwise a newer
// call already replaced the one this timer was scheduled for.
type callClearMsg struct {
	accountIdx int
	gen        int
}

func callClearTimer(accountIdx, gen int) tea.Cmd {
	return tea.Tick(callEndedDisplay, func(time.Time) tea.Msg {
		return callClearMsg{accountIdx: accountIdx, gen: gen}
	})
}

// callTickMsg redraws a connected call's duration each second. Only one
// chain runs per call (callUIState.ticking); it stops once the call isn't
// connected any more.
type callTickMsg struct {
	sid string
}

func callTick(startedAt time.Time, sid string) tea.Cmd {
	// Land just past the next whole second of the call, so the shown
	// duration changes on time.
	d := time.Second - now().Sub(startedAt)%time.Second + 10*time.Millisecond
	return tea.Tick(d, func(time.Time) tea.Msg { return callTickMsg{sid: sid} })
}

// handleCallTick reschedules the tick while the call it was for is still
// connected, else ends its chain.
func (m Model) handleCallTick(msg callTickMsg) (Model, tea.Cmd) {
	if m.call == nil || m.call.sid != msg.sid || !m.call.ticking {
		return m, nil
	}
	if m.call.state != "connected" || m.call.startedAt.IsZero() {
		m.call.ticking = false
		return m, nil
	}
	return m, callTick(m.call.startedAt, msg.sid)
}

// callInProgress reports whether accountIdx currently has a call that isn't
// idle/terminal — decides whether the call menu offers to place a call or
// acts on the one in progress.
func (m Model) callInProgress() bool {
	return m.call != nil && m.call.state != "ended" && m.call.state != "failed"
}

// handleIncomingCallMsg shows an incoming call, ringing until answered or
// rejected.
func (m Model) handleIncomingCallMsg(msg IncomingCallMsg) (Model, tea.Cmd) {
	if m.call != nil && m.call.accountIdx != msg.AccountIdx && m.callInProgress() {
		// One call bar, a call per account: another account's call is only
		// a notice, or actions would hit the wrong call.
		return m, m.showNotification(fmt.Sprintf("incoming call from %s (another call is in progress)", msg.From))
	}
	gen := 0
	if m.call != nil {
		gen = m.call.gen + 1
	}
	wasActive := m.callBarActive()
	m.call = &callUIState{
		accountIdx: msg.AccountIdx,
		peer:       msg.From,
		sid:        msg.SID,
		state:      "ringing-local",
		gen:        gen,
	}
	if !wasActive {
		m.updateSizes()
	}
	m.refreshContextMenu()
	return m, nil
}

// handleCallStateMsg reacts to every transition of an account's current
// call. On a terminal state ("ended"/"failed") the banner stays up briefly
// (callEndedDisplay) showing Reason, then self-clears via callClearMsg.
func (m Model) handleCallStateMsg(msg CallStateMsg) (Model, tea.Cmd) {
	if m.call != nil && m.call.accountIdx != msg.AccountIdx && m.callInProgress() {
		// As in handleIncomingCallMsg, until the shown call ends.
		return m, nil
	}
	gen := 0
	startedAt := time.Time{}
	ticking := false
	// The same connected call keeps startedAt: "connected" is re-sent with
	// every quality sample.
	if m.call != nil {
		gen = m.call.gen + 1
		if m.call.sid == msg.SID {
			ticking = m.call.ticking
		}
		if m.call.sid == msg.SID && !m.call.startedAt.IsZero() {
			startedAt = m.call.startedAt
			gen = m.call.gen // same logical call state stream, not a new call
		}
	}
	if !msg.StartedAt.IsZero() {
		startedAt = msg.StartedAt
	} else if msg.State == "connected" && startedAt.IsZero() {
		startedAt = now()
	}
	wasActive := m.callBarActive()
	m.call = &callUIState{
		accountIdx: msg.AccountIdx,
		peer:       msg.Peer,
		sid:        msg.SID,
		state:      msg.State,
		reason:     msg.Reason,
		gen:        gen,
		muted:      msg.Muted,
		peerMuted:  msg.PeerMuted,
		held:       msg.Held,
		quality:    msg.Quality,
		startedAt:  startedAt,
		ticking:    ticking,

		video:        msg.Video,
		videoPending: msg.VideoPending,
		remoteVideo:  msg.RemoteVideo,
		viewerOpen:   msg.ViewerOpen,

		desktopAudio:        msg.DesktopAudio,
		desktopAudioEnabled: msg.DesktopAudioEnabled,
		desktopVolume:       desktopVolumeOrDefault(msg.DesktopAudioVolume),

		videoQuality: msg.VideoQuality,

		sas:                msg.SAS,
		fingerprintChanged: msg.FingerprintChanged,
	}
	if !wasActive {
		m.updateSizes()
	}
	m.refreshContextMenu()
	m.refreshDesktopVolume()
	var notice tea.Cmd
	if msg.Notice != "" {
		notice = m.showNotification(msg.Notice)
	}
	if msg.State == "ended" || msg.State == "failed" {
		return m, tea.Batch(notice, callClearTimer(msg.AccountIdx, gen))
	}
	if msg.State == "connected" && !m.call.ticking && !startedAt.IsZero() {
		m.call.ticking = true
		return m, tea.Batch(notice, callTick(startedAt, msg.SID))
	}
	return m, notice
}

// callBarActive reports whether the call bar takes a row: while a call, ended
// ones included, shows.
func (m Model) callBarActive() bool {
	return m.call != nil
}

// callPeerName is how the call's peer is shown: the chat's name if the
// call's account has a chat with them, else their bare JID.
func (m Model) callPeerName() string {
	if m.call == nil {
		return ""
	}
	if m.call.accountIdx == m.currentAccount {
		if idx := m.chatIndexByAddress(m.call.accountIdx, m.call.peer); idx >= 0 {
			if chat, ok := m.chats.Items()[idx].(Chat); ok && chat.Name != "" {
				return chat.Name
			}
		}
	}
	return m.call.peer
}

// callStatus is the call bar's status text: who, how long, and everything
// worth knowing about the call right now, most important first so a narrow
// terminal truncates the least important. "" when there's no call.
func (m Model) callStatus() string {
	c := m.call
	if c == nil {
		return ""
	}
	who := m.callPeerName()
	var parts []string
	switch c.state {
	case "ringing-local":
		parts = append(parts, "📞 "+who+" is calling")
	case "proposing", "ringing-remote":
		parts = append(parts, "📞 calling "+who+"…")
	case "negotiating":
		parts = append(parts, "📞 connecting to "+who+"…")
	case "connected":
		dur := "00:00"
		if !c.startedAt.IsZero() {
			dur = formatCallDuration(now().Sub(c.startedAt))
		}
		parts = append(parts, "📞 "+who, dur)
	case "ended", "failed":
		text := "📞 call " + c.state
		if c.reason != "" {
			text += ": " + c.reason
		}
		return text
	default:
		return ""
	}
	if c.fingerprintChanged {
		// Loud and early, so truncation never hides it - this is the
		// automatic half of the MITM mitigation (TOFU), worth noticing even
		// by someone who never checks the SAS.
		parts = append(parts, "⚠ peer's call key changed since last time!")
	}
	if c.state == "connected" {
		// Mic and what we're sending are the call bar's buttons, not text.
		if c.held {
			parts = append(parts, "on hold")
		}
		if c.peerMuted {
			parts = append(parts, "they muted")
		}
		if c.remoteVideo && !c.viewerOpen {
			parts = append(parts, "their video hidden")
		} else if c.remoteVideo {
			parts = append(parts, "their video")
		}
		switch c.quality {
		case "fair":
			parts = append(parts, "weak connection")
		case "poor":
			parts = append(parts, "poor connection")
		}
	}
	if c.sas != "" {
		parts = append(parts, "🔑 "+c.sas)
	}
	return strings.Join(parts, " · ")
}

// The call menu's shortcut letters - one per action, the same in every
// state, and shared with the call bar's buttons, which show them.
const (
	callKeyVoice   = 'v'
	callKeyCamera  = 'c'
	callKeyScreen  = 's'
	callKeyAnswer  = 'y'
	callKeyReject  = 'n'
	callKeyMute    = 'm'
	callKeyDesktop = 'a'
	callKeyVolume  = 'v'
	callKeyVideo   = 'o'
	callKeyQuality = 'q'
	callKeyDevices = 'd'
	callKeyHangup  = 'h'
	callKeyKeypad  = 'k'
)

// callBarButton is one clickable action on the call bar. priority decides
// which buttons survive a narrow terminal: lowest go first.
type callBarButton struct {
	zone     string
	label    string
	priority int
	run      func(m *Model) tea.Cmd
}

// callBarButtons is the call bar's buttons, for drawing and hit-testing
// alike. Each shows a status and the keys doing the same.
func (m Model) callBarButtons() []callBarButton {
	c := m.call
	if c == nil {
		return nil
	}
	menuKey := caretKey(shortestKey(m.keys.CallMenu))
	keyed := func(key rune, text string) string { return menuKey + " " + string(key) + " " + text }
	menu := callBarButton{zone: zoneCallMenu, label: menuKey + " menu", priority: 100, run: (*Model).openCallMenu}
	hangup := callBarButton{zone: zoneCallHangup, label: keyed(callKeyHangup, "hang up"), priority: 90, run: (*Model).hangupCurrentCall}
	switch c.state {
	case "ringing-local":
		return []callBarButton{
			{zone: zoneCallAnswer, label: keyed(callKeyAnswer, "answer"), priority: 95, run: (*Model).answerRingingCall},
			{zone: zoneCallReject, label: keyed(callKeyReject, "reject"), priority: 94, run: (*Model).rejectRingingCall},
			menu,
		}
	case "proposing", "ringing-remote", "negotiating":
		return []callBarButton{hangup, menu}
	case "connected":
	default:
		return nil
	}

	mic := keyed(callKeyMute, "🎤 on")
	if c.muted {
		mic = keyed(callKeyMute, "🔇 muted")
	}
	buttons := []callBarButton{{zone: zoneCallMute, label: mic, priority: 80, run: (*Model).toggleMuteCall}}
	starting := ""
	if c.videoPending {
		starting = " starting…"
	}
	switch c.video {
	case "screen":
		buttons = append(buttons, callBarButton{zone: zoneCallStopScreen, label: keyed(callKeyScreen, "🖥 sharing"+starting+" ✕"), priority: 70,
			run: func(m *Model) tea.Cmd { return m.stopSendingVideo(false) }})
		audio := keyed(callKeyVolume, "🔇 no desktop audio")
		if c.desktopAudioEnabled {
			audio = keyed(callKeyVolume, fmt.Sprintf("🔊 %d%%", c.desktopVolume))
		}
		buttons = append(buttons, callBarButton{zone: zoneCallDesktopAudio, label: audio, priority: 60, run: (*Model).openDesktopVolume})
	case "camera":
		buttons = append(buttons, callBarButton{zone: zoneCallStopCamera, label: keyed(callKeyCamera, "📷 on"+starting+" ✕"), priority: 70,
			run: func(m *Model) tea.Cmd { return m.stopSendingVideo(true) }})
	}
	return append(buttons, hangup, menu)
}

// fitCallBarButtons drops the lowest-priority buttons until what's left,
// rendered by width, fits in room - the menu, which reaches everything the
// others do, goes last.
func fitCallBarButtons(buttons []callBarButton, room int, width func([]callBarButton) int) []callBarButton {
	for len(buttons) > 0 && width(buttons) > room {
		low := 0
		for i, b := range buttons {
			if b.priority < buttons[low].priority {
				low = i
			}
		}
		buttons = append(buttons[:low:low], buttons[low+1:]...)
	}
	return buttons
}

// formatCallDuration renders d as mm:ss — calls in this slice are never
// long enough to need an hours field.
func formatCallDuration(d time.Duration) string {
	total := int(d.Seconds())
	if total < 0 {
		total = 0
	}
	return fmt.Sprintf("%02d:%02d", total/60, total%60)
}

// openCallMenu opens the call menu, which has every call action and follows
// the call's state while open (see contextMenuBody.refresh).
func (m *Model) openCallMenu() tea.Cmd {
	if top := m.modals.Top(); top != nil {
		if body, ok := top.Body.(*contextMenuBody); ok && body.call {
			// Its key again closes it, as esc does.
			return m.modals.Close()
		}
	}
	title, items := m.callMenuItems()
	if len(items) == 0 {
		return m.showNotification("no chat selected")
	}
	body := m.openContextMenu(title, items)
	body.refresh, body.call = (*Model).callMenuItems, true
	return nil
}

// callBarInput handles the call bar's key and clicks while a screen, menu or
// prompt is open: the bar stays on screen with its keys showing, and every
// other input goes to what's open.
func (m *Model) callBarInput(msg tea.Msg) (tea.Cmd, bool) {
	if !m.callBarActive() || !m.modals.Open() {
		return nil, false
	}
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		if matchesKey(msg, m.keys.CallMenu) {
			return m.openCallMenu(), true
		}
	case event.MouseClick:
		if msg.Button != event.MouseLeft {
			return nil, false
		}
		for _, b := range m.callBarButtons() {
			if m.zone.Get(b.zone).InBounds(msg) {
				return b.run(m), true
			}
		}
	}
	return nil, false
}

// callMenuItems is the call menu for the call's state, or for calling the
// selected chat. An action keeps its letter in every state.
func (m *Model) callMenuItems() (string, []contextMenuItem) {
	ctrl := m.daemon
	if ctrl == nil {
		return "", nil
	}
	var devices []contextMenuItem
	devices = []contextMenuItem{{label: "Audio devices", key: callKeyDevices, run: (*Model).requestAudioDevices}}
	c := m.call
	if c == nil || !m.callInProgress() {
		chat, ok := m.currentChat()
		if !ok || chat.Address == "" || chat.InRoom() || (m.selectedView != viewChat && m.selectedView != viewChats) {
			return "Calls", devices
		}
		accountIdx, to := m.currentAccount, chat.Address
		name := chat.Name
		if name == "" {
			name = to
		}
		return "Call " + name, append([]contextMenuItem{
			{label: "Voice call", key: callKeyVoice, run: func(*Model) tea.Cmd {
				return func() tea.Msg { return ctrl.CallAction(accountIdx, CallStart{To: to}) }
			}},
			{label: "Video call", key: callKeyCamera, run: func(*Model) tea.Cmd {
				return func() tea.Msg { return ctrl.CallAction(accountIdx, CallStart{To: to, Video: true, UseCamera: true}) }
			}},
			{label: "Call and share screen", key: callKeyScreen, run: func(*Model) tea.Cmd {
				return func() tea.Msg { return ctrl.CallAction(accountIdx, CallStart{To: to, Video: true}) }
			}},
		}, devices...)
	}

	who := m.callPeerName()
	hangup := contextMenuItem{label: "Hang up", key: callKeyHangup, run: (*Model).hangupCurrentCall}
	switch c.state {
	case "ringing-local":
		return who + " is calling", append([]contextMenuItem{
			{label: "Answer", key: callKeyAnswer, run: (*Model).answerRingingCall},
			{label: "Reject", key: callKeyReject, run: (*Model).rejectRingingCall},
		}, devices...)
	case "connected":
	default:
		return "Calling " + who, append([]contextMenuItem{hangup}, devices...)
	}

	mute := "Mute"
	if c.muted {
		mute = "Unmute"
	}
	items := []contextMenuItem{{label: mute, key: callKeyMute, run: (*Model).toggleMuteCall}}
	items = append(items,
		videoMenuItem(c.video, "camera", "Start camera", "Stop camera", "Switch to camera", callKeyCamera),
		videoMenuItem(c.video, "screen", "Share screen", "Stop sharing screen", "Switch to screen", callKeyScreen),
	)
	if c.video == "screen" {
		label := "Share desktop audio"
		if c.desktopAudioEnabled {
			label = "Stop desktop audio"
		}
		items = append(items, contextMenuItem{label: label, key: callKeyDesktop, run: (*Model).toggleDesktopAudio}, contextMenuItem{label: fmt.Sprintf("Desktop audio volume (%d%%)", c.desktopVolume), key: callKeyVolume, run: (*Model).openDesktopVolume})
	}
	items = append(items, contextMenuItem{label: "Video quality (" + videoQualityLabel(c.videoQuality) + ")", key: callKeyQuality, run: (*Model).openVideoQualityPicker})
	items = append(items, contextMenuItem{label: "Keypad tones", key: callKeyKeypad, run: (*Model).openKeypadPrompt})
	if c.remoteVideo && !c.viewerOpen {
		items = append(items, contextMenuItem{label: "Show their video", key: callKeyVideo, run: func(m *Model) tea.Cmd {
			return m.callCmd(CallReopenVideo{})
		}})
	}
	items = append(items, devices...)
	return "Call with " + who, append(items, hangup)
}

// requestAudioDevices asks for the device listing the "Audio devices" menu
// is built from - enumerating devices is a round trip to the daemon's audio
// backend, so the menu opens once handleAudioDevicesMsg has the answer.
func (m *Model) requestAudioDevices() tea.Cmd {
	m.audioDevicesPending = true
	ctrl := m.daemon
	return ctrl.ListAudioDevices
}

// handleAudioDevicesMsg opens the "Audio devices" menu from a listing
// requestAudioDevices asked for: the microphone and speaker in use, each
// opening a picker of every device that kind.
func (m *Model) handleAudioDevicesMsg(msg AudioDevicesMsg) tea.Cmd {
	if !m.audioDevicesPending {
		return nil
	}
	m.audioDevicesPending = false
	if msg.Err != nil {
		return m.showNotification("audio devices: " + msg.Err.Error())
	}
	m.openContextMenu("Audio devices", []contextMenuItem{
		{label: "Microphone: " + audioDeviceLabel(msg.Input), key: 'm', run: func(m *Model) tea.Cmd {
			m.openAudioDevicePicker("Microphone", false, msg.Inputs, msg.Input)
			return nil
		}},
		{label: "Speaker: " + audioDeviceLabel(msg.Output), key: 's', run: func(m *Model) tea.Cmd {
			m.openAudioDevicePicker("Speaker", true, msg.Outputs, msg.Output)
			return nil
		}},
	})
	return nil
}

// openAudioDevicePicker lists the system default and every device, the
// current one checked, listed even when unplugged.
func (m *Model) openAudioDevicePicker(title string, output bool, devices []AudioDevice, current string) {
	ctrl := m.daemon
	pick := func(label, name string) contextMenuItem {
		label = audioDeviceLabel(label)
		if name == current {
			label = "✓ " + label
		}
		return contextMenuItem{label: label, run: func(*Model) tea.Cmd {
			return saveStateCmd(ctrl, AudioDeviceChoice{Output: output, Name: name}, "audio device")
		}}
	}
	items := []contextMenuItem{pick("System default", "")}
	found := current == ""
	for _, d := range devices {
		items = append(items, pick(d.Name, d.Name))
		found = found || d.Name == current
	}
	if !found {
		items = append(items, pick(current+" (not connected)", current))
	}
	m.openContextMenu(title, items)
}

// audioDeviceLabel is how a device name is shown: as is, but with its
// whitespace collapsed - ALSA's names span several lines and carry tabs,
// which would break the menu's layout.
func audioDeviceLabel(name string) string {
	if name == "" {
		return "System default"
	}
	return strings.Join(strings.Fields(name), " ")
}

// videoMenuItem starts, stops or switches to a video source.
func videoMenuItem(current, source, start, stop, switchTo string, key rune) contextMenuItem {
	useCamera := source == "camera"
	label, sharing := start, true
	switch current {
	case source:
		label, sharing = stop, false
	case "":
	default:
		label = switchTo
	}
	return contextMenuItem{label: label, key: key, run: func(m *Model) tea.Cmd {
		return m.callCmd(CallShareVideo{Sharing: sharing, UseCamera: useCamera})
	}}
}

// The call menu's and call bar's actions, no-ops without a call.

// openKeypadPrompt asks for keypad tones to send, for a phone menu the call
// reaches through a gateway.
func (m *Model) openKeypadPrompt() tea.Cmd {
	return m.openModal(&modal.Modal[*Model]{
		Title: "Keypad tones",
		Body:  m.newInput("", "0-9 * # A-D", "Tones: ", "send"),
		OnSubmit: func(m *Model, v any) tea.Cmd {
			if digits := strings.TrimSpace(v.(string)); digits != "" {
				return m.callCmd(CallDTMF{Digits: digits})
			}
			return nil
		},
	})
}

func (m *Model) answerRingingCall() tea.Cmd { return m.callCmd(CallAnswer{}) }
func (m *Model) rejectRingingCall() tea.Cmd { return m.callCmd(CallReject{}) }
func (m *Model) hangupCurrentCall() tea.Cmd { return m.callCmd(CallHangup{}) }

// stopSendingVideo stops sending our camera (or screen) on the current call.
func (m *Model) stopSendingVideo(camera bool) tea.Cmd {
	return m.callCmd(CallShareVideo{UseCamera: camera})
}

// videoQualities are the video qualities, lowest first.
var videoQualities = []string{"very_low", "low", "medium", "high"}

// videoQualityKeys are the video quality picker's keys.
var videoQualityKeys = map[string]rune{"very_low": 'v', "low": 'l', "medium": 'm', "high": 'h'}

// videoQualityLabel is how a video quality is shown.
func videoQualityLabel(q string) string {
	switch q {
	case "very_low":
		return "very low"
	case "":
		return "medium"
	}
	return q
}

// openVideoQualityPicker picks the quality our camera and screen are sent
// at, the current one checked.
func (m *Model) openVideoQualityPicker() tea.Cmd {
	if m.call == nil {
		return nil
	}
	ctrl, current := m.daemon, m.call.videoQuality
	if current == "" {
		current = "medium"
	}
	items := make([]contextMenuItem, 0, len(videoQualities))
	for _, q := range videoQualities {
		label := videoQualityLabel(q)
		if q == current {
			label = "✓ " + label
		}
		items = append(items, contextMenuItem{label: label, key: videoQualityKeys[q], run: func(*Model) tea.Cmd {
			return saveStateCmd(ctrl, VideoQuality(q), "video quality")
		}})
	}
	m.openContextMenu("Video quality", items)
	return nil
}

// toggleDesktopAudio flips whether sharing the screen also sends desktop
// audio.
func (m *Model) toggleDesktopAudio() tea.Cmd {
	if m.call == nil {
		return nil
	}
	return saveStateCmd(m.daemon, DesktopAudio(!m.call.desktopAudioEnabled), "desktop audio")
}

// toggleMuteCall flips the mic mute on the current (connected) call.
func (m *Model) toggleMuteCall() tea.Cmd {
	if m.call == nil {
		return nil
	}
	return m.callCmd(CallMute{Muted: !m.call.muted})
}

// callCmd does action to the current call, if any.
func (m *Model) callCmd(action CallAction) tea.Cmd {
	if m.call == nil {
		return nil
	}
	ctrl, accountIdx := m.daemon, m.call.accountIdx
	return func() tea.Msg { return ctrl.CallAction(accountIdx, action) }
}
