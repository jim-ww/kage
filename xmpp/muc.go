package xmpp

import (
	"cmp"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"mellium.im/xmlstream"
	"mellium.im/xmpp/disco"
	"mellium.im/xmpp/disco/items"
	"mellium.im/xmpp/form"
	"mellium.im/xmpp/jid"
	"mellium.im/xmpp/ping"
	"mellium.im/xmpp/stanza"
)

// Multi-user chat (XEP-0045) namespaces.
const (
	mucNS      = "http://jabber.org/protocol/muc"
	mucUserNS  = "http://jabber.org/protocol/muc#user"
	mucOwnerNS = "http://jabber.org/protocol/muc#owner"
	// mucRequestNS is the FORM_TYPE of a voice request (§7.13, §8.6).
	mucRequestNS = "http://jabber.org/protocol/muc#request"
)

// XEP-0045 §12 status codes kage acts on.
const (
	MUCStatusSelf        = 110 // the presence is our own
	MUCStatusCreated     = 201 // our join created the room, locked until configured
	MUCStatusNickChanged = 303 // the occupant changed nick; Nick is the new one
	MUCStatusBanned      = 301
	MUCStatusKicked      = 307
	MUCStatusNickByRoom  = 210 // the room changed the nick we joined with
	MUCStatusRemoved     = 321 // removed on an affiliation change
	MUCStatusMembersOnly = 322 // removed as the room became members-only
	MUCStatusShutdown    = 332 // removed as the service is shutting down
	MUCStatusError       = 333 // removed for a technical problem, not by anyone
	MUCStatusConfig      = 104 // the room's configuration changed
)

// occupantIDNS is XEP-0421's: a room stamps an id per occupant on what it
// relays, stable across nick changes.
const occupantIDNS = "urn:xmpp:occupant-id:0"

// occupantIDElem is a room's <occupant-id/>.
type occupantIDElem struct {
	ID string `xml:"id,attr"`
}

// mucUserElem is a room's <x xmlns='...muc#user'/> on an occupant's
// presence: who they are and why the presence was sent.
type mucUserElem struct {
	Item *struct {
		JID         string `xml:"jid,attr"`
		Nick        string `xml:"nick,attr"`
		Affiliation string `xml:"affiliation,attr"`
		Role        string `xml:"role,attr"`
		Reason      string `xml:"http://jabber.org/protocol/muc#user reason"`
	} `xml:"http://jabber.org/protocol/muc#user item"`
	Status []mucStatus `xml:"http://jabber.org/protocol/muc#user status"`
	// Destroy is set on our removal from a room destroyed (XEP-0045 §10.9).
	Destroy *struct {
		Reason string `xml:"http://jabber.org/protocol/muc#user reason"`
	} `xml:"http://jabber.org/protocol/muc#user destroy"`
}

// mucStatus is one of a room's status codes (XEP-0045 §12).
type mucStatus struct {
	Code int `xml:"code,attr"`
}

// hasStatus reports whether code is among statuses.
func hasStatus(statuses []mucStatus, code int) bool {
	return slices.ContainsFunc(statuses, func(s mucStatus) bool { return s.Code == code })
}

// RoomPresenceEvent is an occupant's presence in a room (XEP-0045 §7.2).
type RoomPresenceEvent struct {
	Room string // the room's bare JID
	Nick string // the occupant's nick in it

	// RealJID is the occupant's bare JID, "" where the room hides it from
	// us (a semi-anonymous room, we not being a moderator).
	RealJID string

	// OccupantID is the room's id for the occupant (XEP-0421), meaningful
	// only if the room says it stamps them (RoomInfo.OccupantID).
	OccupantID string

	Affiliation string // owner, admin, member, outcast or none
	Role        string // moderator, participant, visitor or none

	// Available is false once the occupant left (or was made to).
	Available bool
	Show      string

	// NewNick is the nick an occupant leaving with MUCStatusNickChanged
	// comes back as.
	NewNick string

	StatusCodes []int

	// Destroyed is set on our removal from a room destroyed (XEP-0045
	// §10.9); Reason is why it was, or why we or the occupant were kicked
	// or banned.
	Destroyed bool
	Reason    string
}

func (RoomPresenceEvent) isEvent() {}

// Has reports whether the room sent code with the presence.
func (e RoomPresenceEvent) Has(code int) bool { return slices.Contains(e.StatusCodes, code) }

// RoomSubjectEvent is a room's subject (XEP-0045 §8.1), sent on joining and
// whenever it changes; "" clears it.
type RoomSubjectEvent struct {
	Room    string
	Nick    string // who set it, "" for the room itself
	Subject string
}

