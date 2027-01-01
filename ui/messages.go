package ui

import (
	"errors"
	"time"
)

// ErrQueued is Send's error when the message was queued, the account being
// offline or others of the chat still waiting to go: not sent, not failed
// (see Message.Pending and MessageSendResolvedMsg).
var ErrQueued = errors.New("message queued for delivery")

// uploadCanceledMsg is the daemon's errUploadCanceled text: errors cross the
// socket as strings, so a canceled upload is recognised by it.
const uploadCanceledMsg = "upload canceled"

// HistoryAnchor is the message a Daemon.LoadHistoryWindow window is loaded
// around: its SentAt.Unix() and StoreID, or with no StoreID the Index-th of
// the chat's stored messages, oldest first (Delay 0 too). A Delay alone, with
// StoreID 0, is the start of that second. With ID, it's the message with
// that ID, and the load fails if none is stored.
type HistoryAnchor struct {
	Delay   int64
	StoreID int64
	Index   int
	ID      string
}

// HistoryWindowMsg reports Daemon.LoadHistoryWindow's result: Messages,
// oldest first, replaces what was loaded for the chat. HasOlder/HasNewer
// report whether storage has more beyond either end.
type HistoryWindowMsg struct {
	AccountIdx int
	From       string
	Messages   []Message
	HasOlder   bool
	HasNewer   bool

	// Older counts the stored messages before the window, Total all of the
	// chat's.
	Older, Total int

	// AnchorStoreID is the StoreID of the message the window was loaded
	// around, 0 for the newest window.
	AnchorStoreID int64

	// Err is set when the fetch failed, as opposed to an empty window, which
	// would replace the loaded history with nothing.
	Err error `json:"-"`
}

// HistorySearchResultMsg reports Daemon.SearchHistory's result: the
// messages of the chat's whole history containing Query, oldest first.
// Picking one loads a window around it like any other.
type HistorySearchResultMsg struct {
	AccountIdx int
	From       string
	Query      string
	Messages   []Message
	Err        error
}

// ChatFilesMsg reports Daemon.ChatFiles's result: the chat's messages
// carrying attachments, oldest first, with nothing but what a files list
// shows (no Content).
type ChatFilesMsg struct {
	AccountIdx int
	From       string
	Messages   []Message
	Err        error
}

// ContactAddedMsg reports the result of Daemon.AddContact.
type ContactAddedMsg struct {
	AccountIdx int
	Address    string
	Err        error
}

// RoomJoinedMsg reports the result of Daemon.JoinRoom.
type RoomJoinedMsg struct {
	AccountIdx int
	Room       string
	Err        error
}

// RoomLeftMsg reports the result of Daemon.LeaveRoom.
type RoomLeftMsg struct {
	AccountIdx int
	Room       string
	Err        error
}

// RoomDestroyedMsg reports the result of Daemon.DestroyRoom.
type RoomDestroyedMsg struct {
	AccountIdx int
	Room       string
	Err        error
}

// RoomNickSetMsg reports the result of Daemon.SetRoomNick.
type RoomNickSetMsg struct {
	AccountIdx int
	Room, Nick string
	Err        error
}

// RoomSubjectSetMsg reports the result of Daemon.SetRoomSubject.
type RoomSubjectSetMsg struct {
	AccountIdx int
	Room       string
	Err        error
}

// Moderation actions on a room's occupant, for Daemon.ModerateOccupant.
const (
	ModKick        = "kick"
	ModBan         = "ban"
	ModVoice       = "voice"
	ModRevokeVoice = "revoke-voice"
	ModModerator   = "moderator"
	ModUnmoderator = "unmoderator"
)

// MessageModeratedMsg reports the result of Daemon.ModerateMessage; the
// message itself is flagged when the room announces it.
type MessageModeratedMsg struct {
	AccountIdx int
	Room, ID   string
	Err        error
}

// OccupantModeratedMsg reports the result of Daemon.ModerateOccupant.
type OccupantModeratedMsg struct {
	AccountIdx         int
	Room, Nick, Action string
	Err                error
}

// RoomSetting is one of a room's settings, as its configuration form
// (XEP-0045 §10.2) has it. Kind is "text", "secret", "bool" (Value "1" or
// "0") or "choice" (one of Options).
type RoomSetting struct {
	Var, Kind, Label, Value string
	Options                 []RoomSettingOption
	// Desc is the room's word on what the setting does; Required, that
	// it can't be left empty (XEP-0004 §3.2).
	Desc     string
	Required bool
}

