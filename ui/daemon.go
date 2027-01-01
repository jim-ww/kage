package ui

import (
	"time"
)

// Daemon is everything the UI asks of the kage daemon, which owns the XMPP
// connections, storage and config - ui knows nothing of either. The
// methods returning Msg or Cmd, and those that send something, may block on
// the network or on a slow scan of storage, so ui runs them off Update; the
// rest are quick local writes, called straight from it.
type Daemon interface {
	// ── Messages ────────────────────────────────────────────────────────

	// Send delivers an outgoing message from account accountIdx to "to" (a
	// bare/full JID), returning the ID it was sent with. A non-nil err is
	// either ErrQueued (see its doc comment) or a real failure - the
	// caller must not treat the two the same way.
	Send(accountIdx int, to, body string, opts SendOptions) (id string, err error)
	// MarkRetracted flags a message as locally deleted without sending
	// anything - deleting someone else's message, which XEP-0424 can't
	// retract. Its content stays in storage, only flagged.
	MarkRetracted(accountIdx int, to, id string) error
	// SetTyping sends a XEP-0085 chat state for what the user is doing in
	// the compose box for "to".
	SetTyping(accountIdx int, to string, typing Typing) error
	// DeleteQueued discards a still-pending message (Message.LocalID) for
	// good, without ever sending it. Not an error if nothing's queued under
	// localID any more.
	DeleteQueued(accountIdx int, localID string) error
	// PurgeMessage erases an already-retracted message and its reactions
	// from local storage - the second step of the two-step delete. Local
	// only; not an error if nothing matches id any more.
	PurgeMessage(accountIdx int, to, id string) error

	// ── Files ───────────────────────────────────────────────────────────

	// FileTransferAction accepts, declines or cancels the Jingle file
	// transfer that is message id in chat.
	FileTransferAction(accountIdx int, chat, id string, action FileTransferAction) error
	// SendFileDirect offers path to "to" over Jingle, not uploaded: its
	// message follows the transfer. It's encrypted end to end, or plain
	// only when plain is set: when it can't be encrypted and plain isn't,
	// nothing is sent and unencrypted says why.
	SendFileDirect(accountIdx int, to, path string, plain bool) (unencrypted string, err error)
	// UploadFile uploads a file (XEP-0363), applying the chat's encryption, without
	// sending it - an attachment staged for the next message. text and opts
	// are that message: offline, the upload and send are queued whole, and
	// the result comes back Queued rather than failed, so the caller must
	// not Send for it too.
	UploadFile(accountIdx int, to, path, text string, opts SendOptions) Msg
	// CancelUpload aborts the upload of path, if it's still running.
	CancelUpload(path string)

	// ── History ─────────────────────────────────────────────────────────

	// LoadHistoryWindow loads a window of a chat's stored history around
	// anchor - half older than it, half newer or equal - or its latest
	// messages for a nil anchor: paging, jumping to the latest message and
	// jumping to a search result are all this.
	LoadHistoryWindow(accountIdx int, to string, anchor *HistoryAnchor) Cmd
	// SearchHistory finds the messages of a chat's whole stored history
	// containing query.
	SearchHistory(accountIdx int, to, query string) Cmd
	// ChatFiles lists the messages of a chat's whole stored history that
	// carry attachments, oldest first.
	ChatFiles(accountIdx int, to string) Cmd
	// MessageDays lists the local days a chat has stored messages on,
	// oldest first.
	MessageDays(accountIdx int, to string) ([]time.Time, error)

	// ── Contacts and chats ──────────────────────────────────────────────

	// RenameContact sets a contact's display name, a roster set (RFC 6121).
	RenameContact(accountIdx int, address, name string) error
	AddContact(accountIdx int, address string) Msg
	RemoveContact(accountIdx int, address string) Msg
	ResubscribeContact(accountIdx int, address string) Msg
	// AnswerSubscription answers a contact's request to see our presence:
	// allowed, or denied. Network I/O, run as a Cmd. Returns
	// SubscriptionAnsweredMsg.
	AnswerSubscription(accountIdx int, address string, allow bool) Msg
	// SetBlocked blocks or unblocks a contact on the server (XEP-0191),
	// or in kage alone where the server can't; network I/O, run as a
	// Cmd. Returns BlockedSetMsg.
	SetBlocked(accountIdx int, address string, blocked bool) Msg
	// JoinRoom enters a group chat (XEP-0045) as nick, bookmarking it
	// (XEP-0402); slow, run as a Cmd. Returns RoomJoinedMsg once the
	// room let us in or refused.
	JoinRoom(accountIdx int, room, nick, password string) Msg
	// LeaveRoom exits a group chat and drops its bookmark; history stays.
	// Returns RoomLeftMsg.
	LeaveRoom(accountIdx int, room string) Msg
	// DestroyRoom destroys a room we own (everyone in it is removed) and
	// drops its bookmark; history stays. Returns RoomDestroyedMsg.
	DestroyRoom(accountIdx int, room string) Msg
	// SetRoomNick changes our nick in a room. Returns RoomNickSetMsg.
	SetRoomNick(accountIdx int, room, nick string) Msg
	// SetRoomSubject changes a room's subject, once the room took it.
	// Returns RoomSubjectSetMsg.
	SetRoomSubject(accountIdx int, room, subject string) Msg
	// InviteToRoom invites someone to a room, making them a member of a
	// members-only one we administer. Returns RoomInviteSentMsg.
	InviteToRoom(accountIdx int, room, who string) Msg
	// RoomAffiliations reads a room's owners, admins, members and bans, as
	// many of them as it shows us; slow, run as a Cmd. Returns
	// RoomAffiliationsMsg.
	RoomAffiliations(accountIdx int, room string) Msg
	// SetRoomAffiliation makes address an owner, admin, member or outcast
	// (banned) of a room, or, "none", none of them; slow, run as a Cmd.
	// Returns RoomAffiliationSetMsg.
	SetRoomAffiliation(accountIdx int, room, address, affiliation string) Msg
	// RoomRegistration asks a room what registering with it takes; slow,
	// run as a Cmd. Returns RoomRegistrationMsg.
	RoomRegistration(accountIdx int, room string) Msg
	// RegisterWithRoom registers with a room, its form filled in with
	// values, by Var. Slow, run as a Cmd. Returns RoomRegisteredMsg.
	RegisterWithRoom(accountIdx int, room string, values map[string]string) Msg
	// RequestVoice asks a room's moderators to let us speak in it, where
	// we're a visitor. Returns VoiceRequestedMsg.
	RequestVoice(accountIdx int, room string) Msg
	// ModerateMessage removes someone's message id in a room for everyone,
	// as one of its moderators. Returns MessageModeratedMsg.
	ModerateMessage(accountIdx int, room, id string) Msg
	// DeclineRoomInvite declines inviter's invitation to room, one the
	// room relayed (RoomInviteMsg.Mediated). Returns
	// RoomInviteDeclineSentMsg.
	DeclineRoomInvite(accountIdx int, room, inviter string) Msg
	// ModerateOccupant applies a Mod* action to nick in a room. Returns
	// OccupantModeratedMsg.
	ModerateOccupant(accountIdx int, room, nick, action string) Msg
	// CreateRoom makes a room on the account's server, as a private group
	// or a public channel, joins it and invites invitees; localpart "" is
	// made up. Slow, run as a Cmd. Returns RoomCreatedMsg.
	CreateRoom(accountIdx int, name, localpart string, public bool, invitees []string) Msg
	// RoomSettings reads a room's settings, for its owners; slow, run as a
	// Cmd. Returns RoomSettingsMsg.
	RoomSettings(accountIdx int, room string) Msg
	// SaveRoomSettings changes the settings in values, by Var. Slow, run
	// as a Cmd. Returns RoomSettingsSavedMsg.
	SaveRoomSettings(accountIdx int, room string, values map[string]string) Msg
	// StartChat makes a chat with address, locally: no roster item or
	// subscription request. Returns ChatStartedMsg.
	StartChat(accountIdx int, address string) Msg
	// ResyncChat re-walks a chat's server archive for messages an earlier
	// sync missed; slow, run as a Cmd. Returns ChatResyncedMsg.
	ResyncChat(accountIdx int, address string) Msg
	// SetChatFlag turns a chat's ChatHidden, ChatPinned or ChatMuted on or
	// off - all local and reversible.
	SetChatFlag(accountJID, chatAddress string, flag ChatSetting, on bool) error
	// SetChatEncryption sets a chat's outgoing encryption: "omemo-v1",
	// "omemo-v2", "gpg" or "none" (see encryptionModes).
	SetChatEncryption(accountIdx int, peerJID, mode string) error
	// ResetChatUnread clears a chat's unread count; counting is the
	// daemon's (ChatUnreadMsg), which alone knows whether any attached TUI
	// shows the chat.
	ResetChatUnread(accountJID, chatAddress string) error
	ChatUnreadCounts(accountJID string) (map[string]int, error)
	// RetryGPGDecrypt decrypts the account's messages that arrived while its
	// gpg key was locked (see GPGLockedMsg).
	RetryGPGDecrypt(accountIdx int) error
	// SaveDraft stores a chat's unsent text; "" clears it.
	SaveDraft(accountJID, chatAddress, text string) error

	// ── Accounts ────────────────────────────────────────────────────────

	// AddAccount connects and saves a new account - registering it on the
	// server first (XEP-0077) when register is set, which a server asking
	// for more answers with a SignupFormMsg.
	AddAccount(jid, password, gpgKeyID string, register bool) Msg
	// AnswerSignup fills in the SignupFormMsg's form, by field; it ends as
	// AddAccount does, maybe with another form.
	AnswerSignup(answers map[string]string) Msg
	// CancelSignup gives up the registration waiting for an answer.
	CancelSignup()
	// RemoveAccount disconnects an account and drops it from config, and its
	// password from the keyring; its local history and keys are kept.
	RemoveAccount(accountIdx int) Msg
	// DeleteAccount deletes the account from its server, then removes it as
	// RemoveAccount does (AccountRemovedMsg or AccountRemoveErrorMsg).
	DeleteAccount(accountIdx int) Msg
	// SetAccountStatus sets and saves an account's own presence:
	// PresenceOffline disconnects it, anything else connects it if needed.
	SetAccountStatus(accountIdx int, status Presence) Msg
	// SetOwnAvatar publishes the account's avatar (XEP-0084);
	// RemoveOwnAvatar removes it.
	SetOwnAvatar(accountIdx int, path string) error
	RemoveOwnAvatar(accountIdx int) error
	// SyncOwnAvatar fetches the account's published avatar into the cache,
	// as AvatarUpdatedMsg reports, should it differ from the cached one.
	SyncOwnAvatar(accountIdx int) Msg
	// FetchOwnDeviceList and PurgeOwnDeviceList read and republish the
	// account's own OMEMO device lists (v1 and v2).
	FetchOwnDeviceList(accountIdx int) Msg
	// OwnKeys is the account's own OMEMO devices to vouch for: the one kage
	// is and those the user verified (OwnKeysMsg).
	OwnKeys(accountIdx int) Msg
	// PeerDevices lists jid's OMEMO devices with their trust
	// (PeerDevicesMsg). SetDeviceTrust sets one's (DeviceTrustSetMsg);
	// every TUI then hears DeviceTrustChangedMsg.
	PeerDevices(accountIdx int, jid string) Msg
	SetDeviceTrust(accountIdx int, jid string, device OmemoDevice, trust DeviceTrust) Msg
	// PeerOpenPGPKeys lists the OpenPGP keys jid announces with their
	// trust (PeerOpenPGPKeysMsg). SetOpenPGPKeyTrust sets one's
	// (OpenPGPKeyTrustSetMsg); every TUI then hears DeviceTrustChangedMsg.
	PeerOpenPGPKeys(accountIdx int, jid string) Msg
	SetOpenPGPKeyTrust(accountIdx int, jid, fingerprint string, trust DeviceTrust) Msg
	// ContactVCard fetches jid's vCard (VCardMsg). SaveVCard changes the
	// account's own: changes set elements (FN, EMAIL, ...) by name, ""
	// removing one (VCardSavedMsg).
	ContactVCard(accountIdx int, jid string) Msg
	SaveVCard(accountIdx int, changes map[string]string) Msg
	// ResetOmemoSession replaces the OMEMO session with jid's device by a
	// new one, for when it's broken (OmemoSessionResetMsg).
	ResetOmemoSession(accountIdx int, jid string, device OmemoDevice) Msg
	PurgeOwnDeviceList(accountIdx int, keep []OmemoDevice) Msg
	// ChangeAccountPassword changes the account's password on its server
	// and where kage keeps it.
	ChangeAccountPassword(accountIdx int, password string) error
	// ChangeStoragePassword sets or changes the local storage password ("" turns
	// local encryption off).
	ChangeStoragePassword(newPassword string) error
	// RotateStorageKey has new text stored under a new data key and the rest
	// re-encrypted under it in the background (StorageKeyRotatedMsg).
	RotateStorageKey() Msg

	// ── Locking ─────────────────────────────────────────────────────────

	// Lock has every attached TUI, and those started later, show nothing
	// until Unlock gets the storage password; both reach them as LockedMsg.
	// It fails without a storage password.
	Lock() error
	Unlock(password string) error
	// SetWipePassword sets the password that, given to Unlock, erases
	// everything kage keeps on this computer and stops it; "" removes it.
	SetWipePassword(password string) error
	// ReportInput says there was input here, for lock.after_minutes.
	ReportInput()

	// ── UI state, saved for the next start ──────────────────────────────

	SaveState(change StateChange) error
	// SetFocusState tells the daemon which chat ("" for none) is on screen
	// and whether the terminal has focus, so it doesn't notify about what's
	// already being read.
	SetFocusState(accountJID, chatAddress string, focused bool) error

	// ── Calls ───────────────────────────────────────────────────────────

	// CallAction does something to accountIdx's call. The result only says
	// whether the daemon took it (CallActionResultMsg); the call's state
	// transitions arrive as CallStateMsg/IncomingCallMsg events.
	CallAction(accountIdx int, action CallAction) Msg
	// ListAudioDevices lists the microphones and speakers (AudioDevicesMsg).
	ListAudioDevices() Msg
}