func (RoomSubjectEvent) isEvent() {}

// PresenceErrorEvent is an error presence from From: for a room, the join
// failed (XEP-0045 §7.2.6 onwards).
type PresenceErrorEvent struct {
	From      string
	Condition string
	Reason    string
}

func (PresenceErrorEvent) isEvent() {}

// RoomInviteEvent is an invitation to a room, mediated by it (XEP-0045
// §7.8.2) or direct (XEP-0249).
type RoomInviteEvent struct {
	Room string
	From string // the bare JID of who invited us
	// Sender is the full JID the invitation came from: the room's for a
	// mediated one, whose From is only what the room says.
	Sender   string
	Reason   string
	Password string
	// Mediated is an invitation sent through the room, which can be
	// declined (DeclineRoomInvite); a direct one can't.
	Mediated bool
}

func (RoomInviteEvent) isEvent() {}

// VoiceRequestEvent is room asking us, a moderator, to let Nick speak
// (XEP-0045 §8.6).
type VoiceRequestEvent struct {
	Room string
	Nick string
	JID  string // their bare JID, "" where the room doesn't say
}

func (VoiceRequestEvent) isEvent() {}

// messageForm is a data form in a message.
type messageForm struct {
	Type   string      `xml:"type,attr"`
	Fields []FormField `xml:"jabber:x:data field"`
}

// value is field v's value, "" for none.
func (f *messageForm) value(v string) string {
	for _, field := range f.Fields {
		if field.Var == v {
			return field.Value()
		}
	}
	return ""
}

// RoomInviteDeclinedEvent is someone we invited through Room declining
// (XEP-0045 §7.8.2), relayed by the room.
type RoomInviteDeclinedEvent struct {
	Room   string
	From   string // the bare JID of who declined
	Reason string
}

func (RoomInviteDeclinedEvent) isEvent() {}

// mucInviteElem is a mediated invitation, inside the room's muc#user <x/>
// on a message from it.
type mucInviteElem struct {
	Invite *struct {
		From   string `xml:"from,attr"`
		Reason string `xml:"http://jabber.org/protocol/muc#user reason"`
	} `xml:"http://jabber.org/protocol/muc#user invite"`
	Decline *struct {
		From   string `xml:"from,attr"`
		Reason string `xml:"http://jabber.org/protocol/muc#user reason"`
	} `xml:"http://jabber.org/protocol/muc#user decline"`
	// Item is the sender's real JID on a message from a room's archive.
	Item *struct {
		JID string `xml:"jid,attr"`
	} `xml:"http://jabber.org/protocol/muc#user item,omitempty"`
	Password string      `xml:"http://jabber.org/protocol/muc#user password,omitempty"`
	Status   []mucStatus `xml:"http://jabber.org/protocol/muc#user status"`
}

// RoomConfigChangedEvent is a room saying its configuration changed
// (XEP-0045 §10.2.1): what it is is to be asked again.
type RoomConfigChangedEvent struct {
	Room string
}

func (RoomConfigChangedEvent) isEvent() {}

// directInviteElem is XEP-0249's direct invitation.
type directInviteElem struct {
	JID      string `xml:"jid,attr"`
	Reason   string `xml:"reason,attr"`
	Password string `xml:"password,attr"`
}

// roomPresence makes p, with its muc#user element, a RoomPresenceEvent.
func roomPresence(p presenceBody) RoomPresenceEvent {
	ev := RoomPresenceEvent{
		Room:      p.From.Bare().String(),
		Nick:      p.From.Resourcepart(),
		Available: p.Type == stanza.AvailablePresence,
		Show:      p.Show,
	}
	if p.OccupantID != nil {
		ev.OccupantID = p.OccupantID.ID
	}
	if item := p.MUCUser.Item; item != nil {
		ev.Affiliation, ev.Role, ev.NewNick, ev.Reason = item.Affiliation, item.Role, item.Nick, item.Reason
		if j, err := jid.Parse(item.JID); err == nil && item.JID != "" {
			ev.RealJID = j.Bare().String()
		}
	}
	if d := p.MUCUser.Destroy; d != nil {
		ev.Destroyed, ev.Reason = true, cmp.Or(d.Reason, ev.Reason)
	}
	for _, s := range p.MUCUser.Status {
		ev.StatusCodes = append(ev.StatusCodes, s.Code)
	}
	return ev
}

// JoinOptions are how JoinRoom enters a room.
type JoinOptions struct {
	Password string
	// Show is our <show/> in the room, "" for plain online.
	Show string
	// NoHistory asks for no history at all, for a room whose archive
	// (XEP-0313) is read instead; else Since asks for the history since
	// then, a zero Since for the room's default amount of it.
	NoHistory bool
	Since     time.Time
}

