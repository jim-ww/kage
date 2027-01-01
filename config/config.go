package config

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/pelletier/go-toml/v2"

	"github.com/jim-ww/kage/call/cmdline"
	"github.com/jim-ww/kage/socks"
	"github.com/jim-ww/kage/ui"
)

// Config is config.toml's shape and what the app reads. Defaults are
// pre-filled (defaultConfig) before unmarshaling over them, and stripped on
// write (stripDefaults). Bools are named so false is the default. Each
// embedded struct is a table of the file, its fields promoted so code reads
// cfg.MouseDisabled. Theme and Keybinds override parts of the defaults,
// resolved by ResolvedTheme/ResolvedKeyMap.
type Config struct {
	// Debug logs at debug level to <config dir>/kage/debug.log instead of
	// warn. The --debug flag or the KAGE_DEBUG environment variable turn
	// it on too.
	Debug bool `toml:"debug,omitempty"`
	// KeyringDisabled stops kage from ever reading passwords from the OS
	// keyring.
	KeyringDisabled bool `toml:"keyring_disabled,omitempty"`

	// Proxy is a SOCKS5 proxy everything kage does on the network goes
	// through, for every account without one of its own:
	// "socks5://127.0.0.1:9050" for Tor, or with a user name and password
	// "socks5://user:password@host:port". Nothing goes around it: while it's
	// down, kage is offline. Web links are copied rather than opened, as
	// your browser would go around it, and so are only kinds of files
	// opened that load nothing from the web. Setting or changing it has
	// accounts online reconnect at once.
	Proxy string `toml:"proxy,omitempty"`

	// Accounts are the XMPP accounts kage connects.
	Accounts []Account `toml:"accounts,omitempty"`

	UIConfig         `toml:"ui,omitempty"`
	ChatsConfig      `toml:"chats,omitempty"`
	MediaConfig      `toml:"media,omitempty"`
	DesktopConfig    `toml:"desktop,omitempty"`
	EncryptionConfig `toml:"encryption,omitempty"`
	CallsConfig      `toml:"calls,omitempty"`

	// ICEServers are STUN and TURN servers of your own for calls.
	ICEServers []ICEServer `toml:"ice_servers,omitempty"`

	LockConfig `toml:"lock,omitempty"`

	// Storage is where the local message history's password comes from.
	Storage StorageConfig `toml:"storage,omitempty"`

	// Theme is kage's colors.
	Theme ui.Theme `toml:"theme,omitempty"`
	// Keybinds changes keys, by name.
	Keybinds map[string]any `toml:"keybinds,omitempty"`

	// State is state.toml, what the app saves itself (see State).
	State State `toml:"-"`

	// Path is the file loaded, or where one would be written.
	Path string `toml:"-"`
}

