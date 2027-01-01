package ui

import (
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jim-ww/kage/ui/event"

	"github.com/jim-ww/kage/ui/keyname"
	"github.com/jim-ww/kage/ui/rowlist"
)

// pasteAsFileThreshold is the length above which the paste key attaches the
// clipboard's text as a file: long text (logs, code, config dumps) is
// unwieldy in a message.
const pasteAsFileThreshold = 1000

// maxTypedPaste is the length above which even a plain-text paste is
// attached as a file: servers refuse stanzas much larger.
const maxTypedPaste = 32 << 10

// pasteLooksBinary reports whether pasted content is raw binary data rather
// than text — e.g. a "copy image" from a browser landing in the terminal's
// paste buffer as literal image bytes instead of a file path. Regardless of
// length, that's never useful typed into the compose box as text.
func pasteLooksBinary(content string) bool {
	if !utf8.ValidString(content) {
		return true
	}
	return strings.ContainsRune(content, 0)
}

// pasteFileExtension sniffs content to pick a file extension for a pasted
// binary blob, falling back to .bin when the type can't be identified (or
// isn't registered with a known extension) so the file still opens somehow.
func pasteFileExtension(content string) string {
	mimeType := http.DetectContentType([]byte(content))
	if exts, err := mime.ExtensionsByType(mimeType); err == nil && len(exts) > 0 {
		return exts[0]
	}
	return ".bin"
}

// writePasteAsFile saves pasted content to a temp file so it can be staged
// as an attachment the same way a picked/dropped file is. The name is
// timestamped so repeated large pastes in one session don't collide; binary
// pastes (e.g. a copied image) get a sniffed extension instead of .txt so
// the resulting attachment opens in the right viewer.
func writePasteAsFile(content string) (string, error) {
	ext := ".txt"
	if pasteLooksBinary(content) {
		ext = pasteFileExtension(content)
	}
	path := filepath.Join(os.TempDir(), "kage-paste-"+time.Now().Format("20060102-150405.000")+ext)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		return "", err
	}
	return path, nil
}

// droppedFilePaths recognizes bracketed-paste content that is actually one
// or more dragged-and-dropped files rather than typed/pasted text: terminals
// deliver a drop as the file's absolute path (some as a file:// URI); a
// multi-file drop is delivered either as one path per line, or as several
// paths space-separated (quoted individually if they contain spaces) on a
// single line, depending on the terminal. Content that doesn't fully resolve
// to existing regular files is left alone so it reaches the compose input as
// normal paste text.
func droppedFilePaths(content string) ([]string, bool) {
	content = strings.TrimSpace(content)
	if content == "" {
		return nil, false
	}
	if !strings.ContainsAny(content, "\n\r") {
		if path, ok := resolveDroppedPath(content); ok {
			return []string{path}, true
		}
		return resolveDroppedPaths(splitQuotedTokens(content))
	}
	return resolveDroppedPaths(strings.Split(content, "\n"))
}

// resolveDroppedPaths resolves every token to an existing regular file,
// failing the whole batch (rather than a partial one) if any token doesn't
// resolve.
func resolveDroppedPaths(tokens []string) ([]string, bool) {
	paths := make([]string, 0, len(tokens))
	for _, t := range tokens {
		t = strings.TrimSpace(strings.TrimRight(t, "\r"))
		if t == "" {
			continue
		}
		path, ok := resolveDroppedPath(t)
		if !ok {
			return nil, false
		}
		paths = append(paths, path)
	}
	if len(paths) == 0 {
		return nil, false
	}
	return paths, true
}

// resolveDroppedPath resolves a single bracketed-paste token to an existing
// regular file's path, or reports false if it isn't one.
func resolveDroppedPath(content string) (string, bool) {
	path := content
	if u, err := url.Parse(content); err == nil && u.Scheme == "file" && u.Path != "" {
		path = u.Path
	}
	path = strings.Trim(path, `"'`)
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return "", false
	}
	return path, true
}

