package xmpp

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"
	"unicode/utf8"

	"mellium.im/xmpp/disco/info"
	"mellium.im/xmpp/jid"
	"mellium.im/xmpp/stanza"
)

// Send sends a chat-message stanza with the given body to "to", returning
// the stanza ID it was sent with (needed to later correct or be replied to).
func (c *Client) Send(ctx context.Context, to, body string, opts SendOptions) (string, error) {
	msg, err := newMessage(to, body, opts)
	if err != nil {
		return "", err
	}
	// A device, unlike an account, is asked first whether it acknowledges
	// at all (XEP-0184 §5.2).
	if msg.Request != nil && msg.To.Resourcepart() != "" && !c.entitySupports(ctx, msg.To, receiptsNS) {
		msg.Request = nil
	}
	if err := c.checkFits(msg); err != nil {
		return "", fmt.Errorf("message not sent: %w", err)
	}
	logXML("OUT", c.JID.String(), msg)
	if err := c.session.Encode(ctx, msg); err != nil {
		if c.sm.holds(msg.ID) {
			// Written as far as stream management knows: the stream is
			// ending, and it's sent again on the next (XEP-0198 §4, §5).
			return msg.ID, nil
		}
		return "", fmt.Errorf("%w: %w", ErrNotSent, err)
	}
	return msg.ID, nil
}

// ErrNotSent is a message the stream didn't take.
var ErrNotSent = errors.New("message not sent")

// supportAnswerTimeout is how long a message waits for its recipient's
// client to say whether it acknowledges messages.
const supportAnswerTimeout = 5 * time.Second

// entitySupports reports whether j says it supports feature; not if it
// can't be asked, or doesn't answer in time.
func (c *Client) entitySupports(ctx context.Context, j jid.JID, feature string) bool {
	ctx, cancel := context.WithTimeout(ctx, supportAnswerTimeout)
	defer cancel()
	got, err := c.entityInfo(ctx, j)
	if err != nil {
		slog.Debug("asking what an entity supports", "jid", j.String(), "err", err)
		return false
	}
	return slices.ContainsFunc(got.Features, func(f info.Feature) bool { return f.Var == feature })
}

// newMessage builds the stanza Send sends.
func newMessage(to, body string, opts SendOptions) (messageBody, error) {
	toJID, err := jid.Parse(to)
	if err != nil {
		return messageBody{}, fmt.Errorf("parsing recipient %q: %w", to, err)
	}
	id := randomID()
	typ := stanza.ChatMessage
	if opts.Groupchat {
		typ = stanza.GroupChatMessage
	}
	replyTo := to
	if opts.ReplyToJID != "" {
		replyTo = opts.ReplyToJID
	}
	msg := messageBody{
		Message: stanza.Message{
			To:   toJID,
			Type: typ,
			ID:   id,
		},
		Body: body,
		// XEP-0359: always equal to our own stanza id, so a reply/correction/
		// retraction referencing this message has a stable id to prefer over
		// the bare id attribute even if something downstream rewrites that.
		OriginID: &originIDElem{ID: id},
	}
	switch {
	case opts.Encrypted != nil:
		msg.Encrypted = opts.Encrypted
		// No fallback body, so nothing to get it archived by (XEP-0420 §7).
		msg.Body = ""
		msg.Store = &struct{}{}
		msg.Encryption = &emeElem{Namespace: omemoNS}
		// Its <reply/> and <replace/> are in the envelope (XEP-0420 §7).
	case opts.EncryptedV1 != nil:
		msg.EncryptedV1 = opts.EncryptedV1
		msg.Body = "This message is encrypted with legacy OMEMO" // fallback for non-OMEMO clients
		msg.Encryption = &emeElem{Namespace: omemoV1NS}
		if opts.ReplyToID != "" {
			msg.Reply = &replyElem{To: replyTo, ID: opts.ReplyToID}
		}
		if opts.ReplaceID != "" {
			msg.Replace = &replaceElem{ID: opts.ReplaceID}
		}
	case opts.OpenPGP != nil:
		msg.OpenPGP = &openPGPElem{Data: base64.StdEncoding.EncodeToString(opts.OpenPGP)}
		msg.Body = openPGPFallbackBody
		msg.Store = &struct{}{}
		msg.Encryption = &emeElem{Namespace: openPGPNS}
		// Its <reply/> and <replace/> are in the payload.
	case opts.ReactionTargetID != "":
		msg.Reactions = &reactionsElem{ID: opts.ReactionTargetID, Reactions: opts.Reactions}
		// No body to get it archived by (XEP-0444 §4).
		msg.Store = &struct{}{}
	case opts.RetractID != "":
		msg.Retract = &retractElem{ID: opts.RetractID}
		msg.Body = retractFallbackBody
		msg.Fallbacks = []fallbackElem{{
			For:    retractNS,
			Bodies: []fallbackBodyElem{{}}, // no start/end: the whole body is fallback text
		}}
		// Its body is fallback only, which a server may well not archive
		// (XEP-0424 §3).
		msg.Store = &struct{}{}
	case opts.ReplaceID != "" || opts.ReplyToID != "":
		// A correction is the whole message again, a reply's <reply/>
		// and quote included (XEP-0308 §5).
		if opts.ReplaceID != "" {
			msg.Replace = &replaceElem{ID: opts.ReplaceID}
		}
		if opts.ReplyToID == "" {
			break
		}
		quote := BuildFallbackQuote(opts.QuotedAuthor, opts.QuotedBody)
		end := utf8.RuneCountInString(quote) // code points, not bytes - see stripReplyFallback
		msg.Body = quote + body
		msg.Reply = &replyElem{To: replyTo, ID: opts.ReplyToID}
		msg.Fallbacks = []fallbackElem{{
			For:    replyNS,
			Bodies: []fallbackBodyElem{{End: &end}},
		}}
	}
	// Request a XEP-0184 delivery receipt on real content messages - not on
	// retractions/reactions, which are metadata updates about another message
	// rather than content whose own delivery is worth tracking.
	// Nor in a room, where every occupant would answer (XEP-0184 §5.3).
	if opts.RetractID == "" && opts.ReactionTargetID == "" && !opts.Groupchat {
		msg.Request = &struct{}{}
	}
	if opts.MUCPrivate {
		msg.MUCUser = &mucInviteElem{}
	}
	for _, u := range opts.OOBURLs {
		msg.OOB = append(msg.OOB, oobElem{URL: u})
	}
	if opts.ChatStateActive && opts.RetractID == "" && opts.ReactionTargetID == "" {
		msg.setChatState(ChatStateActive)
	}
	return msg, nil
}

// SendChatState sends a standalone XEP-0085 chat state notification to "to"
// — no body, just the state. Typically sent as the user starts typing
// (ChatStateComposing) and again once they stop without sending
// (ChatStateActive) or send it another way.
// opts' Groupchat and MUCPrivate send it to a room, or privately to an
// occupant of one.
func (c *Client) SendChatState(ctx context.Context, to string, state ChatState, opts SendOptions) error {
	toJID, err := jid.Parse(to)
	if err != nil {
		return fmt.Errorf("parsing recipient %q: %w", to, err)
	}
	msg := messageBody{Message: stanza.Message{To: toJID, Type: stanza.ChatMessage, ID: randomID()}}
	if opts.Groupchat {
		msg.Type = stanza.GroupChatMessage
	}
	if opts.MUCPrivate {
		msg.MUCUser = &mucInviteElem{}
	}
	msg.setChatState(state)
	return c.session.Encode(ctx, msg)
}
