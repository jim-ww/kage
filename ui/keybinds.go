package ui

import (
	"strings"

	"github.com/jim-ww/kage/ui/draw"
	"github.com/jim-ww/kage/ui/modal"
	"github.com/jim-ww/kage/ui/sty"

	"github.com/jim-ww/kage/ui/key"
	"github.com/jim-ww/kage/ui/keyname"
	"github.com/jim-ww/kage/ui/rowlist"
	"github.com/jim-ww/kage/ui/textarea"
	"github.com/jim-ww/kage/ui/textinput"
)

// KeyMap holds all configurable key bindings.
type KeyMap struct {
	Quit                key.Binding
	Back                key.Binding
	Switch              key.Binding
	FocusChats          key.Binding
	ChatOpen            key.Binding
	SelectSend          key.Binding
	MsgUp               key.Binding // k — navigate to previous message
	MsgDown             key.Binding // j — navigate to next message
	HalfPageUp          key.Binding // Ctrl+U — jump up by half the visible messages
	HalfPageDown        key.Binding // Ctrl+D — jump down by half the visible messages
	DeleteMsg           key.Binding // Ctrl+Shift+D — delete selected message (with popup)
	YankMsg             key.Binding // Ctrl+Y — yank selected message
	YankDraft           key.Binding // Ctrl+Shift+Y — copy the compose box's current draft
	EditMsg             key.Binding // Ctrl+E — edit the selected own message, else the last one
	ReplyMsg            key.Binding // Ctrl+R — reply to selected message
	RetryMsg            key.Binding // Ctrl+Shift+T — retry a failed send
	InfoMsg             key.Binding // Ctrl+I — show message info popup
	ExpandMsg           key.Binding // Ctrl+X — expand/collapse a long message
	JumpLatest          key.Binding // Ctrl+End — scroll the chat to its latest message
	OpenMsg             key.Binding // Ctrl+O — open links/attachments in selected message
	SaveMsg             key.Binding // Ctrl+S — save links/attachments in selected message to disk
	SaveMsgAs           key.Binding // Ctrl+Shift+S — save links/attachments, prompting for a destination path first
	ReactMsg            key.Binding // Ctrl+T — compose a reaction (shortcode/emoji) on the selected message
	ConfirmYes          key.Binding // y — confirm popup
	ConfirmNo           key.Binding // n / esc — cancel popup
	AddAccount          key.Binding // a — open the add-account form (only while accounts panel is focused)
	AttachFile          key.Binding // Ctrl+F — open the file picker to attach/send a file (toggles closed if pressed again)
	SortFilePicker      key.Binding // Ctrl+S — cycle the file picker's sort order (updated/created × asc/desc)
	Paste               key.Binding // Ctrl+V — paste the clipboard into the compose box: an image or long text as an attachment, else its text
	PasteText           key.Binding // Ctrl+Shift+V — paste the clipboard's text into the compose box, however long (most terminals do it themselves)
	RenameChat          key.Binding // r — open the rename-contact prompt for the selected chat
	PinChat             key.Binding // p — pin/unpin the selected chat to the top of the chat list
	HideChat            key.Binding // h — hide the selected chat from the chat list
	ChatMenu            key.Binding // m — open the selected chat's menu (chat list)
	NewChat             key.Binding // n — start a chat: add a contact, join or create a group chat (chat list)
	ToggleSidebar       key.Binding // Ctrl+\ — show/hide the chat list sidebar
	DeviceList          key.Binding // u (accounts panel) — view/purge the current account's published OMEMO device list
	ContactManager      key.Binding // c — add/remove roster contacts for the current account (accounts panel)
	RemoveAttachment    key.Binding // Backspace (on empty input) — drop the highlighted pending attachment
	ClearDraft          key.Binding // Ctrl+Shift+E — erase the compose box
	UndoDraft           key.Binding // Ctrl+Z — undo the last change to the compose box
	RedoDraft           key.Binding // Ctrl+Shift+Z — redo a change undone by UndoDraft
	AvatarMenu          key.Binding // v (accounts panel) — set or remove this account's published avatar
	AccountMenu         key.Binding // Ctrl+A — the settings screen (the account, privacy, kage's own)
	CallMenu            key.Binding // Ctrl+G — the call menu: place a call to the selected chat, or answer/mute/video/hang up the current one
	ToggleComposeExpand key.Binding // Ctrl+` — grow the compose box to ~half the chat pane, or shrink it back
	Lock                key.Binding // Ctrl+L — lock kage
	Help                key.Binding // Ctrl+H — open the full-keybindings help popup
	SearchChat          key.Binding // Ctrl+/ — search messages in the open chat
	ListKeys            rowlist.KeyMap
	TextInputKeys       textinput.KeyMap
	InputAreaKeys       textarea.KeyMap
}