// RoomSettingOption is one of a choice setting's options.
type RoomSettingOption struct {
	Value, Label string
}

// RoomCreatedMsg reports the result of Daemon.CreateRoom: Room is set
// once created, Err may still say whom it couldn't invite.
type RoomCreatedMsg struct {
	AccountIdx int
	Room       string
	Err        error
}

// RoomSettingsMsg reports the result of Daemon.RoomSettings.
type RoomSettingsMsg struct {
	AccountIdx int
	Room       string
	Settings   []RoomSetting
	Err        error
}

// RoomSettingsSavedMsg reports the result of Daemon.SaveRoomSettings.
type RoomSettingsSavedMsg struct {
	AccountIdx int
	Room       string
	Err        error
}

// RoomInviteSentMsg reports the result of Daemon.InviteToRoom.
type RoomInviteSentMsg struct {
	AccountIdx int
	Room, Who  string
	Err        error
}

// ChatStartedMsg reports the result of Daemon.StartChat.
type ChatStartedMsg struct {
	AccountIdx int
	Address    string
	Err        error
}

// RoomStateMsg is a room's state as it changed: who's in it, its subject
// and whether we are.
type RoomStateMsg struct {
	AccountIdx int
	Room       string
	Nick       string
	Subject    string
	Joined     bool
	JoinError  string
	Occupants  []Occupant
	// Private, EncryptionMode, MaxReactions and AllowedReactions are as
	// Chat's.
	Private          bool
	EncryptionMode   string
	MaxReactions     int
	AllowedReactions []string
	// Moderation is as Chat's.
	Moderation bool
}

// RoomInviteMsg is an invitation to Room from From. A Mediated one, sent
// through the room, can be declined.
type RoomInviteMsg struct {
	AccountIdx int
	Room       string
	From       string
	Reason     string
	Password   string
	Mediated   bool
}

// RoomInviteDeclinedMsg is From declining our invitation to Room.
type RoomInviteDeclinedMsg struct {
	AccountIdx int
	Room, From string
	Reason     string
}

// RoomRegistration is what a room asks of us to register with it: nothing,
// Registered already, or Settings to fill in.
type RoomRegistration struct {
	Registered   bool
	Instructions string
	Settings     []RoomSetting
}

// RoomRegistrationMsg reports the result of Daemon.RoomRegistration.
type RoomRegistrationMsg struct {
	AccountIdx   int
	Room         string
	Registration RoomRegistration
	Err          error
}

// RoomAffiliate is someone on one of a room's affiliation lists: Address
// an owner, admin, member or, Affiliation "outcast", banned.
type RoomAffiliate struct {
	Address     string
	Affiliation string
	Nick        string
	Reason      string
}

// RoomAffiliationsMsg reports the result of Daemon.RoomAffiliations.
type RoomAffiliationsMsg struct {
	AccountIdx int
	Room       string
	Affiliates []RoomAffiliate
	Err        error
}

// RoomAffiliationSetMsg reports the result of Daemon.SetRoomAffiliation.
type RoomAffiliationSetMsg struct {
	AccountIdx  int
	Room        string
	Address     string
	Affiliation string
	Err         error
}

// RoomRegisteredMsg reports the result of Daemon.RegisterWithRoom.
type RoomRegisteredMsg struct {
	AccountIdx int
	Room       string
	Err        error
}

// VoiceRequestMsg is Room asking us, a moderator, to let Nick (JID, where
// the room says) speak.
type VoiceRequestMsg struct {
	AccountIdx      int
	Room, Nick, JID string
}

// VoiceRequestedMsg reports the result of Daemon.RequestVoice.
type VoiceRequestedMsg struct {
	AccountIdx int
	Room       string
	Err        error
}

// RoomInviteDeclineSentMsg reports the result of Daemon.DeclineRoomInvite.
type RoomInviteDeclineSentMsg struct {
	AccountIdx int
	Room       string
	Err        error
}

// BlockedSetMsg reports the result of Daemon.SetBlocked.
type BlockedSetMsg struct {
	AccountIdx int
	Address    string
	Blocked    bool
	// Locally is a block kage keeps itself, the server having none.
	Locally bool
	Err     error
}

