package main

import (
	"errors"
	"log/slog"
	"net"
	"sync"
	"time"

	"github.com/jim-ww/kage/ipc"
	"github.com/jim-ww/kage/textsafe"
	"github.com/jim-ww/kage/ui"
)

// ipcClient is the TUI's ui.Daemon: every method is a call to the daemon
// over conn (see ipc_rpc.go).
type ipcClient struct {
	conn *ipc.Conn

	// cfgPath is the config the TUI runs with, for saving a draft once the
	// daemon is gone.
	cfgPath string

	// events is unbounded: the read loop must never wait on the program,
	// because Update may itself be waiting in a synchronous Call for a
	// Response only that read loop can deliver.
	events eventQueue

	// programReady hands main's program to dispatchLoop; the daemon
	// streams events from Dial on, long before the program exists.
	programReady chan program
}

// eventQueue is a FIFO that never blocks its producer.
type eventQueue struct {
	mu    sync.Mutex
	items []any
	ready chan struct{}
}

func (q *eventQueue) push(ev any) {
	q.mu.Lock()
	q.items = append(q.items, ev)
	q.mu.Unlock()
	select {
	case q.ready <- struct{}{}:
	default:
	}
}

// take waits until the queue is non-empty and returns everything in it.
func (q *eventQueue) take() []any {
	for {
		q.mu.Lock()
		items := q.items
		q.items = nil
		q.mu.Unlock()
		if len(items) > 0 {
			return items
		}
		<-q.ready
	}
}

// newIPCClient creates a client with its event-dispatch goroutine already
// running, so it's ready to be passed to ipc.Dial as the onEvent callback.
func newIPCClient() *ipcClient {
	c := &ipcClient{
		events:       eventQueue{ready: make(chan struct{}, 1)},
		programReady: make(chan program, 1),
	}
	go c.dispatchLoop()
	return c
}

func (c *ipcClient) dispatchLoop() {
	p := <-c.programReady
	for {
		for _, ev := range c.events.take() {
			dispatch(p, ev)
		}
	}
}

// program is what events are delivered to: the TUI's runtime.Program.
type program interface{ Send(ui.Msg) }

// setProgram hands the running program to dispatchLoop, which then delivers
// every event queued so far, in order.
func (c *ipcClient) setProgram(p program) {
	c.programReady <- p
}

func (c *ipcClient) Send(accountIdx int, to, body string, opts ui.SendOptions) (string, error) {
	res, err := do(c.conn, sendReq{AccountIdx: accountIdx, To: to, Body: body, Opts: opts})
	if res.Queued {
		return "", ui.ErrQueued
	}
	return res.ID, err
}

func (c *ipcClient) MarkRetracted(accountIdx int, to, id string) error {
	_, err := do(c.conn, markRetractedReq{AccountIdx: accountIdx, To: to, ID: id})
	return err
}

func (c *ipcClient) FileTransferAction(accountIdx int, chat, id string, action ui.FileTransferAction) error {
	_, err := do(c.conn, fileTransferActionReq{AccountIdx: accountIdx, Chat: chat, ID: id, Action: action})
	return err
}

func (c *ipcClient) SendFileDirect(accountIdx int, to, path string, plain bool) (string, error) {
	return do(c.conn, sendFileDirectReq{AccountIdx: accountIdx, To: to, Path: path, Plain: plain})
}

func (c *ipcClient) PurgeMessage(accountIdx int, to, id string) error {
	_, err := do(c.conn, purgeMessageReq{AccountIdx: accountIdx, To: to, ID: id})
	return err
}

func (c *ipcClient) DeleteQueued(accountIdx int, localID string) error {
	_, err := do(c.conn, deleteQueuedReq{AccountIdx: accountIdx, LocalID: localID})
	return err
}

func (c *ipcClient) SetTyping(accountIdx int, to string, typing ui.Typing) error {
	_, err := do(c.conn, setTypingReq{AccountIdx: accountIdx, To: to, Typing: typing})
	return err
}

func (c *ipcClient) UploadFile(accountIdx int, to, path, text string, opts ui.SendOptions) ui.Msg {
	msg, err := do(c.conn, uploadFileReq{AccountIdx: accountIdx, To: to, Path: path, Text: text, Opts: opts})
	if err != nil {
		return ui.FileUploadResultMsg{Path: path, Err: err}
	}
	return msg
}

func (c *ipcClient) CancelUpload(path string) {
	if _, err := do(c.conn, cancelUploadReq{Path: path}); err != nil {
		slog.Warn("canceling upload", "path", path, "err", err)
	}
}