// splitQuotedTokens splits a single-line paste on whitespace, treating a
// '"'- or '\”-quoted run as one token — the shape some terminals use to
// deliver several dropped file paths (individually quoted if they contain
// spaces) on one line.
func splitQuotedTokens(s string) []string {
	var tokens []string
	var cur strings.Builder
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			} else {
				cur.WriteByte(c)
			}
		case c == '"' || c == '\'':
			quote = c
		case c == ' ':
			if cur.Len() > 0 {
				tokens = append(tokens, cur.String())
				cur.Reset()
			}
		default:
			cur.WriteByte(c)
		}
	}
	if cur.Len() > 0 {
		tokens = append(tokens, cur.String())
	}
	return tokens
}

// isActivityMsg reports whether msg represents real keyboard/mouse input,
// as opposed to a tick, an IPC event, or anything else the program can
// receive with nobody actually at the keyboard — see Model.idle.
func isActivityMsg(msg Msg) bool {
	switch msg.(type) {
	case keyname.Key, event.MouseClick, event.MouseWheel, event.MouseMotion, event.MouseRelease, FocusMsg:
		return true
	default:
		return false
	}
}

// normalizeKey drops shift from backspace: terminals with the kitty keyboard
// protocol report it as "shift+backspace", which no text input binds, so
// erasing stopped working while shift was held.
func normalizeKey(msg Msg) Msg {
	if k, ok := msg.(keyname.Key); ok && k.Code == keyname.KeyBackspace && k.Mod&keyname.ModShift != 0 {
		k.Mod &^= keyname.ModShift
		return k
	}
	return msg
}

// Updated is what Update hands back: the next Model, which callers
// type-assert.
type Updated = any