// defaultInputAreaKeys is textarea.DefaultKeyMap with InsertNewline moved off
// plain "enter" — enter is globally bound to SelectSend (send the message),
// so the compose box's own newline key must be something else to avoid the
// two racing for the same keypress. shift+enter only arrives as a distinct
// key when the terminal supports the Kitty keyboard protocol (kitty,
// wezterm, ghostty, alacritty, foot, ...) — plain VTE/xterm-family terminals
// and unpatched tmux report it identically to bare enter, which SelectSend
// would swallow first. alt+enter (ESC + CR, no special protocol needed) is
// kept as a fallback that works in effectively every terminal.
func defaultInputAreaKeys() textarea.KeyMap {
	km := textarea.DefaultKeyMap()
	km.InsertNewline = key.NewBinding(key.WithKeys("shift+enter", "alt+enter"), key.WithHelp("shift+enter", "new line"))
	// ctrl+left/right alongside the defaults (alt+left/right) — the more
	// familiar word-jump binding in terminals/editors outside the readline
	// tradition, and free to bind here (nothing else in the app claims
	// ctrl+left/right).
	km.WordBackward.SetKeys(append(km.WordBackward.Keys(), "ctrl+left")...)
	km.WordForward.SetKeys(append(km.WordForward.Keys(), "ctrl+right")...)
	// ctrl+end is the chat's jump to the latest message; the compose box
	// keeps alt+> for the end of what's typed.
	km.InputEnd.SetKeys("alt+>")
	// The chat's own Paste key reads the clipboard (an image too).
	km.Paste.Unbind()
	return km
}

// caretKey shortens a "ctrl+x" key label to "^X" — the footer hint is
// already tight on space, and control-key labels are the common case there.
// Anything else (plain letters, "up", "tab", "esc", ...) passes through
// unchanged.
func caretKey(k string) string {
	rest, ok := strings.CutPrefix(k, "ctrl+")
	if !ok {
		return k
	}
	// Letters upper-case and named keys capitalized: ^R, ^End, ^Shift+D.
	parts := strings.Split(rest, "+")
	for i, p := range parts {
		if len(p) == 1 {
			parts[i] = strings.ToUpper(p)
		} else if p != "" {
			parts[i] = strings.ToUpper(p[:1]) + p[1:]
		}
	}
	return "^" + strings.Join(parts, "+")
}

// NewBinding builds a key.Binding bound to keys, described by desc.
func NewBinding(keys []string, desc string) key.Binding {
	return key.NewBinding(key.WithKeys(keys...), key.WithHelp(strings.Join(keys, "/"), desc))
}

