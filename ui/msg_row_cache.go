package ui

import (
	"hash/maphash"

	"github.com/jim-ww/kage/ui/zone"
)

// msgRowKey is everything a rendered message row varies on within one chat
// width and name column (msgRowCacheState has those).
type msgRowKey struct {
	content     uint64 // see rowContent
	selected    bool
	rowHovered  bool
	replyKey    bool
	reactKey    bool
	expandBtn   bool
	expanded    bool
	flashed     bool
	reactionIdx int // hovered reaction chip on this row, -1 for none
	gifFrame    int // the playing GIF's frame, on the selected row; else -1
}

// msgRow is a rendered message row.
type msgRow struct {
	text string
	idx  int // the message's index when it was rendered
	// indexed is set when text has zones of its own (its quote, reactions,
	// "show more"), which are named by idx.
	indexed bool
}

// msgRowCacheState memoizes rendered message rows (before zone.Mark), so a
// change renders again only the rows it shows in.
type msgRowCacheState struct {
	cw        int
	nameWidth int
	rows      map[msgRowKey]msgRow
	// before is what rows was at the start of the refresh going on, nil
	// outside of one: rows it doesn't take over are gone with it.
	before map[msgRowKey]msgRow
	loaded int // how many messages the last refresh rendered
}

// msgRowCacheLimit caps the rows kept on top of one for each message
// loaded; past it the cache is cleared.
const msgRowCacheLimit = 2048

func newMsgRowCacheState() *msgRowCacheState {
	return &msgRowCacheState{rows: make(map[msgRowKey]msgRow)}
}

// rowCache returns the row cache, creating it for a Model built as a
// literal. Value-receiver renderers treat nil as uncached.
func (m *Model) rowCache() *msgRowCacheState {
	if m.msgRowCache == nil {
		m.msgRowCache = newMsgRowCacheState()
	}
	return m.msgRowCache
}

// refresh runs render, which goes over all n messages loaded, and keeps
// only the rows it used.
func (c *msgRowCacheState) refresh(n int, render func()) {
	c.loaded = n
	c.before, c.rows = c.rows, make(map[msgRowKey]msgRow, n)
	render()
	c.before = nil
}

// get is the row under key, if it can stand for the message at idx.
func (c *msgRowCacheState) get(key msgRowKey, idx int) (string, bool) {
	row, ok := c.rows[key]
	if !ok {
		row, ok = c.before[key]
	}
	if !ok || row.indexed && row.idx != idx {
		return "", false
	}
	c.rows[key] = row
	return row.text, true
}

func (m Model) msgRowCacheKey(msgs []Message, idx int) msgRowKey {
	k := msgRowKey{
		content:     m.rowContent(msgs, idx),
		selected:    idx == m.selectedMsg,
		flashed:     m.flashMsgIdx >= 0 && idx == m.flashMsgIdx,
		expanded:    m.expandedMsgs[msgKey(msgs[idx], idx)],
		reactionIdx: -1,
		gifFrame:    -1,
	}
	if k.selected {
		k.gifFrame = gifFrameShown()
	}
	if m.hover == nil {
		return k
	}
	if m.hover.reactionMsgIdx == idx {
		k.reactionIdx = m.hover.reactionIdx
	}
	if hovered, ok := messageIndexFromZone(m.hover.id); ok && hovered == idx {
		k.rowHovered = true
		k.replyKey = m.isReplyKeyHovered(idx)
		k.reactKey = m.isReactKeyHovered(idx)
		k.expandBtn = m.isExpandButtonHovered(idx)
	}
	return k
}

// renderMessageRow renders one message row padded to cw, or reuses its
// rendering in that same state. See msgRowCacheState.
func (m Model) renderMessageRow(msgs []Message, idx, cw, nameWidth int) string {
	render := func() string {
		return padLinesToWidth(m.renderMessage(msgs[idx], idx, cw, msgs, nameWidth), cw)
	}
	c := m.msgRowCache
	if c == nil {
		return render()
	}
	if c.cw != cw || c.nameWidth != nameWidth || len(c.rows) > c.loaded+msgRowCacheLimit {
		clear(c.rows)
		clear(c.before)
		c.cw, c.nameWidth = cw, nameWidth
	}
	key := m.msgRowCacheKey(msgs, idx)
	if key.gifFrame >= 0 {
		// Its GIF's frame marker stands for the frame last rendered
		// (imageFrameMarker): rendered every time.
		return render()
	}
	if text, ok := c.get(key, idx); ok {
		return text
	}
	text := render()
	c.rows[key] = msgRow{text: text, idx: idx, indexed: zone.Marked(text)}
	return text
}

var rowSeed = maphash.MakeSeed()

// rowContent hashes what the row of the message at idx shows, whatever its
// state: the message, and what it takes from around it.
func (m Model) rowContent(msgs []Message, idx int) uint64 {
	h := rowHash{}
	h.SetSeed(rowSeed)
	msg := &msgs[idx]
	h.message(msg)
	h.text(dateDividerAbove(msgs, idx))

	chat, _ := m.currentChat()
	h.flag(chat.Room)
	h.text(chat.Nick)

	target := messageIndexByID(msgs, msg.ReplyToID)
	h.flag(target >= 0)
	if target >= 0 {
		h.message(&msgs[target])
	}

	// Pictures and link cards change with what's downloaded and decoded:
	// a row with one is kept only until the next refresh.
	card := false
	if showsLinkCard(*msg) {
		_, _, card = linkCard(m.webRoute(), msg.Content)
	}
	live := card || len(msg.Attachments) > 0
	h.flag(live)
	if live {
		h.number(int64(previewGen.Load()))
	}
	return h.Sum64()
}

// rowHash hashes values one after another, each delimited.
type rowHash struct{ maphash.Hash }

func (h *rowHash) number(n int64) { maphash.WriteComparable(&h.Hash, n) }
func (h *rowHash) flag(b bool)    { maphash.WriteComparable(&h.Hash, b) }

func (h *rowHash) text(s string) {
	h.number(int64(len(s)))
	h.WriteString(s)
}

func (h *rowHash) texts(list []string) {
	h.number(int64(len(list)))
	for _, s := range list {
		h.text(s)
	}
}

// message hashes every field of msg, shown or not.
func (h *rowHash) message(msg *Message) {
	for _, s := range [...]string{
		msg.ID, msg.Author, msg.Content, msg.ReplyToID, msg.QuotedAuthor, msg.QuotedPreview,
		msg.LocalID, msg.EncMethod, msg.UntrustedKey,
	} {
		h.text(s)
	}
	h.number(msg.StoreID)
	h.number(msg.SentAt.Unix())
	h.number(int64(msg.SentAt.Nanosecond()))
	_, offset := msg.SentAt.Zone()
	h.number(int64(offset))
	for _, b := range [...]bool{
		msg.IsMe, msg.Pending, msg.Failed, msg.Encrypted, msg.Retracted, msg.Edited, msg.Unstyled,
		msg.Delivered, msg.ServerAcked, msg.DecryptFailed,
	} {
		h.flag(b)
	}
	h.texts(msg.Attachments)
	h.texts(msg.PendingAttachmentPaths)
	h.number(int64(len(msg.Reactions)))
	for _, r := range msg.Reactions {
		maphash.WriteComparable(&h.Hash, r)
	}
	h.flag(msg.CallLog != nil)
	if msg.CallLog != nil {
		maphash.WriteComparable(&h.Hash, *msg.CallLog)
	}
	h.flag(msg.File != nil)
	if msg.File != nil {
		maphash.WriteComparable(&h.Hash, *msg.File)
	}
}