// UIConfig is how kage looks and reacts to the mouse.
type UIConfig struct {
	// MouseDisabled turns mouse support (clicks, scrolling) off.
	MouseDisabled bool `toml:"mouse_disabled,omitempty"`
	// HoverSelectDisabled stops hovering a message from selecting it, so
	// only a click (or the keyboard) does.
	HoverSelectDisabled bool `toml:"hover_select_disabled,omitempty"`
	// ScrollbarDisabled hides the scrollbars beside the messages and the
	// chat list, giving their columns back.
	ScrollbarDisabled bool `toml:"scrollbar_disabled,omitempty"`
	// IconsDisabled shows plain-text tags in place of icons, for fonts
	// without them.
	IconsDisabled bool `toml:"icons_disabled,omitempty"`
	// ShowEncryptedIcon shows a lock next to encrypted messages.
	ShowEncryptedIcon bool `toml:"show_encrypted_icon,omitempty"`
	// TimeLayout is a custom Go time layout for message timestamps;
	// unset means the default bare "15:04" (dates are shown via a
	// once-per-day divider line, not repeated on every message).
	TimeLayout string `toml:"time_layout,omitempty"`
	// NoticeDuration is how many seconds an in-app notice stays on
	// screen.
	NoticeDuration int `toml:"notice_duration,omitempty"`
	// EditMaxHeight caps the message box's rows while editing a message;
	// 0 is about half the chat pane.
	EditMaxHeight int `toml:"edit_max_height,omitempty"`
	// TransferProgressHidden leaves parts out of a file transfer's progress
	// line: any of "bar", "percent", "speed" and "time_left".
	TransferProgressHidden []ui.TransferPart `toml:"transfer_progress_hidden,omitempty"`
	// FilePickerFilesFirst lists files before directories in the file
	// picker.
	FilePickerFilesFirst bool `toml:"file_picker_files_first,omitempty"`
	// KeyboardLayouts are your keyboard layouts, as setxkbmap names them
	// (["us", "ru"], "ru(phonetic)" for a variant). Key bindings work by
	// key position on every layout, but terminals without the Kitty
	// keyboard protocol (xterm, GNOME Terminal, Konsole, tmux) only say
	// which character was typed, so kage looks it up in your layouts to
	// find the key. Unset, they're asked of the desktop (sway, Hyprland,
	// GNOME, KDE, X11).
	KeyboardLayouts []string `toml:"keyboard_layouts,omitempty"`
	// ContactColors tints contacts' names in the chat list, by bare JID, as
	// "#rgb" or "#rrggbb".
	ContactColors map[string]string `toml:"contact_colors,omitempty"`
}

// ChatsConfig is how chats behave.
type ChatsConfig struct {
	// OpenLastChatDisabled stops reopening, on startup, the chat last
	// opened in the account that opens first.
	OpenLastChatDisabled bool `toml:"open_last_chat_disabled,omitempty"`
	// Autofocus selects and scrolls to new messages in the open chat as
	// they arrive: "own" (yours), "others" (everyone else's) or "all".
	// Unset, the chat only follows along if it's scrolled to the bottom.
	Autofocus ui.Autofocus `toml:"autofocus,omitempty"`
	// AutoUnhideDisabled keeps a hidden chat hidden when a message arrives.
	AutoUnhideDisabled bool `toml:"auto_unhide_disabled,omitempty"`
	// ChatStatesDisabled stops telling contacts you're typing, or away from
	// their chat (XEP-0085 chat states).
	ChatStatesDisabled bool `toml:"chat_states_disabled,omitempty"`
	// LinkPreviews fetches the links in messages to show a card of the
	// page (site, title, description, picture) under them. Off by default:
	// fetching a link tells its host the message was read, and from where.
	LinkPreviews bool `toml:"link_previews,omitempty"`
	// StripLinkTrackersDisabled sends web links as you typed them.
	// Otherwise the parameters in them that only tell who shared a link
	// (utm_source, fbclid, YouTube's si and the like) are removed as you
	// send, and kage says so. A link in `code` is left as it is.
	StripLinkTrackersDisabled bool `toml:"strip_link_trackers_disabled,omitempty"`
	// HistoryPageSize is the number of messages loaded per chat at a
	// time (when it opens, and each time older ones are loaded).
	HistoryPageSize int `toml:"history_page_size,omitempty"`
	// MaxMessagesPerChat caps how many messages are kept in memory per
	// chat.
	MaxMessagesPerChat int `toml:"max_messages_per_chat,omitempty"`
}