func (c *ipcClient) LoadHistoryWindow(accountIdx int, to string, anchor *ui.HistoryAnchor) ui.Cmd {
	return func() ui.Msg {
		msg, err := do(c.conn, loadHistoryWindowReq{AccountIdx: accountIdx, To: to, Anchor: anchor})
		if err != nil {
			slog.Warn("loading history window", "err", err)
			// Err, not a zero-valued window: the latter reads as "this chat
			// has no messages and no more history in either direction",
			// which blanks the chat and permanently stops its paging.
			return ui.HistoryWindowMsg{AccountIdx: accountIdx, From: to, Err: err}
		}
		return msg
	}
}

func (c *ipcClient) SearchHistory(accountIdx int, to, query string) ui.Cmd {
	return func() ui.Msg {
		msg, err := do(c.conn, searchHistoryReq{AccountIdx: accountIdx, To: to, Query: query})
		if err != nil {
			return ui.HistorySearchResultMsg{AccountIdx: accountIdx, From: to, Query: query, Err: err}
		}
		return msg
	}
}

func (c *ipcClient) ChatFiles(accountIdx int, to string) ui.Cmd {
	return func() ui.Msg {
		msg, err := do(c.conn, chatFilesReq{AccountIdx: accountIdx, To: to})
		if err != nil {
			return ui.ChatFilesMsg{AccountIdx: accountIdx, From: to, Err: err}
		}
		return msg
	}
}

// MessageDays buckets the daemon's 15-minute slots into days here, in the
// TUI's time zone, which the daemon's needn't match.
func (c *ipcClient) MessageDays(accountIdx int, to string) ([]time.Time, error) {
	slots, err := do(c.conn, messageSlotsReq{AccountIdx: accountIdx, To: to})
	if err != nil {
		return nil, err
	}
	var days []time.Time
	for _, s := range slots {
		t := time.Unix(s, 0)
		day := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
		if len(days) == 0 || !days[len(days)-1].Equal(day) {
			days = append(days, day)
		}
	}
	return days, nil
}

func (c *ipcClient) RenameContact(accountIdx int, address, name string) error {
	_, err := do(c.conn, renameContactReq{AccountIdx: accountIdx, Address: address, Name: name})
	return err
}

func (c *ipcClient) AddContact(accountIdx int, address string) ui.Msg {
	_, err := do(c.conn, addContactReq{AccountIdx: accountIdx, Address: address})
	return ui.ContactAddedMsg{AccountIdx: accountIdx, Address: address, Err: err}
}

func (c *ipcClient) RemoveContact(accountIdx int, address string) ui.Msg {
	_, err := do(c.conn, removeContactReq{AccountIdx: accountIdx, Address: address})
	return ui.ContactRemovedMsg{AccountIdx: accountIdx, Address: address, Err: err}
}

func (c *ipcClient) SetBlocked(accountIdx int, address string, blocked bool) ui.Msg {
	locally, err := do(c.conn, setBlockedReq{AccountIdx: accountIdx, Address: address, Blocked: blocked})
	return ui.BlockedSetMsg{AccountIdx: accountIdx, Address: address, Blocked: blocked, Locally: locally, Err: err}
}

func (c *ipcClient) JoinRoom(accountIdx int, room, nick, password string) ui.Msg {
	_, err := do(c.conn, joinRoomReq{AccountIdx: accountIdx, Room: room, Nick: nick, Password: password})
	return ui.RoomJoinedMsg{AccountIdx: accountIdx, Room: room, Err: err}
}

func (c *ipcClient) LeaveRoom(accountIdx int, room string) ui.Msg {
	_, err := do(c.conn, leaveRoomReq{AccountIdx: accountIdx, Room: room})
	return ui.RoomLeftMsg{AccountIdx: accountIdx, Room: room, Err: err}
}

func (c *ipcClient) DestroyRoom(accountIdx int, room string) ui.Msg {
	_, err := do(c.conn, destroyRoomReq{AccountIdx: accountIdx, Room: room})
	return ui.RoomDestroyedMsg{AccountIdx: accountIdx, Room: room, Err: err}
}

func (c *ipcClient) SetRoomNick(accountIdx int, room, nick string) ui.Msg {
	_, err := do(c.conn, setRoomNickReq{AccountIdx: accountIdx, Room: room, Nick: nick})
	return ui.RoomNickSetMsg{AccountIdx: accountIdx, Room: room, Nick: nick, Err: err}
}