// JoinRoom enters room as nick (XEP-0045 §7.2). The outcome arrives as our
// own RoomPresenceEvent, or a PresenceErrorEvent.
func (c *Client) JoinRoom(ctx context.Context, room, nick string, opts JoinOptions) error {
	occupant, err := occupantJID(room, nick)
	if err != nil {
		return err
	}
	children := []xml.TokenReader{historyElem(opts)}
	if opts.Password != "" {
		children = append(children, xmlstream.Wrap(xmlstream.Token(xml.CharData(opts.Password)), xml.StartElement{Name: xml.Name{Local: "password"}}))
	}
	return c.session.Send(ctx, stanza.Presence{To: occupant, Type: stanza.AvailablePresence}.Wrap(
		xmlstream.MultiReader(
			xmlstream.Wrap(xmlstream.MultiReader(children...), xml.StartElement{Name: xml.Name{Space: mucNS, Local: "x"}}),
			showElem(opts.Show),
			discoCaps().TokenReader(),
			c.photoUpdate(),
		),
	))
}

// historyElem is the <history/> asking for the history opts want, nothing
// for the room's default (XEP-0045 §7.2.14).
func historyElem(opts JoinOptions) xml.TokenReader {
	var attr xml.Attr
	switch {
	case opts.NoHistory:
		attr = xml.Attr{Name: xml.Name{Local: "maxchars"}, Value: "0"}
	case !opts.Since.IsZero():
		attr = xml.Attr{Name: xml.Name{Local: "since"}, Value: opts.Since.UTC().Format(time.RFC3339)}
	default:
		return nil
	}
	return xmlstream.Wrap(nil, xml.StartElement{Name: xml.Name{Local: "history"}, Attr: []xml.Attr{attr}})
}

// SetRoomPresence sends our <show/> to the room we're in as nick, or with a
// new nick changes it (XEP-0045 §7.6).
func (c *Client) SetRoomPresence(ctx context.Context, room, nick, show string) error {
	occupant, err := occupantJID(room, nick)
	if err != nil {
		return err
	}
	return c.session.Send(ctx, stanza.Presence{To: occupant, Type: stanza.AvailablePresence}.Wrap(
		xmlstream.MultiReader(showElem(show), discoCaps().TokenReader(), c.photoUpdate()),
	))
}

// showElem is <show>show</show>, nothing for "".
func showElem(show string) xml.TokenReader {
	if show == "" {
		return nil
	}
	return xmlstream.Wrap(xmlstream.Token(xml.CharData(show)), xml.StartElement{Name: xml.Name{Local: "show"}})
}

// LeaveRoom exits room, which we're in as nick (XEP-0045 §7.14).
func (c *Client) LeaveRoom(ctx context.Context, room, nick string) error {
	occupant, err := occupantJID(room, nick)
	if err != nil {
		return err
	}
	return c.session.Send(ctx, stanza.Presence{To: occupant, Type: stanza.UnavailablePresence}.Wrap(nil))
}

// DestroyRoom destroys room, which only its owners may (XEP-0045 §10.9):
// everyone in it is removed.
func (c *Client) DestroyRoom(ctx context.Context, room string) error {
	ctx, cancel := c.bound(ctx)
	defer cancel()
	to, err := jid.Parse(room)
	if err != nil {
		return fmt.Errorf("parsing room %q: %w", room, err)
	}
	destroy := xmlstream.Wrap(nil, xml.StartElement{Name: xml.Name{Space: mucOwnerNS, Local: "destroy"}})
	query := xmlstream.Wrap(destroy, xml.StartElement{Name: xml.Name{Space: mucOwnerNS, Local: "query"}})
	return c.session.UnmarshalIQElement(ctx, query, stanza.IQ{Type: stanza.SetIQ, To: to.Bare()}, nil)
}

// ConfigureInstantRoom accepts the default configuration of a room our join
// just created, unlocking it for others (XEP-0045 §10.1.2).
func (c *Client) ConfigureInstantRoom(ctx context.Context, room string) error {
	ctx, cancel := c.bound(ctx)
	defer cancel()
	to, err := jid.Parse(room)
	if err != nil {
		return fmt.Errorf("parsing room %q: %w", room, err)
	}
	submit := xmlstream.Wrap(nil, xml.StartElement{
		Name: xml.Name{Space: "jabber:x:data", Local: "x"},
		Attr: []xml.Attr{{Name: xml.Name{Local: "type"}, Value: "submit"}},
	})
	query := xmlstream.Wrap(submit, xml.StartElement{Name: xml.Name{Space: mucOwnerNS, Local: "query"}})
	return c.session.UnmarshalIQElement(ctx, query, stanza.IQ{Type: stanza.SetIQ, To: to.Bare()}, nil)
}