// MediaConfig is pictures, videos and other attachments.
type MediaConfig struct {
	// AvatarsDisabled leaves avatars out of the chat list and the account
	// switcher. A chat's info screen and your own avatar's menu show them
	// regardless.
	AvatarsDisabled bool `toml:"avatars_disabled,omitempty"`
	// AvatarsAnimationDisabled shows animated (GIF) avatars' first frame
	// only. Otherwise one plays where it's looked at: on the selected row
	// of the chat list or the account switcher while it has focus, and on a
	// chat's info screen and in the avatar menu when drawn with characters
	// (drawn in sixel, those show it still, at full size).
	AvatarsAnimationDisabled bool `toml:"avatars_animation_disabled,omitempty"`
	// Deprecated: AvatarsAnimated is what avatars do now unless
	// avatars_animation_disabled, read so a config.toml that sets it still
	// loads.
	AvatarsAnimated bool `toml:"avatars_animated,omitempty"`
	// MediaPreviewsDisabled stops drawing image and video attachments in
	// the chat. Only downloaded attachments are ever previewed.
	MediaPreviewsDisabled bool `toml:"previews_disabled,omitempty"`
	// MediaPreviewHeight caps a preview's height in rows. Drawn with
	// characters, that's also its resolution (two pixels per row); a
	// terminal showing sixel graphics draws it at full resolution.
	MediaPreviewHeight int `toml:"preview_height,omitempty"`
	// MediaPreviewsSixelDisabled draws previews and avatars with characters
	// even in a terminal that shows sixel graphics. The chat list and the
	// account switcher show avatars only in sixel: at the size of a row,
	// characters can't draw a face.
	MediaPreviewsSixelDisabled bool `toml:"previews_sixel_disabled,omitempty"`
	// RoundAvatarsDisabled draws the chat list's and the account
	// switcher's avatars square. Round is for those only, drawn in sixel: a
	// chat's info screen and the avatar menu show the picture whole.
	RoundAvatarsDisabled bool `toml:"round_avatars_disabled,omitempty"`
	// MediaPreviewNamesShown keeps a previewed attachment's name line
	// above its picture. Off by default: the picture is the attachment,
	// and one with no preview yet still shows its name.
	MediaPreviewNamesShown bool `toml:"preview_names_shown,omitempty"`
	// AutoDownload is whose image and video attachments kage downloads
	// as messages arrive (including those caught up on after being
	// offline, never older history): "off"; "contacts", your own and your
	// contacts', in a group chat too where it shows who a nick is; or
	// "all", strangers' too. Downloading a link tells its server, which
	// whoever sent it may run, your address and that you're online. Only
	// public addresses are downloaded from, and your own server's, so a
	// link can't reach anything else on your machine or network. Any
	// attachment can still be downloaded from its message's menu.
	AutoDownload AutoDownload `toml:"auto_download,omitempty"`
	// Deprecated: AutoDownloadDisabled is auto_download = "off", read so
	// a config.toml that sets it still loads.
	AutoDownloadDisabled bool `toml:"auto_download_disabled,omitempty"`
	// HTTPAvatars is whose avatars kage fetches when they're only hosted on
	// a web server rather than on their XMPP server (XEP-0084): "off";
	// "contacts", your own and your contacts'; or "all", strangers' too.
	// Fetching one tells that server, which whoever set the avatar may run,
	// your address and that you're online.
	HTTPAvatars HTTPAvatars `toml:"http_avatars,omitempty"`
	// AutoDownloadMaxMB is the largest attachment auto-download fetches, in
	// MiB.
	AutoDownloadMaxMB int `toml:"auto_download_max_mb,omitempty"`
	// StripPhotoMetadataDisabled sends photos as they are. Otherwise JPEG,
	// PNG and WebP ones go without what they say beyond the picture, such
	// as where and when they were taken and with which camera, their
	// quality untouched; kage tells you when it can't do that for a photo
	// or video, as for HEIC and MP4. Your own copy isn't changed, and the
	// file's name is sent as it is.
	StripPhotoMetadataDisabled bool `toml:"strip_photo_metadata_disabled,omitempty"`
	// AttachmentsDir is the directory downloaded attachments are kept
	// in for viewing; unset means kage/attachments in the user cache
	// directory ($XDG_CACHE_HOME on Linux). Files from end-to-end
	// encrypted chats are kept there decrypted: kage takes group and
	// other access off the default directory at startup, but leaves one
	// set here as it is, so don't point it at a shared folder.
	AttachmentsDir string `toml:"attachments_dir,omitempty"`
}

