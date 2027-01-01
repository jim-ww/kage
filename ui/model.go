package ui

import (
	"os"
	"os/exec"
	"time"

	"github.com/jim-ww/kage/ui/rowlist"
	"github.com/jim-ww/kage/ui/textarea"

	"github.com/jim-ww/kage/ui/cells"
	"github.com/jim-ww/kage/ui/filepicker"
	"github.com/jim-ww/kage/ui/modal"
	"github.com/jim-ww/kage/ui/viewport"
	"github.com/jim-ww/kage/ui/zone"
)

// ── Model ─────────────────────────────────────────────────────────────────────

// Model is the top-level UI model for the app.
type Model struct {
	width, height int
	termHeight    int // raw terminal rows from the last WindowSizeMsg; height is derived from this minus the footer's actual (view-dependent) row count
	selectedView
	keys   *KeyMap
	theme  Theme
	styles *uiStyles
	zone   *zone.Manager // owns mouse click/scroll regions marked in View(); see ui/mouse.go

	// maxMessagesPerChat caps a chat's loaded messages, trimming the oldest
	// (see appendAndTrim), and is the history window size. <= 0: no cap.
	maxMessagesPerChat int
	// editMaxHeight is DisplayOptions.EditMaxHeight.
	editMaxHeight int

	// mouseEnabled gates all mouse handling, zone marks and mouse-only
	// elements.
	mouseEnabled bool

	// icons selects icon glyphs for attachments/encryption instead of the
	// plain-text [tag] fallback — on only when the user's config opts in.
	icons bool

	// showEncryptedIcon shows a lock icon/tag next to encrypted messages —
	// off unless the user's config opts in.
	showEncryptedIcon bool

	// useGPG mirrors config's use_gpg: whether gpg encryption is available
	// at all. When off, "gpg" is hidden from the per-chat encryption picker.
	useGPG bool

	// defaultEncryptionMode is a chat's encryption until one is picked.
	defaultEncryptionMode string

	// timeLayout is a time layout for message timestamps; "" for "15:04",
	// dates being on day dividers.
	timeLayout string

	// hover is the zone under the pointer. A pointer, shared with the chat
	// list delegate, which only sees rowlist.Model.
	hover *hoverState

	// hoverGen counts hover changes, see hoverDevicesRevealMsg.
	hoverGen int

	// sidebarWidthOverride is the dragged sidebar width; 0 for the default.
	sidebarWidthOverride int
	// resizingSidebar is set while the sidebar border is dragged.
	resizingSidebar bool
	// sidebarHidden is set while the chat list is toggled off.
	sidebarHidden bool

	// inputHeightOverride is the dragged compose box height, applied as its
	// MinHeight; 0 for the default.
	inputHeightOverride int
	// resizingInput is set while the compose box border is dragged.
	resizingInput bool

	// scrollDrag is set while the messages' scrollbar is dragged.
	scrollDrag *scrollDrag

	// chatListDrag is set while the chat list's scrollbar is dragged.
	chatListDrag bool

	// pendingScrollJump is the chat a scrollbar drag is loading history of.
	pendingScrollJump *scrollJump

	// composeExpanded is set while ToggleComposeExpand grew the compose box;
	// composeHeightBeforeExpand is the height to go back to. Not saved.
	composeExpanded           bool
	composeHeightBeforeExpand int

	// daemon is the kage daemon everything the UI does goes through.
	daemon Daemon
	// sends orders this TUI's sends per chat (see sendQueue); shared by
	// every copy.
	sends *sendQueues

	accounts       []Account
	currentAccount int
	// accountsPending is set until the daemon's AccountsSnapshotMsg, unless
	// there are no accounts to come; see loadingAccounts.
	accountsPending bool
	// defaultAccount is the account set to open first on startup, -1 for
	// none.
	defaultAccount int
	// accountCursor is the account highlighted in the account switcher,
	// len(accounts) for its Add account row.
	accountCursor int
	// chats, input and filePicker are pointers: Model is passed by value
	// everywhere, and these are several KB each.
	chats *rowlist.Model

	// viewportFrameCache is renderSidebar's counterpart for the message
	// pane's border/frame — see viewportFrameCacheEntry's doc comment.
	viewportFrameCache *viewportFrameCacheEntry
	// lastFrame is the last frame drawn, reused when a mouse motion
	// changed nothing it shows (see handleMouseMotion).
	lastFrame *lastFrame
	// msgRowCache memoizes individual rendered message rows — see
	// msgRowCacheState's doc comment.
	msgRowCache *msgRowCacheState
	// renderedFor is what the viewport's lines were last fully rendered
	// for; see viewportStamp.
	renderedFor viewportStamp
	// chatListViewCache memoizes the chat list's body, see chatListBody.
	chatListViewCache *chatListCacheEntry

	input    *textarea.Model
	viewport *viewport.Model

	// draftHistory is the compose box's undo stack; draftHistory[draftHistIdx]
	// is what's in it. Reset when it changes other than by typing.
	draftHistory []string
	draftHistIdx int
	// nickCompletion is the tab completion in progress in a room, nil for
	// none.
	nickCompletion *nickCompletion

	// openChatAccountIdx/openChatAddress are the chat whose draft is in
	// m.input, "" for none yet (see swapComposeDraft).
	openChatAccountIdx int
	openChatAddress    string
	// composed is the reply and attachments left in the chats that aren't
	// open; the open one's are in replyTo, pendingAttachments, ...
	composed map[chatKey]composedExtras
	// unsavedDrafts are the drafts the daemon hasn't stored: failed to, or
	// not yet. draftFailed are the chats it was last said of.
	unsavedDrafts map[chatKey]string
	draftFailed   map[chatKey]bool
	// unsent are our messages not sent whose part of the history isn't
	// loaded, as none of a hidden chat's is, oldest first.
	unsent map[chatKey][]Message
	// leftOut are the messages that came past the end of what's loaded while
	// a history load is in flight, which may have missed them; a chat has an
	// entry only during one.
	leftOut map[chatKey][]Message

	lastKey time.Time // the last key press, see askAfterTyping

	// draftSaveGen counts draft changes, see draftSaveMsg.
	draftSaveGen int

	// stashedDraft is the draft put aside while editing a message, restored
	// by restoreStashedDraft.
	stashedDraft *string

	// message interaction state
	selectedMsg int    // index of highlighted message (meaningful in viewViewport)
	editingMsg  msgRef // names the message being edited; zero value while not editing
	// replyTo is the message being replied to, if any. By identity, not
	// index, as is editingMsg: trimming or a history load moves indices.
	replyTo            msgRef
	replyQuote         replyQuote      // replyTo's, taken when it was picked, for when it's no longer loaded
	flashMsgIdx        int             // >= 0 while a message is briefly highlighted (e.g. after jumping to it via a reply quote); -1 otherwise
	expandedMsgs       map[string]bool // keyed by msgKey(msg, idx); true once a long message's collapsed body has been manually expanded
	flashGen           int             // bumped on every flash so a stale flashClearMsg from a superseded flash is ignored
	reactionEmojiUsage map[string]int  // emoji -> times sent as a reaction (in-memory mirror of config.State.ReactionEmojiUsage); ranked and passed to emojipicker.New as its "recent" seed
	// modals are the open modals, the top one taking all input (see
	// ui/modal and ui/modals.go).
	modals             modal.Stack[*Model]
	filePicker         *filepicker.Model
	pendingAttachments []pendingAttachment // files staged (via the file picker) to go out with the next sent message; nothing is uploaded until send
	selectedAttachment int                 // index into pendingAttachments highlighted for Tab/Backspace/ctrl+o; -1 when empty
	msgOffsets         []int               // line offset of each message inside viewport content
	renderedRefs       []msgRef            // the messages msgOffsets are of
	viewportLines      []string            // viewport content split into lines, kept in sync with msgOffsets for refreshViewportSelection's line-range patching
	noticeText         string
	noticeID           int
	// gpgUnlock builds the command unlocking a gpg key on this terminal
	// (see SetGPGUnlock); gpgUnlocking is set while it's asked or running.
	gpgUnlock              func(keyID string) *exec.Cmd
	gpgUnlocking           bool
	noticeDuration         time.Duration                      // how long a notification toast stays visible before auto-dismissing
	transferOrder          []string                           // insertion order of transfers keys, for stable multi-line rendering
	transfers              map[string]FileTransferProgressMsg // active uploads/downloads, keyed by ID (local path for an upload, URL for a download); removed once the transfer's terminal result msg arrives
	transferRates          map[string]*transferRate           // each active transfer's speed, keyed as transfers
	transferHidden         map[TransferPart]bool              // progress line parts left out (config's transfer_progress_hidden)
	finishedTransfers      map[string]bool                    // IDs whose terminal result msg already arrived, so a progress msg racing in afterward (e.g. a final 100% event arriving after the result) doesn't resurrect the entry
	downloadsInFlight      map[string]bool                    // URLs currently being downloaded (open or save), so mashing the open/save key doesn't start a duplicate download of the same file; cleared once the terminal openResultMsg/saveResultMsg for that URL arrives
	prints                 *fingerprintStyle
	attachmentSizes        map[string]int64 // attachment target -> size fetched via fetchAttachmentSizeCmd (on-demand, see actionInfoMessage) or measured from a local copy
	attachmentSizeFetching map[string]bool  // attachment targets with a fetchAttachmentSizeCmd in flight, so reopening the info popup doesn't refire it
	attachmentSizeFailed   map[string]bool  // attachment targets whose HEAD request failed or didn't report a size, so the info popup doesn't keep retrying every time it's reopened

	// double-click detection for messages
	lastClickedMsgIdx int       // index of the last clicked message (for double-click detection)
	lastClickTime     time.Time // time of the last message click (for double-click detection)

	// hiddenChats holds the chats kept out of each account's list, keyed
	// by account index then lowercased bare JID — see ui/hidden_chats.go.
	hiddenChats map[int]map[string]Chat
	// linkTrackersKept sends links with their trackers (withoutTrackers).
	linkTrackersKept bool

	// autoUnhideDisabled keeps a hidden chat hidden when a message arrives
	// from it (config's auto_unhide_disabled).
	autoUnhideDisabled bool
	// hoverSelectDisabled: see DisplayOptions.HoverSelectDisabled.
	hoverSelectDisabled bool
	// scrollbarDisabled: see DisplayOptions.ScrollbarDisabled.
	scrollbarDisabled bool
	// autofocus: see DisplayOptions.Autofocus.
	autofocus Autofocus
	// landedOnce marks the startup landing on the newest message done (see
	// landedInChat): later reconnects mustn't move the view.
	landedOnce bool
	// audioDevicesPending is set while the audio devices are being listed.
	audioDevicesPending bool

	// focused is whether the terminal has focus. Starts true, for terminals
	// that never report it.
	focused bool
	// lock is the lock screen, nil unless kage is locked.
	lock *lockScreen
	// reportInput is DisplayOptions.ReportInput; inputReported, when input
	// was last reported.
	reportInput   bool
	inputReported time.Time
	// focusReport keeps focus reports to the daemon in order.
	focusReport *focusReporter
	// lastChatSaves keep saves of the chat last opened in an account, by its
	// index, in order. One each: a sender drops what a later update overtook.
	lastChatSaves map[int]*orderedSender
	// lastAccountSave does so for the account last in use.
	lastAccountSave *orderedSender

	// idle is set after notifyIdleTimeout without input, so a chat left on
	// screen still gets notified. lastActivity is the last input's time;
	// idleArmed says an idle timer is pending (one at most, see idleMsg).
	idle bool
	// avatarTicking says an avatarFrameMsg is pending (one at most).
	avatarTicking bool
	// gifTicking says a gifFrameMsg is pending (one at most).
	gifTicking   bool
	lastActivity time.Time
	idleArmed    bool

	// loadingHistoryWindow marks chats with a history load in flight.
	loadingHistoryWindow map[int]bool

	// pendingWindowAnchor is, per chat, the message a history load is
	// anchored on, selected once it arrives.
	pendingWindowAnchor map[int]string

	// pendingOpenChatAddress is the last chat, to open once its account's
	// chats load; cleared after the first try.
	pendingOpenChatAddress string

	// pendingDateJump is the day jumpToDate is loading a history window
	// for; the HistoryWindowMsg answering it scrolls to that day's first
	// message.
	pendingDateJump *dateJump

	// pendingReplyJump is the ID of the replied-to message goToReplied is
	// loading a history window around; the HistoryWindowMsg answering it
	// flashes it.
	pendingReplyJump string

	// typingActiveTo is the chat we're "composing" to, or "paused" in when
	// typingPaused, if any. typingGen counts keystrokes, see
	// typingPauseMsg.
	typingActiveTo string
	typingPaused   bool
	typingGen      int

	// peerTypingGen counts each contact's "composing", by peerTypingKey; see
	// peerTypingExpiredMsg.
	peerTypingGen map[string]int

	// chatSwitchGen counts selection moves, see chatSwitchSettledMsg.
	chatSwitchGen int

	// call is the call in progress, or just ended (see ui/call.go).
	call *callUIState
}