// DefaultKeyMap is the default set of key bindings.
var DefaultKeyMap = KeyMap{
	Quit:         NewBinding([]string{"q", "ctrl+c"}, "quit"),
	Back:         NewBinding([]string{"esc"}, "back to chats"),
	Switch:       NewBinding([]string{"tab"}, "switch focus"),
	FocusChats:   NewBinding([]string{"ctrl+\\"}, "focus chats"),
	ChatOpen:     NewBinding([]string{"l", "right"}, "open chat"),
	SelectSend:   NewBinding([]string{"enter"}, "select/send"),
	MsgUp:        NewBinding([]string{"ctrl+k", "up"}, "prev msg"),
	MsgDown:      NewBinding([]string{"ctrl+j", "down"}, "next msg"),
	HalfPageUp:   NewBinding([]string{"ctrl+u"}, "half page up"),
	HalfPageDown: NewBinding([]string{"ctrl+d"}, "half page down"),
	DeleteMsg:    NewBinding([]string{"ctrl+shift+d"}, "delete"),
	YankMsg:      NewBinding([]string{"ctrl+y"}, "yank"),
	YankDraft:    NewBinding([]string{"ctrl+shift+y"}, "copy draft"),
	EditMsg:      NewBinding([]string{"ctrl+e"}, "edit"),
	ReplyMsg:     NewBinding([]string{"ctrl+r"}, "reply"),
	RetryMsg:     NewBinding([]string{"ctrl+shift+t"}, "retry"),
	InfoMsg:      NewBinding([]string{"ctrl+i"}, "message info"),
	ExpandMsg:    NewBinding([]string{"ctrl+x"}, "expand/collapse message"),
	JumpLatest:   NewBinding([]string{"ctrl+end"}, "jump to latest"),
	OpenMsg:      NewBinding([]string{"ctrl+o"}, "open links/attachments"),
	SaveMsg:      NewBinding([]string{"ctrl+s"}, "save links/attachments"),
	SaveMsgAs:    NewBinding([]string{"ctrl+shift+s"}, "save links/attachments as"),
	ReactMsg:     NewBinding([]string{"ctrl+t"}, "react"),
	// Upper case too: a terminal without the Kitty protocol sends caps
	// lock's y as Y, like shift+y.
	ConfirmYes: NewBinding([]string{"y", "Y"}, "yes"),
	ConfirmNo:  NewBinding([]string{"n", "N", "esc"}, "no"),
	AddAccount: NewBinding([]string{"a"}, "add account"),
	AttachFile: NewBinding([]string{"ctrl+f"}, "attach file"),
	// Not a bare letter: the file picker's filter takes typed letters.
	// Reused from SaveMsg's binding is fine: the file picker intercepts all
	// input while open, so SaveMsg never sees a keypress in that state.
	SortFilePicker: NewBinding([]string{"ctrl+s"}, "cycle sort"),
	Paste:          NewBinding([]string{"ctrl+v"}, "paste"),
	PasteText:      NewBinding([]string{"ctrl+shift+v"}, "paste as text"),
	RenameChat:     NewBinding([]string{"r"}, "rename chat"),
	PinChat:        NewBinding([]string{"p"}, "pin chat"),
	HideChat:       NewBinding([]string{"h"}, "hide chat"),
	ChatMenu:       NewBinding([]string{"m"}, "chat menu"),
	NewChat:        NewBinding([]string{"n"}, "new chat"),
	ToggleSidebar:  NewBinding([]string{"ctrl+shift+\\"}, "toggle chat list"),
	DeviceList:     NewBinding([]string{"u"}, "omemo devices"),
	AvatarMenu:     NewBinding([]string{"v"}, "avatar"),
	// Ctrl+A for "account" - the mnemonic, and free here. Not
	// Ctrl+Shift+<letter>: its shift only survives the Kitty protocol.
	AccountMenu:      NewBinding([]string{"ctrl+a"}, "settings"),
	ContactManager:   NewBinding([]string{"c"}, "manage contacts"),
	RemoveAttachment: NewBinding([]string{"backspace"}, "remove attachment"),
	ClearDraft:       NewBinding([]string{"ctrl+shift+e"}, "erase draft"),
	// Every call action lives behind this one key, in a menu with plain
	// letter shortcuts (see callMenuItems) - nothing call-related is bound
	// globally, so no call action can ever shadow a chat key, and none
	// relies on a ctrl+letter that's ambiguous in legacy terminal encoding
	// (ctrl+h/ctrl+m/ctrl+i read as backspace/enter/tab there) or a
	// ctrl+shift combo whose shift only survives the Kitty protocol.
	CallMenu:            NewBinding([]string{"ctrl+g"}, "call"),
	ToggleComposeExpand: NewBinding([]string{"ctrl+`"}, "expand input"),
	UndoDraft:           NewBinding([]string{"ctrl+z"}, "undo"),
	RedoDraft:           NewBinding([]string{"ctrl+shift+z"}, "redo"),
	Lock:                NewBinding([]string{"ctrl+l"}, "lock"),
	Help:                NewBinding([]string{"ctrl+h"}, "help"),
	// "ctrl+?" is the intended gesture (ctrl + the "?" that shares the "/"
	// key on a US layout), but no terminal actually reports that literal
	// string: legacy encoding sends the raw ctrl+/ control byte as
	// "ctrl+_" (see uv's C0 table — ansi.US maps to Code:'_', ModCtrl),
	// while under the Kitty protocol used here (see ReportAllKeysAsEscapeCodes
	// in view.go) Key.String() prefers the shifted "?" text over the
	// ctrl-prefixed keystroke, so it plainly reports "ctrl+/" (no shift in
	// the string) or occasionally "ctrl+shift+/". Bind every variant; list
	// "ctrl+/" first purely so it's what the footer/help-popup label shows.
	SearchChat: key.NewBinding(
		key.WithKeys("ctrl+/", "ctrl+_", "ctrl+shift+/"),
		key.WithHelp("ctrl+/", "search"),
	),

	ListKeys:      rowlist.DefaultKeyMap(),
	TextInputKeys: textinput.DefaultKeyMap(),
	InputAreaKeys: defaultInputAreaKeys(),
}