// DesktopConfig is kage outside its window: notifications and the tray icon.
type DesktopConfig struct {
	// NotificationsDisabled turns desktop notifications for incoming
	// messages off.
	NotificationsDisabled bool `toml:"notifications_disabled,omitempty"`
	// TrayMono uses the white tray icon, for panels that tint icons
	// themselves.
	TrayMono bool `toml:"tray_mono,omitempty"`
	// TerminalCmd is the terminal emulator to launch from the tray icon;
	// unset means $TERMINAL, then xdg-terminal-exec, then the first
	// common terminal found.
	TerminalCmd string `toml:"terminal_cmd,omitempty"`
}

// EncryptionConfig is end-to-end encryption.
type EncryptionConfig struct {
	// DefaultEncryptionMode is a chat's encryption until one is picked
	// for it: "omemo-v1", "omemo-v2", "gpg" or "none".
	DefaultEncryptionMode string `toml:"default_mode,omitempty"`
	// GPGDisabled turns GPG encryption off entirely: gpg is never run,
	// and chats can't pick it.
	GPGDisabled bool `toml:"gpg_disabled,omitempty"`
	// Trust decides which of a contact's OMEMO devices and GPG keys
	// messages are encrypted for: "blind" trusts every one; "btbv" (blind
	// trust before verification) trusts new ones until you verify one of
	// the contact's, then waits for you to approve each new one; "manual"
	// waits for you to approve every new one. The same goes for your own
	// other OMEMO devices.
	Trust string `toml:"trust,omitempty"`
}

// CallsConfig is voice and video calls.
type CallsConfig struct {
	// Relay is who you connect to through a relay only, a TURN server, so
	// that they don't learn your IP address: "off" for nobody; "strangers"
	// for people who aren't your contacts; or "all". The relay does learn
	// it, and adds some delay. With none, neither from your server nor in
	// ice_servers, such a call isn't made or answered, and a file sent
	// directly goes through the servers instead.
	Relay Relay `toml:"relay,omitempty"`
	// VideoQuality is the quality of the video you send: "very_low",
	// "low", "medium" or "high". Also picked from the call menu.
	VideoQuality string `toml:"video_quality,omitempty"`
	// ScreenRecorder is the program capturing the screen to share it:
	// "gpu-screen-recorder" (encodes on the GPU) or "wf-recorder" (on the
	// CPU).
	ScreenRecorder string `toml:"screen_recorder,omitempty"`
	// VideoArgs are options for the capture programs, a table per
	// program: wf_recorder, gpu_screen_recorder, camera_input (ffmpeg,
	// before -i), camera (ffmpeg, the encoder) and vp8_transcode. Each
	// flag = value replaces kage's value for that flag, or is added after
	// kage's options; true passes a flag alone, false drops kage's. Flags
	// holding key=value settings (wf-recorder's -p, gpu-screen-recorder's
	// -ffmpeg-video-opts) take a table, merged per key. A value set here
	// holds at every video quality. Flags the call depends on (output,
	// codec, container, H.264 profile) are refused. E.g.:
	//
	//	[calls.video_args.camera_input]
	//	"-input_format" = "mjpeg"
	//	[calls.video_args.gpu_screen_recorder]
	//	"-f" = 30
	VideoArgs map[string]map[string]any `toml:"video_args,omitempty"`
}

// ICEServer is a STUN or TURN server of your own that calls find their way
// to the other side through. Calls also use those your XMPP server offers
// (XEP-0215); this is for a server that offers none, or for using your own
// alongside them. Repeat the table for each server.
type ICEServer struct {
	// URL is the server's address: "stun:host:port", "stuns:host:port",
	// "turn:host:port" or "turns:host:port", with "?transport=tcp" after a
	// TURN server reached over TCP.
	URL string `toml:"url"`
	// Username is the TURN server's user name.
	Username string `toml:"username,omitempty"`
	// PasswordCmd is a shell command printing the TURN server's password,
	// run as each call starts.
	PasswordCmd string `toml:"password_cmd,omitempty"`
	// Password is the TURN server's password, in plain text: prefer
	// password_cmd.
	Password string `toml:"password,omitempty"`
}