// Update acts on msg, returning the next Model and the work it starts.
func (m Model) Update(msg Msg) (retModel Updated, retCmd Cmd) {
	defer logSlowFrame("update", msg, time.Now())
	// Captured before the idle bookkeeping below, which mutates m.idle. The
	// state reported to the daemon is focused && !idle, so reading "old"
	// after that mutation made every idle transition compare equal to itself
	// and never get reported at all - leaving the idle fallback, the only
	// thing covering terminals that don't send focus events (plain tmux
	// among them), completely dead. The daemon then believed the open chat
	// was on screen forever and suppressed its notifications.
	oldFocused := m.looking()
	oldAccountJID, oldChatAddress := m.activeChatKey()

	if im, ok := msg.(idleMsg); ok {
		m.idleArmed = false
		if left := notifyIdleTimeout - im.at.Sub(m.lastActivity); left > 0 {
			m.idleArmed = true
			defer func() {
				retCmd = Batch(retCmd, idleTimer(left))
			}()
		} else {
			m.idle = true
		}
	} else if isActivityMsg(msg) {
		m.idle = false
		// Typing or clicking here means the terminal has focus, whatever
		// the last focus event said: a focus-in can go missing (tmux
		// switching panes or sessions, a terminal that only reports the
		// blur), which left messages counted unread mid-conversation.
		switch msg.(type) {
		case keyname.Key, event.MouseClick:
			m.focused = true
		}
		if _, ok := msg.(keyname.Key); ok {
			m.lastKey = time.Now()
		}
		m.lastActivity = time.Now()
		if m.reportInput && m.lock == nil && time.Since(m.inputReported) >= inputReportEvery {
			m.inputReported = m.lastActivity
			d := m.daemon
			defer func() {
				retCmd = Batch(retCmd, func() Msg { d.ReportInput(); return nil })
			}()
		}
		if !m.idleArmed {
			m.idleArmed = true
			defer func() {
				retCmd = Batch(retCmd, idleTimer(notifyIdleTimeout))
			}()
		}
	}

	switch msg := msg.(type) {
	case avatarFrameMsg:
		m.avatarTicking = false
	case gifFrameMsg:
		m.gifTicking = false
	case gifDecodedMsg:
		m.applyGIFDecoded(msg)
	}
	// After every update: what's on screen (and so which avatars play) may
	// have changed.
	defer func() {
		rm, ok := retModel.(Model)
		if !ok {
			return
		}
		if cmd := rm.animateAvatars(); cmd != nil {
			retModel, retCmd = rm, Batch(retCmd, cmd)
		}
	}()
	// Likewise the selected message, and so whether a GIF plays.
	defer func() {
		if rm, ok := retModel.(Model); ok {
			cmd := rm.animateGIF()
			retModel, retCmd = rm, Batch(retCmd, cmd)
		}
	}()

	defer func() {
		rm, ok := retModel.(Model)
		if !ok {
			return
		}
		newFocused := rm.looking()
		newAccountJID, newChatAddress := rm.activeChatKey()
		if newFocused == oldFocused && newAccountJID == oldAccountJID && newChatAddress == oldChatAddress {
			return
		}
		// The chat on screen is being read from now on, however that came
		// about (focus or input returning, the pointer moving into the chat
		// pane, ...): messages that arrived meanwhile counted as unread.
		// Only once counted here: the daemon pushes every count (and
		// opening a chat resets on its own).
		if chat, ok := rm.currentChat(); ok && newFocused && newChatAddress != "" && chat.Unread > 0 {
			retCmd = Batch(retCmd, rm.readOpenChat())
			retModel = rm
		}
		slog.Debug("ui: focus state changed, reporting to daemon", "oldFocused", oldFocused, "newFocused", newFocused, "accountJID", newAccountJID, "chatAddress", newChatAddress)
		retCmd = Batch(retCmd, rm.focusReport.report(rm.daemon, newAccountJID, newChatAddress, newFocused))
	}()

	// The settings screen shows what's set now, whatever changed it, and
	// the chat list fits under the account bar, which grows a row while
	// the account isn't connected.
	defer func() {
		rm, ok := retModel.(Model)
		if !ok {
			return
		}
		if rm.modals.Open() {
			rm.refreshSettings()
			rm.sizeModals()
			retModel = rm
		}
		if rm.width > 0 && rm.chats != nil && rm.input != nil && rm.chats.Height() != rm.chatListHeight() {
			rm.updateSizes()
			retModel = rm
		}
	}()

	// Renders during this Update queue the media previews they found
	// missing; see lookupMediaThumb.
	defer func() { retCmd = Batch(retCmd, takeMediaThumbRequests()) }()
	// The avatars on screen, at full size for pixels: asked for here,
	// since they're drawn after Update, when nothing's left to run the
	// decode.
	defer func() {
		if rm, ok := retModel.(Model); ok && sixelOn.Load() {
			for _, address := range rm.overlayAvatars() {
				requestAvatarFile(address)
			}
		}
	}()

	msg = normalizeKey(msg)
	if m.lock != nil {
		cmd, handled := m.updateLock(msg)
		if handled {
			return m, cmd
		}
		defer func() { retCmd = Batch(retCmd, cmd) }()
	} else if m.isLockKey(msg) {
		return m, m.lockNow()
	}
	if mouse, ok := msg.(event.MouseMsg); ok && m.hover != nil {
		// Over a modal too, for what's under it once it closes.
		m.hover.x, m.hover.y = mouse.Mouse().X, mouse.Mouse().Y
	}
	if cmd, ok := m.callBarInput(msg); ok {
		return m, cmd
	}
	var modalCmd Cmd
	if m.modals.Open() {
		// The top modal takes all input; everything else still reaches the
		// rest of the app below.
		var consumed bool
		if modalCmd, consumed = m.modals.Update(&m, msg); consumed {
			return m, modalCmd
		}
	}
	if modalCmd != nil {
		defer func() { retCmd = Batch(retCmd, modalCmd) }()
	}

	if model, cmd, handled := m.handleEventMsg(msg); handled {
		return model, cmd
	}

	var cmds []Cmd

	if keyMsg, ok := msg.(keyname.Key); ok {
		if model, cmd, handled := m.updateKeyMsg(keyMsg); handled {
			return model, cmd
		}
	}

	// Dragging a file onto most terminal emulators isn't a distinct
	// input event — the terminal just bracketed-pastes the dropped
	// file's absolute path(s) as text. Treat a paste that resolves entirely
	// to existing files, rather than typed/pasted prose, as a drop and stage
	// them as pending attachments of the open chat, wherever focus is.
	if pasteMsg, ok := msg.(event.Paste); ok && m.currentChatIndex() >= 0 &&
		!(m.selectedView == viewChats && m.chats.FilterState() == rowlist.Filtering) {
		if paths, ok := droppedFilePaths(pasteMsg.Content); ok {
			var cmd Cmd
			if m.selectedView != viewChat {
				cmd = m.enterChatPane()
			}
			for _, path := range paths {
				m.stageAttachment(path)
			}
			return m, cmd
		}
	}

	// Route remaining events to the focused component.
	var cmd Cmd
	switch m.selectedView {
	case viewAccounts:
		// Account focus is handled by global keys only.
	case viewChats:
		// Not filtering here (see updateKeyMsg), so no text is typed: the
		// list's own bindings (j/k, /, ...) match by physical key.
		listMsg := msg
		if k, ok := msg.(keyname.Key); ok {
			if p, ok := keyname.Physical(k); ok {
				listMsg = p
			}
		}
		cmds = append(cmds, m.updateChatList(listMsg))
	case viewChat:
		if pasteMsg, ok := msg.(event.Paste); ok {
			// The terminal's paste key with no text on the clipboard:
			// there may be an image.
			if pasteMsg.Content == "" && m.currentChatIndex() >= 0 {
				return m, pasteClipboardImage
			}
			// Text is typed in, however long (the paste key makes long
			// text a file itself, see pasteClipboard), unless it's more
			// than a message can carry. Binary content (e.g. an image
			// copied in a browser landing here as raw bytes) is staged
			// as an attachment.
			if pasteLooksBinary(pasteMsg.Content) || len(pasteMsg.Content) > maxTypedPaste {
				if path, err := writePasteAsFile(pasteMsg.Content); err == nil {
					m.stageAttachment(path)
					return m, nil
				}
			}
		}

		oldValue := m.composeValue()
		wasMultiline := m.composeMultiline()
		beforeLine, beforeCol := m.input.Line(), m.input.Column()
		isDownKey := false
		if keyMsg, ok := msg.(keyname.Key); ok {
			isDownKey = keyMsg.String() == "down"
		}
		completed := false
		if keyMsg, ok := msg.(keyname.Key); ok {
			if completed = keyMsg.String() == "tab" && m.completeNick(); !completed {
				m.nickCompletion = nil
			}
		}
		if !completed {
			*m.input, cmd = m.input.Update(termTextInput(msg))
			cmds = append(cmds, cmd)
		}
		if wasMultiline && isDownKey && m.composeValue() == oldValue &&
			m.input.Line() == beforeLine && m.input.Column() == beforeCol {
			m.fixStuckComposeCursorDown()
		}
		if m.composeValue() != oldValue {
			// The textarea grows/shrinks with content (DynamicHeight), which
			// shifts inputAreaHeight() — the viewport must be resized in
			// lockstep or it'll under/overlap the compose box by however
			// many rows just changed.
			wasAtBottom := m.viewport.AtBottom()
			m.updateSizes()
			// SetHeight (inside updateSizes) only stores the new height —
			// it doesn't touch YOffset. If the input just grew and shrank
			// the viewport while the user was pinned to the bottom, the
			// stale offset now sits above the new bottom, scrolling the
			// most recent messages out of view behind the taller compose
			// box. Re-pin only if they were already at the bottom, so
			// scrolling up to read history while typing isn't disturbed.
			if wasAtBottom {
				m.viewport.GotoBottom()
			}
		}
		if m.composeValue() != oldValue {
			m.pushDraftSnapshot(m.composeValue())
			// Editing/reacting content isn't a new-message draft — don't let
			// the debounce timer overwrite the chat's real stored Draft with
			// it (see stashDraftForCompose/restoreStashedDraft instead).
			if m.editingMsg.empty() {
				if chat, ok := m.currentChat(); ok && chat.Address != "" {
					m.draftSaveGen++
					cmds = append(cmds, draftSaveTimer(m.currentAccount, chat.Address, m.draftSaveGen))
				}
			}
		}
		cmds = append(cmds, m.notifyTypingChanged(oldValue))
	}

	return m, Batch(cmds...)
}