// occupantJID is room/nick.
func occupantJID(room, nick string) (jid.JID, error) {
	r, err := jid.Parse(room)
	if err != nil {
		return jid.JID{}, fmt.Errorf("parsing room %q: %w", room, err)
	}
	j, err := r.Bare().WithResource(nick)
	if err != nil {
		return jid.JID{}, fmt.Errorf("nick %q: %w", nick, err)
	}
	return j, nil
}

// ValidRoomNick reports whether nick can be used in room's occupant JID.
func ValidRoomNick(room, nick string) error {
	if nick == "" {
		return fmt.Errorf("nick is empty")
	}
	_, err := occupantJID(room, nick)
	return err
}

// RoomInfo is what a room says of itself (XEP-0045 §6.4).
type RoomInfo struct {
	Name string
	// MembersOnly and NonAnonymous together make a room OMEMO can be used
	// in: every member's real JID is known to everyone.
	MembersOnly  bool
	NonAnonymous bool
	// OccupantID is set if the room stamps occupant-ids (XEP-0421), which
	// are then to be trusted.
	OccupantID bool
	// MAM is set if the room keeps an archive (XEP-0313).
	MAM bool
	// StanzaIDs is set if the room says it assigns stanza-ids (XEP-0359
	// §6), as one with an archive must (XEP-0313 §3.5): only then can an
	// id it seems to have assigned be told from one a sender made up.
	StanzaIDs bool
	// RetractMaxAge is how old a message the room still takes a
	// retraction of (XEP-0424 §2), 0 for any.
	RetractMaxAge time.Duration
	// Moderation is set if its moderators can retract anyone's message
	// (XEP-0425).
	Moderation bool
	// MaxReactions is how many reactions on a message the room takes of
	// each occupant, 0 for any; AllowedReactions the only emoji it takes,
	// nil for any (XEP-0444 §2.2).
	MaxReactions     int
	AllowedReactions []string
}

// Private reports whether OMEMO can be used in the room.
func (i RoomInfo) Private() bool { return i.MembersOnly && i.NonAnonymous }

// ReservedNick is the nick room has reserved for us, "" for none
// (XEP-0045 §7.12).
func (c *Client) ReservedNick(ctx context.Context, room string) (string, error) {
	ctx, cancel := c.bound(ctx)
	defer cancel()
	j, err := jid.Parse(room)
	if err != nil {
		return "", fmt.Errorf("parsing room %q: %w", room, err)
	}
	info, err := disco.GetInfo(ctx, "x-roomuser-item", j.Bare(), c.session)
	if err != nil {
		return "", err
	}
	return reservedNickOf(info), nil
}

// reservedNickOf is the nick a room's x-roomuser-item node gives.
func reservedNickOf(info disco.Info) string {
	for _, id := range info.Identity {
		if id.Category == "conference" && id.Name != "" {
			return id.Name
		}
	}
	return ""
}

// RoomInfo asks room what it is.
func (c *Client) RoomInfo(ctx context.Context, room string) (RoomInfo, error) {
	ctx, cancel := c.bound(ctx)
	defer cancel()
	j, err := jid.Parse(room)
	if err != nil {
		return RoomInfo{}, fmt.Errorf("parsing room %q: %w", room, err)
	}
	info, err := disco.GetInfo(ctx, "", j.Bare(), c.session)
	if err != nil {
		return RoomInfo{}, err
	}
	return roomInfoOf(info), nil
}

// roomInfoOf is what a room's disco#info says of it.
func roomInfoOf(info disco.Info) RoomInfo {
	var out RoomInfo
	for _, id := range info.Identity {
		if id.Category == "conference" && out.Name == "" {
			out.Name = id.Name
		}
	}
	for _, f := range info.Features {
		switch f.Var {
		case "muc_membersonly":
			out.MembersOnly = true
		case "muc_nonanonymous":
			out.NonAnonymous = true
		case occupantIDNS:
			out.OccupantID = true
		case mamNS:
			out.MAM = true
		case sidNS:
			out.StanzaIDs = true
		case moderateNS:
			out.Moderation = true
		}
	}
	if out.MAM {
		out.StanzaIDs = true
	}
	for i := range info.Form {
		f := &info.Form[i]
		switch typ, _ := f.GetString("FORM_TYPE"); typ {
		case retractNS:
			if v, ok := f.GetString("max-age"); ok {
				if secs, err := strconv.Atoi(v); err == nil && secs > 0 {
					out.RetractMaxAge = time.Duration(secs) * time.Second
				}
			}
		case reactionRestrictionsNS:
			if v, ok := f.Raw("max_reactions_per_user"); ok && len(v) > 0 {
				if n, err := strconv.Atoi(strings.TrimSpace(v[0])); err == nil && n > 0 {
					out.MaxReactions = n
				}
			}
			if v, ok := f.Raw("allowlist"); ok {
				for _, e := range v {
					if e = strings.TrimSpace(e); e != "" && !slices.Contains(out.AllowedReactions, e) {
						out.AllowedReactions = append(out.AllowedReactions, e)
					}
				}
			}
		}
	}
	return out
}