func (c *ipcClient) SetRoomSubject(accountIdx int, room, subject string) ui.Msg {
	_, err := do(c.conn, setRoomSubjectReq{AccountIdx: accountIdx, Room: room, Subject: subject})
	return ui.RoomSubjectSetMsg{AccountIdx: accountIdx, Room: room, Err: err}
}

func (c *ipcClient) InviteToRoom(accountIdx int, room, who string) ui.Msg {
	_, err := do(c.conn, inviteToRoomReq{AccountIdx: accountIdx, Room: room, Who: who})
	return ui.RoomInviteSentMsg{AccountIdx: accountIdx, Room: room, Who: who, Err: err}
}

func (c *ipcClient) RoomAffiliations(accountIdx int, room string) ui.Msg {
	list, err := do(c.conn, roomAffiliationsReq{AccountIdx: accountIdx, Room: room})
	return ui.RoomAffiliationsMsg{AccountIdx: accountIdx, Room: room, Affiliates: list, Err: err}
}

func (c *ipcClient) SetRoomAffiliation(accountIdx int, room, address, affiliation string) ui.Msg {
	_, err := do(c.conn, setRoomAffiliationReq{AccountIdx: accountIdx, Room: room, Address: address, Affiliation: affiliation})
	return ui.RoomAffiliationSetMsg{AccountIdx: accountIdx, Room: room, Address: address, Affiliation: affiliation, Err: err}
}

func (c *ipcClient) RoomRegistration(accountIdx int, room string) ui.Msg {
	reg, err := do(c.conn, roomRegistrationReq{AccountIdx: accountIdx, Room: room})
	return ui.RoomRegistrationMsg{AccountIdx: accountIdx, Room: room, Registration: reg, Err: err}
}

func (c *ipcClient) RegisterWithRoom(accountIdx int, room string, values map[string]string) ui.Msg {
	_, err := do(c.conn, registerWithRoomReq{AccountIdx: accountIdx, Room: room, Values: values})
	return ui.RoomRegisteredMsg{AccountIdx: accountIdx, Room: room, Err: err}
}

func (c *ipcClient) RequestVoice(accountIdx int, room string) ui.Msg {
	_, err := do(c.conn, requestVoiceReq{AccountIdx: accountIdx, Room: room})
	return ui.VoiceRequestedMsg{AccountIdx: accountIdx, Room: room, Err: err}
}

func (c *ipcClient) ModerateMessage(accountIdx int, room, id string) ui.Msg {
	_, err := do(c.conn, moderateMessageReq{AccountIdx: accountIdx, Room: room, ID: id})
	return ui.MessageModeratedMsg{AccountIdx: accountIdx, Room: room, ID: id, Err: err}
}

func (c *ipcClient) DeclineRoomInvite(accountIdx int, room, inviter string) ui.Msg {
	_, err := do(c.conn, declineRoomInviteReq{AccountIdx: accountIdx, Room: room, Inviter: inviter})
	return ui.RoomInviteDeclineSentMsg{AccountIdx: accountIdx, Room: room, Err: err}
}

func (c *ipcClient) ModerateOccupant(accountIdx int, room, nick, action string) ui.Msg {
	_, err := do(c.conn, moderateOccupantReq{AccountIdx: accountIdx, Room: room, Nick: nick, Action: action})
	return ui.OccupantModeratedMsg{AccountIdx: accountIdx, Room: room, Nick: nick, Action: action, Err: err}
}

func (c *ipcClient) CreateRoom(accountIdx int, name, localpart string, public bool, invitees []string) ui.Msg {
	reply, err := do(c.conn, createRoomReq{AccountIdx: accountIdx, Name: name, Localpart: localpart, Public: public, Invitees: invitees})
	if err == nil && reply.InviteErr != "" {
		err = errors.New(reply.InviteErr)
	}
	return ui.RoomCreatedMsg{AccountIdx: accountIdx, Room: reply.Room, Err: err}
}

func (c *ipcClient) RoomSettings(accountIdx int, room string) ui.Msg {
	settings, err := do(c.conn, roomSettingsReq{AccountIdx: accountIdx, Room: room})
	return ui.RoomSettingsMsg{AccountIdx: accountIdx, Room: room, Settings: settings, Err: err}
}

func (c *ipcClient) SaveRoomSettings(accountIdx int, room string, values map[string]string) ui.Msg {
	_, err := do(c.conn, saveRoomSettingsReq{AccountIdx: accountIdx, Room: room, Values: values})
	return ui.RoomSettingsSavedMsg{AccountIdx: accountIdx, Room: room, Err: err}
}