// notifyTypingChanged reacts to a keystroke in the compose input by sending
// a XEP-0085 chat-state update when needed, and returns a cmd that arms (or
// re-arms) the pause timeout — see typingPauseTimer.
//
//   - Input went from empty to non-empty, or we'd paused or stopped: send
//     "composing" and start the pause timer.
//   - Input is still non-empty and we're already marked composing to this
//     chat: no new stanza (a held-down key shouldn't resend "composing"
//     every tick) — just re-arm the pause timer so it doesn't fire early.
//   - Input went empty: send "stopped" and don't arm a timer.
//   - The pause timer fired: send "paused" (typingPauseMsg).
func (m *Model) notifyTypingChanged(oldValue string) Cmd {
	chat, ok := m.currentChat()
	if !ok || chat.Address == "" {
		return nil
	}
	newValue := m.composeValue()
	if newValue == oldValue {
		return nil
	}

	// Even when we didn't tell it composing: the chat may still be paused
	// from before; the daemon sends nothing it was told already.
	if newValue == "" {
		return m.setTyping(chat.Address, TypingStopped)
	}

	var told Cmd
	if m.typingActiveTo != chat.Address || m.typingPaused {
		told = m.setTyping(chat.Address, TypingComposing)
	}
	m.typingGen++
	return Batch(told, typingPauseTimer(chat.Address, m.typingGen))
}