// SelfPingResult is what a self-ping (XEP-0410) says of our place in a
// room.
type SelfPingResult int

const (
	// StillJoined: the room still has us as nick.
	StillJoined SelfPingResult = iota
	// NotJoined: the room doesn't have us (any more), to rejoin.
	NotJoined
	// PingUnknown: no telling, the room's service didn't answer.
	PingUnknown
)

// SelfPing asks room whether we're still in it as nick (XEP-0410 §3): a
// room may drop us without a word, on a restart say.
func (c *Client) SelfPing(ctx context.Context, room, nick string) SelfPingResult {
	occupant, err := occupantJID(room, nick)
	if err != nil {
		return PingUnknown
	}
	ctx, cancel := c.bound(ctx)
	defer cancel()
	return selfPingResult(ping.Send(ctx, c.session, occupant))
}

// selfPingResult reads a self-ping's answer (XEP-0410 §3.2).
func selfPingResult(err error) SelfPingResult {
	if err == nil {
		return StillJoined
	}
	var se stanza.Error
	if !errors.As(err, &se) {
		return PingUnknown
	}
	switch se.Condition {
	// Our own client answered, through the room: we're in it. Or another
	// of them just changed the nick.
	case stanza.ServiceUnavailable, stanza.FeatureNotImplemented, stanza.ItemNotFound:
		return StillJoined
	// The room's service is unreachable, as good as no answer.
	case stanza.RemoteServerNotFound, stanza.RemoteServerTimeout:
		return PingUnknown
	}
	// not-acceptable, or what some services say instead.
	return NotJoined
}

// mucAdminNS is XEP-0045's for affiliation lists.
const mucAdminNS = "http://jabber.org/protocol/muc#admin"

// RoomMembers is the bare JIDs affiliated with room as owner, admin or
// member (XEP-0045 §9.5): everyone a message in a private room is
// encrypted for, online or not. A list the room won't show us is left out,
// complete then being false; only all of them refused is an error.
func (c *Client) RoomMembers(ctx context.Context, room string) (members []string, complete bool, err error) {
	var lastErr error
	got := 0
	for _, affiliation := range []string{"owner", "admin", "member"} {
		list, err := c.AffiliationList(ctx, room, affiliation)
		if err != nil {
			lastErr = err
			continue
		}
		got++
		for _, a := range list {
			members = append(members, a.JID)
		}
	}
	if got == 0 {
		return nil, false, fmt.Errorf("reading room members: %w", lastErr)
	}
	slices.Sort(members)
	return slices.Compact(members), lastErr == nil, nil
}

// Affiliate is one entry of a room's affiliation list.
type Affiliate struct {
	// JID is bare, or a whole server's domain (an outcast may be one).
	JID         string
	Affiliation string
	// Nick is the one registered with the room, if any.
	Nick   string
	Reason string
}

// AffiliationList is everyone room has as affiliation: "owner", "admin",
// "member" or "outcast" (XEP-0045 §9.1, §9.5, §10.5, §10.8). The room
// decides who may see which.
func (c *Client) AffiliationList(ctx context.Context, room, affiliation string) ([]Affiliate, error) {
	ctx, cancel := c.bound(ctx)
	defer cancel()
	to, err := jid.Parse(room)
	if err != nil {
		return nil, fmt.Errorf("parsing room %q: %w", room, err)
	}
	query := xmlstream.Wrap(
		xmlstream.Wrap(nil, xml.StartElement{
			Name: xml.Name{Local: "item"},
			Attr: []xml.Attr{{Name: xml.Name{Local: "affiliation"}, Value: affiliation}},
		}),
		xml.StartElement{Name: xml.Name{Space: mucAdminNS, Local: "query"}},
	)
	var resp struct {
		Items []struct {
			JID    string `xml:"jid,attr"`
			Nick   string `xml:"nick,attr"`
			Reason string `xml:"http://jabber.org/protocol/muc#admin reason"`
		} `xml:"http://jabber.org/protocol/muc#admin item"`
	}
	if err := c.session.UnmarshalIQElement(ctx, query, stanza.IQ{Type: stanza.GetIQ, To: to.Bare()}, &resp); err != nil {
		return nil, err
	}
	var list []Affiliate
	for _, item := range resp.Items {
		j, err := jid.Parse(item.JID)
		if err != nil || item.JID == "" {
			continue
		}
		list = append(list, Affiliate{JID: j.Bare().String(), Affiliation: affiliation, Nick: item.Nick, Reason: item.Reason})
	}
	return list, nil
}