// Keybind is one binding config.toml's [keybinds] table can rebind.
type Keybind struct {
	Name  string // its key in [keybinds]
	Where string // where it works
	Desc  string // what it does
	get   func(*KeyMap) *key.Binding
}

// Binding is b's binding in k.
func (b Keybind) Binding(k *KeyMap) *key.Binding { return b.get(k) }

// Keybinds lists every binding [keybinds] can rebind, grouped by Where in
// the order docs show them.
var Keybinds = []Keybind{
	{"quit", "Everywhere", "quit kage (the background service keeps running)", func(k *KeyMap) *key.Binding { return &k.Quit }},
	{"back", "Everywhere", "go back: close a screen, menu or prompt, or leave the chat", func(k *KeyMap) *key.Binding { return &k.Back }},
	{"switch", "Everywhere", "move focus to the next pane", func(k *KeyMap) *key.Binding { return &k.Switch }},
	{"help", "Everywhere", "show every key binding", func(k *KeyMap) *key.Binding { return &k.Help }},
	{"account_menu", "Everywhere", "settings: the current account's, privacy and kage's own", func(k *KeyMap) *key.Binding { return &k.AccountMenu }},
	{"lock", "Everywhere", "lock kage until the storage password is typed", func(k *KeyMap) *key.Binding { return &k.Lock }},
	{"focus_chats", "Everywhere", "focus the chat list", func(k *KeyMap) *key.Binding { return &k.FocusChats }},
	{"toggle_sidebar", "Everywhere", "show or hide the chat list", func(k *KeyMap) *key.Binding { return &k.ToggleSidebar }},
	{"chat_open", "Chat list", "open the selected chat", func(k *KeyMap) *key.Binding { return &k.ChatOpen }},
	{"select_send", "Chat list", "select; in a chat, send the message being written", func(k *KeyMap) *key.Binding { return &k.SelectSend }},
	{"chat_menu", "Chat list", "the selected chat's menu", func(k *KeyMap) *key.Binding { return &k.ChatMenu }},
	{"new_chat", "Chat list", "start a chat: add a contact, join or create a group chat", func(k *KeyMap) *key.Binding { return &k.NewChat }},
	{"rename_chat", "Chat list", "rename the selected chat", func(k *KeyMap) *key.Binding { return &k.RenameChat }},
	{"pin_chat", "Chat list", "pin or unpin the selected chat", func(k *KeyMap) *key.Binding { return &k.PinChat }},
	{"hide_chat", "Chat list", "hide the selected chat", func(k *KeyMap) *key.Binding { return &k.HideChat }},
	{"add_account", "Accounts", "add an account (accounts pane)", func(k *KeyMap) *key.Binding { return &k.AddAccount }},
	{"contacts", "Accounts", "manage contacts (accounts pane)", func(k *KeyMap) *key.Binding { return &k.ContactManager }},
	{"omemo_devices", "Accounts", "the account's OMEMO devices (accounts pane)", func(k *KeyMap) *key.Binding { return &k.DeviceList }},
	{"avatar_menu", "Accounts", "set or remove the account's avatar (accounts pane)", func(k *KeyMap) *key.Binding { return &k.AvatarMenu }},
	{"message_up", "Messages", "select the previous message", func(k *KeyMap) *key.Binding { return &k.MsgUp }},
	{"message_down", "Messages", "select the next message", func(k *KeyMap) *key.Binding { return &k.MsgDown }},
	{"half_page_up", "Messages", "move up half a page of messages", func(k *KeyMap) *key.Binding { return &k.HalfPageUp }},
	{"half_page_down", "Messages", "move down half a page of messages", func(k *KeyMap) *key.Binding { return &k.HalfPageDown }},
	{"jump_latest", "Messages", "jump to the latest message", func(k *KeyMap) *key.Binding { return &k.JumpLatest }},
	{"search", "Messages", "search the open chat", func(k *KeyMap) *key.Binding { return &k.SearchChat }},
	{"reply", "Messages", "reply to the selected message", func(k *KeyMap) *key.Binding { return &k.ReplyMsg }},
	{"edit", "Messages", "edit the selected message if it's yours, else your last one", func(k *KeyMap) *key.Binding { return &k.EditMsg }},
	{"delete", "Messages", "delete the selected message", func(k *KeyMap) *key.Binding { return &k.DeleteMsg }},
	{"retry", "Messages", "resend a message that failed to send", func(k *KeyMap) *key.Binding { return &k.RetryMsg }},
	{"react", "Messages", "react to the selected message", func(k *KeyMap) *key.Binding { return &k.ReactMsg }},
	{"yank", "Messages", "copy the selected message; a picture is copied as the image", func(k *KeyMap) *key.Binding { return &k.YankMsg }},
	{"info", "Messages", "details of the selected message", func(k *KeyMap) *key.Binding { return &k.InfoMsg }},
	{"expand", "Messages", "expand or collapse a long message", func(k *KeyMap) *key.Binding { return &k.ExpandMsg }},
	{"open", "Messages", "open the selected message's links and attachments", func(k *KeyMap) *key.Binding { return &k.OpenMsg }},
	{"save", "Messages", "save the selected message's links and attachments", func(k *KeyMap) *key.Binding { return &k.SaveMsg }},
	{"save_as", "Messages", "save them, asking where first", func(k *KeyMap) *key.Binding { return &k.SaveMsgAs }},
	{"attach_file", "Message box", "attach a file", func(k *KeyMap) *key.Binding { return &k.AttachFile }},
	{"paste", "Message box", "paste the clipboard: a picture or long text is attached as a file, short text typed in", func(k *KeyMap) *key.Binding { return &k.Paste }},
	{"paste_text", "Message box", "paste the clipboard's text into the message, however long", func(k *KeyMap) *key.Binding { return &k.PasteText }},
	{"remove_attachment", "Message box", "drop the selected attachment from the message being written", func(k *KeyMap) *key.Binding { return &k.RemoveAttachment }},
	{"sort_file_picker", "File picker", "change the file picker's sort order", func(k *KeyMap) *key.Binding { return &k.SortFilePicker }},
	{"call_menu", "Messages", "the call menu: call, answer, mute, video, hang up", func(k *KeyMap) *key.Binding { return &k.CallMenu }},
	{"expand_input", "Message box", "grow or shrink the message box", func(k *KeyMap) *key.Binding { return &k.ToggleComposeExpand }},
	{"erase_draft", "Message box", "erase the message being written", func(k *KeyMap) *key.Binding { return &k.ClearDraft }},
	{"copy_draft", "Message box", "copy the message being written", func(k *KeyMap) *key.Binding { return &k.YankDraft }},
	{"undo", "Message box", "undo a change to the message being written", func(k *KeyMap) *key.Binding { return &k.UndoDraft }},
	{"redo", "Message box", "redo it", func(k *KeyMap) *key.Binding { return &k.RedoDraft }},
	{"confirm_yes", "Questions", "answer yes to a question", func(k *KeyMap) *key.Binding { return &k.ConfirmYes }},
	{"confirm_no", "Questions", "answer no to a question", func(k *KeyMap) *key.Binding { return &k.ConfirmNo }},
}