// DisplayOptions bundles the message-rendering config toggles.
type DisplayOptions struct {
	Icons              bool   // show icons for attachments/encryption instead of plain-text tags
	TimeLayout         string // custom Go time layout for message timestamps; empty means the default
	MaxMessagesPerChat int    // cap on messages kept per chat in memory/view; <= 0 means no cap
	UseGPG             bool   // whether gpg encryption is available; hides "gpg" from the per-chat encryption picker when off
	ShowEncryptedIcon  bool   // show a lock icon/tag next to encrypted messages
	// DefaultEncryptionMode is a chat's encryption until one is picked; ""
	// for "omemo-v1".
	DefaultEncryptionMode string
	NoticeDuration        time.Duration // how long an in-app notification toast stays visible; <= 0 means the default
	FilePickerDirsFirst   bool          // group directories before files in the attach-file picker regardless of sort order
	// FilePickerSortField/FilePickerSortAscending are the file picker's
	// saved sort (see filepicker.ParseSortField).
	FilePickerSortField     string
	FilePickerSortAscending bool
	// AvatarsDisabled leaves avatars out of the chat list; the info
	// screen and the avatar menu show them regardless. Negative so the
	// zero value is the default.
	AvatarsDisabled bool
	// AvatarsAnimationDisabled shows animated avatars' first frame only.
	AvatarsAnimationDisabled bool
	// MediaPreviewsDisabled stops drawing image and video attachments in
	// the chat.
	MediaPreviewsDisabled bool
	// EditMaxHeight caps the compose box's rows while editing a message;
	// <= 0 for about half the chat pane.
	EditMaxHeight int
	// MediaPreviewHeight caps a preview's height in rows; <= 0 for
	// DefaultMediaPreviewHeight.
	MediaPreviewHeight int
	// MediaPreviewNamesShown keeps a previewed attachment's name above its
	// picture; by default the picture is shown alone, and one with no
	// preview (yet) keeps its name.
	MediaPreviewNamesShown bool
	// LinkPreviews fetches links in messages for a card of the page; off
	// by default.
	LinkPreviews bool
	// StripLinkTrackersDisabled sends links as they were typed.
	StripLinkTrackersDisabled bool
	// AutoUnhideDisabled keeps a hidden chat hidden when a message arrives.
	AutoUnhideDisabled bool
	// HoverSelectDisabled stops hovering a message from selecting it; a
	// click still does. Named the same way: hover selects by default.
	HoverSelectDisabled bool
	// ScrollbarDisabled hides the scrollbars beside the messages and the
	// chat list.
	ScrollbarDisabled bool
	// Autofocus is whose new messages get selected and scrolled to.
	Autofocus Autofocus
	// ReportInput reports input to the daemon, for lock.after_minutes.
	ReportInput bool
	// TransferProgressHidden are the parts of a transfer's progress line
	// left out.
	TransferProgressHidden []TransferPart
	// RoundAvatarsDisabled draws the chat list's avatars square.
	RoundAvatarsDisabled bool
	// SixelPreviews draws media and link previews in pixels too, for a
	// terminal that shows sixel graphics. SixelCellWidth and
	// SixelCellHeight are its cell size in pixels, 0 if it didn't say:
	// previews take the shape of the picture in cells of that size,
	// drawn in pixels or not.
	SixelPreviews                   bool
	SixelCellWidth, SixelCellHeight int
}