// FormField is one field of a data form (XEP-0004).
type FormField struct {
	Var   string `xml:"var,attr"`
	Type  string `xml:"type,attr"`
	Label string `xml:"label,attr"`
	// Desc says what the field is for (XEP-0004 §3.2).
	Desc string `xml:"jabber:x:data desc"`
	// Required is set when the form isn't valid without it.
	Required *struct{} `xml:"jabber:x:data required"`
	// Values are its values: one, except for a -multi field.
	Values  []string     `xml:"jabber:x:data value"`
	Options []FormOption `xml:"jabber:x:data option"`
}

// FormOption is one of a list field's options.
type FormOption struct {
	Label string `xml:"label,attr"`
	Value string `xml:"jabber:x:data value"`
}

// Value is f's first value, "" for none.
func (f FormField) Value() string {
	if len(f.Values) > 0 {
		return f.Values[0]
	}
	return ""
}

// RoomConfig reads room's configuration form (XEP-0045 §10.2), which only
// its owners may.
func (c *Client) RoomConfig(ctx context.Context, room string) ([]FormField, error) {
	ctx, cancel := c.bound(ctx)
	defer cancel()
	to, err := jid.Parse(room)
	if err != nil {
		return nil, fmt.Errorf("parsing room %q: %w", room, err)
	}
	var resp struct {
		Form struct {
			Fields []FormField `xml:"jabber:x:data field"`
		} `xml:"jabber:x:data x"`
	}
	query := xmlstream.Wrap(nil, xml.StartElement{Name: xml.Name{Space: mucOwnerNS, Local: "query"}})
	if err := c.session.UnmarshalIQElement(ctx, query, stanza.IQ{Type: stanza.GetIQ, To: to.Bare()}, &resp); err != nil {
		return nil, err
	}
	return resp.Form.Fields, nil
}

// SetRoomConfig submits values for fields of room's configuration form
// (XEP-0045 §10.2), e.g. "muc#roomconfig_membersonly": "1"; the rest keep
// what they are.
func (c *Client) SetRoomConfig(ctx context.Context, room string, values map[string]string) error {
	ctx, cancel := c.bound(ctx)
	defer cancel()
	to, err := jid.Parse(room)
	if err != nil {
		return fmt.Errorf("parsing room %q: %w", room, err)
	}
	submit := submitForm("http://jabber.org/protocol/muc#roomconfig", values)
	query := xmlstream.Wrap(submit, xml.StartElement{Name: xml.Name{Space: mucOwnerNS, Local: "query"}})
	return c.session.UnmarshalIQElement(ctx, query, stanza.IQ{Type: stanza.SetIQ, To: to.Bare()}, nil)
}

// submitForm is a submitted data form of formType with values, by field.
func submitForm(formType string, values map[string]string) xml.TokenReader {
	fields := []xml.TokenReader{formField("FORM_TYPE", formType, "hidden")}
	for _, name := range slices.Sorted(maps.Keys(values)) {
		fields = append(fields, formField(name, values[name], ""))
	}
	return xmlstream.Wrap(xmlstream.MultiReader(fields...), xml.StartElement{
		Name: xml.Name{Space: "jabber:x:data", Local: "x"},
		Attr: []xml.Attr{{Name: xml.Name{Local: "type"}, Value: "submit"}},
	})
}

// SetAffiliation makes who (a bare JID) owner, admin, member, outcast or
// none in room (XEP-0045 §9, §10).
func (c *Client) SetAffiliation(ctx context.Context, room, who, affiliation string) error {
	ctx, cancel := c.bound(ctx)
	defer cancel()
	to, err := jid.Parse(room)
	if err != nil {
		return fmt.Errorf("parsing room %q: %w", room, err)
	}
	item := xmlstream.Wrap(nil, xml.StartElement{
		Name: xml.Name{Local: "item"},
		Attr: []xml.Attr{{Name: xml.Name{Local: "affiliation"}, Value: affiliation}, {Name: xml.Name{Local: "jid"}, Value: who}},
	})
	query := xmlstream.Wrap(item, xml.StartElement{Name: xml.Name{Space: mucAdminNS, Local: "query"}})
	return c.session.UnmarshalIQElement(ctx, query, stanza.IQ{Type: stanza.SetIQ, To: to.Bare()}, nil)
}

