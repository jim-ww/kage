-- name: DeleteRosterByJID :exec
DELETE FROM rosterJIDs
WHERE accountJID = sqlc.arg(account_jid)
	AND jid = sqlc.arg(jid);


-- name: UpsertRoster :exec
INSERT INTO rosterJIDs (accountJID, jid, name, subs, ask)
VALUES (sqlc.arg(account_jid), sqlc.arg(jid), sqlc.arg(name), sqlc.arg(subs), sqlc.arg(ask))
ON CONFLICT(accountJID, jid) DO UPDATE
SET
	name = excluded.name,
	subs = excluded.subs,
	ask = excluded.ask;


-- name: UpsertRosterVersion :exec
INSERT INTO rosterVersions (accountJID, ver)
VALUES (sqlc.arg(account_jid), sqlc.arg(ver))
ON CONFLICT(accountJID) DO UPDATE
SET ver = excluded.ver;


-- name: GetRosterVersion :one
SELECT ver
FROM rosterVersions
WHERE accountJID = sqlc.arg(account_jid);


-- name: ListRoster :many
SELECT
	jid,
	name,
	subs,
	ask
FROM rosterJIDs
WHERE accountJID = sqlc.arg(account_jid);


-- name: InsertMessage :one
INSERT INTO messages (
	accountJID,
	sent,
	toAttr,
	fromAttr,
	idAttr,
	body,
	keyGen,
	e2eEncrypted,
	e2eeMethod,
	stanzaType,
	originID,
	delay,
	rosterJID,
	archiveID,
	replyToIdAttr,
	replyQuoteAuthor,
	replyQuotePreview,
	oobURLs,
	occupantID,
	unstyled,
	untrustedKey
)
VALUES (
	sqlc.arg(account_jid),
	sqlc.arg(sent),
	sqlc.arg(to_attr),
	sqlc.arg(from_attr),
	sqlc.arg(id_attr),
	sqlc.arg(body),
	sqlc.arg(key_gen),
	sqlc.arg(e2e_encrypted),
	sqlc.arg(e2ee_method),
	sqlc.arg(stanza_type),
	sqlc.arg(origin_id),
	IFNULL(
		NULLIF(sqlc.arg(delay), 0),
		CAST(strftime('%s', 'now') AS INTEGER)
	),
	sqlc.arg(roster_jid),
	sqlc.arg(archive_id),
	sqlc.arg(reply_to_id_attr),
	sqlc.arg(reply_quote_author),
	sqlc.arg(reply_quote_preview),
	sqlc.arg(oob_urls),
	sqlc.narg(occupant_id),
	sqlc.arg(unstyled),
	sqlc.arg(untrusted_key)
)
ON CONFLICT (accountJID, originID, fromAttr) DO UPDATE
SET archiveID = excluded.archiveID
RETURNING id;


-- name: InsertCallLog :one
-- A local-only row recording the outcome of a finished voice call, inserted
-- directly by the daemon (never round-tripped through MAM) so it shows up in
-- the chat's normal message timeline like any other message.
INSERT INTO messages (
	accountJID,
	sent,
	rosterJID,
	stanzaType,
	delay,
	callDirection,
	callOutcome,
	callDurationSecs
)
VALUES (
	sqlc.arg(account_jid),
	sqlc.arg(sent),
	sqlc.arg(roster_jid),
	'call',
	IFNULL(
		NULLIF(sqlc.arg(delay), 0),
		CAST(strftime('%s', 'now') AS INTEGER)
	),
	sqlc.arg(call_direction),
	sqlc.arg(call_outcome),
	sqlc.arg(call_duration_secs)
)
RETURNING id;


-- name: InsertFileTransfer :one
-- A local-only row for a file sent or offered over Jingle (XEP-0234),
-- shown in the chat's timeline; its state is updated as the transfer goes.
INSERT INTO messages (
	accountJID,
	sent,
	rosterJID,
	idAttr,
	stanzaType,
	delay,
	fileName,
	fileSize,
	fileState,
	filePath,
	fileReason,
	fileEncrypted,
	untrustedKey
)
VALUES (
	sqlc.arg(account_jid),
	sqlc.arg(sent),
	sqlc.arg(roster_jid),
	sqlc.arg(id_attr),
	'file',
	CAST(strftime('%s', 'now') AS INTEGER),
	sqlc.arg(file_name),
	sqlc.arg(file_size),
	sqlc.arg(file_state),
	sqlc.arg(file_path),
	sqlc.arg(file_reason),
	sqlc.arg(file_encrypted),
	sqlc.arg(untrusted_key)
)
RETURNING id;


-- name: UpdateFileTransfer :exec
UPDATE messages
SET fileState = sqlc.arg(file_state),
	filePath = sqlc.arg(file_path),
	fileReason = sqlc.arg(file_reason),
	fileRoute = sqlc.arg(file_route)
WHERE accountJID = sqlc.arg(account_jid) AND id = sqlc.arg(id) AND stanzaType = 'file';


-- name: InterruptFileTransfers :exec
-- Transfers a daemon that stopped left unfinished: nothing carries them
-- on.
UPDATE messages
SET fileState = 'failed', fileReason = 'interrupted'
WHERE accountJID = sqlc.arg(account_jid) AND stanzaType = 'file'
	AND fileState IN ('offered', 'receiving', 'sending');


-- name: MessageKeyGenByID :one
-- The key generation of the message UpdateMessageBodyByID would correct.
SELECT keyGen
FROM messages
WHERE accountJID = sqlc.arg(account_jid)
	AND idAttr = sqlc.arg(id_attr)
	AND rosterJID = sqlc.arg(roster_jid)
	AND sent = sqlc.arg(sent);

-- name: UpdateMessageBodyByID :execrows
-- XEP-0308: apply a correction to a previously sent/received message,
-- identified by its own idAttr within a given contact's history - and by
-- direction: only the message's own sender may correct it (XEP-0308 4),
-- never the other side of the same chat. body is sealed under the key
-- generation the row is under (see MessageKeyGenByID), so it stays with its
-- attachment URLs and quote; a row under another one now is left alone.
UPDATE messages
SET
	body = sqlc.arg(body),
	e2eEncrypted = sqlc.arg(e2e_encrypted),
	e2eeMethod = sqlc.arg(e2ee_method),
	edited = sqlc.arg(edited),
	unstyled = sqlc.arg(unstyled),
	untrustedKey = sqlc.arg(untrusted_key)
WHERE accountJID = sqlc.arg(account_jid)
	AND idAttr = sqlc.arg(id_attr)
	AND rosterJID = sqlc.arg(roster_jid)
	AND sent = sqlc.arg(sent)
	AND keyGen = sqlc.arg(key_gen);


-- name: ClearUntrustedKey :exec
-- The user trusts the key now: its messages are like any other.
UPDATE messages
SET untrustedKey = NULL
WHERE accountJID = sqlc.arg(account_jid)
	AND untrustedKey = sqlc.arg(untrusted_key);


-- name: MarkMessageRetracted :execrows
-- XEP-0424: flag a message retracted, matched by direction too: only the
-- message's own sender may retract it, as with a correction.
UPDATE messages
SET retracted = TRUE
WHERE accountJID = sqlc.arg(account_jid)
	AND idAttr = sqlc.arg(id_attr)
	AND rosterJID = sqlc.arg(roster_jid)
	AND sent = sqlc.arg(sent);


-- name: MarkMessageEdited :execrows
UPDATE messages
SET edited = TRUE
WHERE accountJID = sqlc.arg(account_jid)
	AND idAttr = sqlc.arg(id_attr)
	AND rosterJID = sqlc.arg(roster_jid);


-- name: MarkMessageDelivered :execrows
UPDATE messages
SET delivered = TRUE
WHERE accountJID = sqlc.arg(account_jid)
	AND idAttr = sqlc.arg(id_attr)
	AND rosterJID = sqlc.arg(roster_jid);

-- name: MarkMessageServerAcked :execrows
-- Not one that failed or bounced since: a resend clears that first.
UPDATE messages
SET serverAcked = TRUE
WHERE accountJID = sqlc.arg(account_jid)
	AND idAttr = sqlc.arg(id_attr)
	AND rosterJID = sqlc.arg(roster_jid)
	AND sendFailed = FALSE;