// New builds the initial Model. initialCallState is a call already in
// progress when the TUI attaches.
func New(accounts []Account, startAccount int, keys KeyMap, theme Theme, daemon Daemon, mouseEnabled bool, initialSidebarWidth int, initialSidebarHidden bool, openLastChatAddress string, initialInputHeight int, initialReactionEmojiUsage map[string]int, display DisplayOptions, initialCallState *CallStateMsg) Model {
	setAvatarsEnabled(!display.AvatarsDisabled)
	setAvatarsAnimated(!display.AvatarsAnimationDisabled)
	setMediaPreviewsEnabled(!display.MediaPreviewsDisabled)
	setMediaPreviewHeight(display.MediaPreviewHeight)
	setSixelPreviews(display.SixelPreviews && !display.MediaPreviewsDisabled, display.SixelCellWidth, display.SixelCellHeight)
	setRoundAvatars(!display.RoundAvatarsDisabled)
	mediaPreviewNamesShown.Store(display.MediaPreviewNamesShown)
	setLinkPreviewsEnabled(display.LinkPreviews)
	styles := newUIStyles(theme)
	zm := zone.New()
	zm.SetEnabled(mouseEnabled)
	hv := &hoverState{replyKeyIdx: -1, reactKeyIdx: -1, expandBtnIdx: -1, reactionMsgIdx: -1, reactionIdx: -1}
	delegate := newChatListDelegate(styles.colors, zm, mouseEnabled, hv)

	if startAccount < 0 || startAccount >= len(accounts) {
		startAccount = 0
	}
	var initialChats []rowlist.Item
	if len(accounts) > 0 {
		initialChats = chatItems(accounts[startAccount].Chats)
	}
	l := rowlist.New(initialChats, delegate, 0, 0)
	l.InfiniteScrolling = true
	// The scrollbar shows the page instead.
	l.SetShowPagination(display.ScrollbarDisabled)
	applyChatListStyles(&l, styles.colors)

	ti := textarea.New()
	ti.Placeholder = "message..."
	// On the first line only: repeated down every line of a multi-line
	// message it reads as a column of bullets.
	ti.SetPromptFunc(cells.BlockWidth(inputPrompt), func(p textarea.PromptInfo) string {
		if p.LineNumber == 0 {
			return inputPrompt
		}
		return ""
	})
	ti.KeyMap = keys.InputAreaKeys
	ti.DynamicHeight = true
	ti.MaxContentHeight = composeMaxContentHeight
	ti.MinHeight = 1
	ti.MaxHeight = inputMaxHeight
	if initialInputHeight > 0 {
		ti.MinHeight = initialInputHeight
		ti.MaxHeight = max(inputMaxHeight, initialInputHeight)
	}
	ti.Focus()
	applyTextAreaStyles(&ti, styles.colors)
	picker := filepicker.New()
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		picker.CurrentDirectory = home
	}
	picker.ShowPermissions = false
	picker.DirsFirst = display.FilePickerDirsFirst
	picker.SortField = filepicker.ParseSortField(display.FilePickerSortField)
	picker.SortAscending = display.FilePickerSortAscending
	applyFilePickerStyles(&picker, styles.colors)
	vp := viewport.New()

	noticeDuration := display.NoticeDuration
	if noticeDuration <= 0 {
		noticeDuration = DefaultNoticeDuration
	}

	m := Model{
		selectedView:           viewChat,
		keys:                   &keys,
		theme:                  theme,
		styles:                 styles,
		zone:                   zm,
		modals:                 newModalStack(zm, styles.colors),
		prints:                 &fingerprintStyle{},
		daemon:                 daemon,
		sends:                  &sendQueues{},
		mouseEnabled:           mouseEnabled,
		maxMessagesPerChat:     display.MaxMessagesPerChat,
		editMaxHeight:          display.EditMaxHeight,
		icons:                  display.Icons,
		showEncryptedIcon:      display.ShowEncryptedIcon,
		useGPG:                 display.UseGPG,
		defaultEncryptionMode:  display.DefaultEncryptionMode,
		noticeDuration:         noticeDuration,
		timeLayout:             display.TimeLayout,
		hover:                  hv,
		accounts:               accounts,
		linkTrackersKept:       display.StripLinkTrackersDisabled,
		autoUnhideDisabled:     display.AutoUnhideDisabled,
		hoverSelectDisabled:    display.HoverSelectDisabled,
		scrollbarDisabled:      display.ScrollbarDisabled,
		transferHidden:         transferHiddenSet(display.TransferProgressHidden),
		autofocus:              display.Autofocus,
		reportInput:            display.ReportInput,
		currentAccount:         startAccount,
		chats:                  &l,
		viewportFrameCache:     &viewportFrameCacheEntry{},
		lastFrame:              &lastFrame{},
		msgRowCache:            newMsgRowCacheState(),
		chatListViewCache:      &chatListCacheEntry{},
		input:                  &ti,
		draftHistory:           []string{""},
		viewport:               &vp,
		selectedAttachment:     -1,
		flashMsgIdx:            -1,
		expandedMsgs:           make(map[string]bool),
		lastClickedMsgIdx:      -1,
		focused:                true,
		focusReport:            &focusReporter{},
		lastChatSaves:          map[int]*orderedSender{},
		lastAccountSave:        &orderedSender{},
		defaultAccount:         -1,
		openChatAccountIdx:     -1,
		loadingHistoryWindow:   make(map[int]bool),
		pendingOpenChatAddress: openLastChatAddress,
		accountsPending:        true,
		sidebarWidthOverride:   initialSidebarWidth,
		reactionEmojiUsage:     copyEmojiUsage(initialReactionEmojiUsage),
		sidebarHidden:          initialSidebarHidden,
		inputHeightOverride:    initialInputHeight,
		filePicker:             &picker,
		lastActivity:           time.Now(),
		idleArmed:              true, // by Init
	}
	m.installAccounts(accounts, startAccount)
	if initialCallState != nil {
		m, _ = m.handleCallStateMsg(*initialCallState)
	}
	return m
}