func (c *ipcClient) StartChat(accountIdx int, address string) ui.Msg {
	_, err := do(c.conn, startChatReq{AccountIdx: accountIdx, Address: address})
	return ui.ChatStartedMsg{AccountIdx: accountIdx, Address: address, Err: err}
}

func (c *ipcClient) ResubscribeContact(accountIdx int, address string) ui.Msg {
	_, err := do(c.conn, resubscribeContactReq{AccountIdx: accountIdx, Address: address})
	return ui.ContactResubscribedMsg{AccountIdx: accountIdx, Address: address, Err: err}
}

func (c *ipcClient) AnswerSubscription(accountIdx int, address string, allow bool) ui.Msg {
	_, err := do(c.conn, answerSubscriptionReq{AccountIdx: accountIdx, Address: address, Allow: allow})
	return ui.SubscriptionAnsweredMsg{AccountIdx: accountIdx, Address: address, Allow: allow, Err: err}
}

func (c *ipcClient) ResyncChat(accountIdx int, address string) ui.Msg {
	n, err := do(c.conn, resyncChatReq{AccountIdx: accountIdx, Address: address})
	return ui.ChatResyncedMsg{AccountIdx: accountIdx, Address: address, Recovered: n, Err: err}
}

func (c *ipcClient) SetChatFlag(accountJID, chatAddress string, flag ui.ChatSetting, on bool) error {
	_, err := do(c.conn, setChatFlagReq{AccountJID: accountJID, ChatAddress: chatAddress, Flag: flag, On: on})
	return err
}

func (c *ipcClient) SetChatEncryption(accountIdx int, peerJID, mode string) error {
	_, err := do(c.conn, setChatEncryptionReq{AccountIdx: accountIdx, PeerJID: peerJID, Mode: mode})
	return err
}

func (c *ipcClient) ResetChatUnread(accountJID, chatAddress string) error {
	_, err := do(c.conn, resetChatUnreadReq{AccountJID: accountJID, ChatAddress: chatAddress})
	return err
}

func (c *ipcClient) ChatUnreadCounts(accountJID string) (map[string]int, error) {
	return do(c.conn, chatUnreadCountsReq{AccountJID: accountJID})
}

func (c *ipcClient) RetryGPGDecrypt(accountIdx int) error {
	_, err := do(c.conn, retryGPGDecryptReq{AccountIdx: accountIdx})
	return err
}

func (c *ipcClient) SaveDraft(accountJID, chatAddress, text string) error {
	_, err := do(c.conn, saveDraftReq{AccountJID: accountJID, ChatAddress: chatAddress, Text: text})
	if connectionLost(err) {
		return saveOrphanDraft(c.cfgPath, accountJID, chatAddress, text)
	}
	return err
}

// connectionLost is whether a call failed for want of a daemon, not in it: a
// daemon's own errors arrive as text alone.
func connectionLost(err error) bool {
	var netErr *net.OpError
	return errors.Is(err, ipc.ErrClosed) || errors.As(err, &netErr)
}

// listAccounts is the snapshot a TUI starts from (not part of ui.Daemon -
// main calls it directly).
func (c *ipcClient) listAccounts() ([]ui.Account, error) {
	return do(c.conn, listAccountsReq{})
}

func (c *ipcClient) AddAccount(jid, password, gpgKeyID string, register bool) ui.Msg {
	return accountAdded(do(c.conn, addAccountReq{JID: jid, Password: password, GPGKeyID: gpgKeyID, Register: register}))
}

func (c *ipcClient) AnswerSignup(answers map[string]string) ui.Msg {
	return accountAdded(do(c.conn, answerSignupReq{Answers: answers}))
}

func (c *ipcClient) CancelSignup() {
	if _, err := do(c.conn, cancelSignupReq{}); err != nil {
		slog.Warn("cancelling the registration", "err", err)
	}
}

func accountAdded(r addAccountReply, err error) ui.Msg {
	switch {
	case err != nil:
		return ui.AccountAddErrorMsg{Err: err}
	case r.Form != nil:
		return ui.SignupFormMsg{Form: *r.Form}
	}
	return ui.AccountAddedMsg{Account: r.Account}
}

func (c *ipcClient) RemoveAccount(accountIdx int) ui.Msg {
	if _, err := do(c.conn, removeAccountReq{AccountIdx: accountIdx}); err != nil {
		return ui.AccountRemoveErrorMsg{Index: accountIdx, Err: err}
	}
	return ui.AccountRemovedMsg{Index: accountIdx}
}

