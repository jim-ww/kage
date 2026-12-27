package ui

import (
	"errors"
	"fmt"
	"path/filepath"
)

// pendingAttachment is one file staged (via the file picker) to go out with
// the next sent message — shown as a chip above the compose box. Nothing is
// uploaded until the message is actually sent (see startAttachedSend).
type pendingAttachment struct {
	path string
	name string
}

// stageAttachment adds path as a pending attachment and selects it — the
// file picker stays open (see update_keys.go) so more can be staged before
// sending. The set of staged paths has no duplicates: re-selecting a file
// that's already staged toggles it off (removes its chip) instead of
// adding a second copy.
func (m *Model) stageAttachment(path string) {
	for i, a := range m.pendingAttachments {
		if a.path == path {
			m.removeAttachment(i)
			return
		}
	}
	m.pendingAttachments = append(m.pendingAttachments, pendingAttachment{
		path: path,
		name: filepath.Base(path),
	})
	m.selectedAttachment = len(m.pendingAttachments) - 1
}

// removeAttachment drops the pending attachment at idx (e.g. Backspace on
// the selected one, or clicking its chip) and keeps selectedAttachment
// pointing at a valid index (or -1 once the list is empty).
func (m *Model) removeAttachment(idx int) {
	if idx < 0 || idx >= len(m.pendingAttachments) {
		return
	}
	m.pendingAttachments = append(m.pendingAttachments[:idx], m.pendingAttachments[idx+1:]...)
	switch {
	case len(m.pendingAttachments) == 0:
		m.selectedAttachment = -1
	case m.selectedAttachment >= len(m.pendingAttachments):
		m.selectedAttachment = len(m.pendingAttachments) - 1
	}
}

// cycleSelectedAttachment moves selectedAttachment forward by one,
// wrapping back to 0 past the end — bound to Tab while attachments are
// staged (see update_keys.go).
func (m *Model) cycleSelectedAttachment() {
	if len(m.pendingAttachments) == 0 {
		return
	}
	m.selectedAttachment = (m.selectedAttachment + 1) % len(m.pendingAttachments)
}

// QueuedFileContent is what a file waiting to be uploaded and sent shows as.
func QueuedFileContent(path string) string {
	return "[queued: " + filepath.Base(path) + "]"
}

// FailedFileContent is what files that weren't sent show as.
func FailedFileContent(paths []string) string {
	if len(paths) > 1 {
		return fmt.Sprintf("[failed: %s +%d more]", filepath.Base(paths[0]), len(paths)-1)
	}
	return "[failed: " + filepath.Base(paths[0]) + "]"
}

// attachmentQueued shows msg's queued file as pending, unless it's been sent
// already, and goes on with the files after it.
func (m *Model) attachmentQueued(msg ComposedSendResultMsg) Cmd {
	cmds := []Cmd{m.showNotification("attachment queued")}
	if len(msg.Rest) > 0 {
		reply := SendOptions{ReplyToID: msg.ReplyToID, QuotedAuthor: msg.QuotedAuthor, QuotedBody: msg.QuotedPreview}
		cmds = append(cmds, m.sendAttachments(msg.AccountIdx, msg.To, reply, msg.Rest, ""))
	}
	chatIdx := m.chatIndexByAddress(msg.AccountIdx, msg.To)
	if chatIdx < 0 || msg.QueuedLocalID == "" {
		return Batch(cmds...)
	}
	placeholder := Message{
		LocalID:   msg.QueuedLocalID,
		Author:    "me",
		Content:   QueuedFileContent(msg.QueuedPath),
		SentAt:    now(),
		IsMe:      true,
		Pending:   true,
		ReplyToID: msg.ReplyToID,

		QuotedAuthor:           msg.QuotedAuthor,
		QuotedPreview:          msg.QuotedPreview,
		PendingAttachmentPaths: []string{msg.QueuedPath},
	}
	msgs := m.accounts[msg.AccountIdx].Messages[chatIdx]
	switch idx := messageIndexByLocalID(msgs, msg.QueuedLocalID); {
	case idx < 0:
		m.appendAndTrim(msg.AccountIdx, chatIdx, placeholder)
	case msgs[idx].ID != "":
		return Batch(cmds...)
	default:
		msgs[idx] = placeholder // a retry's failed one
	}
	// Asked before setChatLastMessage: the activity bump it applies re-sorts
	// the list, after which chatIdx names a different chat.
	isOpenChat := msg.AccountIdx == m.currentAccount && chatIdx == m.currentChatIndex()
	cmds = append(cmds, m.setChatLastMessage(msg.AccountIdx, chatIdx, MessagePreviewContent(placeholder)))
	if isOpenChat {
		m.followNew(true)
	}
	return Batch(cmds...)
}