// ContactRemovedMsg reports the result of Daemon.RemoveContact.
type ContactRemovedMsg struct {
	AccountIdx int
	Address    string
	Err        error
}

// ChatAddedMsg reports a chat that came to be, or was renamed, while TUIs are
// attached: a stranger writing, a contact added elsewhere, a subscription
// approved. An upsert.
type ChatAddedMsg struct {
	AccountIdx int
	Chat       Chat

	// Messages is the chat's latest history, HistoryMore whether there's
	// older.
	Messages    []Message
	HistoryMore bool
}

// ChatRemovedMsg reports a contact removed elsewhere. History stays.
type ChatRemovedMsg struct {
	AccountIdx int
	Address    string
}

// ChatResyncedMsg reports the result of Daemon.ResyncChat: Recovered is how
// many messages it found that weren't stored, already broadcast as
// HistorySyncedMsg.
type ChatResyncedMsg struct {
	AccountIdx int
	Address    string
	Recovered  int
	Err        error
}

// SubscriptionAnsweredMsg reports the result of Daemon.AnswerSubscription.
type SubscriptionAnsweredMsg struct {
	AccountIdx int
	Address    string
	Allow      bool
	Err        error
}

// ContactResubscribedMsg reports the result of Daemon.ResubscribeContact.
type ContactResubscribedMsg struct {
	AccountIdx int
	Address    string
	Err        error
}

// FileTransferProgressMsg reports one transfer's progress. ID tells
// transfers apart (an upload's path, a download's URL). Total is 0 while
// unknown.
type FileTransferProgressMsg struct {
	ID    string
	Label string
	Sent  int64
	Total int64
}

// FileTransferUpdatedMsg reports a Jingle file transfer's new state, the
// message ID in the chat Chat.
type FileTransferUpdatedMsg struct {
	AccountIdx  int
	Chat        string
	ID          string
	File        FileTransferInfo
	Attachments []string
}

// FileTransferDoneMsg reports a transfer finished, so TUIs that only saw its
// progress clear it.
type FileTransferDoneMsg struct {
	ID string
}

// FileUploadResultMsg reports Daemon.UploadFile's result. AttachID is the
// pendingAttachment it's for: one path can be staged twice.
type FileUploadResultMsg struct {
	AttachID int
	Path     string
	URL      string
	Queued   bool // true: account was offline, upload+send was queued instead of attempted - URL/Err are both zero
	Err      error
	// DirectPossible is set when the server won't take the file but the
	// chat's peer can take it sent directly (SendFileDirect).
	DirectPossible bool
}

// ComposedSendResultMsg reports startAttachedSend's result. Messages is every
// attachment sent before Err, if any, stopped the rest.
type ComposedSendResultMsg struct {
	AccountIdx int
	To         string
	ReplyToID  string   // non-empty if this was sent in reply to a message
	Paths      []string // every staged local path this batch attempted, for clearing their transfer-progress entries regardless of how far the batch got
	Messages   []SentMessage
	Queued     bool // the file after Messages was queued; the batch stopped there

	// QueuedLocalID/QueuedPath are the queued file, shown as a pending
	// placeholder that the outbox replay resolves by LocalID. Rest are the
	// files after it, still to be sent.
	QueuedLocalID string
	QueuedPath    string
	Rest          []string

	// RetryOfLocalID is the failed placeholder a retry updates in place.
	RetryOfLocalID string

	// FailedLocalID/FailedPaths are the files not sent after a failure, kept
	// as a retryable failed placeholder.
	FailedLocalID string
	FailedPaths   []string
	// DirectPossible is set when the server wouldn't take the first of
	// FailedPaths, but the peer can take them sent directly.
	DirectPossible bool

	Err error

	// QuotedAuthor/QuotedPreview are the replied-to message's, as
	// Message's.
	QuotedAuthor, QuotedPreview string
}

// SentMessage is one message startAttachedSend successfully sent.
type SentMessage struct {
	ID          string
	LocalID     string // set when this was startAttachedSend's first message in an actionRetryMessage retry - see ComposedSendResultMsg.RetryOfLocalID
	Content     string
	Attachments []string
}