// LockConfig is locking kage, so that it shows nothing until the storage
// password is typed.
type LockConfig struct {
	// LockAtStart has kage ask for the storage password each time you open
	// it, unless another of its windows is open already. It takes a storage
	// password.
	LockAtStart bool `toml:"at_start,omitempty"`
	// LockAfterMinutes locks kage by itself after that many minutes
	// without a key pressed or the mouse moved in it, though not during a
	// call; 0 never does. It takes a storage password.
	LockAfterMinutes int `toml:"after_minutes,omitempty"`
}

// StorageConfig is the password the message history kept on this computer
// is encrypted under, one for every account. Without one, history is
// stored as is.
type StorageConfig struct {
	// PasswordCmd is a shell command printing the password.
	PasswordCmd string `toml:"password_cmd,omitempty"`
	// Password is the password itself, in plain text: prefer
	// password_cmd or the keyring.
	Password string `toml:"password,omitempty"`
}

// DefaultHistoryPageSize is how many messages are loaded per chat at a time
// when history_page_size isn't set in config.toml.
const DefaultHistoryPageSize = 60

// DefaultMaxMessagesPerChat is how many messages are kept loaded per chat
// when max_messages_per_chat isn't set in config.toml.
const DefaultMaxMessagesPerChat = 120

// DefaultNoticeDurationSeconds is how long (in seconds) an in-app
// notification toast stays visible before auto-dismissing when
// notice_duration isn't set in config.toml.
const DefaultNoticeDurationSeconds = 3

// DefaultVideoQuality is the capture profile used when video_quality isn't
// set in config.toml.
const DefaultVideoQuality = "medium"

// DefaultScreenRecorder is the screen-share capture program used when
// screen_recorder isn't set in config.toml.
const DefaultScreenRecorder = "gpu-screen-recorder"

// DefaultAutoDownloadMaxMB is the largest attachment auto-downloaded when
// auto_download_max_mb isn't set in config.toml.
const DefaultAutoDownloadMaxMB = 20

// DefaultEncryptionMode is the outgoing encryption mode a chat starts with
// when default_encryption_mode isn't set in config.toml.
const DefaultEncryptionMode = "omemo-v1"

// ValidEncryptionMode reports whether mode is an outgoing encryption mode.
func ValidEncryptionMode(mode string) bool {
	switch mode {
	case "omemo-v1", "omemo-v2", "gpg", "none":
		return true
	}
	return false
}

// Defaults is the configuration with no config.toml.
func Defaults() Config { return defaultConfig() }

// AutoDownload is MediaConfig.AutoDownload: whose attachments are
// downloaded unasked.
type AutoDownload string

const (
	AutoDownloadOff      AutoDownload = "off"
	AutoDownloadContacts AutoDownload = "contacts"
	AutoDownloadAll      AutoDownload = "all"
)

// Relay is CallsConfig.Relay: who only gets to us through a relay.
type Relay string

const (
	RelayOff       Relay = "off"
	RelayStrangers Relay = "strangers"
	RelayAll       Relay = "all"
)

// HTTPAvatars is MediaConfig.HTTPAvatars: whose avatars hosted over HTTP
// are fetched.
type HTTPAvatars string

const (
	HTTPAvatarsOff      HTTPAvatars = "off"
	HTTPAvatarsContacts HTTPAvatars = "contacts"
	HTTPAvatarsAll      HTTPAvatars = "all"
)

// OMEMO trust policies, for EncryptionConfig.Trust.
const (
	TrustBlind  = "blind"
	TrustBTBV   = "btbv"
	TrustManual = "manual"
)