func (c *ipcClient) DeleteAccount(accountIdx int) ui.Msg {
	if _, err := do(c.conn, deleteAccountReq{AccountIdx: accountIdx}); err != nil {
		return ui.AccountRemoveErrorMsg{Index: accountIdx, Err: err, Deleting: true}
	}
	return ui.AccountRemovedMsg{Index: accountIdx}
}

// SetAccountStatus only reports success or failure: the change itself
// reaches every attached TUI as an AccountStatusChangedMsg.
func (c *ipcClient) SetAccountStatus(accountIdx int, status ui.Presence) ui.Msg {
	_, err := do(c.conn, setAccountStatusReq{AccountIdx: accountIdx, Status: status})
	return ui.AccountStatusSetMsg{Index: accountIdx, Status: status, Err: err}
}

func (c *ipcClient) SetOwnAvatar(accountIdx int, path string) error {
	_, err := do(c.conn, setOwnAvatarReq{AccountIdx: accountIdx, Path: path})
	return err
}

func (c *ipcClient) RemoveOwnAvatar(accountIdx int) error {
	_, err := do(c.conn, removeOwnAvatarReq{AccountIdx: accountIdx})
	return err
}

func (c *ipcClient) SyncOwnAvatar(accountIdx int) ui.Msg {
	own, err := do(c.conn, syncOwnAvatarReq{AccountIdx: accountIdx})
	if err == nil && own.Path != "" {
		// Loaded here, off the UI's goroutine, as dispatch does.
		err = ui.LoadAvatarFile(own.JID, own.Path)
	}
	return ui.OwnAvatarSyncedMsg{AccountIdx: accountIdx, Err: err}
}

func (c *ipcClient) FetchOwnDeviceList(accountIdx int) ui.Msg {
	msg, err := do(c.conn, fetchOwnDeviceListReq{AccountIdx: accountIdx})
	if err != nil {
		return ui.OmemoDeviceListMsg{AccountIdx: accountIdx, Err: err}
	}
	return msg
}

func (c *ipcClient) OwnKeys(accountIdx int) ui.Msg {
	msg, err := do(c.conn, ownKeysReq{AccountIdx: accountIdx})
	if err != nil {
		return ui.OwnKeysMsg{AccountIdx: accountIdx, Err: err}
	}
	return msg
}

func (c *ipcClient) PeerDevices(accountIdx int, jid string) ui.Msg {
	msg, err := do(c.conn, peerDevicesReq{AccountIdx: accountIdx, JID: jid})
	if err != nil {
		return ui.PeerDevicesMsg{AccountIdx: accountIdx, JID: jid, Err: err}
	}
	return msg
}

func (c *ipcClient) SetDeviceTrust(accountIdx int, jid string, device ui.OmemoDevice, trust ui.DeviceTrust) ui.Msg {
	_, err := do(c.conn, setDeviceTrustReq{AccountIdx: accountIdx, JID: jid, Device: device, Trust: trust})
	return ui.DeviceTrustSetMsg{AccountIdx: accountIdx, JID: jid, Err: err}
}

func (c *ipcClient) ContactVCard(accountIdx int, jid string) ui.Msg {
	msg, err := do(c.conn, contactVCardReq{AccountIdx: accountIdx, JID: jid})
	if err != nil {
		return ui.VCardMsg{AccountIdx: accountIdx, JID: jid, Err: err}
	}
	return msg
}

func (c *ipcClient) SaveVCard(accountIdx int, changes map[string]string) ui.Msg {
	_, err := do(c.conn, saveVCardReq{AccountIdx: accountIdx, Changes: changes})
	return ui.VCardSavedMsg{AccountIdx: accountIdx, Err: err}
}

func (c *ipcClient) PeerOpenPGPKeys(accountIdx int, jid string) ui.Msg {
	msg, err := do(c.conn, peerOpenPGPKeysReq{AccountIdx: accountIdx, JID: jid})
	if err != nil {
		return ui.PeerOpenPGPKeysMsg{AccountIdx: accountIdx, JID: jid, Err: err}
	}
	return msg
}

func (c *ipcClient) SetOpenPGPKeyTrust(accountIdx int, jid, fingerprint string, trust ui.DeviceTrust) ui.Msg {
	_, err := do(c.conn, setOpenPGPKeyTrustReq{AccountIdx: accountIdx, JID: jid, Fingerprint: fingerprint, Trust: trust})
	return ui.OpenPGPKeyTrustSetMsg{AccountIdx: accountIdx, JID: jid, Err: err}
}