// failedAttachmentPlaceholder builds the Failed, retryable placeholder
// message for a ComposedSendResultMsg that ended in a genuine failure (Err
// set, not Queued) — the same local-echo treatment the Queued branch already
// gives a queued send, but flagged Failed instead of Pending so
// actionRetryMessage can find and re-attempt it via
// PendingAttachmentPaths/retryAttachedSend. false if msg carries no failure
// info to build one from.
func failedAttachmentPlaceholder(msg ComposedSendResultMsg) (Message, bool) {
	if msg.FailedLocalID == "" || len(msg.FailedPaths) == 0 {
		return Message{}, false
	}
	return Message{
		LocalID:                msg.FailedLocalID,
		Author:                 "me",
		Content:                FailedFileContent(msg.FailedPaths),
		SentAt:                 now(),
		IsMe:                   true,
		Failed:                 true,
		PendingAttachmentPaths: msg.FailedPaths,
	}, true
}

// showFailedAttachmentPlaceholder appends failedAttachmentPlaceholder's
// result to the target chat, updating selection/viewport if it's the one
// currently open — same treatment the Queued branch's placeholder gets.
// false (nil Cmd) if there's no failure info or chat to attach it to.
func (m *Model) showFailedAttachmentPlaceholder(msg ComposedSendResultMsg) (Cmd, bool) {
	placeholder, ok := failedAttachmentPlaceholder(msg)
	if !ok {
		return nil, false
	}
	chatIdx := m.chatIndexByAddress(msg.AccountIdx, msg.To)
	if chatIdx < 0 {
		return nil, false
	}
	m.appendAndTrim(msg.AccountIdx, chatIdx, placeholder)
	// Asked before setChatLastMessage: the activity bump it applies re-sorts
	// the list, after which chatIdx names a different chat (see
	// IncomingMessageMsg).
	isOpenChat := msg.AccountIdx == m.currentAccount && chatIdx == m.currentChatIndex()
	cmd := m.setChatLastMessage(msg.AccountIdx, chatIdx, MessagePreviewContent(placeholder))
	if isOpenChat {
		m.followNew(true)
	}
	return cmd, true
}

// startAttachedSend uploads every staged attachment and sends each as its
// own single-attachment message, as a single command — uploading
// (like SendFile) can take a while, so it must not block Update(). Multiple
// files aren't combined into one message: other clients (verified against
// Dino) only read the first XEP-0066 <x xmlns='jabber:x:oob'>/attachment
// URL in a message and silently drop the rest, so a "combined" message
// would only ever show its first file to anyone else. Any caption text is
// sent as its own separate message by the caller (sendCurrentInput) before
// this runs - attachments never carry text in their own body, so every sent
// message here is exactly one file's URL. Every message shares reply's
// ReplyToID, so a multi-file reply threads all of them to the same original
// message. Nothing is uploaded until this actually runs, i.e. not until the
// user hits send; staging a file earlier (stageAttachment) never touches the
// network. reply carries the same reply metadata the text-only send path
// resolves inline, since by the time the async upload finishes the message
// being replied to might have scrolled out of m.currentMessages().
func (m *Model) startAttachedSend(to string, reply SendOptions) Cmd {
	paths := make([]string, len(m.pendingAttachments))
	for i, a := range m.pendingAttachments {
		paths[i] = a.path
	}
	return m.sendAttachments(m.currentAccount, to, reply, paths, "")
}