// ConferenceService is our server's group chat service (XEP-0045 §6.1):
// the first of its items that says it's one, "" when it has none.
func (c *Client) ConferenceService(ctx context.Context) (string, error) {
	ctx, cancel := c.bound(ctx)
	defer cancel()
	iter := disco.FetchItems(ctx, items.Item{JID: c.JID.Domain()}, c.session)
	var candidates []jid.JID
	for iter.Next() {
		if item := iter.Item(); item.Node == "" {
			candidates = append(candidates, item.JID)
		}
	}
	err := iter.Err()
	// Closed before anything else is asked on the session.
	iter.Close()
	if err != nil {
		return "", fmt.Errorf("listing the server's services: %w", err)
	}
	for _, j := range candidates {
		info, err := disco.GetInfo(ctx, "", j, c.session)
		if err != nil {
			continue
		}
		for _, id := range info.Identity {
			if id.Category == "conference" && id.Type == "text" {
				return j.String(), nil
			}
		}
	}
	return "", nil
}

// SetRole sets nick's role in room (XEP-0045 §8): "none" kicks them,
// "visitor" and "participant" take and give voice, "moderator" makes them
// one.
func (c *Client) SetRole(ctx context.Context, room, nick, role string) error {
	ctx, cancel := c.bound(ctx)
	defer cancel()
	to, err := jid.Parse(room)
	if err != nil {
		return fmt.Errorf("parsing room %q: %w", room, err)
	}
	item := xmlstream.Wrap(nil, xml.StartElement{
		Name: xml.Name{Local: "item"},
		Attr: []xml.Attr{{Name: xml.Name{Local: "nick"}, Value: nick}, {Name: xml.Name{Local: "role"}, Value: role}},
	})
	query := xmlstream.Wrap(item, xml.StartElement{Name: xml.Name{Space: mucAdminNS, Local: "query"}})
	return c.session.UnmarshalIQElement(ctx, query, stanza.IQ{Type: stanza.SetIQ, To: to.Bare()}, nil)
}

// SetRoomSubject asks room to change its subject, "" clearing it
// (XEP-0045 §8.1), in a message with id: the room bounces it from an
// occupant not allowed to, and sends everyone the new subject otherwise.
func (c *Client) SetRoomSubject(ctx context.Context, room, id, subject string) error {
	to, err := jid.Parse(room)
	if err != nil {
		return fmt.Errorf("parsing room %q: %w", room, err)
	}
	payload := xmlstream.Wrap(xmlstream.Token(xml.CharData(subject)), xml.StartElement{Name: xml.Name{Local: "subject"}})
	return c.session.Send(ctx, stanza.Message{To: to.Bare(), Type: stanza.GroupChatMessage, ID: id}.Wrap(payload))
}

// InviteToRoom invites to to room directly (XEP-0249), with the room's
// password when it has one.
func (c *Client) InviteToRoom(ctx context.Context, to, room, password, reason string) error {
	toJID, err := jid.Parse(to)
	if err != nil {
		return fmt.Errorf("parsing invitee %q: %w", to, err)
	}
	attrs := []xml.Attr{{Name: xml.Name{Local: "jid"}, Value: room}}
	if password != "" {
		attrs = append(attrs, xml.Attr{Name: xml.Name{Local: "password"}, Value: password})
	}
	if reason != "" {
		attrs = append(attrs, xml.Attr{Name: xml.Name{Local: "reason"}, Value: reason})
	}
	payload := xmlstream.Wrap(nil, xml.StartElement{Name: xml.Name{Space: directInviteNS, Local: "x"}, Attr: attrs})
	return c.session.Send(ctx, stanza.Message{To: toJID.Bare(), Type: stanza.NormalMessage, ID: randomID()}.Wrap(payload))
}

// directInviteNS is XEP-0249's namespace.
const directInviteNS = "jabber:x:conference"

// devicesWithCaps is every full JID of bare's we have caps for.
func (c *Client) devicesWithCaps(bare jid.JID) []jid.JID {
	c.capsMu.Lock()
	defer c.capsMu.Unlock()
	var devices []jid.JID
	for full := range c.caps {
		if j, err := jid.Parse(full); err == nil && j.Bare().Equal(bare) && j.Resourcepart() != "" {
			devices = append(devices, j)
		}
	}
	return devices
}

