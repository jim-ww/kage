package ui

import tea "charm.land/bubbletea/v2"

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