// defaultConfig returns the Config to pre-fill before unmarshaling a file on
// top of it, so an absent toml key leaves the default in place. Theme/
// Keybinds are deliberately left zero — see Config's doc.
func defaultConfig() Config {
	return Config{
		UIConfig: UIConfig{
			NoticeDuration: DefaultNoticeDurationSeconds,
		},
		ChatsConfig: ChatsConfig{
			HistoryPageSize:    DefaultHistoryPageSize,
			MaxMessagesPerChat: DefaultMaxMessagesPerChat,
		},
		MediaConfig: MediaConfig{
			MediaPreviewHeight: ui.DefaultMediaPreviewHeight,
			AutoDownloadMaxMB:  DefaultAutoDownloadMaxMB,
			AutoDownload:       AutoDownloadContacts,
			HTTPAvatars:        HTTPAvatarsContacts,
		},
		EncryptionConfig: EncryptionConfig{
			DefaultEncryptionMode: DefaultEncryptionMode,
			Trust:                 TrustBTBV,
		},
		CallsConfig: CallsConfig{
			Relay:          RelayOff,
			VideoQuality:   DefaultVideoQuality,
			ScreenRecorder: DefaultScreenRecorder,
		},
	}
}

// NoticeDurationValue returns NoticeDuration as a time.Duration.
func (c Config) NoticeDurationValue() time.Duration {
	return time.Duration(c.NoticeDuration) * time.Second
}

// ResolvedTheme returns the theme to render with: the preset c.Theme names
// (the terminal's own colors by default) with any colors c.Theme sets
// overlaid on top.
func (c Config) ResolvedTheme() ui.Theme {
	base, ok := ui.ThemePreset(c.Theme.Preset)
	if !ok {
		base = ui.DefaultTheme() // rejected at load; see loadConfigFile
	}
	return mergeTheme(base, c.Theme)
}

// ResolvedKeyMap returns the keymap to use: DefaultKeyMap with any bindings
// in c.Keybinds overlaid on top.
func (c Config) ResolvedKeyMap() (ui.KeyMap, error) {
	return applyKeybinds(ui.DefaultKeyMap, c.Keybinds)
}

// DefaultAccountIndex is the index into Accounts of the one set to open
// first on startup, -1 for none.
func (c Config) DefaultAccountIndex() int { return c.accountIndex(c.State.DefaultAccount) }

// accountIndex is jid's index into Accounts, or -1.
func (c Config) accountIndex(jid string) int {
	return slices.IndexFunc(c.Accounts, func(a Account) bool { return a.JID == jid })
}

// StartChat is where the TUI comes up: the index of the default account, else
// of the one last in use, else 0, and the chat last opened in that account,
// "" for none or if OpenLastChatDisabled.
func (c Config) StartChat() (account int, address string) {
	account = c.DefaultAccountIndex()
	if account < 0 {
		account = max(c.accountIndex(c.State.LastAccount), 0)
	}
	if c.OpenLastChatDisabled || account >= len(c.Accounts) {
		return account, ""
	}
	return account, c.State.LastChats[c.Accounts[account].JID]
}

// File is name's path in kage's own directory under the user config dir,
// created if need be - the database, socket, lock and logs all live there.
func File(name string) (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	dir = filepath.Join(dir, "kage")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	return filepath.Join(dir, name), nil
}

// Load reads path, else $KAGE_CONFIG, else defaultConfigPath. Only the last
// may be missing: it's the defaults then. Never one just lying in the
// current directory: a config can run commands.
func Load(path string) (Config, error) {
	defaultPath, defaultErr := defaultConfigPath()
	path = cmp.Or(path, strings.TrimSpace(os.Getenv("KAGE_CONFIG")), defaultPath)
	if path == "" {
		return defaultConfig(), defaultErr
	}
	cfg, found, err := loadConfigFile(path)
	if err != nil {
		return defaultConfig(), err
	}
	// The default one is also asked for by path: by the TUI, of the daemon.
	if !found && path != defaultPath {
		return defaultConfig(), fmt.Errorf("config %q: no such file (to start a new one, create it empty)", path)
	}
	cfg.Path = path
	return loadStateInto(cfg)
}

// loadStateInto loads state.toml into cfg.State, its account statuses over
// config's: they're the latest choice. An account with no proxy of its own
// gets config's.
func loadStateInto(cfg Config) (Config, error) {
	st, err := loadState(cfg.Path)
	if err != nil {
		return cfg, err
	}
	cfg.State = st
	for i, acct := range cfg.Accounts {
		cfg.Accounts[i].Proxy = cmp.Or(acct.Proxy, cfg.Proxy)
		if status, ok := st.AccountStatuses[acct.JID]; ok {
			cfg.Accounts[i].Status = status
		}
	}
	return cfg, nil
}

