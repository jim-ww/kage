package ui

import (
	"fmt"
	"path/filepath"

	tea "charm.land/bubbletea/v2"
)

// Files sent or offered over Jingle (XEP-0234), each a message whose state
// the daemon updates as the transfer goes (FileTransferUpdatedMsg).

// selectedFileTransfer is the selected message, if it's a file transfer
// still going or awaiting an answer.
func (m *Model) selectedFileTransfer() (Message, bool) {
	msgs := m.currentMessages()
	if m.selectedMsg < 0 || m.selectedMsg >= len(msgs) || msgs[m.selectedMsg].File == nil {
		return Message{}, false
	}
	msg := msgs[m.selectedMsg]
	return msg, msg.File.Active()
}

// fileTransferAction does action to the selected file transfer.
func (m *Model) fileTransferAction(action FileTransferAction) tea.Cmd {
	msg, ok := m.selectedFileTransfer()
	chat, chatOK := m.currentChat()
	if !ok || !chatOK {
		return m.showNotification("that file transfer is over")
	}
	if err := m.daemon.FileTransferAction(m.currentAccount, chat.Address, msg.ID, action); err != nil {
		return m.showNotification(err.Error())
	}
	return nil
}

// actionAcceptFile accepts the selected file offered.
func (m *Model) actionAcceptFile() tea.Cmd { return m.fileTransferAction(FileTransferAccept) }

// actionStopFile declines the selected file offered, or cancels the
// selected transfer.
func (m *Model) actionStopFile() tea.Cmd {
	msg, ok := m.selectedFileTransfer()
	if ok && msg.File.State == "offered" && !msg.IsMe {
		return m.fileTransferAction(FileTransferDecline)
	}
	return m.fileTransferAction(FileTransferCancel)
}

// fileTransferMenuItems are the message menu's items for a file transfer
// going on or awaiting an answer.
func fileTransferMenuItems(msg Message) []contextMenuItem {
	if msg.File == nil || !msg.File.Active() {
		return nil
	}
	if msg.File.State == "offered" && !msg.IsMe {
		return []contextMenuItem{
			{label: "Accept file", run: (*Model).actionAcceptFile},
			{label: "Decline file", run: (*Model).actionStopFile},
		}
	}
	return []contextMenuItem{{label: "Cancel transfer", run: (*Model).actionStopFile}}
}

// applyFileTransferUpdate shows a file transfer's new state.
func (m *Model) applyFileTransferUpdate(msg FileTransferUpdatedMsg) tea.Cmd {
	chatIdx := m.chatIndexByAddress(msg.AccountIdx, msg.Chat)
	if chatIdx < 0 {
		return nil
	}
	msgs := m.accounts[msg.AccountIdx].Messages[chatIdx]
	idx := messageIndexByID(msgs, msg.ID)
	if idx < 0 {
		return nil
	}
	file := msg.File
	msgs[idx].File = &file
	msgs[idx].Attachments = msg.Attachments
	var cmd tea.Cmd
	isOpenChat := msg.AccountIdx == m.currentAccount && chatIdx == m.currentChatIndex()
	if idx == len(msgs)-1 {
		cmd = m.setChatLastMessage(msg.AccountIdx, chatIdx, MessagePreviewContent(msgs[idx]))
	}
	if isOpenChat {
		m.refreshViewport()
	}
	m.refreshContextMenu()
	return cmd
}

// actionSendFileDirect picks a file to send directly to the selected chat.
func (m *Model) actionSendFileDirect() tea.Cmd { return m.openFilePicker(pickDirect) }

// confirmSendFileDirect sends paths directly to the current chat's peer,
// encrypted end to end; when why ("" if not) says the server wouldn't
// take them, once the user agreed to send them so instead. sending, if
// not nil, runs as they're sent.
func (m *Model) confirmSendFileDirect(paths []string, why string, sending func(*Model)) tea.Cmd {
	chat, ok := m.currentChat()
	if !ok || chat.Address == "" || len(paths) == 0 {
		return nil
	}
	accountIdx := m.currentAccount
	send := func(m *Model) tea.Cmd {
		if sending != nil {
			sending(m)
		}
		return m.sendFileDirect(accountIdx, chat, paths, false)
	}
	if why != "" {
		detail := why + "\n" + fileNames(paths) + " goes to " + chat.Name + " once they accept it, end-to-end encrypted."
		return m.confirm("Send directly instead?", detail, send)
	}
	return send(m)
}

// fileNames names paths for a question about them.
func fileNames(paths []string) string {
	if len(paths) > 1 {
		return fmt.Sprintf("%d files", len(paths))
	}
	return filepath.Base(paths[0])
}

// sendFileDirect sends paths to chat directly, plain only if plain is set.
// The first that can't go encrypted, and those after it, are put to the
// user to send unencrypted (directUnencryptedMsg).
func (m *Model) sendFileDirect(accountIdx int, chat Chat, paths []string, plain bool) tea.Cmd {
	d := m.daemon
	return func() tea.Msg {
		for i, path := range paths {
			why, err := d.SendFileDirect(accountIdx, chat.Address, path, plain)
			if err != nil {
				return NoticeMsg{Text: "not sent directly: " + err.Error()}
			}
			if why != "" {
				return directUnencryptedMsg{accountIdx: accountIdx, chat: chat, paths: paths[i:], why: why}
			}
		}
		return nil
	}
}

// directUnencryptedMsg is files that can't be sent directly encrypted,
// and why: they're only sent unencrypted once the user agrees.
type directUnencryptedMsg struct {
	accountIdx int
	chat       Chat
	paths      []string
	why        string
}

// askSendUnencrypted asks whether to send msg's files unencrypted.
func (m *Model) askSendUnencrypted(msg directUnencryptedMsg) tea.Cmd {
	detail := msg.why + "\n" + fileNames(msg.paths) + " would go to " + msg.chat.Name + " unencrypted: both servers can read it."
	return m.confirm("Send unencrypted?", detail, func(m *Model) tea.Cmd {
		return m.sendFileDirect(msg.accountIdx, msg.chat, msg.paths, true)
	})
}

// offerDirectSend asks whether to send the files the server wouldn't take
// directly instead, when the peer can take them so. Sent, their failed
// placeholder goes.
func (m *Model) offerDirectSend(msg ComposedSendResultMsg) tea.Cmd {
	if !msg.DirectPossible || len(msg.FailedPaths) == 0 || msg.AccountIdx != m.currentAccount {
		return nil
	}
	if chat, ok := m.currentChat(); !ok || chat.Address != msg.To {
		return nil
	}
	why := "The server won't take " + filepath.Base(msg.FailedPaths[0]) + "."
	return m.confirmSendFileDirect(msg.FailedPaths, why, func(m *Model) {
		msgs := m.currentMessages()
		if i := messageIndexByLocalID(msgs, msg.FailedLocalID); i >= 0 && msg.FailedLocalID != "" {
			var rest []Message
			rest, m.selectedMsg = removeMessageAt(msgs, i, m.selectedMsg)
			m.setCurrentMessages(rest)
			m.refreshViewport()
		}
	})
}