func (c *ipcClient) ResetOmemoSession(accountIdx int, jid string, device ui.OmemoDevice) ui.Msg {
	_, err := do(c.conn, resetOmemoSessionReq{AccountIdx: accountIdx, JID: jid, Device: device})
	return ui.OmemoSessionResetMsg{AccountIdx: accountIdx, JID: jid, Device: device, Err: err}
}

func (c *ipcClient) PurgeOwnDeviceList(accountIdx int, keep []ui.OmemoDevice) ui.Msg {
	msg, err := do(c.conn, purgeOwnDeviceListReq{AccountIdx: accountIdx, Keep: keep})
	if err != nil {
		return ui.OmemoDevicePurgedMsg{AccountIdx: accountIdx, Err: err}
	}
	return msg
}

func (c *ipcClient) ChangeAccountPassword(accountIdx int, password string) error {
	_, err := do(c.conn, changeAccountPasswordReq{AccountIdx: accountIdx, Password: password})
	return err
}

func (c *ipcClient) ChangeStoragePassword(newPassword string) error {
	_, err := do(c.conn, changeStoragePasswordReq{NewPassword: newPassword})
	return err
}

func (c *ipcClient) Lock() error {
	_, err := do(c.conn, lockReq{})
	return err
}

func (c *ipcClient) Unlock(password string) error {
	_, err := do(c.conn, unlockReq{Password: password})
	return err
}

func (c *ipcClient) SetWipePassword(password string) error {
	_, err := do(c.conn, setWipePasswordReq{Password: password})
	return err
}

func (c *ipcClient) ReportInput() {
	if _, err := do(c.conn, inputReq{}); err != nil {
		slog.Debug("reporting input", "err", err)
	}
}

// opened tells the daemon this TUI starts, and is whether it starts locked;
// later, LockedMsg says so.
func (c *ipcClient) opened() (locked bool, err error) { return do(c.conn, openedReq{}) }

func (c *ipcClient) RotateStorageKey() ui.Msg {
	rot, err := do(c.conn, rotateStorageKeyReq{})
	return ui.StorageKeyRotatedMsg{Total: rot.Total, Err: err}
}

func (c *ipcClient) SaveState(change ui.StateChange) error {
	_, err := do(c.conn, saveStateReq{Change: change})
	return err
}

func (c *ipcClient) SetFocusState(accountJID, chatAddress string, focused bool) error {
	_, err := do(c.conn, setFocusStateReq{AccountJID: accountJID, ChatAddress: chatAddress, Focused: focused})
	return err
}

// callState is the call in progress when this TUI attached, if any, so the
// call bar shows right away instead of at the next transition.
func (c *ipcClient) callState() (*ui.CallStateMsg, error) {
	msg, err := do(c.conn, callStateReq{})
	if err != nil || msg.State == "" {
		return nil, err
	}
	return &msg, nil
}

func (c *ipcClient) CallAction(accountIdx int, action ui.CallAction) ui.Msg {
	_, err := do(c.conn, callActionReq{AccountIdx: accountIdx, Action: action})
	return ui.CallActionResultMsg{Action: action, Err: err}
}

func (c *ipcClient) ListAudioDevices() ui.Msg {
	msg, err := do(c.conn, listAudioDevicesReq{})
	if err != nil {
		return ui.AudioDevicesMsg{Err: err}
	}
	return msg
}

// handleEvent is passed to ipc.Dial as the onEvent callback: it runs on the
// Conn's own read loop, so it must never block - it only enqueues onto
// events, which dispatchLoop drains on its own goroutine. Its text is
// cleaned of control characters first (see textsafe): much of it is other
// people's.
func (c *ipcClient) handleEvent(ev any) {
	c.events.push(textsafe.Strings(ev))
}

// dispatch forwards one event to the program. Runs only on dispatchLoop's
// goroutine.
func dispatch(p program, ev any) {
	if msg, ok := ev.(ui.AvatarUpdatedMsg); ok {
		// Decoded here rather than inside Update on the UI's goroutine.
		if msg.Path == "" {
			ui.RemoveAvatarImage(msg.JID)
		} else if err := ui.LoadAvatarFile(msg.JID, msg.Path); err != nil {
			slog.Debug("loading cached avatar", "jid", msg.JID, "path", msg.Path, "err", err)
		}
	}
	p.Send(ev)
}