// loadConfigFile pre-fills defaultConfig() and unmarshals path on top of it.
// found is false (with a zero error) when path doesn't exist.
func loadConfigFile(path string) (cfg Config, found bool, err error) {
	cfg = defaultConfig()
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return cfg, false, nil
		}
		return cfg, false, fmt.Errorf("read config %q: %w", path, err)
	}
	dec := toml.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&cfg); err != nil {
		var strict *toml.StrictMissingError
		if errors.As(err, &strict) {
			return cfg, false, fmt.Errorf("config %q: unknown settings:\n%s", path, strict.String())
		}
		return cfg, false, fmt.Errorf("parse config %q: %w", path, err)
	}
	if _, ok := ui.ThemePreset(cfg.Theme.Preset); !ok {
		return cfg, false, fmt.Errorf("config %q: theme preset = %q, want %q or %q", path, cfg.Theme.Preset, ui.ThemeTerminal, ui.ThemeTokyoNight)
	}
	if _, err := cmdline.Parse(cfg.VideoArgs); err != nil {
		return cfg, false, fmt.Errorf("config %q: %w", path, err)
	}
	if _, err := socks.Parse(cfg.Proxy); err != nil {
		return cfg, false, fmt.Errorf("config %q: proxy: %w", path, err)
	}
	for _, a := range cfg.Accounts {
		if _, err := socks.Parse(a.Proxy); err != nil {
			return cfg, false, fmt.Errorf("config %q: proxy of %s: %w", path, a.JID, err)
		}
	}
	for _, s := range cfg.ICEServers {
		if err := s.check(); err != nil {
			return cfg, false, fmt.Errorf("config %q: ice_servers: %w", path, err)
		}
	}
	if !ValidEncryptionMode(cfg.DefaultEncryptionMode) {
		return cfg, false, fmt.Errorf("config %q: encryption.default_mode = %q, want \"omemo-v1\", \"omemo-v2\", \"gpg\" or \"none\"", path, cfg.DefaultEncryptionMode)
	}
	switch cfg.Trust {
	case TrustBlind, TrustBTBV, TrustManual:
	default:
		return cfg, false, fmt.Errorf("config %q: encryption.trust = %q, want %q, %q or %q", path, cfg.Trust, TrustBlind, TrustBTBV, TrustManual)
	}
	for _, p := range cfg.TransferProgressHidden {
		if !p.Valid() {
			return cfg, false, fmt.Errorf("config %q: transfer_progress_hidden has %q, want \"bar\", \"percent\", \"speed\" or \"time_left\"", path, p)
		}
	}
	switch cfg.AutoDownload {
	case AutoDownloadOff, AutoDownloadContacts, AutoDownloadAll:
	default:
		return cfg, false, fmt.Errorf("config %q: media.auto_download = %q, want %q, %q or %q", path, cfg.AutoDownload, AutoDownloadOff, AutoDownloadContacts, AutoDownloadAll)
	}
	switch cfg.HTTPAvatars {
	case HTTPAvatarsOff, HTTPAvatarsContacts, HTTPAvatarsAll:
	default:
		return cfg, false, fmt.Errorf("config %q: media.http_avatars = %q, want %q, %q or %q", path, cfg.HTTPAvatars, HTTPAvatarsOff, HTTPAvatarsContacts, HTTPAvatarsAll)
	}
	switch cfg.Relay {
	case RelayOff, RelayStrangers, RelayAll:
	default:
		return cfg, false, fmt.Errorf("config %q: calls.relay = %q, want %q, %q or %q", path, cfg.Relay, RelayOff, RelayStrangers, RelayAll)
	}
	if cfg.LockAfterMinutes < 0 {
		return cfg, false, fmt.Errorf("config %q: lock.after_minutes = %d, want 0 (never) or more", path, cfg.LockAfterMinutes)
	}
	if cfg.AutoDownloadDisabled {
		cfg.AutoDownload, cfg.AutoDownloadDisabled = AutoDownloadOff, false
	}
	cfg.AvatarsAnimated = false
	if !cfg.Autofocus.Valid() {
		return cfg, false, fmt.Errorf("config %q: autofocus = %q, want \"own\", \"others\" or \"all\"", path, cfg.Autofocus)
	}
	return cfg, true, nil
}