// IncomingMessageMsg is sent into the UI loop when a message arrives
// from the network for one of the configured accounts.
type IncomingMessageMsg struct {
	AccountIdx int
	From       string // bare/full JID the message came from
	ReplyToID  string // non-empty if this message is a XEP-0461 reply
	Message    Message
}

// MessageCorrectedMsg reports a XEP-0308 correction.
type MessageCorrectedMsg struct {
	AccountIdx int
	From       string // bare JID (chat)
	ReplaceID  string // ID of the message being corrected
	NewContent string
	Unstyled   bool   // whether the sender asked for NewContent not to be styled (XEP-0393 §7)
	Encrypted  bool   // whether the correction itself was e2e encrypted on the wire
	EncMethod  string // "omemo-v1", "omemo-v2", "omemo", or "gpg", matching Message.EncMethod; empty when Encrypted is false

	UntrustedKey string // the correction's own, as Message.UntrustedKey
}

// MessageDecryptedMsg reports a stored message that couldn't be decrypted
// on arrival, now read (see Daemon.RetryGPGDecrypt).
type MessageDecryptedMsg struct {
	AccountIdx int
	From       string // bare JID (chat)
	StoreID    int64
	Content    string
	Unstyled   bool // the sender asked for Content not to be styled (XEP-0393)

	UntrustedKey string // as Message.UntrustedKey
}

// GPGLockedMsg reports a gpg message the daemon couldn't decrypt because
// the account's key is locked: no pinentry reaches a user from the daemon.
// The TUI unlocks it on its terminal, then calls Daemon.RetryGPGDecrypt.
type GPGLockedMsg struct {
	AccountIdx int
	KeyID      string
}

// MessageRetractedMsg reports a XEP-0424 retraction; the message is only
// flagged (see Message.Retracted).
type MessageRetractedMsg struct {
	AccountIdx int
	From       string // bare JID (chat)
	RetractID  string // ID of the message being retracted
}

// MessageSendResolvedMsg reports a queued send's outcome, for its
// placeholder, found by LocalID: ID and encryption once sent, or Err. No
// LocalID is a change to a message that failed: an edit, reaction or deletion.
type MessageSendResolvedMsg struct {
	AccountIdx int
	To         string // bare/full JID this was addressed to (chat key)
	LocalID    string
	ID         string // the real stanza ID, non-empty only on success
	Encrypted  bool
	EncMethod  string
	Err        string // non-empty means the queued send ultimately failed

	// Attachments/Content, when Attachments is set, replace the
	// placeholder's: a queued attachment's URL is only known now.
	Content     string
	Attachments []string
}

// OutboxDeletedMsg reports a queued message discarded (Daemon.DeleteQueued);
// its placeholder is removed.
type OutboxDeletedMsg struct {
	AccountIdx int
	To         string // bare/full JID this was addressed to (chat key)
	LocalID    string
}

// MessagePurgedMsg reports a retracted message erased (Daemon.PurgeMessage).
type MessagePurgedMsg struct {
	AccountIdx int
	Peer       string // bare JID (chat)
	MessageID  string // ID of the message that was erased
}

// MessageDeliveredMsg is sent into the UI loop when a XEP-0184
// delivery receipt arrives for a message we sent.
type MessageDeliveredMsg struct {
	AccountIdx int
	From       string // bare JID (chat)
	MessageID  string // ID of the message the peer acknowledged
}

// MessageServerAckedMsg reports our server has a message we sent (see
// Message.ServerAcked).
type MessageServerAckedMsg struct {
	AccountIdx int
	To         string // bare/full JID this was addressed to (chat key)
	MessageID  string
}

// MessageSendFailedMsg reports a sent message that never arrived: the server
// didn't confirm it, or the recipient's side bounced it.
type MessageSendFailedMsg struct {
	AccountIdx int
	To         string // bare/full JID this was addressed to (chat key)
	MessageID  string
	// Reason is set when the recipient's side bounced the message (it was
	// never delivered, even if our server had acked it); empty for a send
	// lost to a dropped connection.
	Reason string
}

// MessageReactionsMsg is sent into the UI loop when a XEP-0444
// reaction-set update arrives for a message already shown for one of the
// configured accounts. Reactions is the full recomputed aggregate to
// display, replacing whatever was there before.
type MessageReactionsMsg struct {
	AccountIdx int
	From       string // bare JID (chat)
	MessageID  string // ID of the message being reacted to
	Reactions  []Reaction
}