// TakesDirectInvites reports whether who can be sent a direct invitation:
// not when every device of theirs online with caps says it can't
// (XEP-0249 §4), which a room can still reach with a mediated one.
func (c *Client) TakesDirectInvites(ctx context.Context, who string) bool {
	bare, err := jid.Parse(who)
	if err != nil {
		return true
	}
	devices := c.devicesWithCaps(bare.Bare())
	if len(devices) == 0 {
		return true
	}
	for _, d := range devices {
		if c.entitySupports(ctx, d, directInviteNS) {
			return true
		}
	}
	return false
}

// InviteThroughRoom has room invite to (XEP-0045 §7.8.2): a members-only
// room may make them a member for it, which a direct invitation can't.
func (c *Client) InviteThroughRoom(ctx context.Context, room, to, reason string) error {
	roomJID, err := jid.Parse(room)
	if err != nil {
		return fmt.Errorf("parsing room %q: %w", room, err)
	}
	var reasonEl xml.TokenReader
	if reason != "" {
		reasonEl = xmlstream.Wrap(xmlstream.Token(xml.CharData(reason)), xml.StartElement{Name: xml.Name{Local: "reason"}})
	}
	invite := xmlstream.Wrap(reasonEl, xml.StartElement{
		Name: xml.Name{Local: "invite"},
		Attr: []xml.Attr{{Name: xml.Name{Local: "to"}, Value: to}},
	})
	payload := xmlstream.Wrap(invite, xml.StartElement{Name: xml.Name{Space: mucUserNS, Local: "x"}})
	return c.session.Send(ctx, stanza.Message{To: roomJID.Bare(), Type: stanza.NormalMessage, ID: randomID()}.Wrap(payload))
}

// Moderate retracts the message room gave stanzaID for everyone in it, as
// one of its moderators (XEP-0425 §3); the room then announces it.
func (c *Client) Moderate(ctx context.Context, room, stanzaID string) error {
	ctx, cancel := c.bound(ctx)
	defer cancel()
	to, err := jid.Parse(room)
	if err != nil {
		return fmt.Errorf("parsing room %q: %w", room, err)
	}
	moderate := xmlstream.Wrap(
		xmlstream.Wrap(nil, xml.StartElement{Name: xml.Name{Space: retractNS, Local: "retract"}}),
		xml.StartElement{Name: xml.Name{Space: moderateNS, Local: "moderate"}, Attr: []xml.Attr{{Name: xml.Name{Local: "id"}, Value: stanzaID}}},
	)
	return c.session.UnmarshalIQElement(ctx, moderate, stanza.IQ{Type: stanza.SetIQ, To: to.Bare()}, nil)
}

// RequestVoice asks room's moderators to let us speak in it, where we're a
// visitor (XEP-0045 §7.13).
func (c *Client) RequestVoice(ctx context.Context, room string) error {
	to, err := jid.Parse(room)
	if err != nil {
		return fmt.Errorf("parsing room %q: %w", room, err)
	}
	request, ok := form.New(
		form.Hidden("FORM_TYPE", form.Value(mucRequestNS)),
		form.List("muc#role", form.Value("participant")),
	).Submit()
	if !ok {
		return errors.New("building the voice request")
	}
	return c.session.Send(ctx, stanza.Message{To: to.Bare(), Type: stanza.NormalMessage, ID: randomID()}.Wrap(request))
}

// DeclineRoomInvite declines inviter's invitation to room, mediated by it
// (XEP-0045 §7.8.2): the room tells inviter.
func (c *Client) DeclineRoomInvite(ctx context.Context, room, inviter, reason string) error {
	roomJID, err := jid.Parse(room)
	if err != nil {
		return fmt.Errorf("parsing room %q: %w", room, err)
	}
	if _, err := jid.Parse(inviter); err != nil {
		return fmt.Errorf("parsing inviter %q: %w", inviter, err)
	}
	var reasonEl xml.TokenReader
	if reason != "" {
		reasonEl = xmlstream.Wrap(xmlstream.Token(xml.CharData(reason)), xml.StartElement{Name: xml.Name{Local: "reason"}})
	}
	decline := xmlstream.Wrap(reasonEl, xml.StartElement{
		Name: xml.Name{Local: "decline"},
		Attr: []xml.Attr{{Name: xml.Name{Local: "to"}, Value: inviter}},
	})
	payload := xmlstream.Wrap(decline, xml.StartElement{Name: xml.Name{Space: mucUserNS, Local: "x"}})
	return c.session.Send(ctx, stanza.Message{To: roomJID.Bare(), Type: stanza.NormalMessage, ID: randomID()}.Wrap(payload))
}
