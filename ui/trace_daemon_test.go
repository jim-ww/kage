package ui

// recordingDaemon's methods: one per Daemon method (ui/daemon.go), each
// recorded, then passed on. A method added to Daemon needs one here too;
// the assertion below fails to compile until it has.

import (
	"time"
)

var _ Daemon = (*recordingDaemon)(nil)

func (r *recordingDaemon) Send(p0 int, p1 string, p2 string, p3 SendOptions) (string, error) {
	r.record("Send", p0, p1, p2, p3)
	return r.d.Send(p0, p1, p2, p3)
}

func (r *recordingDaemon) MarkRetracted(p0 int, p1 string, p2 string) error {
	r.record("MarkRetracted", p0, p1, p2)
	return r.d.MarkRetracted(p0, p1, p2)
}

func (r *recordingDaemon) SetTyping(p0 int, p1 string, p2 Typing) error {
	r.record("SetTyping", p0, p1, p2)
	return r.d.SetTyping(p0, p1, p2)
}

func (r *recordingDaemon) DeleteQueued(p0 int, p1 string) error {
	r.record("DeleteQueued", p0, p1)
	return r.d.DeleteQueued(p0, p1)
}

func (r *recordingDaemon) PurgeMessage(p0 int, p1 string, p2 string) error {
	r.record("PurgeMessage", p0, p1, p2)
	return r.d.PurgeMessage(p0, p1, p2)
}

func (r *recordingDaemon) FileTransferAction(p0 int, p1 string, p2 string, p3 FileTransferAction) error {
	r.record("FileTransferAction", p0, p1, p2, p3)
	return r.d.FileTransferAction(p0, p1, p2, p3)
}

func (r *recordingDaemon) SendFileDirect(p0 int, p1 string, p2 string, p3 bool) (string, error) {
	r.record("SendFileDirect", p0, p1, p2, p3)
	return r.d.SendFileDirect(p0, p1, p2, p3)
}

func (r *recordingDaemon) UploadFile(p0 int, p1 string, p2 string, p3 string, p4 SendOptions) Msg {
	r.record("UploadFile", p0, p1, p2, p3, p4)
	return r.d.UploadFile(p0, p1, p2, p3, p4)
}

func (r *recordingDaemon) CancelUpload(p0 string) {
	r.record("CancelUpload", p0)
	r.d.CancelUpload(p0)
}

func (r *recordingDaemon) LoadHistoryWindow(p0 int, p1 string, p2 *HistoryAnchor) Cmd {
	r.record("LoadHistoryWindow", p0, p1, p2)
	return r.d.LoadHistoryWindow(p0, p1, p2)
}

func (r *recordingDaemon) SearchHistory(p0 int, p1 string, p2 string) Cmd {
	r.record("SearchHistory", p0, p1, p2)
	return r.d.SearchHistory(p0, p1, p2)
}

func (r *recordingDaemon) ChatFiles(p0 int, p1 string) Cmd {
	r.record("ChatFiles", p0, p1)
	return r.d.ChatFiles(p0, p1)
}

func (r *recordingDaemon) MessageDays(p0 int, p1 string) ([]time.Time, error) {
	r.record("MessageDays", p0, p1)
	return r.d.MessageDays(p0, p1)
}

func (r *recordingDaemon) RenameContact(p0 int, p1 string, p2 string) error {
	r.record("RenameContact", p0, p1, p2)
	return r.d.RenameContact(p0, p1, p2)
}

func (r *recordingDaemon) AddContact(p0 int, p1 string) Msg {
	r.record("AddContact", p0, p1)
	return r.d.AddContact(p0, p1)
}

func (r *recordingDaemon) RemoveContact(p0 int, p1 string) Msg {
	r.record("RemoveContact", p0, p1)
	return r.d.RemoveContact(p0, p1)
}

func (r *recordingDaemon) ResubscribeContact(p0 int, p1 string) Msg {
	r.record("ResubscribeContact", p0, p1)
	return r.d.ResubscribeContact(p0, p1)
}