// PresenceMsg is sent into the UI loop when a contact's presence
// changes for one of the configured accounts.
type PresenceMsg struct {
	AccountIdx int
	From       string // bare JID
	Presence   Presence
	Resource   string // resource part of the full JID the presence stanza came from; "" if it had none
}

// ChatSettingMsg reports one chat's setting changed - by any attached TUI,
// this one included (for which it's a no-op, already applied) - so every
// TUI shows the same thing. Mode carries ChatEncryption, On the rest.
type ChatSettingMsg struct {
	AccountJID  string
	ChatAddress string
	Setting     ChatSetting
	Mode        string
	On          bool
}

// ChatSetting is one of a chat's settings.
type ChatSetting string

const (
	// ChatEncryption is the chat's outgoing encryption.
	ChatEncryption ChatSetting = "encryption"
	// ChatHidden keeps the chat out of the list, see Chat.Hidden.
	ChatHidden ChatSetting = "hidden"
	// ChatPinned sorts the chat to the top of the list.
	ChatPinned ChatSetting = "pinned"
	// ChatMuted stops the chat's messages raising notifications.
	ChatMuted ChatSetting = "muted"
	// ChatBlocked is the contact on the server's blocklist (XEP-0191).
	ChatBlocked ChatSetting = "blocked"
	// ChatBlockedLocally is the contact blocked by kage alone, see
	// Chat.BlockedLocally.
	ChatBlockedLocally ChatSetting = "blocked-locally"
	// ChatBlockedDomain is a whole server on the blocklist; its
	// ChatAddress is the server's domain, and it applies to every contact
	// there (Chat.BlockedDomain).
	ChatBlockedDomain ChatSetting = "blocked-domain"
)

// AccountStatusChangedMsg reports an account's own status changed, by any
// attached TUI - the state half of a status change, applied in every TUI
// alike (AccountStatusSetMsg is only the requesting TUI's result). NewChats
// etc. carry whatever coming back online loaded, as AccountLiveMsg's do.
type AccountStatusChangedMsg struct {
	Index          int
	Status         Presence
	NewChats       []Chat
	NewMessages    map[int][]Message
	NewHistoryMore map[int]bool
}

// AvatarPublishedMsg reports setting (or, Removed, removing) our avatar.
type AvatarPublishedMsg struct {
	AccountIdx int
	Removed    bool
	Err        error
}

// OwnAvatarSyncedMsg reports SyncOwnAvatar done: any change it made has
// been sent as an AvatarUpdatedMsg.
type OwnAvatarSyncedMsg struct {
	AccountIdx int
	Err        error
}

// AvatarUpdatedMsg reports a contact's avatar cached at Path ("" removed).
// The TUI reads the file, decoding it before this reaches Update.
type AvatarUpdatedMsg struct {
	AccountIdx int
	JID        string // bare JID
	Path       string
}

// DeviceNameMsg reports a contact resource's client name (see
// xmpp.Client.DeviceName), some time after its presence.
type DeviceNameMsg struct {
	AccountIdx int
	From       string // bare JID
	Resource   string
	Name       string
}

// TypingMsg is sent into the UI loop when a contact's XEP-0085 chat
// state changes for one of the configured accounts.
type TypingMsg struct {
	AccountIdx int
	From       string // bare JID
	// Nick is who in room From is typing, "" for a contact.
	Nick   string
	Typing bool
}

// Typing is what the user is doing in a chat's compose box, told to the
// contact as a XEP-0085 chat state.
type Typing int

const (
	// TypingStopped is an empty compose box: <active/>.
	TypingStopped Typing = iota
	// TypingComposing is typing: <composing/>.
	TypingComposing
	// TypingPaused is a draft left alone: <paused/>.
	TypingPaused
)

// typingPauseTimeout is how long after the last keystroke we're "paused"
// rather than "composing" (XEP-0085), the text still in the box.
const typingPauseTimeout = 5 * time.Second

// typingPauseMsg fires typingPauseTimeout after a keystroke; stale unless Gen
// is still Model.typingGen.
type typingPauseMsg struct {
	addr string
	gen  int
}