// matchesKey reports whether msg matches any of b's bound keys, by
// physical key on non-Latin layouts (see keyname).
func matchesKey(msg keyname.Key, b key.Binding) bool { return keyname.Matches(msg, b) }

// matchesLetter is matchesKey's counterpart for call sites that switch on a
// raw letter instead of a key.Binding.
func matchesLetter(msg keyname.Key, r rune) bool { return keyname.Of(msg) == string(r) }

// helpEntry pairs a binding with the description it should show for a
// particular view — the same binding can mean different things depending on
// which view it's pressed in (e.g. SelectSend is "select" in the accounts
// list but "send" in a chat).
type helpEntry struct {
	binding key.Binding
	desc    string
}

// shortestKey is the shortest bound key for b, not the full "ctrl+k/up"-style
// joined label Help().Key would give — used wherever space is tight (the
// footer) or a single representative label is wanted (the help popup).
func shortestKey(b key.Binding) string {
	keys := b.Keys()
	if len(keys) == 0 {
		return ""
	}
	shortest := keys[0]
	for _, k := range keys[1:] {
		if len(k) < len(shortest) {
			shortest = k
		}
	}
	return shortest
}

// globalEntries lists bindings that work the same in every view — shown as
// their own section in the help popup, and appended to each view's entries
// for the footer hint.
func (k *KeyMap) globalEntries() []helpEntry {
	return []helpEntry{
		{k.Switch, "switch focus"},
		{k.AccountMenu, "settings"},
		{k.Lock, "lock"},
		{k.Help, "help"},
		{k.Quit, "quit"},
	}
}