// retryAttachedSend re-attempts a Failed attachment message's upload+send
// (see actionRetryMessage) — paths is that message's
// PendingAttachmentPaths, and localID is its existing Message.LocalID, so
// the first outcome updates that placeholder in place (ComposedSendResultMsg
// .RetryOfLocalID) instead of appending a new message.
func (m *Model) retryAttachedSend(to string, reply SendOptions, paths []string, localID string) Cmd {
	return m.sendAttachments(m.currentAccount, to, reply, paths, localID)
}

// sendAttachments uploads every path in turn and sends each as its own
// single-attachment message, as a single command — uploading
// (like SendFile) can take a while, so it must not block Update(). Multiple
// files aren't combined into one message: other clients (verified against
// Dino) only read the first XEP-0066 <x xmlns='jabber:x:oob'>/attachment
// URL in a message and silently drop the rest, so a "combined" message
// would only ever show its first file to anyone else. Every message shares
// reply's ReplyToID, so a multi-file reply threads all of them to the same
// original message. retryLocalID is "" for a fresh send (startAttachedSend);
// for a retry (retryAttachedSend) it's the LocalID of the existing Failed
// placeholder the first path's outcome should update in place rather than
// append.
func (m *Model) sendAttachments(accountIdx int, to string, reply SendOptions, paths []string, retryLocalID string) Cmd {
	fileSender := m.daemon
	sender := m.daemon
	// The caption, and anything else sent before, goes out (or into the
	// outbox) first.
	ready := m.sends.chat(accountIdx, to).after()

	return func() Msg {
		<-ready
		result := ComposedSendResultMsg{AccountIdx: accountIdx, To: to, ReplyToID: reply.ReplyToID, QuotedAuthor: reply.QuotedAuthor, QuotedPreview: reply.QuotedBody, Paths: paths, RetryOfLocalID: retryLocalID}
		for i, path := range paths {
			sendOpts := reply
			// A LocalID up front, same as sendCurrentInput's live-echo path -
			// needed whether this ends up queued (identifies the outbox row,
			// and the placeholder built for it below) or sent live (identifies
			// nothing here, but costs nothing to always set). Reuse the
			// placeholder's own LocalID for the first path of a retry, so its
			// outcome patches that placeholder instead of adding a new row.
			if i == 0 && retryLocalID != "" {
				sendOpts.LocalID = retryLocalID
			} else {
				sendOpts.LocalID = newLocalID()
			}
			// upload+send is one atomic unit if the account is offline
			// (fileSender.UploadFile queues both together, see its
			// docstring) - pass sendOpts through so it has everything needed
			// to replay this file's message later. No caption text ever
			// rides along - see this function's doc comment.
			upload, ok := fileSender.UploadFile(accountIdx, to, path, "", sendOpts).(FileUploadResultMsg)
			if !ok {
				result.Err = fmt.Errorf("uploading %s: unexpected result", filepath.Base(path))
				result.FailedLocalID, result.FailedPaths = sendOpts.LocalID, paths[i:]
				return result
			}
			// Reported at once, the rest sent from there (attachmentQueued):
			// how it went may be known before the rest are uploaded.
			queued := func() Msg {
				result.Queued, result.QueuedLocalID, result.QueuedPath = true, sendOpts.LocalID, path
				result.Rest = paths[i+1:]
				return result
			}
			if upload.Queued {
				return queued()
			}
			if upload.Err != nil {
				result.Err = fmt.Errorf("uploading %s: %w", filepath.Base(path), upload.Err)
				result.FailedLocalID, result.FailedPaths = sendOpts.LocalID, paths[i:]
				result.DirectPossible = upload.DirectPossible
				return result
			}

			sendOpts.OOBURLs = []string{upload.URL}
			id, err := sender.Send(accountIdx, to, upload.URL, sendOpts)
			if errors.Is(err, ErrQueued) {
				return queued()
			}
			if err != nil {
				result.Err = fmt.Errorf("sending %s: %w", filepath.Base(path), err)
				result.FailedLocalID, result.FailedPaths = sendOpts.LocalID, paths[i:]
				return result
			}
			result.Messages = append(result.Messages, SentMessage{ID: id, LocalID: sendOpts.LocalID, Content: upload.URL, Attachments: []string{upload.URL}})
		}
		return result
	}
}