// stripDefaults zeroes cfg's fields equal to def's, those of its tables
// one by one, so omitempty leaves them out of the file.
func stripDefaults(cfg *Config, def Config) {
	stripFields(reflect.ValueOf(cfg).Elem(), reflect.ValueOf(def))
}

func stripFields(v, d reflect.Value) {
	for i := 0; i < v.NumField(); i++ {
		f := v.Field(i)
		if !f.CanSet() {
			continue
		}
		if v.Type().Field(i).Anonymous && f.Kind() == reflect.Struct {
			stripFields(f, d.Field(i))
			continue
		}
		if reflect.DeepEqual(f.Interface(), d.Field(i).Interface()) {
			f.Set(reflect.Zero(f.Type()))
		}
	}
}

func applyKeybinds(keys ui.KeyMap, binds map[string]any) (ui.KeyMap, error) {
	byName := make(map[string]ui.Keybind, len(ui.Keybinds))
	for _, kb := range ui.Keybinds {
		byName[kb.Name] = kb
	}
	for name, raw := range binds {
		kb, ok := byName[name]
		if !ok {
			return ui.DefaultKeyMap, fmt.Errorf("unknown keybind %q", name)
		}
		override, err := normalizeKeys(raw)
		if err != nil {
			return ui.DefaultKeyMap, fmt.Errorf("invalid keybind %q: %w", name, err)
		}
		b := kb.Binding(&keys)
		*b = ui.NewBinding(override, b.Help().Desc)
	}
	return keys, nil
}

func normalizeKeys(raw any) ([]string, error) {
	switch v := raw.(type) {
	case string:
		if strings.TrimSpace(v) == "" {
			return nil, fmt.Errorf("binding cannot be empty")
		}
		return []string{v}, nil
	case []any:
		keys := make([]string, 0, len(v))
		for _, item := range v {
			s, ok := item.(string)
			if !ok {
				return nil, fmt.Errorf("expected string array")
			}
			if strings.TrimSpace(s) == "" {
				return nil, fmt.Errorf("binding cannot be empty")
			}
			keys = append(keys, s)
		}
		return keys, nil
	default:
		return nil, fmt.Errorf("expected string or string array")
	}
}

func mergeTheme(base, override ui.Theme) ui.Theme {
	if override.AppBg != "" {
		base.AppBg = override.AppBg
	}
	if override.PanelEdge != "" {
		base.PanelEdge = override.PanelEdge
	}
	if override.ThemFg != "" {
		base.ThemFg = override.ThemFg
	}
	if override.TextMuted != "" {
		base.TextMuted = override.TextMuted
	}
	if override.Time != "" {
		base.Time = override.Time
	}
	if override.BorderD != "" {
		base.BorderD = override.BorderD
	}
	if override.BorderA != "" {
		base.BorderA = override.BorderA
	}
	if override.AccentCyan != "" {
		base.AccentCyan = override.AccentCyan
	}
	if override.ReplyFg != "" {
		base.ReplyFg = override.ReplyFg
	}
	if override.PopupDanger != "" {
		base.PopupDanger = override.PopupDanger
	}
	if override.FilterMatch != "" {
		base.FilterMatch = override.FilterMatch
	}
	if override.NickMe != "" {
		base.NickMe = override.NickMe
	}
	if override.NickThem != "" {
		base.NickThem = override.NickThem
	}
	if override.StatusFg != "" {
		base.StatusFg = override.StatusFg
	}
	if override.NoticeBg != "" {
		base.NoticeBg = override.NoticeBg
	}
	if override.NoticeFg != "" {
		base.NoticeFg = override.NoticeFg
	}
	return base
}