// StateChange is one piece of UI state the daemon saves for the next start.
type StateChange interface{ stateChange() }

type (
	SidebarWidth   int
	SidebarHidden  bool
	InputHeight    int
	FilePickerSort struct {
		Field     string
		Ascending bool
	}
	// LastChat is the chat last opened in an account, reopened on startup if
	// the account opens first.
	LastChat struct{ AccountJID, ChatAddress string }
	// DefaultAccount is the account set to open first on startup, "" for
	// the LastAccount to.
	DefaultAccount string
	// LastAccount is the account last in use.
	LastAccount string
	// ReactionsSent counts reactions sent, which rank the emoji picker's
	// suggestions (see rankReactionUsage).
	ReactionsSent []string
	// DesktopAudio is whether a screen share also sends what other
	// applications play.
	DesktopAudio bool
	// DesktopAudioVolume is the desktop audio's volume, in percent.
	DesktopAudioVolume int
	// AudioDeviceChoice picks the microphone or speaker (Output) calls use,
	// moving a call in progress over to it.
	AudioDeviceChoice struct {
		Output bool
		Name   string
	}
	// VideoQuality is the quality our camera and screen are sent at:
	// "very_low", "low", "medium" or "high". Saved to config.toml's
	// video_quality.
	VideoQuality string
)