// setTyping notes typing in to and queues telling the daemon, in order with
// the chat's messages: a "composing" after the message would have the peer
// wait for another. It's told whether or not the returned cmd is run, which
// only reports a "composing" that failed.
func (m *Model) setTyping(to string, typing Typing) Cmd {
	m.typingActiveTo, m.typingPaused = to, typing == TypingPaused
	if typing == TypingStopped {
		m.typingActiveTo = ""
	}
	daemon, accountIdx := m.daemon, m.currentAccount
	return m.sends.chat(accountIdx, to).runTyping(func() Msg {
		err := daemon.SetTyping(accountIdx, to, typing)
		if err == nil || typing != TypingComposing {
			return nil
		}
		return composingFailedMsg{accountIdx: accountIdx, to: to}
	})
}

// onComposingFailed forgets the "composing" that didn't get through, for
// the next keystroke to tell it again.
func (m *Model) onComposingFailed(msg composingFailedMsg) {
	if msg.accountIdx == m.currentAccount && msg.to == m.typingActiveTo {
		m.typingActiveTo, m.typingPaused = "", false
	}
}

// typingSent forgets we were composing: the message just sent says
// <active/> itself (XEP-0085 §5.3). With none sent, it's
// notifyTypingStopped's to tell.
func (m *Model) typingSent() {
	m.typingActiveTo, m.typingPaused = "", false
}

// notifyTypingStopped tells the peer we've stopped composing, if we'd told
// them otherwise — paused over a draft, or stopped with none — called
// wherever the input is cleared programmatically or the user navigates
// away from the chat, neither of which go through notifyTypingChanged's
// normal keystroke path. Either way the chat's then left alone.
func (m *Model) notifyTypingStopped() {
	if m.typingActiveTo == "" {
		return
	}
	typing := TypingStopped
	if m.composeValue() != "" {
		typing = TypingPaused
	}
	if !m.typingPaused || typing != TypingPaused {
		m.setTyping(m.typingActiveTo, typing)
	}
	m.typingActiveTo, m.typingPaused = "", false
}

func isViewportPagingKey(msg keyname.Key) bool {
	switch msg.String() {
	case "pgup", "pgdown", "pageup", "pagedown":
		return true
	default:
		return false
	}
}
