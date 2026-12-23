package ui

import (
	"time"

	tea "charm.land/bubbletea/v2"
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
func (stubDaemon) SendFile(int, string, string, SendOptions) tea.Msg                { return nil }
func (stubDaemon) UploadFile(int, string, string, string, SendOptions) tea.Msg      { return nil }
func (stubDaemon) CancelUpload(string)                                              {}
func (stubDaemon) LoadHistoryWindow(int, string, *HistoryAnchor) tea.Cmd            { return nil }
func (stubDaemon) SearchHistory(int, string, string) tea.Cmd                        { return nil }
func (stubDaemon) ChatFiles(int, string) tea.Cmd                                    { return nil }
func (stubDaemon) MessageDays(int, string) ([]time.Time, error)                     { return nil, nil }
func (stubDaemon) RenameContact(int, string, string) error                          { return nil }
func (stubDaemon) AddContact(int, string) tea.Msg                                   { return nil }
func (stubDaemon) RemoveContact(int, string) tea.Msg                                { return nil }
func (stubDaemon) ResubscribeContact(int, string) tea.Msg                           { return nil }
func (stubDaemon) AnswerSubscription(int, string, bool) tea.Msg                     { return nil }
func (stubDaemon) SetBlocked(int, string, bool) tea.Msg                             { return nil }
func (stubDaemon) JoinRoom(int, string, string, string) tea.Msg                     { return nil }
func (stubDaemon) SetRoomNick(int, string, string) tea.Msg                          { return nil }
func (stubDaemon) SetRoomSubject(int, string, string) tea.Msg                       { return nil }
func (stubDaemon) InviteToRoom(int, string, string) tea.Msg                         { return nil }
func (stubDaemon) RequestVoice(int, string) tea.Msg                                 { return nil }
func (stubDaemon) ModerateMessage(int, string, string) tea.Msg                      { return nil }
func (stubDaemon) RoomAffiliations(int, string) tea.Msg                             { return nil }
func (stubDaemon) SetRoomAffiliation(int, string, string, string) tea.Msg           { return nil }
func (stubDaemon) RoomRegistration(int, string) tea.Msg                             { return nil }
func (stubDaemon) RegisterWithRoom(int, string, map[string]string) tea.Msg          { return nil }
func (stubDaemon) DeclineRoomInvite(int, string, string) tea.Msg                    { return nil }
func (stubDaemon) ModerateOccupant(int, string, string, string) tea.Msg             { return nil }
func (stubDaemon) RoomSettings(int, string) tea.Msg                                 { return nil }
func (stubDaemon) CreateRoom(int, string, string, bool, []string) tea.Msg           { return nil }
func (stubDaemon) SaveRoomSettings(int, string, map[string]string) tea.Msg          { return nil }
func (stubDaemon) StartChat(int, string) tea.Msg                                    { return nil }
func (stubDaemon) DestroyRoom(int, string) tea.Msg                                  { return nil }
func (stubDaemon) LeaveRoom(int, string) tea.Msg                                    { return nil }
func (stubDaemon) ResyncChat(int, string) tea.Msg                                   { return nil }
func (stubDaemon) SetChatFlag(string, string, ChatSetting, bool) error              { return nil }
func (stubDaemon) SetChatEncryption(int, string, string) error                      { return nil }
func (stubDaemon) ResetChatUnread(string, string) error                             { return nil }
func (stubDaemon) ChatUnreadCounts(string) (map[string]int, error)                  { return nil, nil }
func (stubDaemon) SaveDraft(string, string, string) error                           { return nil }
func (stubDaemon) RetryGPGDecrypt(int) error                                        { return nil }
func (stubDaemon) AddAccount(string, string, string, bool) tea.Msg                  { return nil }
func (stubDaemon) RemoveAccount(int) tea.Msg                                        { return nil }
func (stubDaemon) SetAccountStatus(int, Presence) tea.Msg                           { return nil }
func (stubDaemon) SetOwnAvatar(int, string) error                                   { return nil }
func (stubDaemon) SyncOwnAvatar(int) tea.Msg                                        { return nil }
func (stubDaemon) RemoveOwnAvatar(int) error                                        { return nil }
func (stubDaemon) FetchOwnDeviceList(int) tea.Msg                                   { return nil }
func (stubDaemon) PurgeOwnDeviceList(int, []OmemoDevice) tea.Msg                    { return nil }
func (stubDaemon) PeerDevices(int, string) tea.Msg                                  { return nil }
func (stubDaemon) SetDeviceTrust(int, string, OmemoDevice, DeviceTrust) tea.Msg     { return nil }
func (stubDaemon) ContactVCard(int, string) tea.Msg                                 { return nil }
func (stubDaemon) SaveVCard(int, map[string]string) tea.Msg                         { return nil }
func (stubDaemon) PeerOpenPGPKeys(int, string) tea.Msg                              { return nil }
func (stubDaemon) SetOpenPGPKeyTrust(int, string, string, DeviceTrust) tea.Msg      { return nil }
func (stubDaemon) ResetOmemoSession(int, string, OmemoDevice) tea.Msg               { return nil }
func (stubDaemon) ChangeAccountPassword(int, string) error                          { return nil }
func (stubDaemon) DeleteAccount(int) tea.Msg                                        { return nil }
func (stubDaemon) ChangeStoragePassword(string) error                               { return nil }
func (stubDaemon) RotateStorageKey() tea.Msg                                        { return nil }
func (stubDaemon) SaveState(StateChange) error                                      { return nil }
func (stubDaemon) SetFocusState(string, string, bool) error                         { return nil }
func (stubDaemon) ListAudioDevices() tea.Msg                                        { return nil }
func (stubDaemon) CallAction(int, CallAction) tea.Msg                               { return nil }