func (SidebarWidth) stateChange()       {}
func (SidebarHidden) stateChange()      {}
func (InputHeight) stateChange()        {}
func (FilePickerSort) stateChange()     {}
func (LastChat) stateChange()           {}
func (DefaultAccount) stateChange()     {}
func (LastAccount) stateChange()        {}
func (ReactionsSent) stateChange()      {}
func (DesktopAudio) stateChange()       {}
func (DesktopAudioVolume) stateChange() {}
func (AudioDeviceChoice) stateChange()  {}
func (VideoQuality) stateChange()       {}

// saveStateCmd saves change off the UI goroutine - applying it can take a
// while, like moving a call over to another audio device - reporting a
// failure to save what as a notice.
func saveStateCmd(d Daemon, change StateChange, what string) Cmd {
	return func() Msg {
		if err := d.SaveState(change); err != nil {
			return NoticeMsg{Text: "saving " + what + ": " + err.Error()}
		}
		return nil
	}
}

// CallAction is one thing done to a call.
type CallAction interface{ callAction() string }

type (
	// CallStart places a call to To - sending our video from the moment it
	// connects with Video, the camera's with UseCamera, else the screen's.
	CallStart struct {
		To               string
		Video, UseCamera bool
	}
	CallAnswer struct{}
	CallReject struct{}
	CallHangup struct{}
	CallMute   struct{ Muted bool }
	// CallShareVideo starts or stops sending our camera (UseCamera) or
	// screen.
	CallShareVideo struct{ Sharing, UseCamera bool }
	// CallReopenVideo asks for a fresh keyframe of the call's incoming
	// video, reopening its viewer if it was closed.
	CallReopenVideo struct{}
	// CallDTMF sends keypad tones (0-9, *, #, A-D), for menus of phone
	// systems the call reaches through a gateway.
	CallDTMF struct{ Digits string }
)

func (CallStart) callAction() string       { return "start" }
func (CallAnswer) callAction() string      { return "answer" }
func (CallReject) callAction() string      { return "reject" }
func (CallHangup) callAction() string      { return "hangup" }
func (CallMute) callAction() string        { return "mute" }
func (CallShareVideo) callAction() string  { return "video" }
func (CallReopenVideo) callAction() string { return "reopen video" }
func (CallDTMF) callAction() string        { return "keypad" }

// FileTransferAction is what FileTransferAction does to a transfer.
type FileTransferAction string

// FileTransferAction values.
const (
	FileTransferAccept  FileTransferAction = "accept"
	FileTransferDecline FileTransferAction = "decline"
	FileTransferCancel  FileTransferAction = "cancel"
)