func (r *recordingDaemon) AnswerSubscription(p0 int, p1 string, p2 bool) Msg {
	r.record("AnswerSubscription", p0, p1, p2)
	return r.d.AnswerSubscription(p0, p1, p2)
}

func (r *recordingDaemon) SetBlocked(p0 int, p1 string, p2 bool) Msg {
	r.record("SetBlocked", p0, p1, p2)
	return r.d.SetBlocked(p0, p1, p2)
}

func (r *recordingDaemon) JoinRoom(p0 int, p1 string, p2 string, p3 string) Msg {
	r.record("JoinRoom", p0, p1, p2, p3)
	return r.d.JoinRoom(p0, p1, p2, p3)
}

func (r *recordingDaemon) LeaveRoom(p0 int, p1 string) Msg {
	r.record("LeaveRoom", p0, p1)
	return r.d.LeaveRoom(p0, p1)
}

func (r *recordingDaemon) DestroyRoom(p0 int, p1 string) Msg {
	r.record("DestroyRoom", p0, p1)
	return r.d.DestroyRoom(p0, p1)
}

func (r *recordingDaemon) SetRoomNick(p0 int, p1 string, p2 string) Msg {
	r.record("SetRoomNick", p0, p1, p2)
	return r.d.SetRoomNick(p0, p1, p2)
}

func (r *recordingDaemon) SetRoomSubject(p0 int, p1 string, p2 string) Msg {
	r.record("SetRoomSubject", p0, p1, p2)
	return r.d.SetRoomSubject(p0, p1, p2)
}

func (r *recordingDaemon) InviteToRoom(p0 int, p1 string, p2 string) Msg {
	r.record("InviteToRoom", p0, p1, p2)
	return r.d.InviteToRoom(p0, p1, p2)
}

func (r *recordingDaemon) RoomAffiliations(p0 int, p1 string) Msg {
	r.record("RoomAffiliations", p0, p1)
	return r.d.RoomAffiliations(p0, p1)
}

func (r *recordingDaemon) SetRoomAffiliation(p0 int, p1 string, p2 string, p3 string) Msg {
	r.record("SetRoomAffiliation", p0, p1, p2, p3)
	return r.d.SetRoomAffiliation(p0, p1, p2, p3)
}

func (r *recordingDaemon) RoomRegistration(p0 int, p1 string) Msg {
	r.record("RoomRegistration", p0, p1)
	return r.d.RoomRegistration(p0, p1)
}

func (r *recordingDaemon) RegisterWithRoom(p0 int, p1 string, p2 map[string]string) Msg {
	r.record("RegisterWithRoom", p0, p1, p2)
	return r.d.RegisterWithRoom(p0, p1, p2)
}

func (r *recordingDaemon) RequestVoice(p0 int, p1 string) Msg {
	r.record("RequestVoice", p0, p1)
	return r.d.RequestVoice(p0, p1)
}

func (r *recordingDaemon) ModerateMessage(p0 int, p1 string, p2 string) Msg {
	r.record("ModerateMessage", p0, p1, p2)
	return r.d.ModerateMessage(p0, p1, p2)
}

func (r *recordingDaemon) DeclineRoomInvite(p0 int, p1 string, p2 string) Msg {
	r.record("DeclineRoomInvite", p0, p1, p2)
	return r.d.DeclineRoomInvite(p0, p1, p2)
}

func (r *recordingDaemon) ModerateOccupant(p0 int, p1 string, p2 string, p3 string) Msg {
	r.record("ModerateOccupant", p0, p1, p2, p3)
	return r.d.ModerateOccupant(p0, p1, p2, p3)
}

func (r *recordingDaemon) CreateRoom(p0 int, p1 string, p2 string, p3 bool, p4 []string) Msg {
	r.record("CreateRoom", p0, p1, p2, p3, p4)
	return r.d.CreateRoom(p0, p1, p2, p3, p4)
}