func typingPauseTimer(addr string, gen int) Cmd {
	return Tick(typingPauseTimeout, func(time.Time) Msg {
		return typingPauseMsg{addr: addr, gen: gen}
	})
}

// composingFailedMsg is a "composing" the daemon couldn't tell to.
type composingFailedMsg struct {
	accountIdx int
	to         string
}

// peerTypingTimeout is how long a contact's "composing" is believed, as
// XEP-0085 advises: a peer that drops off never sends "active". One still
// typing sends "composing" again.
const peerTypingTimeout = 30 * time.Second

// peerTypingExpiredMsg fires peerTypingTimeout after a "composing"; stale
// unless Gen is still the chat's peerTypingGen.
type peerTypingExpiredMsg struct {
	accountIdx int
	from, nick string
	gen        int
}

func peerTypingTimer(accountIdx int, from, nick string, gen int) Cmd {
	return Tick(peerTypingTimeout, func(time.Time) Msg {
		return peerTypingExpiredMsg{accountIdx: accountIdx, from: from, nick: nick, gen: gen}
	})
}

// flashDuration is how long a message stays highlighted after jumping to it
// (e.g. clicking a reply quote) before the highlight clears itself.
const flashDuration = 600 * time.Millisecond

// flashClearMsg fires flashDuration after a flash; stale unless Gen is still
// Model.flashGen.
type flashClearMsg struct {
	gen int
}

func flashTimer(gen int) Cmd {
	return Tick(flashDuration, func(time.Time) Msg {
		return flashClearMsg{gen: gen}
	})
}

// chatSwitchDebounce is how long the chat-list selection must sit still
// before the selected chat renders: rendering every chat a held key passes
// would lag the cursor.
const chatSwitchDebounce = 40 * time.Millisecond

// chatSwitchSettledMsg fires chatSwitchDebounce after the selection moved;
// stale unless gen is still Model.chatSwitchGen.
type chatSwitchSettledMsg struct {
	gen int
}

func chatSwitchTimer(gen int) Cmd {
	return Tick(chatSwitchDebounce, func(time.Time) Msg {
		return chatSwitchSettledMsg{gen: gen}
	})
}

// hoverDevicesDelay is how long the mouse must rest on a chat row before its
// contact's devices show, so passing over rows doesn't flash them.
const hoverDevicesDelay = time.Second

// hoverDevicesRevealMsg fires hoverDevicesDelay after a row was hovered;
// stale unless gen is still Model.hoverGen.
type hoverDevicesRevealMsg struct {
	id  string
	gen int
}

func hoverDevicesTimer(id string, gen int) Cmd {
	return Tick(hoverDevicesDelay, func(time.Time) Msg {
		return hoverDevicesRevealMsg{id: id, gen: gen}
	})
}

// draftSaveDebounce is how long typing must pause before the draft is saved.
// Switching chats and sending save it right away.
const draftSaveDebounce = 3 * time.Second

// draftSaveMsg fires draftSaveDebounce after a keystroke; stale unless gen is
// still Model.draftSaveGen and addr the chat in the input.
type draftSaveMsg struct {
	accountIdx int
	addr       string
	gen        int
}

func draftSaveTimer(accountIdx int, addr string, gen int) Cmd {
	return Tick(draftSaveDebounce, func(time.Time) Msg {
		return draftSaveMsg{accountIdx: accountIdx, addr: addr, gen: gen}
	})
}

// notifyIdleTimeout is how long without input before the user is taken as
// not looking, focus or not (see Model.idle).
const notifyIdleTimeout = 10 * time.Minute

// idleMsg is the idle timer firing at at. Input doesn't re-arm it, only
// notes its time: a timer per key press or mouse motion would each hold
// goroutines for notifyIdleTimeout, thousands of them piling up while the
// mouse moves. Firing early (input came since), it arms itself again for
// what's left.
type idleMsg struct {
	at time.Time
}

func idleTimer(d time.Duration) Cmd {
	return Tick(d, func(at time.Time) Msg {
		return idleMsg{at: at}
	})
}

// AccountAddedMsg is sent into the UI loop once Daemon.AddAccount
// has connected the new account and it's ready to show in the sidebar.
type AccountAddedMsg struct {
	Account Account
}