// installAccounts replaces the model's accounts with a daemon snapshot, for
// New and AccountsSnapshotMsg, and updates what derives from them.
func (m *Model) installAccounts(accounts []Account, startAccount int) Cmd {
	m.accounts = accounts
	m.unsent = nil
	if startAccount < 0 || startAccount >= len(accounts) {
		startAccount = 0
	}
	m.currentAccount = startAccount
	m.forgetHistoryLoads()

	// Hidden chats are taken out (see ui/hidden_chats.go), and every
	// account's chats sorted: the daemon doesn't sort them.
	for i := range m.accounts {
		m.stripHiddenChats(i)
		m.sortChatsByActivity(i)
	}
	if len(m.accounts) == 0 {
		return nil
	}
	return m.chats.SetItems(chatItems(m.accounts[m.currentAccount].Chats))
}

// newAddAccountForm builds fresh, empty textinput.Model fields for the
// add-account popup: JID, password (masked), and an optional GPG key ID.

// DefaultNoticeDuration is how long an in-app notification toast stays
// visible before auto-dismissing when DisplayOptions.NoticeDuration is unset.
const DefaultNoticeDuration = 3 * time.Second

// ── Init ──────────────────────────────────────────────────────────────────────

// Init implements tea.Model.
func (m Model) Init() Cmd {
	// The idle timer New armed.
	cmds := []Cmd{textarea.Blink, func() Msg { return openPendingChatMsg{} }, idleTimer(notifyIdleTimeout)}
	if m.call != nil && m.call.ticking {
		// New started the attached call's tick chain but can't return it.
		cmds = append(cmds, callTick(m.call.startedAt, m.call.sid))
	}
	// Report the starting focus now: Update only reports changes. Not while
	// the chat to open is pending without accounts, which would undo the
	// starting chat runTUI already reported.
	if len(m.accounts) > 0 || m.pendingOpenChatAddress == "" {
		accountJID, chatAddress := m.activeChatKey()
		cmds = append(cmds, m.focusReport.report(m.daemon, accountJID, chatAddress, m.looking()))
	}
	return Batch(cmds...)
}