func (r *recordingDaemon) RoomSettings(p0 int, p1 string) Msg {
	r.record("RoomSettings", p0, p1)
	return r.d.RoomSettings(p0, p1)
}

func (r *recordingDaemon) SaveRoomSettings(p0 int, p1 string, p2 map[string]string) Msg {
	r.record("SaveRoomSettings", p0, p1, p2)
	return r.d.SaveRoomSettings(p0, p1, p2)
}

func (r *recordingDaemon) StartChat(p0 int, p1 string) Msg {
	r.record("StartChat", p0, p1)
	return r.d.StartChat(p0, p1)
}

func (r *recordingDaemon) ResyncChat(p0 int, p1 string) Msg {
	r.record("ResyncChat", p0, p1)
	return r.d.ResyncChat(p0, p1)
}

func (r *recordingDaemon) SetChatFlag(p0 string, p1 string, p2 ChatSetting, p3 bool) error {
	r.record("SetChatFlag", p0, p1, p2, p3)
	return r.d.SetChatFlag(p0, p1, p2, p3)
}

func (r *recordingDaemon) SetChatEncryption(p0 int, p1 string, p2 string) error {
	r.record("SetChatEncryption", p0, p1, p2)
	return r.d.SetChatEncryption(p0, p1, p2)
}

func (r *recordingDaemon) ResetChatUnread(p0 string, p1 string) error {
	r.record("ResetChatUnread", p0, p1)
	return r.d.ResetChatUnread(p0, p1)
}

func (r *recordingDaemon) ChatUnreadCounts(p0 string) (map[string]int, error) {
	r.record("ChatUnreadCounts", p0)
	return r.d.ChatUnreadCounts(p0)
}

func (r *recordingDaemon) RetryGPGDecrypt(p0 int) error {
	r.record("RetryGPGDecrypt", p0)
	return r.d.RetryGPGDecrypt(p0)
}

func (r *recordingDaemon) SaveDraft(p0 string, p1 string, p2 string) error {
	r.record("SaveDraft", p0, p1, p2)
	return r.d.SaveDraft(p0, p1, p2)
}

func (r *recordingDaemon) AnswerSignup(p0 map[string]string) Msg {
	r.record("AnswerSignup", p0)
	return r.d.AnswerSignup(p0)
}

func (r *recordingDaemon) CancelSignup() {
	r.record("CancelSignup")
	r.d.CancelSignup()
}

func (r *recordingDaemon) AddAccount(p0 string, p1 string, p2 string, p3 bool) Msg {
	r.record("AddAccount", p0, p1, p2, p3)
	return r.d.AddAccount(p0, p1, p2, p3)
}

func (r *recordingDaemon) RemoveAccount(p0 int) Msg {
	r.record("RemoveAccount", p0)
	return r.d.RemoveAccount(p0)
}

func (r *recordingDaemon) DeleteAccount(p0 int) Msg {
	r.record("DeleteAccount", p0)
	return r.d.DeleteAccount(p0)
}

func (r *recordingDaemon) SetAccountStatus(p0 int, p1 Presence) Msg {
	r.record("SetAccountStatus", p0, p1)
	return r.d.SetAccountStatus(p0, p1)
}

func (r *recordingDaemon) SetOwnAvatar(p0 int, p1 string) error {
	r.record("SetOwnAvatar", p0, p1)
	return r.d.SetOwnAvatar(p0, p1)
}

func (r *recordingDaemon) RemoveOwnAvatar(p0 int) error {
	r.record("RemoveOwnAvatar", p0)
	return r.d.RemoveOwnAvatar(p0)
}

func (r *recordingDaemon) SyncOwnAvatar(p0 int) Msg {
	r.record("SyncOwnAvatar", p0)
	return r.d.SyncOwnAvatar(p0)
}

func (r *recordingDaemon) FetchOwnDeviceList(p0 int) Msg {
	r.record("FetchOwnDeviceList", p0)
	return r.d.FetchOwnDeviceList(p0)
}