// SignupFormMsg is what a server asks for to register an account, besides
// the username and the password (Daemon.AnswerSignup).
type SignupFormMsg struct{ Form SignupForm }

// SignupForm is a server's registration form. Only WebPage is set for a
// server to register with on its website, with maybe Instructions.
type SignupForm struct {
	Instructions string
	Settings     []RoomSetting
	// Picture is the CAPTCHA to solve, an image file; PictureURL, where it
	// is if it didn't come with the form.
	Picture    []byte
	PictureURL string
	WebPage    string
	// Proxied is whether the account goes through a proxy, and so nothing may
	// be opened in a browser.
	Proxied bool
	// Refusal is why the server didn't take the last answer.
	Refusal string
}

// AccountAppearedMsg reports an account added, by any TUI, at Index: every
// TUI must mirror the daemon's indices, which address accounts in calls.
type AccountAppearedMsg struct {
	Index   int
	Account Account
}

// AccountAddErrorMsg is sent into the UI loop when Daemon.AddAccount
// fails; the add-account form stays open so the user can correct and retry.
type AccountAddErrorMsg struct {
	Err error
}

// AccountRemovedMsg reports an account removed (Daemon.RemoveAccount). It
// stays listed as removed until restart: indices must stay stable.
type AccountRemovedMsg struct {
	Index int
}

// AccountRemoveErrorMsg is sent into the UI loop when
// Daemon.RemoveAccount fails.
type AccountRemoveErrorMsg struct {
	Index int
	Err   error
	// Deleting is a failed Daemon.DeleteAccount.
	Deleting bool
}

// UntrustedDevicesMsg reports that a message sent to Chat wasn't encrypted
// for Count devices (the contact's, or your own other ones) the OMEMO trust
// policy leaves for the user to approve.
type UntrustedDevicesMsg struct {
	AccountIdx int
	Chat       string
	Count      int
}

// NoticeMsg shows Text in the notice line, like the UI's own notices.
type NoticeMsg struct {
	Text string
}

// AccountsSnapshotMsg delivers the daemon's account snapshot once the TUI is
// running: it can take seconds, so the TUI doesn't wait for it to draw.
type AccountsSnapshotMsg struct {
	Accounts []Account

	// StartAccount is the account to display: the default one, or the one
	// last in use.
	StartAccount int
	// DefaultAccount is the account set to open first on startup, -1 for
	// none.
	DefaultAccount int

	// CallState is the daemon's current call state, if any was in progress
	// when this client attached.
	CallState *CallStateMsg

	// Err is set when the snapshot couldn't be fetched, which would otherwise
	// look like having no accounts.
	Err string
}

// AccountConnectedMsg delivers an account's stored chats, before it's
// online; it stays Connecting until AccountLiveMsg.
type AccountConnectedMsg struct {
	Index   int
	Account Account
}

// AccountLiveMsg reports an account online. NewChats are contacts the stored
// roster didn't have.
type AccountLiveMsg struct {
	Index          int
	NewChats       []Chat
	NewMessages    map[int][]Message // by index in NewChats
	NewHistoryMore map[int]bool      // by index in NewChats; whether older history exists beyond what's loaded

	// SupportsInvisible is whether the server offers XEP-0186, which the
	// snapshot doesn't wait for.
	SupportsInvisible bool
}

// AccountConnectErrorMsg reports an account failed to load or connect; it
// stays listed, with the error.
type AccountConnectErrorMsg struct {
	Index int
	Err   error
}

// HistorySyncedMsg delivers messages backfilled from the archive (XEP-0313),
// handled like incoming ones.
type HistorySyncedMsg struct {
	AccountIdx int
	From       string
	Messages   []Message
}

// ChatUnreadMsg carries a chat's current unread count, pushed by the daemon
// whenever it changes: it counts incoming messages for chats no attached TUI
// is looking at, and zeroes a chat when any TUI opens it (ResetChatUnread).
type ChatUnreadMsg struct {
	AccountJID  string
	ChatAddress string
	Count       int
}

// ChatDraftMsg reports a chat's stored draft changed, by any attached TUI -
// this one included, for which it's a no-op - so another TUI with the chat
// open doesn't keep showing, and later save back, what it loaded.
type ChatDraftMsg struct {
	AccountJID  string
	ChatAddress string
	Text        string
}