-- name: MarkMessageResent :execrows
-- One of ours the server never acknowledged, sent again on a new stream.
UPDATE messages
SET sendFailed = FALSE
WHERE accountJID = sqlc.arg(account_jid)
	AND idAttr = sqlc.arg(id_attr)
	AND rosterJID = sqlc.arg(roster_jid)
	AND sent = TRUE
	AND serverAcked = FALSE;

-- name: MarkMessageBounced :execrows
-- Our message came back from the recipient's server as an error: it was
-- never delivered, even if our own server had already accepted it
-- (serverAcked), so this overrides that.
UPDATE messages
SET sendFailed = TRUE, serverAcked = FALSE
WHERE accountJID = sqlc.arg(account_jid)
	AND idAttr = sqlc.arg(id_attr)
	AND rosterJID = sqlc.arg(roster_jid)
	AND sent = TRUE;

-- name: MarkMessageSendFailed :execrows
UPDATE messages
SET sendFailed = TRUE
WHERE accountJID = sqlc.arg(account_jid)
	AND idAttr = sqlc.arg(id_attr)
	AND rosterJID = sqlc.arg(roster_jid)
	AND serverAcked = FALSE;

-- name: DeleteMessageByID :execrows
-- Used when a manual retry (ui.actionRetryMessage) of a message previously
-- flagged sendFailed succeeds and gets its own fresh row: the old row (kept
-- around by idAttr, never a localID - see InsertMessage's doc comment) would
-- otherwise survive forever and keep reappearing as a Failed duplicate
-- alongside the newly-sent message on every reload. Also the second half of
-- the two-step delete (adapter.PurgeMessage): a message already flagged
-- retracted is erased outright on a second delete.
DELETE FROM messages
WHERE accountJID = sqlc.arg(account_jid)
	AND idAttr = sqlc.arg(id_attr)
	AND rosterJID = sqlc.arg(roster_jid);


-- A chat's messages carrying attachments, newest first: only what a files
-- list shows.
-- name: ListAttachmentsByRoster :many
SELECT id, idAttr, delay, sent, oobURLs, keyGen
FROM messages
WHERE accountJID = sqlc.arg(account_jid)
	AND rosterJID = sqlc.arg(roster_jid)
	AND oobURLs IS NOT NULL AND oobURLs != ''
ORDER BY delay, id;

-- name: ListMessagesByRoster :many
SELECT *
FROM messages
WHERE accountJID = sqlc.arg(account_jid)
	AND rosterJID = sqlc.arg(roster_jid)
	AND stanzaType = COALESCE(
		NULLIF(sqlc.arg(stanza_type), ''),
		stanzaType
	)
ORDER BY delay ASC;

-- ListMessagesByRosterBefore returns one page of a chat's history older
-- than the (before_delay, before_id) cursor, newest-first (the caller
-- reverses rows back to chronological order for display). Pass
-- math.MaxInt64 for both cursor args to fetch the most recent page. Keyset
-- (not OFFSET) pagination: every page is an indexed range scan regardless
-- of how deep the user has scrolled, and pages stay correct even as new
-- messages are inserted concurrently. id (the table's rowid) breaks ties
-- between messages sharing the same delay (second-granularity timestamp).
-- Used instead of ListMessagesByRoster to avoid loading/decrypting an
-- entire multi-thousand message history at once.
-- name: ListMessagesByRosterBefore :many
SELECT *
FROM messages
WHERE accountJID = sqlc.arg(account_jid)
	AND rosterJID = sqlc.arg(roster_jid)
	AND stanzaType = COALESCE(
		NULLIF(sqlc.arg(stanza_type), ''),
		stanzaType
	)
	AND (
		delay < sqlc.arg(before_delay)
		OR (delay = sqlc.arg(before_delay) AND id < sqlc.arg(before_id))
	)
ORDER BY delay DESC, id DESC
LIMIT sqlc.arg(page_limit);


-- ListMessagesByRosterAtOrAfter is ListMessagesByRosterBefore's mirror: one
-- page of a chat's history at-or-newer than the (after_delay, after_id)
-- cursor, oldest-first, keyset-paginated the same way. Together, the two
-- queries build one "window" of a chat centered on an arbitrary anchor
-- message: this one gets everything from the anchor forward,
-- ListMessagesByRosterBefore gets everything strictly before it - see
-- loadHistoryWindow in history.go, which is the only caller of either.
-- name: ListMessagesByRosterAtOrAfter :many
SELECT *
FROM messages
WHERE accountJID = sqlc.arg(account_jid)
	AND rosterJID = sqlc.arg(roster_jid)
	AND stanzaType = COALESCE(
		NULLIF(sqlc.arg(stanza_type), ''),
		stanzaType
	)
	AND (
		delay > sqlc.arg(after_delay)
		OR (delay = sqlc.arg(after_delay) AND id >= sqlc.arg(after_id))
	)
ORDER BY delay ASC, id ASC
LIMIT sqlc.arg(page_limit);


-- CountMessagesByRosterBefore counts a chat's messages strictly older than
-- the (before_delay, before_id) cursor, ordered as ListMessagesByRosterBefore
-- pages them: how much history lies before a loaded window.
-- name: CountMessagesByRosterBefore :one
SELECT COUNT(*)
FROM messages
WHERE accountJID = sqlc.arg(account_jid)
	AND rosterJID = sqlc.arg(roster_jid)
	AND (
		delay < sqlc.arg(before_delay)
		OR (delay = sqlc.arg(before_delay) AND id < sqlc.arg(before_id))
	);


-- GetMessageCursorByRosterIndex is the (delay, id) of a chat's message at
-- position idx, oldest first, ordered as the window queries page them.
-- name: GetMessageCursorByRosterIndex :one
SELECT delay, id
FROM messages
WHERE accountJID = sqlc.arg(account_jid)
	AND rosterJID = sqlc.arg(roster_jid)
ORDER BY delay ASC, id ASC
LIMIT 1 OFFSET sqlc.arg(idx);


-- GetMessageCursorByIDAttr is the (delay, id) of a chat's message with
-- idAttr, the newest if more than one has it.
-- name: GetMessageCursorByIDAttr :one
SELECT delay, id
FROM messages
WHERE accountJID = sqlc.arg(account_jid)
	AND rosterJID = sqlc.arg(roster_jid)
	AND idAttr = sqlc.arg(id_attr)
ORDER BY id DESC
LIMIT 1;


-- ListMessageQuarterHours returns the distinct 15-minute slots (delay/900)
-- a chat has messages in: coarse enough to stay small, fine enough that
-- the TUI can bucket them into local days under any UTC offset.
-- name: ListMessageQuarterHours :many
SELECT DISTINCT delay / 900
FROM messages
WHERE accountJID = sqlc.arg(account_jid)
	AND rosterJID = sqlc.arg(roster_jid)
ORDER BY 1;


-- name: ListAllMessages :many
-- Every message row across every account, oldest first, used by the
-- "export" CLI command. Bodies come back exactly as stored (plaintext or
-- localstore-sealed); the caller decrypts.
SELECT
	accountJID,
	sent,
	toAttr,
	fromAttr,
	idAttr,
	body,
	keyGen,
	e2eEncrypted,
	e2eeMethod,
	originID,
	stanzaType,
	received,
	delay,
	rosterJID,
	archiveID,
	replyToIdAttr,
	replyQuoteAuthor,
	replyQuotePreview,
	retracted,
	edited,
	delivered,
	serverAcked,
	sendFailed,
	oobURLs,
	callDirection,
	callOutcome,
	callDurationSecs
FROM messages
ORDER BY delay ASC, id ASC;

-- name: ListAllReactions :many
-- Every reaction row across every account, used by the "export" CLI
-- command alongside ListAllMessages.
SELECT accountJID, rosterJID, idAttr, fromJID, emoji
FROM messageReactions;

-- name: DeleteReactionsByReactor :exec
DELETE FROM messageReactions
WHERE accountJID = sqlc.arg(account_jid)
	AND rosterJID = sqlc.arg(roster_jid)
	AND idAttr = sqlc.arg(id_attr)
	AND fromJID = sqlc.arg(from_jid);


-- name: NoteReactionSet :execrows
-- Records when from_jid's set on a message was sent, unless a newer one
-- was taken already: no row affected then.
INSERT INTO messageReactors (accountJID, rosterJID, idAttr, fromJID, sentAt)
VALUES (sqlc.arg(account_jid), sqlc.arg(roster_jid), sqlc.arg(id_attr), sqlc.arg(from_jid), sqlc.arg(sent_at))
ON CONFLICT (accountJID, rosterJID, idAttr, fromJID) DO UPDATE SET sentAt = excluded.sentAt
WHERE excluded.sentAt >= messageReactors.sentAt;

-- name: RetireReactions :exec
-- Moves from_jid's reactions on a message, if set before before_ms, to
-- retired_jid: a nick's previous holder's, whom its next holder doesn't
-- update. RetireReactor then moves when they were set.
UPDATE messageReactions SET fromJID = sqlc.arg(retired_jid)
WHERE messageReactions.accountJID = sqlc.arg(account_jid)
	AND messageReactions.rosterJID = sqlc.arg(roster_jid)
	AND messageReactions.idAttr = sqlc.arg(id_attr)
	AND messageReactions.fromJID = sqlc.arg(from_jid)
	AND EXISTS (
		SELECT 1 FROM messageReactors r
		WHERE r.accountJID = messageReactions.accountJID
			AND r.rosterJID = messageReactions.rosterJID
			AND r.idAttr = messageReactions.idAttr
			AND r.fromJID = messageReactions.fromJID
			AND r.sentAt < sqlc.arg(before_ms)
	);

-- name: RetireReactor :exec
UPDATE messageReactors SET fromJID = sqlc.arg(retired_jid)
WHERE accountJID = sqlc.arg(account_jid)
	AND rosterJID = sqlc.arg(roster_jid)
	AND idAttr = sqlc.arg(id_attr)
	AND fromJID = sqlc.arg(from_jid)
	AND sentAt < sqlc.arg(before_ms);

-- name: DeleteReactionsByMessage :exec
-- Every reactor's rows for one message, as opposed to
-- DeleteReactionsByReactor's single-reactor replace. Used when a message is
-- purged outright (adapter.PurgeMessage) so its reactions don't outlive it.
DELETE FROM messageReactions
WHERE accountJID = sqlc.arg(account_jid)
	AND rosterJID = sqlc.arg(roster_jid)
	AND idAttr = sqlc.arg(id_attr);


-- name: InsertReaction :exec
INSERT INTO messageReactions (accountJID, rosterJID, idAttr, fromJID, emoji)
VALUES (sqlc.arg(account_jid), sqlc.arg(roster_jid), sqlc.arg(id_attr), sqlc.arg(from_jid), sqlc.arg(emoji))
ON CONFLICT (accountJID, rosterJID, idAttr, fromJID, emoji) DO NOTHING;


-- name: ListReactionsForMessage :many
SELECT fromJID, emoji
FROM messageReactions
WHERE accountJID = sqlc.arg(account_jid)
	AND rosterJID = sqlc.arg(roster_jid)
	AND idAttr = sqlc.arg(id_attr);


-- name: ListReactionsForMessages :many
SELECT idAttr, fromJID, emoji
FROM messageReactions
WHERE accountJID = sqlc.arg(account_jid)
	AND rosterJID = sqlc.arg(roster_jid)
	AND idAttr IN (sqlc.slice(id_attrs))
ORDER BY idAttr, fromJID, emoji;


-- name: ListOpenPGPKeys :many
SELECT fingerprint, announced, trust, publishedAt AS published_at
FROM openpgpKeys
WHERE accountJID = sqlc.arg(account_jid)
	AND jid = sqlc.arg(jid)
ORDER BY announced DESC, fingerprint;


-- name: UnannounceOpenPGPKeys :exec
UPDATE openpgpKeys
SET announced = FALSE
WHERE accountJID = sqlc.arg(account_jid)
	AND jid = sqlc.arg(jid);


-- name: AnnounceOpenPGPKey :exec
INSERT INTO openpgpKeys (accountJID, jid, fingerprint, publishedAt)
VALUES (sqlc.arg(account_jid), sqlc.arg(jid), sqlc.arg(fingerprint), sqlc.arg(published_at))
ON CONFLICT (accountJID, jid, fingerprint) DO UPDATE
SET announced = TRUE, publishedAt = excluded.publishedAt;


-- name: SetOpenPGPKeyTrust :execrows
UPDATE openpgpKeys
SET trust = sqlc.arg(trust)
WHERE accountJID = sqlc.arg(account_jid)
	AND jid = sqlc.arg(jid)
	AND fingerprint = sqlc.arg(fingerprint);


-- name: UpsertCallPeerFingerprint :exec
INSERT INTO callPeerFingerprints (accountJID, jid, fingerprint)
VALUES (sqlc.arg(account_jid), sqlc.arg(jid), sqlc.arg(fingerprint))
ON CONFLICT (accountJID, jid) DO UPDATE
SET calls = CASE WHEN fingerprint = excluded.fingerprint THEN calls + 1 ELSE 1 END,
	fingerprint = excluded.fingerprint;


-- name: GetCallPeerFingerprint :one
SELECT fingerprint, calls
FROM callPeerFingerprints
WHERE accountJID = sqlc.arg(account_jid)
	AND jid = sqlc.arg(jid);


-- name: GetLocalKeySalt :one
SELECT salt
FROM localKeySalt
WHERE id = 0;

-- name: SetLocalKeySalt :exec
INSERT INTO localKeySalt (id, salt)
VALUES (FALSE, ?)
ON CONFLICT(id) DO UPDATE
SET salt = excluded.salt;

-- name: DeleteLocalKeySalt :exec
DELETE FROM localKeySalt;

-- name: GetStorageKeySlotSalt :one
SELECT salt
FROM storageKeySlots
WHERE slot = sqlc.arg(slot);

-- name: CreateStorageKeySlot :exec
INSERT INTO storageKeySlots (slot, salt)
VALUES (sqlc.arg(slot), sqlc.arg(salt));

-- name: DeleteStorageKeySlot :exec
DELETE FROM storageKeySlots
WHERE slot = sqlc.arg(slot);

-- name: PromotePendingStorageKeys :execrows
UPDATE storageKeySlots
SET slot = 'current'
WHERE slot = 'pending';

-- name: ListStorageKeys :many
SELECT keyGen, wrapped
FROM storageKeys
WHERE slot = sqlc.arg(slot)
ORDER BY keyGen;

-- name: AddStorageKey :exec
INSERT INTO storageKeys (slot, keyGen, wrapped)
VALUES (sqlc.arg(slot), sqlc.arg(key_gen), sqlc.arg(wrapped));

-- name: GetStorageKeyState :one
SELECT target, lastGen
FROM storageKeyState
WHERE id = FALSE;

-- name: SetStorageKeyState :exec
INSERT INTO storageKeyState (id, target, lastGen)
VALUES (FALSE, sqlc.arg(target), sqlc.arg(last_gen))
ON CONFLICT(id) DO UPDATE
SET target = excluded.target, lastGen = excluded.lastGen;

-- name: AnyStoredSealed :one
SELECT EXISTS (
	SELECT 1 FROM messages WHERE keyGen > 0
	UNION ALL SELECT 1 FROM outbox WHERE keyGen > 0
	UNION ALL SELECT 1 FROM chatDraft WHERE keyGen > 0
	UNION ALL SELECT 1 FROM omemoIdentity WHERE keyGen > 0
	UNION ALL SELECT 1 FROM omemoSignedPreKey WHERE keyGen > 0
	UNION ALL SELECT 1 FROM omemoPreKey WHERE keyGen > 0
	UNION ALL SELECT 1 FROM omemoSession WHERE keyGen > 0
);

-- name: GetChatEncryptionMode :one
SELECT mode
FROM chatEncryption
WHERE accountJID = sqlc.arg(account_jid)
	AND rosterJID = sqlc.arg(roster_jid);

-- name: SetChatEncryptionMode :exec
INSERT INTO chatEncryption (accountJID, rosterJID, mode)
VALUES (sqlc.arg(account_jid), sqlc.arg(roster_jid), sqlc.arg(mode))
ON CONFLICT (accountJID, rosterJID) DO UPDATE
SET mode = excluded.mode;

-- name: SetOmemoOptOut :exec
INSERT INTO omemoOptOut (accountJID, rosterJID, reason)
VALUES (sqlc.arg(account_jid), sqlc.arg(roster_jid), sqlc.arg(reason))
ON CONFLICT (accountJID, rosterJID) DO UPDATE
SET reason = excluded.reason;

-- name: GetOmemoOptOut :one
SELECT reason
FROM omemoOptOut
WHERE accountJID = sqlc.arg(account_jid)
	AND rosterJID = sqlc.arg(roster_jid);

-- name: ClearOmemoOptOut :exec
DELETE FROM omemoOptOut
WHERE accountJID = sqlc.arg(account_jid)
	AND rosterJID = sqlc.arg(roster_jid);

-- name: HasGPGChat :one
SELECT EXISTS(
	SELECT 1 FROM chatEncryption
	WHERE accountJID = sqlc.arg(account_jid) AND mode = 'gpg'
);

-- name: BumpChatUnread :one
-- Counts messages arriving for a chat no attached TUI is looking at. Returns
-- the new count for the tray badge and the TUIs' chat lists.
INSERT INTO chatUnread (accountJID, rosterJID, count)
VALUES (sqlc.arg(account_jid), sqlc.arg(roster_jid), sqlc.arg(delta))
ON CONFLICT (accountJID, rosterJID) DO UPDATE
SET count = count + excluded.count
RETURNING count;

-- name: ResetChatUnread :exec
INSERT INTO chatUnread (accountJID, rosterJID, count)
VALUES (sqlc.arg(account_jid), sqlc.arg(roster_jid), 0)
ON CONFLICT (accountJID, rosterJID) DO UPDATE
SET count = 0;

-- name: DeleteChatUnread :exec
-- Dropped alongside the chat's roster entry: a count left behind for a
-- contact that no longer has a row anywhere keeps the tray's unread dot lit
-- with nothing the user can open to clear it.
DELETE FROM chatUnread
WHERE accountJID = sqlc.arg(account_jid) AND rosterJID = sqlc.arg(roster_jid);

-- name: ListChatUnread :many
SELECT rosterJID, count
FROM chatUnread
WHERE accountJID = sqlc.arg(account_jid) AND count > 0;

-- name: GetChatUnread :one
SELECT count
FROM chatUnread
WHERE accountJID = sqlc.arg(account_jid) AND rosterJID = sqlc.arg(roster_jid);


-- name: SetChatDraft :exec
INSERT INTO chatDraft (accountJID, rosterJID, body, keyGen)
VALUES (sqlc.arg(account_jid), sqlc.arg(roster_jid), sqlc.arg(body), sqlc.arg(key_gen))
ON CONFLICT (accountJID, rosterJID) DO UPDATE
SET body = excluded.body, keyGen = excluded.keyGen;

-- name: DeleteChatDraft :exec
DELETE FROM chatDraft
WHERE accountJID = sqlc.arg(account_jid) AND rosterJID = sqlc.arg(roster_jid);

-- name: ListChatDrafts :many
SELECT rosterJID, body, keyGen
FROM chatDraft
WHERE accountJID = sqlc.arg(account_jid);


-- name: InsertOutboxEntry :one
-- failed/error_text are explicit args (not left to the failed column's
-- schema default) so this single query serves both enqueueOutboxRow (queued
-- while offline: failed=false) and markOutboxFailed (a real send failure,
-- persisted as a durable record: failed=true) - see outbox.failed's doc
-- comment for why a real failure is kept, not just dropped.
INSERT INTO outbox (
	accountJID, localID, toAttr, body, keyGen, filePath,
	replaceID, replyToID, quotedAuthor, quotedBody,
	retractID, reactionTargetID, reactions, oobURLs,
	failed, errorText
)
VALUES (
	sqlc.arg(account_jid), sqlc.arg(local_id), sqlc.arg(to_attr), sqlc.arg(body), sqlc.arg(key_gen), sqlc.arg(file_path),
	sqlc.arg(replace_id), sqlc.arg(reply_to_id), sqlc.arg(quoted_author), sqlc.arg(quoted_body),
	sqlc.arg(retract_id), sqlc.arg(reaction_target_id), sqlc.arg(reactions), sqlc.arg(oob_urls),
	sqlc.arg(failed), sqlc.arg(error_text)
)
RETURNING *;

-- name: ListOutboxByAccount :many
-- Every row, pending and given-up/failed alike, oldest first - used to
-- build the chat view's Pending/Failed placeholders (see
-- pendingOutboxMessagesByPeer), which must show both kinds.
SELECT *
FROM outbox
WHERE accountJID = sqlc.arg(account_jid)
ORDER BY id ASC;

-- name: ListPendingOutboxByAccount :many
-- Same as ListOutboxByAccount but excluding failed=TRUE rows - used by
-- flushOutbox, which must never automatically retry a send the user already
-- saw marked Failed (and, by not deleting it, implicitly accepted rather
-- than discarded).
SELECT *
FROM outbox
WHERE accountJID = sqlc.arg(account_jid) AND failed = FALSE
ORDER BY id ASC;

-- name: NextPendingOutboxEntry :one
-- What a chat's queue holds next after the row after_id, 0 for its first.
SELECT *
FROM outbox
WHERE accountJID = sqlc.arg(account_jid) AND toAttr = sqlc.arg(to_attr)
	AND id > sqlc.arg(after_id) AND failed = FALSE
ORDER BY id ASC
LIMIT 1;

-- name: MarkOutboxEntryFailed :exec
UPDATE outbox SET failed = TRUE, errorText = sqlc.arg(error_text) WHERE id = sqlc.arg(id);

-- name: SetOutboxEntryUploaded :exec
-- The file of a queued send is uploaded: what's left is to send its URL.
UPDATE outbox
SET filePath = NULL, body = sqlc.arg(body), oobURLs = sqlc.arg(oob_urls),
	quotedBody = sqlc.arg(quoted_body), keyGen = sqlc.arg(key_gen)
WHERE id = sqlc.arg(id);

-- name: DeleteFailedOutboxEntry :exec
-- The failed record of a send now tried again under the same local_id.
DELETE FROM outbox
WHERE accountJID = sqlc.arg(account_jid) AND localID = sqlc.arg(local_id) AND failed = TRUE;

-- name: DeleteOutboxEntry :exec
DELETE FROM outbox WHERE id = sqlc.arg(id);

-- name: DeleteOutboxEntryByLocalID :one
-- Used for a user-initiated permanent delete of a still-pending send (never
-- sent, unlike a normal message delete which only flags Retracted).
-- RETURNING toAttr both lets the caller broadcast which chat lost a message
-- and, via sql.ErrNoRows, tells "deleted" apart from "already gone" (e.g.
-- lost a race with flushOutbox actually sending it in the meantime).
DELETE FROM outbox
WHERE accountJID = sqlc.arg(account_jid) AND localID = sqlc.arg(local_id)
RETURNING toAttr;


-- name: GetOmemoIdentity :one
SELECT privateKey, deviceID, keyGen
FROM omemoIdentity
WHERE accountJID = sqlc.arg(account_jid) AND protocol = sqlc.arg(protocol);

-- name: SetOmemoIdentity :exec
INSERT INTO omemoIdentity (accountJID, protocol, privateKey, deviceID, keyGen)
VALUES (sqlc.arg(account_jid), sqlc.arg(protocol), sqlc.arg(private_key), sqlc.arg(device_id), sqlc.arg(key_gen))
ON CONFLICT (accountJID, protocol) DO UPDATE
SET privateKey = excluded.privateKey, deviceID = excluded.deviceID, keyGen = excluded.keyGen;


-- name: GetOmemoCurrentSignedPreKey :one
SELECT id, public, private, signature, keyGen
FROM omemoSignedPreKey
WHERE accountJID = sqlc.arg(account_jid) AND protocol = sqlc.arg(protocol) AND stale = FALSE
ORDER BY id DESC
LIMIT 1;

-- name: GetOmemoStaleSignedPreKey :one
SELECT id, public, private, signature, keyGen
FROM omemoSignedPreKey
WHERE accountJID = sqlc.arg(account_jid) AND protocol = sqlc.arg(protocol) AND stale = TRUE
LIMIT 1;

-- name: MarkOmemoSignedPreKeyStale :exec
UPDATE omemoSignedPreKey
SET stale = TRUE
WHERE accountJID = sqlc.arg(account_jid) AND protocol = sqlc.arg(protocol) AND stale = FALSE;

-- name: DeleteOmemoStaleSignedPreKey :exec
DELETE FROM omemoSignedPreKey
WHERE accountJID = sqlc.arg(account_jid) AND protocol = sqlc.arg(protocol) AND stale = TRUE;

-- name: InsertOmemoSignedPreKey :exec
INSERT INTO omemoSignedPreKey (accountJID, protocol, id, public, private, signature, stale, keyGen)
VALUES (sqlc.arg(account_jid), sqlc.arg(protocol), sqlc.arg(id), sqlc.arg(public), sqlc.arg(private), sqlc.arg(signature), FALSE, sqlc.arg(key_gen));


-- name: CountOmemoPreKeys :one
SELECT count(*)
FROM omemoPreKey
WHERE accountJID = sqlc.arg(account_jid) AND protocol = sqlc.arg(protocol);

-- name: ListOmemoPreKeys :many
SELECT id, public, private, keyGen
FROM omemoPreKey
WHERE accountJID = sqlc.arg(account_jid) AND protocol = sqlc.arg(protocol);

-- name: InsertOmemoPreKey :exec
INSERT INTO omemoPreKey (accountJID, protocol, id, public, private, keyGen)
VALUES (sqlc.arg(account_jid), sqlc.arg(protocol), sqlc.arg(id), sqlc.arg(public), sqlc.arg(private), sqlc.arg(key_gen));

-- name: ConsumeOmemoPreKey :one
DELETE FROM omemoPreKey
WHERE accountJID = sqlc.arg(account_jid) AND protocol = sqlc.arg(protocol) AND id = sqlc.arg(id)
RETURNING id, public, private, keyGen;


-- name: GetOmemoNextPreKeyID :one
SELECT nextID
FROM omemoNextPreKeyID
WHERE accountJID = sqlc.arg(account_jid) AND protocol = sqlc.arg(protocol);

-- name: SetOmemoNextPreKeyID :exec
INSERT INTO omemoNextPreKeyID (accountJID, protocol, nextID)
VALUES (sqlc.arg(account_jid), sqlc.arg(protocol), sqlc.arg(next_id))
ON CONFLICT (accountJID, protocol) DO UPDATE
SET nextID = excluded.nextID;


-- name: GetOmemoSession :one
SELECT data, keyGen
FROM omemoSession
WHERE accountJID = sqlc.arg(account_jid) AND protocol = sqlc.arg(protocol) AND peerJID = sqlc.arg(peer_jid) AND deviceID = sqlc.arg(device_id);

-- name: PutOmemoSession :exec
INSERT INTO omemoSession (accountJID, protocol, peerJID, deviceID, data, keyGen)
VALUES (sqlc.arg(account_jid), sqlc.arg(protocol), sqlc.arg(peer_jid), sqlc.arg(device_id), sqlc.arg(data), sqlc.arg(key_gen))
ON CONFLICT (accountJID, protocol, peerJID, deviceID) DO UPDATE
SET data = excluded.data, keyGen = excluded.keyGen;

-- name: DeleteOmemoSession :exec
DELETE FROM omemoSession
WHERE accountJID = sqlc.arg(account_jid) AND protocol = sqlc.arg(protocol) AND peerJID = sqlc.arg(peer_jid) AND deviceID = sqlc.arg(device_id);

-- name: DeleteAllOmemoSessions :exec
DELETE FROM omemoSession
WHERE accountJID = sqlc.arg(account_jid) AND protocol = sqlc.arg(protocol);


-- name: GetOmemoTrust :one
-- The peer's own decision, else the one for every peer (empty peerJID).
SELECT state
FROM omemoTrust
WHERE accountJID = sqlc.arg(account_jid) AND protocol = sqlc.arg(protocol) AND identityKey = sqlc.arg(identity_key)
    AND peerJID IN (sqlc.arg(peer_jid), '')
ORDER BY peerJID DESC
LIMIT 1;

-- name: SetOmemoTrust :exec
INSERT INTO omemoTrust (accountJID, protocol, peerJID, identityKey, state)
VALUES (sqlc.arg(account_jid), sqlc.arg(protocol), sqlc.arg(peer_jid), sqlc.arg(identity_key), sqlc.arg(state))
ON CONFLICT (accountJID, protocol, peerJID, identityKey) DO UPDATE
SET state = excluded.state;


-- name: HasVerifiedOmemoIdentity :one
-- Whether any of peerJID's devices, in either protocol, has an identity key
-- the user verified (state 3, see crypto/omemo.TrustVerified), or had until
-- another replaced it.
SELECT EXISTS (
    SELECT 1
    FROM omemoRemoteIdentity r
    JOIN omemoTrust t ON t.accountJID = r.accountJID AND t.protocol = r.protocol AND t.peerJID = r.peerJID AND t.identityKey = r.identityKey
    WHERE r.accountJID = sqlc.arg(account_jid) AND r.peerJID = sqlc.arg(peer_jid) AND t.state = 3
    UNION ALL
    SELECT 1
    FROM omemoVerifiedReplaced v
    WHERE v.accountJID = sqlc.arg(account_jid) AND v.peerJID = sqlc.arg(peer_jid)
) AS verified;

-- name: HasPeerKeys :one
-- Whether peer_jid ever had encryption keys of its own, OMEMO's or OpenPGP's.
SELECT EXISTS (
    SELECT 1
    FROM omemoRemoteIdentity r
    WHERE r.accountJID = sqlc.arg(account_jid) AND r.peerJID = sqlc.arg(peer_jid)
    UNION ALL
    SELECT 1
    FROM openpgpKeys k
    WHERE k.accountJID = sqlc.arg(account_jid) AND k.jid = sqlc.arg(peer_jid)
) AS known;

-- name: NoteOmemoVerifiedReplaced :exec
-- Notes that identity_key is about to replace one the user verified, if it is.
INSERT INTO omemoVerifiedReplaced (accountJID, peerJID)
SELECT r.accountJID, r.peerJID
FROM omemoRemoteIdentity r
JOIN omemoTrust t ON t.accountJID = r.accountJID AND t.protocol = r.protocol AND t.peerJID = r.peerJID AND t.identityKey = r.identityKey
WHERE r.accountJID = sqlc.arg(account_jid) AND r.protocol = sqlc.arg(protocol) AND r.peerJID = sqlc.arg(peer_jid)
    AND r.deviceID = sqlc.arg(device_id) AND r.identityKey <> sqlc.arg(identity_key) AND t.state = 3
ON CONFLICT DO NOTHING;


-- name: ListOmemoDevices :many
SELECT deviceID
FROM omemoDevice
WHERE accountJID = sqlc.arg(account_jid) AND protocol = sqlc.arg(protocol) AND peerJID = sqlc.arg(peer_jid);

-- name: DeleteOmemoDevices :exec
DELETE FROM omemoDevice
WHERE accountJID = sqlc.arg(account_jid) AND protocol = sqlc.arg(protocol) AND peerJID = sqlc.arg(peer_jid);

-- name: InsertOmemoDevice :exec
INSERT INTO omemoDevice (accountJID, protocol, peerJID, deviceID)
VALUES (sqlc.arg(account_jid), sqlc.arg(protocol), sqlc.arg(peer_jid), sqlc.arg(device_id))
ON CONFLICT (accountJID, protocol, peerJID, deviceID) DO NOTHING;


-- name: GetOmemoRemoteIdentity :one
SELECT identityKey
FROM omemoRemoteIdentity
WHERE accountJID = sqlc.arg(account_jid) AND protocol = sqlc.arg(protocol) AND peerJID = sqlc.arg(peer_jid) AND deviceID = sqlc.arg(device_id);

-- name: PutOmemoRemoteIdentity :exec
INSERT INTO omemoRemoteIdentity (accountJID, protocol, peerJID, deviceID, identityKey)
VALUES (sqlc.arg(account_jid), sqlc.arg(protocol), sqlc.arg(peer_jid), sqlc.arg(device_id), sqlc.arg(identity_key))
ON CONFLICT (accountJID, protocol, peerJID, deviceID) DO UPDATE
SET identityKey = excluded.identityKey;


-- name: GetOmemoPeerProtocol :one
SELECT protocol, probedAt
FROM omemoPeerProtocol
WHERE accountJID = sqlc.arg(account_jid) AND peerJID = sqlc.arg(peer_jid);

-- name: SetOmemoPeerProtocol :exec
INSERT INTO omemoPeerProtocol (accountJID, peerJID, protocol, probedAt)
VALUES (sqlc.arg(account_jid), sqlc.arg(peer_jid), sqlc.arg(protocol), sqlc.arg(probed_at))
ON CONFLICT (accountJID, peerJID) DO UPDATE
SET protocol = excluded.protocol, probedAt = excluded.probedAt;


-- name: ListMamSyncCursors :many
SELECT rosterJID, archiveID, lastSentAt
FROM mamSyncCursor
WHERE accountJID = sqlc.arg(account_jid);

-- name: UpsertMamSyncCursor :exec
INSERT INTO mamSyncCursor (accountJID, rosterJID, archiveID, lastSentAt)
VALUES (sqlc.arg(account_jid), sqlc.arg(roster_jid), sqlc.arg(archive_id), sqlc.arg(last_sent_at))
ON CONFLICT (accountJID, rosterJID) DO UPDATE
SET archiveID = excluded.archiveID, lastSentAt = excluded.lastSentAt;


-- name: GetMessageDelayByArchiveID :one
-- Resolves a stored mamSyncCursor.archiveID back to the wall-clock time of
-- the message it points to, so a cursor the server's RSM paging can no
-- longer resolve (see syncArchiveForContact's start-date fallback) can be
-- retried with an XEP-0313 <start> date filter instead of the poisoned id.
SELECT delay
FROM messages
WHERE accountJID = sqlc.arg(account_jid)
	AND archiveID = sqlc.arg(archive_id)
LIMIT 1;

-- name: MessageExistsByArchiveID :one
-- Checked before decrypting a XEP-0313 (MAM) archive item, so a page
-- re-fetched after a stale cursor doesn't re-run OMEMO decrypt (and its
-- ratchet side effects) on ciphertext already stored.
SELECT EXISTS (
	SELECT 1 FROM messages
	WHERE accountJID = sqlc.arg(account_jid)
		AND archiveID = sqlc.arg(archive_id)
);

-- name: MessageKeyGenByRowID :one
SELECT keyGen FROM messages WHERE id = sqlc.arg(id);

-- name: UpdateMessageBodyByRowID :execrows
-- Writes a message's body, whether it's unstyled and its untrusted key,
-- sealed under the key generation the row is under, so it stays with its
-- attachment URLs and quote: only if the row is still under key_gen.
UPDATE messages
SET body = sqlc.arg(body), unstyled = sqlc.arg(unstyled), untrustedKey = sqlc.arg(untrusted_key)
WHERE id = sqlc.arg(id) AND keyGen = sqlc.arg(key_gen);

-- name: ListMessageTextsUnderGenAfter :many
-- Up to batch_size messages with private text under key generation key_gen
-- (0: in the clear) and an id above after_id, oldest first: resealed under
-- another generation in batches.
SELECT id, body, oobURLs, replyQuotePreview
FROM messages
WHERE keyGen = sqlc.arg(key_gen) AND id > sqlc.arg(after_id)
	AND (body IS NOT NULL OR oobURLs IS NOT NULL OR replyQuotePreview IS NOT NULL)
ORDER BY id
LIMIT sqlc.arg(batch_size);

-- name: CountStoredNotUnderGen :one
-- How many messages with private text, queued sends, drafts and OMEMO
-- secrets are under a key generation other than key_gen: what is left to
-- reseal under it.
SELECT CAST((SELECT count(*) FROM messages m
		WHERE m.keyGen != sqlc.arg(key_gen)
			AND (m.body IS NOT NULL OR m.oobURLs IS NOT NULL OR m.replyQuotePreview IS NOT NULL))
	+ (SELECT count(*) FROM outbox o WHERE o.keyGen != sqlc.arg(key_gen))
	+ (SELECT count(*) FROM chatDraft d WHERE d.keyGen != sqlc.arg(key_gen))
	+ (SELECT count(*) FROM omemoIdentity i WHERE i.keyGen != sqlc.arg(key_gen))
	+ (SELECT count(*) FROM omemoSignedPreKey s WHERE s.keyGen != sqlc.arg(key_gen))
	+ (SELECT count(*) FROM omemoPreKey p WHERE p.keyGen != sqlc.arg(key_gen))
	+ (SELECT count(*) FROM omemoSession e WHERE e.keyGen != sqlc.arg(key_gen)) AS INTEGER) AS n;

-- name: SetMessageTextIfUnchanged :execrows
-- Writes a message's text resealed under key_gen, only if the row is still
-- under old_key_gen with the text it was read with: a row written meanwhile
-- is left alone.
UPDATE messages
SET body = sqlc.arg(body), oobURLs = sqlc.arg(oob_urls),
	replyQuotePreview = sqlc.arg(reply_quote_preview), keyGen = sqlc.arg(key_gen)
WHERE id = sqlc.arg(id) AND keyGen = sqlc.arg(old_key_gen)
	AND body IS sqlc.arg(old_body)
	AND oobURLs IS sqlc.arg(old_oob_urls)
	AND replyQuotePreview IS sqlc.arg(old_reply_quote_preview);

-- name: ListOutboxTextsNotUnderGen :many
-- Every queued or failed send not under key generation key_gen: a handful.
SELECT id, body, oobURLs, quotedBody, keyGen
FROM outbox
WHERE keyGen != sqlc.arg(key_gen);

-- name: SetOutboxTextIfUnchanged :execrows
UPDATE outbox
SET body = sqlc.arg(body), oobURLs = sqlc.arg(oob_urls),
	quotedBody = sqlc.arg(quoted_body), keyGen = sqlc.arg(key_gen)
WHERE id = sqlc.arg(id) AND keyGen = sqlc.arg(old_key_gen)
	AND body IS sqlc.arg(old_body)
	AND oobURLs IS sqlc.arg(old_oob_urls)
	AND quotedBody IS sqlc.arg(old_quoted_body);

-- name: ListChatDraftsNotUnderGen :many
-- Every draft not under key generation key_gen: one per chat at most.
SELECT accountJID, rosterJID, body, keyGen
FROM chatDraft
WHERE keyGen != sqlc.arg(key_gen);

-- name: SetChatDraftIfUnchanged :execrows
UPDATE chatDraft
SET body = sqlc.arg(body), keyGen = sqlc.arg(key_gen)
WHERE accountJID = sqlc.arg(account_jid) AND rosterJID = sqlc.arg(roster_jid)
	AND keyGen = sqlc.arg(old_key_gen) AND body IS sqlc.arg(old_body);

-- name: KeyGenInUse :one
-- Whether any stored text or OMEMO secret is under key generation key_gen.
SELECT EXISTS (
	SELECT 1 FROM messages m WHERE m.keyGen = sqlc.arg(key_gen)
	UNION ALL SELECT 1 FROM outbox o WHERE o.keyGen = sqlc.arg(key_gen)
	UNION ALL SELECT 1 FROM chatDraft d WHERE d.keyGen = sqlc.arg(key_gen)
	UNION ALL SELECT 1 FROM omemoIdentity i WHERE i.keyGen = sqlc.arg(key_gen)
	UNION ALL SELECT 1 FROM omemoSignedPreKey s WHERE s.keyGen = sqlc.arg(key_gen)
	UNION ALL SELECT 1 FROM omemoPreKey p WHERE p.keyGen = sqlc.arg(key_gen)
	UNION ALL SELECT 1 FROM omemoSession e WHERE e.keyGen = sqlc.arg(key_gen)
);

-- name: DeleteStorageKeyGen :exec
-- Drops generation key_gen's data key from every slot.
DELETE FROM storageKeys
WHERE keyGen = sqlc.arg(key_gen);

-- name: ListEncryptedMessageExtrasAfter :many
-- Up to batch_size encrypted messages with attachment URLs or a quote and an
-- id above after_id, oldest first: before attachment URLs and quotes were
-- sealed with the body, they were stored in the clear.
SELECT id, oobURLs, replyQuotePreview, keyGen
FROM messages
WHERE keyGen > 0 AND id > sqlc.arg(after_id)
	AND (oobURLs != '' OR replyQuotePreview != '')
ORDER BY id
LIMIT sqlc.arg(batch_size);

-- name: SetMessageExtrasIfUnchanged :execrows
-- Writes an encrypted message's attachment URLs and quote, only if the row
-- is still under key_gen and they are still what they were read as.
UPDATE messages
SET oobURLs = sqlc.arg(oob_urls), replyQuotePreview = sqlc.arg(reply_quote_preview)
WHERE id = sqlc.arg(id) AND keyGen = sqlc.arg(key_gen)
	AND oobURLs IS sqlc.arg(old_oob_urls)
	AND replyQuotePreview IS sqlc.arg(old_reply_quote_preview);


-- name: ListEncryptedChatDrafts :many
-- Every locally-encrypted draft across every account, used alongside
-- ListEncryptedMessageTexts by the storage-password change flow.
SELECT accountJID, rosterJID, body, keyGen
FROM chatDraft
WHERE keyGen > 0;

-- name: ListEncryptedOutboxTexts :many
-- Every locally-encrypted queued or failed send, resealed alongside
-- ListEncryptedMessageTexts by the storage-password change flow.
SELECT id, body, oobURLs, quotedBody, keyGen
FROM outbox
WHERE keyGen > 0;

-- name: SetOutboxExtrasIfUnchanged :execrows
-- Writes an encrypted queued send's attachment URLs and quote, only if the
-- row is still under key_gen and they are still what they were read as.
UPDATE outbox
SET oobURLs = sqlc.arg(oob_urls), quotedBody = sqlc.arg(quoted_body)
WHERE id = sqlc.arg(id) AND keyGen = sqlc.arg(key_gen)
	AND oobURLs IS sqlc.arg(old_oob_urls)
	AND quotedBody IS sqlc.arg(old_quoted_body);

-- name: DataMigrationApplied :one
SELECT EXISTS (SELECT 1 FROM dataMigrations WHERE name = sqlc.arg(name));

-- name: MarkDataMigrationApplied :exec
INSERT OR IGNORE INTO dataMigrations (name) VALUES (sqlc.arg(name));

-- name: NewestEncryptedMessageBodies :many
-- What the local storage password is checked against at startup.
SELECT body, keyGen
FROM messages
WHERE keyGen > 0
ORDER BY id DESC
LIMIT sqlc.arg(n);


-- name: GetMessageSnippetByIDAttr :one
-- Looks up the message a live/MAM reply's <reply/> element points at, so its
-- author+preview can be snapshotted onto the new row (see
-- resolveReplyQuote in history.go) - unlike the sender, who already has the
-- target in its own currently-open UI state, the recipient only has
-- storage to check. Best-effort: a miss just means no fallback snapshot,
-- not a failed send.
SELECT id, sent, idAttr, body, oobURLs, keyGen, fromAttr, stanzaType
FROM messages
WHERE accountJID = sqlc.arg(account_jid)
	AND rosterJID = sqlc.arg(roster_jid)
	AND idAttr = sqlc.arg(id_attr)
ORDER BY id DESC
LIMIT 1;


-- name: MessageExistsByIDAttr :one
-- Checked before decrypting a live incoming OMEMO message, so a message
-- already backfilled via MAM (or otherwise already stored) isn't decrypted
-- a second time.
SELECT EXISTS (
	SELECT 1 FROM messages
	WHERE accountJID = sqlc.arg(account_jid)
		AND rosterJID = sqlc.arg(roster_jid)
		AND idAttr = sqlc.arg(id_attr)
);

-- name: InsertAppliedCorrection :exec
-- Records a XEP-0308 correction stanza's own idAttr/archiveID once its
-- decrypted body has been applied to the target message, so a redelivery
-- (stream resumption or a later MAM resync) can be recognized without
-- re-running OMEMO decrypt against an already-consumed ratchet key - see
-- appliedCorrections's doc comment in schema.sql.
INSERT INTO appliedCorrections (accountJID, rosterJID, idAttr, archiveID, replaceID)
VALUES (sqlc.arg(account_jid), sqlc.arg(roster_jid), sqlc.narg(id_attr), sqlc.narg(archive_id), sqlc.narg(replace_id))
ON CONFLICT DO NOTHING;

-- name: CorrectedByCorrection :one
-- The message a correction stored as applied corrected, by the
-- correction's id or archive id, a room's stanza-id: what a retraction
-- naming the correction retracts (XEP-0424 6).
SELECT replaceID
FROM appliedCorrections
WHERE accountJID = sqlc.arg(account_jid)
	AND rosterJID = sqlc.arg(roster_jid)
	AND (idAttr = sqlc.arg(ref) OR archiveID = sqlc.arg(ref))
	AND replaceID IS NOT NULL
LIMIT 1;

-- name: CorrectionAppliedByIDAttr :one
SELECT EXISTS (
	SELECT 1 FROM appliedCorrections
	WHERE accountJID = sqlc.arg(account_jid)
		AND rosterJID = sqlc.arg(roster_jid)
		AND idAttr = sqlc.arg(id_attr)
);

-- name: CorrectionAppliedByArchiveID :one
SELECT EXISTS (
	SELECT 1 FROM appliedCorrections
	WHERE accountJID = sqlc.arg(account_jid)
		AND archiveID = sqlc.arg(archive_id)
);

-- name: InsertPurgedMessage :exec
-- Records the ids of a message about to be purged; see purgedMessages in
-- schema.sql.
INSERT INTO purgedMessages (accountJID, rosterJID, idAttr, archiveID)
SELECT m.accountJID, m.rosterJID, m.idAttr, m.archiveID FROM messages m
WHERE m.accountJID = sqlc.arg(account_jid)
	AND m.idAttr = sqlc.arg(id_attr)
	AND m.rosterJID = sqlc.arg(roster_jid)
ON CONFLICT DO NOTHING;

-- name: MessagePurgedByArchiveID :one
SELECT EXISTS (
	SELECT 1 FROM purgedMessages
	WHERE accountJID = sqlc.arg(account_jid)
		AND archiveID = sqlc.arg(archive_id)
);

-- name: MessagePurgedByIDAttr :one
SELECT EXISTS (
	SELECT 1 FROM purgedMessages
	WHERE accountJID = sqlc.arg(account_jid)
		AND rosterJID = sqlc.arg(roster_jid)
		AND idAttr = sqlc.arg(id_attr)
);


-- name: UpsertRoom :exec
INSERT INTO rooms (accountJID, jid, name, nick, password, bookmarked, archiveFrom, archiveFromAt)
VALUES (sqlc.arg(account_jid), sqlc.arg(jid), sqlc.arg(name), sqlc.arg(nick), sqlc.arg(password), sqlc.arg(bookmarked), sqlc.narg(archive_from), sqlc.arg(archive_from_at))
ON CONFLICT(accountJID, jid) DO UPDATE
SET
	name = excluded.name,
	nick = excluded.nick,
	password = excluded.password,
	bookmarked = excluded.bookmarked,
	archiveFrom = excluded.archiveFrom,
	archiveFromAt = excluded.archiveFromAt;


-- name: SetRoomArchiveFrom :exec
UPDATE rooms
SET archiveFrom = sqlc.narg(archive_from), archiveFromAt = sqlc.arg(archive_from_at)
WHERE accountJID = sqlc.arg(account_jid)
	AND jid = sqlc.arg(jid);


-- name: SetRoomSubject :exec
UPDATE rooms
SET subject = sqlc.arg(subject)
WHERE accountJID = sqlc.arg(account_jid)
	AND jid = sqlc.arg(jid);


-- name: DeleteRoom :exec
DELETE FROM rooms
WHERE accountJID = sqlc.arg(account_jid)
	AND jid = sqlc.arg(jid);


-- name: ListRooms :many
SELECT jid, name, nick, password, subject, bookmarked, archiveFrom AS archive_from, archiveFromAt AS archive_from_at
FROM rooms
WHERE accountJID = sqlc.arg(account_jid);


-- name: SetRoomStanzaID :exec
-- The stanza-id a room gave a message, learned from its copy of it: for
-- our own message, its echo (XEP-0045 7.4).
UPDATE messages
SET roomStanzaID = sqlc.arg(room_stanza_id)
WHERE accountJID = sqlc.arg(account_jid)
	AND rosterJID = sqlc.arg(roster_jid)
	AND idAttr = sqlc.arg(id_attr);


-- name: MarkRoomMessageModerated :execrows
-- XEP-0425: flag a room's message retracted by its moderators, matched by
-- the stanza ID the room gave it, whoever sent it.
UPDATE messages
SET retracted = TRUE
WHERE accountJID = sqlc.arg(account_jid)
	AND rosterJID = sqlc.arg(roster_jid)
	AND roomStanzaID = sqlc.arg(room_stanza_id);

-- name: GetIDAttrByRoomStanzaID :one
SELECT idAttr
FROM messages
WHERE accountJID = sqlc.arg(account_jid)
	AND rosterJID = sqlc.arg(roster_jid)
	AND roomStanzaID = sqlc.arg(room_stanza_id)
ORDER BY id DESC
LIMIT 1;


-- name: GetRoomStanzaIDByIDAttr :one
SELECT roomStanzaID
FROM messages
WHERE accountJID = sqlc.arg(account_jid)
	AND rosterJID = sqlc.arg(roster_jid)
	AND idAttr = sqlc.arg(id_attr)
ORDER BY id DESC
LIMIT 1;


-- name: GetMessageSenderByIDAttr :one
-- Who sent a message: in a room every occupant's message is "received", so
-- only fromAttr tells whose it is to correct or retract, and delay whether
-- the nick was someone else's then.
SELECT sent, fromAttr, occupantID, delay
FROM messages
WHERE accountJID = sqlc.arg(account_jid)
	AND rosterJID = sqlc.arg(roster_jid)
	AND idAttr = sqlc.arg(id_attr)
ORDER BY id DESC
LIMIT 1;


-- name: GetLatestMessageDelay :one
-- When a chat's newest stored message was sent, 0 for none: what a room
-- is asked for history since on joining.
SELECT CAST(COALESCE(MAX(delay), 0) AS INTEGER)
FROM messages
WHERE accountJID = sqlc.arg(account_jid)
	AND rosterJID = sqlc.arg(roster_jid);


-- name: UpsertRoomPrivate :exec
INSERT INTO roomPrivates (accountJID, room, nick)
VALUES (sqlc.arg(account_jid), sqlc.arg(room), sqlc.arg(nick))
ON CONFLICT DO NOTHING;


-- name: ListRoomPrivates :many
SELECT room, nick
FROM roomPrivates
WHERE accountJID = sqlc.arg(account_jid);


-- name: DeleteRoomPrivates :exec
DELETE FROM roomPrivates
WHERE accountJID = sqlc.arg(account_jid)
	AND room = sqlc.arg(room);


-- name: GetLatestRoomStanzaID :one
-- The stanza-id of a room's newest stored message that has one, and its
-- time: where to read its archive on from.
SELECT roomStanzaID AS room_stanza_id, delay
FROM messages
WHERE accountJID = sqlc.arg(account_jid)
	AND rosterJID = sqlc.arg(roster_jid)
	AND roomStanzaID IS NOT NULL
ORDER BY delay DESC, id DESC
LIMIT 1;

-- name: ListOmemoIdentitiesNotUnderGen :many
-- Every OMEMO identity whose private key isn't under key generation
-- key_gen: one per account and protocol.
SELECT accountJID, protocol, privateKey, keyGen
FROM omemoIdentity
WHERE keyGen != sqlc.arg(key_gen);

-- name: SetOmemoIdentityKeyIfUnchanged :execrows
-- Writes an identity's private key resealed under key_gen, only if it is
-- still under old_key_gen as it was read.
UPDATE omemoIdentity
SET privateKey = sqlc.arg(private_key), keyGen = sqlc.arg(key_gen)
WHERE accountJID = sqlc.arg(account_jid) AND protocol = sqlc.arg(protocol)
	AND keyGen = sqlc.arg(old_key_gen) AND privateKey = sqlc.arg(old_private_key);

-- name: ListOmemoSignedPreKeysNotUnderGen :many
-- Every signed prekey whose private key isn't under key generation key_gen:
-- two at most per account and protocol.
SELECT accountJID, protocol, id, private, keyGen
FROM omemoSignedPreKey
WHERE keyGen != sqlc.arg(key_gen);

-- name: SetOmemoSignedPreKeyIfUnchanged :execrows
UPDATE omemoSignedPreKey
SET private = sqlc.arg(private), keyGen = sqlc.arg(key_gen)
WHERE accountJID = sqlc.arg(account_jid) AND protocol = sqlc.arg(protocol) AND id = sqlc.arg(id)
	AND keyGen = sqlc.arg(old_key_gen) AND private = sqlc.arg(old_private);

-- name: ListOmemoPreKeysUnderGenAfter :many
-- One batch of the one-time prekeys under key generation key_gen, in key
-- order after the one named by the after_ arguments.
SELECT accountJID, protocol, id, private
FROM omemoPreKey
WHERE keyGen = sqlc.arg(key_gen)
	AND (accountJID, protocol, id) > (sqlc.arg(after_account_jid), sqlc.arg(after_protocol), CAST(sqlc.arg(after_id) AS INTEGER))
ORDER BY accountJID, protocol, id
LIMIT sqlc.arg(batch_size);

-- name: SetOmemoPreKeyIfUnchanged :execrows
UPDATE omemoPreKey
SET private = sqlc.arg(private), keyGen = sqlc.arg(key_gen)
WHERE accountJID = sqlc.arg(account_jid) AND protocol = sqlc.arg(protocol) AND id = sqlc.arg(id)
	AND keyGen = sqlc.arg(old_key_gen) AND private = sqlc.arg(old_private);

-- name: ListOmemoSessionsUnderGenAfter :many
-- One batch of the OMEMO sessions under key generation key_gen, in key
-- order after the one named by the after_ arguments.
SELECT accountJID, protocol, peerJID, deviceID, data
FROM omemoSession
WHERE keyGen = sqlc.arg(key_gen)
	AND (accountJID, protocol, peerJID, deviceID) > (sqlc.arg(after_account_jid), sqlc.arg(after_protocol), sqlc.arg(after_peer_jid), CAST(sqlc.arg(after_device_id) AS INTEGER))
ORDER BY accountJID, protocol, peerJID, deviceID
LIMIT sqlc.arg(batch_size);

-- name: SetOmemoSessionIfUnchanged :execrows
UPDATE omemoSession
SET data = sqlc.arg(data), keyGen = sqlc.arg(key_gen)
WHERE accountJID = sqlc.arg(account_jid) AND protocol = sqlc.arg(protocol)
	AND peerJID = sqlc.arg(peer_jid) AND deviceID = sqlc.arg(device_id)
	AND keyGen = sqlc.arg(old_key_gen) AND data = sqlc.arg(old_data);

-- name: GetWipePassword :one
SELECT salt, hash
FROM wipePassword
WHERE id = FALSE;

-- name: SetWipePassword :exec
INSERT INTO wipePassword (id, salt, hash)
VALUES (FALSE, sqlc.arg(salt), sqlc.arg(hash))
ON CONFLICT(id) DO UPDATE
SET salt = excluded.salt, hash = excluded.hash;

-- name: DeleteWipePassword :exec
DELETE FROM wipePassword;