func (r *recordingDaemon) OwnKeys(p0 int) Msg {
	r.record("OwnKeys", p0)
	return r.d.OwnKeys(p0)
}

func (r *recordingDaemon) PeerDevices(p0 int, p1 string) Msg {
	r.record("PeerDevices", p0, p1)
	return r.d.PeerDevices(p0, p1)
}

func (r *recordingDaemon) SetDeviceTrust(p0 int, p1 string, p2 OmemoDevice, p3 DeviceTrust) Msg {
	r.record("SetDeviceTrust", p0, p1, p2, p3)
	return r.d.SetDeviceTrust(p0, p1, p2, p3)
}

func (r *recordingDaemon) PeerOpenPGPKeys(p0 int, p1 string) Msg {
	r.record("PeerOpenPGPKeys", p0, p1)
	return r.d.PeerOpenPGPKeys(p0, p1)
}

func (r *recordingDaemon) SetOpenPGPKeyTrust(p0 int, p1 string, p2 string, p3 DeviceTrust) Msg {
	r.record("SetOpenPGPKeyTrust", p0, p1, p2, p3)
	return r.d.SetOpenPGPKeyTrust(p0, p1, p2, p3)
}

func (r *recordingDaemon) ContactVCard(p0 int, p1 string) Msg {
	r.record("ContactVCard", p0, p1)
	return r.d.ContactVCard(p0, p1)
}

func (r *recordingDaemon) SaveVCard(p0 int, p1 map[string]string) Msg {
	r.record("SaveVCard", p0, p1)
	return r.d.SaveVCard(p0, p1)
}

func (r *recordingDaemon) ResetOmemoSession(p0 int, p1 string, p2 OmemoDevice) Msg {
	r.record("ResetOmemoSession", p0, p1, p2)
	return r.d.ResetOmemoSession(p0, p1, p2)
}

func (r *recordingDaemon) PurgeOwnDeviceList(p0 int, p1 []OmemoDevice) Msg {
	r.record("PurgeOwnDeviceList", p0, p1)
	return r.d.PurgeOwnDeviceList(p0, p1)
}

func (r *recordingDaemon) ChangeAccountPassword(p0 int, p1 string) error {
	r.record("ChangeAccountPassword", p0, p1)
	return r.d.ChangeAccountPassword(p0, p1)
}

func (r *recordingDaemon) ChangeStoragePassword(p0 string) error {
	r.record("ChangeStoragePassword", p0)
	return r.d.ChangeStoragePassword(p0)
}

func (r *recordingDaemon) Lock() error {
	r.record("Lock")
	return r.d.Lock()
}

func (r *recordingDaemon) Unlock(p0 string) error {
	r.record("Unlock", p0)
	return r.d.Unlock(p0)
}

func (r *recordingDaemon) SetWipePassword(p0 string) error {
	r.record("SetWipePassword", p0)
	return r.d.SetWipePassword(p0)
}

func (r *recordingDaemon) ReportInput() {
	r.record("ReportInput")
	r.d.ReportInput()
}

func (r *recordingDaemon) RotateStorageKey() Msg {
	r.record("RotateStorageKey")
	return r.d.RotateStorageKey()
}

func (r *recordingDaemon) SaveState(p0 StateChange) error {
	r.record("SaveState", p0)
	return r.d.SaveState(p0)
}

func (r *recordingDaemon) SetFocusState(p0 string, p1 string, p2 bool) error {
	r.record("SetFocusState", p0, p1, p2)
	return r.d.SetFocusState(p0, p1, p2)
}

func (r *recordingDaemon) CallAction(p0 int, p1 CallAction) Msg {
	r.record("CallAction", p0, p1)
	return r.d.CallAction(p0, p1)
}

func (r *recordingDaemon) ListAudioDevices() Msg {
	r.record("ListAudioDevices")
	return r.d.ListAudioDevices()
}