// HistorySyncStartedMsg marks an account's archive backfill starting (see
// syncArchive), for a "syncing" indicator.
type HistorySyncStartedMsg struct {
	AccountIdx int
}

// HistorySyncFinishedMsg marks the end of that backfill, successful or not.
type HistorySyncFinishedMsg struct {
	AccountIdx int
}

// AccountStatusSetMsg reports the result of Daemon.SetAccountStatus to the
// TUI that asked; the change itself reaches every attached TUI as an
// AccountStatusChangedMsg.
type AccountStatusSetMsg struct {
	Index  int
	Status Presence
	Err    error
}

// AccountPasswordChangedMsg reports a Daemon.ChangeAccountPassword call
// from the account password form.
type AccountPasswordChangedMsg struct {
	AccountIdx int
	Err        error
}

// StoragePasswordChangedMsg reports the result of a Daemon
// call, produced by the "change storage password" popup's submit action.
type StoragePasswordChangedMsg struct {
	Err error
}

// StorageKeyRotatedMsg reports a Daemon.RotateStorageKey call: how many
// stored items are being re-encrypted under the new key.
type StorageKeyRotatedMsg struct {
	Total int64
	Err   error
}

// AudioDevice is one microphone or speaker, by the audio backend's name.
type AudioDevice struct {
	Name    string
	Default bool // the system's current default
}

// AudioDevicesMsg answers Daemon.ListAudioDevices: every
// device available, and which input/output calls use ("" for the system
// default).
type AudioDevicesMsg struct {
	Inputs, Outputs []AudioDevice
	Input, Output   string
	Err             error
}

// CallActionResultMsg reports whether the daemon took a Daemon.CallAction.
type CallActionResultMsg struct {
	Action CallAction
	Err    error
}

// IncomingCallMsg reports an incoming call (XEP-0353), already ringing.
type IncomingCallMsg struct {
	AccountIdx int
	From       string // bare JID
	SID        string
	Media      string // "audio"
}

// CallStateMsg reports an account's call, on every change. State is
// "proposing", "ringing-remote", "ringing-local", "negotiating",
// "connected", "ended" or "failed"; "" for no call. Reason goes with an
// ending.
type CallStateMsg struct {
	AccountIdx int
	Peer       string // bare JID
	SID        string
	State      string
	Reason     string
	Muted      bool
	// PeerMuted is set while the peer says it muted its microphone
	// (XEP-0167 <mute/>).
	PeerMuted bool
	// Held is set while the peer has the call on hold (XEP-0167 <hold/>):
	// it hears nothing from us.
	Held    bool
	Quality string // "", "good", "fair", "poor"
	Sharing bool   // true while we're actively sending our own video
	// Video is what we're sending ("camera"/"screen", "" for nothing) -
	// already set while VideoPending, i.e. requested but not flowing yet.
	Video        string
	VideoPending bool
	// RemoteVideo is true while the peer streams video to us; ViewerOpen is
	// whether its window is currently up (closed by hand until CallReopenVideo).
	RemoteVideo bool
	ViewerOpen  bool
	// DesktopAudio is true while other applications' audio is mixed into
	// what we send; DesktopAudioEnabled is the setting that does it while
	// sharing the screen.
	DesktopAudio        bool
	DesktopAudioEnabled bool
	DesktopAudioVolume  int // percent
	// VideoQuality is the quality picked for our video (see the
	// VideoQuality StateChange).
	VideoQuality string
	// Notice is a one-off message to surface as a toast (e.g. a camera that
	// failed to open) - not call state.
	Notice string
	// StartedAt is set for a TUI attaching mid-call; otherwise the TUI
	// stamps the first "connected".
	StartedAt time.Time
	// SAS is the short authentication string of both ends' DTLS fingerprints,
	// to compare aloud; "" until negotiated.
	SAS string
	// FingerprintChanged is set if the peer's DTLS fingerprint differs from
	// the one pinned at an earlier call: possibly an interception.
	FingerprintChanged bool
}

// MissedCallMsg reports a call declined because one was in progress.
type MissedCallMsg struct {
	AccountIdx int
	From       string // bare JID
	SID        string
}

type noticeClearMsg struct {
	id int
}

// openPendingChatMsg runs openPendingChat at startup: the last chat's account
// may be connected already, so no account message would.
type openPendingChatMsg struct{}