// viewEntries lists the bindings meaningful in view, each paired with the
// description that applies there. This is the single source of truth for
// both the footer hint (helpHint) and the per-tab sections in the help popup
// (renderHelpPopup) — keeping one list means the two can't drift apart.
func (k *KeyMap) viewEntries(view selectedView, hasPendingAttachments bool) []helpEntry {
	switch view {
	case viewAccounts:
		return []helpEntry{
			{k.ListKeys.CursorUp, "up"},
			{k.ListKeys.CursorDown, "down"},
			{k.SelectSend, "switch"},
			{k.AddAccount, "add account"},
			{k.Back, "close"},
		}
	case viewChats:
		return []helpEntry{
			{k.ListKeys.CursorUp, "up"},
			{k.ListKeys.CursorDown, "down"},
			{k.ChatOpen, "open"},
			{k.NewChat, "new chat"},
			{k.RenameChat, "rename"},
			{k.PinChat, "pin"},
			{k.ChatMenu, "menu"},
			{k.HideChat, "hide chat"},
			{k.ListKeys.Filter, "filter"},
			{k.ToggleSidebar, "hide chats"},
		}
	case viewChat:
		// Ordered by how often each is used — least-used trail off the end
		// so narrow terminals still show the important ones first when
		// footerMaxLines caps how far the footer hint wraps.
		entries := []helpEntry{
			{k.SelectSend, "send"},
			{k.ReplyMsg, "reply"},
			{k.EditMsg, "edit"},
			{k.DeleteMsg, "delete"},
			{k.RetryMsg, "retry"},
			{k.ReactMsg, "react"},
			{k.SearchChat, "search"},
			{k.YankMsg, "yank"},
			{k.InfoMsg, "info"},
			{k.ExpandMsg, "expand"},
			{k.JumpLatest, "latest"},
			{k.OpenMsg, "open"},
			{k.SaveMsg, "save"},
			{k.SaveMsgAs, "save as"},
			{k.AttachFile, "attach"},
			{k.Paste, "paste"},
			{k.PasteText, "paste as text"},
			{k.CallMenu, "call"},
			{k.ClearDraft, "erase draft"},
			{k.YankDraft, "copy draft"},
			{k.UndoDraft, "undo"},
			{k.RedoDraft, "redo"},
			{k.ToggleComposeExpand, "expand input"},
		}
		if hasPendingAttachments {
			entries = append(entries, helpEntry{k.RemoveAttachment, "remove attachment"})
		}
		entries = append(entries,
			helpEntry{k.FocusChats, "chats"},
			helpEntry{k.ToggleSidebar, "hide list"},
			helpEntry{k.Back, "back"},
		)
		return entries
	default:
		return nil
	}
}

