package ui

import (
	"time"
)

// stubDaemon is a Daemon doing nothing: test fakes embed it and override
// only the methods their test is about.
type stubDaemon struct{}

var _ Daemon = stubDaemon{}

func (stubDaemon) Send(int, string, string, SendOptions) (string, error)            { return "", nil }
func (stubDaemon) MarkRetracted(int, string, string) error                          { return nil }
func (stubDaemon) FileTransferAction(int, string, string, FileTransferAction) error { return nil }
func (stubDaemon) SendFileDirect(int, string, string, bool) (string, error)         { return "", nil }
func (stubDaemon) SetTyping(int, string, Typing) error                              { return nil }
func (stubDaemon) DeleteQueued(int, string) error                                   { return nil }
func (stubDaemon) PurgeMessage(int, string, string) error                           { return nil }
func (stubDaemon) UploadFile(int, string, string, string, SendOptions) Msg          { return nil }
func (stubDaemon) CancelUpload(string)                                              {}
func (stubDaemon) LoadHistoryWindow(int, string, *HistoryAnchor) Cmd                { return nil }
func (stubDaemon) SearchHistory(int, string, string) Cmd                            { return nil }
func (stubDaemon) ChatFiles(int, string) Cmd                                        { return nil }
func (stubDaemon) MessageDays(int, string) ([]time.Time, error)                     { return nil, nil }
func (stubDaemon) RenameContact(int, string, string) error                          { return nil }
func (stubDaemon) AddContact(int, string) Msg                                       { return nil }
func (stubDaemon) RemoveContact(int, string) Msg                                    { return nil }
func (stubDaemon) ResubscribeContact(int, string) Msg                               { return nil }
func (stubDaemon) AnswerSubscription(int, string, bool) Msg                         { return nil }
func (stubDaemon) SetBlocked(int, string, bool) Msg                                 { return nil }
func (stubDaemon) JoinRoom(int, string, string, string) Msg                         { return nil }
func (stubDaemon) SetRoomNick(int, string, string) Msg                              { return nil }
func (stubDaemon) SetRoomSubject(int, string, string) Msg                           { return nil }
func (stubDaemon) InviteToRoom(int, string, string) Msg                             { return nil }
func (stubDaemon) RequestVoice(int, string) Msg                                     { return nil }
func (stubDaemon) ModerateMessage(int, string, string) Msg                          { return nil }
func (stubDaemon) RoomAffiliations(int, string) Msg                                 { return nil }
func (stubDaemon) SetRoomAffiliation(int, string, string, string) Msg               { return nil }
func (stubDaemon) RoomRegistration(int, string) Msg                                 { return nil }
func (stubDaemon) RegisterWithRoom(int, string, map[string]string) Msg              { return nil }
func (stubDaemon) DeclineRoomInvite(int, string, string) Msg                        { return nil }
func (stubDaemon) ModerateOccupant(int, string, string, string) Msg                 { return nil }
func (stubDaemon) RoomSettings(int, string) Msg                                     { return nil }
func (stubDaemon) CreateRoom(int, string, string, bool, []string) Msg               { return nil }
func (stubDaemon) SaveRoomSettings(int, string, map[string]string) Msg              { return nil }
func (stubDaemon) StartChat(int, string) Msg                                        { return nil }
func (stubDaemon) DestroyRoom(int, string) Msg                                      { return nil }
func (stubDaemon) LeaveRoom(int, string) Msg                                        { return nil }
func (stubDaemon) ResyncChat(int, string) Msg                                       { return nil }
func (stubDaemon) SetChatFlag(string, string, ChatSetting, bool) error              { return nil }
func (stubDaemon) SetChatEncryption(int, string, string) error                      { return nil }
func (stubDaemon) ResetChatUnread(string, string) error                             { return nil }
func (stubDaemon) ChatUnreadCounts(string) (map[string]int, error)                  { return nil, nil }
func (stubDaemon) SaveDraft(string, string, string) error                           { return nil }
func (stubDaemon) RetryGPGDecrypt(int) error                                        { return nil }
func (stubDaemon) AnswerSignup(map[string]string) Msg                               { return nil }
func (stubDaemon) CancelSignup()                                                    {}
func (stubDaemon) AddAccount(string, string, string, bool) Msg                      { return nil }
func (stubDaemon) RemoveAccount(int) Msg                                            { return nil }
func (stubDaemon) SetAccountStatus(int, Presence) Msg                               { return nil }
func (stubDaemon) SetOwnAvatar(int, string) error                                   { return nil }
func (stubDaemon) SyncOwnAvatar(int) Msg                                            { return nil }
func (stubDaemon) RemoveOwnAvatar(int) error                                        { return nil }
func (stubDaemon) FetchOwnDeviceList(int) Msg                                       { return nil }
func (stubDaemon) PurgeOwnDeviceList(int, []OmemoDevice) Msg                        { return nil }
func (stubDaemon) OwnKeys(int) Msg                                                  { return nil }
func (stubDaemon) PeerDevices(int, string) Msg                                      { return nil }
func (stubDaemon) SetDeviceTrust(int, string, OmemoDevice, DeviceTrust) Msg         { return nil }
func (stubDaemon) ContactVCard(int, string) Msg                                     { return nil }
func (stubDaemon) SaveVCard(int, map[string]string) Msg                             { return nil }
func (stubDaemon) PeerOpenPGPKeys(int, string) Msg                                  { return nil }
func (stubDaemon) SetOpenPGPKeyTrust(int, string, string, DeviceTrust) Msg          { return nil }
func (stubDaemon) ResetOmemoSession(int, string, OmemoDevice) Msg                   { return nil }
func (stubDaemon) ChangeAccountPassword(int, string) error                          { return nil }
func (stubDaemon) DeleteAccount(int) Msg                                            { return nil }
func (stubDaemon) ChangeStoragePassword(string) error                               { return nil }
func (stubDaemon) Lock() error                                                      { return nil }
func (stubDaemon) Unlock(string) error                                              { return nil }
func (stubDaemon) SetWipePassword(string) error                                     { return nil }
func (stubDaemon) ReportInput()                                                     {}
func (stubDaemon) RotateStorageKey() Msg                                            { return nil }
func (stubDaemon) SaveState(StateChange) error                                      { return nil }
func (stubDaemon) SetFocusState(string, string, bool) error                         { return nil }
func (stubDaemon) ListAudioDevices() Msg                                            { return nil }
func (stubDaemon) CallAction(int, CallAction) Msg                                   { return nil }