// footerEntries are the footer's hints for view: what works there, then
// the keys that work everywhere, pinned ones apart - the footer's right
// end, never cut off: help, and, while the sidebar that offers them is
// hidden, the settings. New chat is offered there alone.
func (k *KeyMap) footerEntries(view selectedView, hasPendingAttachments, sidebarShown bool) (entries, pinned []helpEntry) {
	for _, e := range k.viewEntries(view, hasPendingAttachments) {
		if e.binding.Help() != k.NewChat.Help() {
			entries = append(entries, e)
		}
	}
	if entries == nil {
		return nil, nil
	}
	entries = append(entries, helpEntry{k.Switch, "switch focus"}, helpEntry{k.Quit, "quit"})
	if !sidebarShown {
		pinned = append(pinned, helpEntry{k.AccountMenu, "settings"})
	}
	return entries, append(pinned, helpEntry{k.Help, "help"})
}

// hintText is one hint as the hint rows show it (see modal.KeyLabel), with
// its key's shortest binding; text is styled, plain isn't.
func hintText(e helpEntry, keySt, labelSt sty.Style) (text, plain string) {
	key := shortestKey(e.binding)
	if key == "" {
		return labelSt.Render(e.desc), e.desc
	}
	return modal.KeyLabel(caretKey(key), e.desc, keySt, labelSt)
}

// hintSep separates hints on a hint row.
const hintSep = "  "

// renderHints is entries on one row, as many as fit in width (all for
// width < 0), and that row's width.
func renderHints(entries []helpEntry, keySt, labelSt sty.Style, width int) (string, int) {
	var parts []string
	used := 0
	for _, e := range entries {
		text, plain := hintText(e, keySt, labelSt)
		w := draw.Width(plain)
		if len(parts) > 0 {
			w += len(hintSep)
		}
		if width >= 0 && used+w > width {
			break
		}
		parts = append(parts, text)
		used += w
	}
	return strings.Join(parts, hintSep), used
}

// helpHint is the footer's hints for view, unstyled, all of them.
func (k *KeyMap) helpHint(view selectedView, hasPendingAttachments bool) string {
	entries, pinned := k.footerEntries(view, hasPendingAttachments, false)
	plain := sty.NewStyle()
	left, _ := renderHints(entries, plain, plain, -1)
	right, _ := renderHints(pinned, plain, plain, -1)
	return left + hintSep + right
}

// helpSection is one titled group of bindings in the full-keybindings help
// popup — one section per tab (view) plus a "Global" section, so it's clear
// which keys only apply while that tab is focused.
type helpSection struct {
	Title   string
	Entries []helpEntry
}

// helpSections builds the full-keybindings help popup's content: one section
// per tab (labeled so it's clear which keys apply where), plus the bindings
// that work everywhere.
func (k *KeyMap) helpSections() []helpSection {
	return []helpSection{
		{"Account switcher", k.viewEntries(viewAccounts, false)},
		{"Chat list", k.viewEntries(viewChats, false)},
		// hasPendingAttachments: true so the popup documents every binding
		// that view can use, not just the ones live for the current draft.
		{"Chat", k.viewEntries(viewChat, true)},
		{"Everywhere", k.globalEntries()},
	}
}
