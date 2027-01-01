// Package xmpp wraps mellium.im/xmpp into a per-account client: dial/auth,
// roster fetch, sending messages, and listening for incoming stanzas. It
// moves plain stanza bodies only — encryption is layered on top by callers.
package xmpp

import (
	"context"
	"crypto/tls"
	"encoding/xml"
	"fmt"
	"log/slog"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jim-ww/kage/socks"
	"mellium.im/sasl"
	"mellium.im/xmlstream"
	"mellium.im/xmpp"
	"mellium.im/xmpp/disco"
	"mellium.im/xmpp/jid"
	"mellium.im/xmpp/mux"
	"mellium.im/xmpp/ping"
	"mellium.im/xmpp/roster"
	"mellium.im/xmpp/stanza"
)

// Client is one account's connection. Its stream is read from Dial on, as
// IQ responses need it.
type Client struct {
	JID     jid.JID
	session *xmpp.Session
	events  chan Event

	// sm counts stanzas for Stream Management (XEP-0198); nil for a Client
	// not from Dial.
	sm *streamMgmt

	closed atomic.Bool // set by Close; distinguishes intentional shutdown from a dropped connection

	// csiMu guards csiInactive, the state last sent to the server
	// (XEP-0352; see SetActive).
	csiMu       sync.Mutex
	csiInactive bool

	// receiptsFor, if set, says who may have delivery receipts from us (see
	// SetReceiptPolicy).
	receiptsFor atomic.Pointer[func(bareJID string) bool]

	// evMu/evCond/evBuf/evClosed buffer events without bound, so the stream
	// reader never blocks on a slow Events() reader: it also delivers our
	// IQ responses, so blocking it would wedge the connection.
	// forwardEvents feeds the channel.
	evMu     sync.Mutex
	evCond   *sync.Cond
	evBuf    []Event
	evClosed bool

	// uploadWalk is held through uploadService, so callers at once share
	// one disco walk.
	uploadWalk sync.Mutex

	mu                    sync.Mutex
	err                   error        // set when serve() returns, e.g. on an unexpected disconnect
	uploadSvc             jid.JID      // cached result of uploadService's disco walk, once found
	uploadMax             int64        // the upload service's max-file-size, 0 if it gives none
	uploadSvcSet          bool         // true once uploadSvc has been resolved (even if disco found none — see uploadSvcErr)
	uploadSvcErr          error        // cached failure, so a server with no upload service doesn't get re-walked on every send
	uploadGetHosts        []string     // hosts of the download URLs our uploads got
	invisibleSupported    bool         // cached result of InvisibleSupported's disco#info check
	invisibleSupportedSet bool         // true once invisibleSupported has been resolved by a successful disco round trip
	invisible             bool         // the stream is invisible (XEP-0186), until it's made visible
	ownPhoto              *string      // our vCard photo's hash, "" for none, nil until fetched (XEP-0153)
	blocking              *bool        // whether the server has XEP-0191, nil until asked
	account               *accountInfo // what our bare JID advertises (disco#info), once asked; nil until then

	// discoMux answers incoming disco#info/disco#items queries (see disco.go)
	// - without it, contacts can't learn we support OMEMO at all.
	discoMux *mux.ServeMux

	// mamMu guards mamWaiters, the set of in-flight FetchArchive calls keyed
	// by their queryid — populated by handleStanza as MAM <result/> messages
	// stream in, ahead of the <iq> fin that FetchArchive is blocked on.
	mamMu      sync.Mutex
	mamWaiters map[string]mamWaiter

	// life ends with the stream (see bound); nil for a Client not from Dial.
	life    context.Context
	endLife context.CancelFunc

	// traffic counts what the connection under the stream carries (see
	// CheckAlive).
	traffic *traffic

	// via is the proxy everything goes through, nil for none.
	via *socks.Proxy

	// clockOffset is how far the server's clock is ahead of ours, in
	// nanoseconds (see Now).
	clockOffset atomic.Int64

	jingleState
	ibbState
	peerCaps
}

// bound is ctx, also ended when the stream does. mellium waits for an IQ's
// answer until its context ends, and a dead stream never brings one: with a
// context that doesn't end by itself, the caller would wait forever.
func (c *Client) bound(ctx context.Context) (context.Context, context.CancelFunc) {
	if c.life == nil {
		return ctx, func() {}
	}
	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(c.life, cancel)
	return ctx, func() {
		stop()
		cancel()
	}
}

// Proxy is the proxy the client goes through, nil for none.
func (c *Client) Proxy() *socks.Proxy { return c.via }

// Dial is Connect, then initial presence: available, no <show/>.
func Dial(ctx context.Context, address, password string, tlsConfig *tls.Config) (*Client, error) {
	c, err := Connect(ctx, address, password, tlsConfig, nil)
	if err != nil {
		return nil, err
	}
	if err := c.SetPresence(ctx, ""); err != nil {
		c.Close()
		return nil, fmt.Errorf("sending initial presence: %w", err)
	}
	return c, nil
}

// Connect connects and authenticates address with password and starts
// reading the stream, without sending presence: the caller fetches the
// roster first, then sends initial presence (RFC 6121 §2.2). A nil
// tlsConfig verifies against the system roots. Everything the client connects
// to is reached through via, if not nil.
func Connect(ctx context.Context, address, password string, tlsConfig *tls.Config, via *socks.Proxy) (*Client, error) {
	return connect(ctx, address, password, tlsConfig, via, nil)
}

// Reconnect is Connect after prev's stream broke, resuming it if the server
// still can (XEP-0198 §5; see Resumed).
func Reconnect(ctx context.Context, prev *Client, password string, tlsConfig *tls.Config, via *socks.Proxy) (*Client, error) {
	return connect(ctx, prev.JID.String(), password, tlsConfig, via, prev)
}

func connect(ctx context.Context, address, password string, tlsConfig *tls.Config, via *socks.Proxy, prev *Client) (*Client, error) {
	j, err := jid.Parse(address)
	if err != nil {
		return nil, fmt.Errorf("parsing jid %q: %w", address, err)
	}

	if tlsConfig == nil {
		tlsConfig = &tls.Config{ServerName: j.Domain().String()}
	}
	c := &Client{JID: j, via: via, events: make(chan Event, 32)}
	var prevSM *streamMgmt
	if prev != nil {
		prevSM = prev.sm
	}
	c.sm = newStreamMgmt(c.requestAck, prevSM)
	conn, traffic, err := dialStream(ctx, j, tlsConfig, via)
	if err != nil {
		return nil, fmt.Errorf("dialing %s: %w", j, err)
	}
	ctx, loggedIn := limitLogin(ctx, conn)
	features := []xmpp.StreamFeature{
		bindFeature(),
		resumeFeature(c.sm),
		xmpp.StartTLS(tlsConfig),
		xmpp.SASL("", password, sasl.ScramSha256Plus, sasl.ScramSha256, sasl.ScramSha1Plus, sasl.ScramSha1, sasl.Plain),
		roster.Versioning(),
		csiFeature,
		limitsFeature,
	}
	session, err := xmpp.NewSession(ctx, j.Domain(), j, conn, 0, xmpp.NewNegotiator(func(*xmpp.Session, *xmpp.StreamConfig) xmpp.StreamConfig {
		return xmpp.StreamConfig{Features: features, TeeIn: c.sm.inTee(), TeeOut: c.sm.outTee()}
	}))
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("dialing %s: %w", j, loggedIn(err))
	}
	c.session = session
	c.traffic = traffic
	c.life, c.endLife = context.WithCancel(context.Background())
	c.evCond = sync.NewCond(&c.evMu)
	// What the previous stream's server said it handled, now that there's
	// a queue to tell of it.
	if msgs := messagesIn(c.sm.takeHandledAtConnect()); len(msgs) > 0 {
		c.enqueue(MessagesHandledEvent{Messages: msgs})
	}
	c.discoMux = newDiscoMux(c.handleJingleIQ, c.handleIBB, c.handleRosterPush, c.handleBlockPush, c.handleServicesPush, c.handlePing)
	go c.serve()
	go c.forwardEvents()

	if prev != nil {
		c.inheritUploadService(prev)
	}
	if c.Resumed() {
		c.inheritStream(prev)
	} else {
		c.setUpStream(ctx)
	}
	if err := loggedIn(nil); err != nil {
		c.Kill()
		return nil, fmt.Errorf("dialing %s: %w", j, err)
	}
	return c, nil
}

// inheritStream takes over what the server kept of prev's stream, resumed.
func (c *Client) inheritStream(prev *Client) {
	c.clockOffset.Store(prev.clockOffset.Load())
	prev.csiMu.Lock()
	c.csiInactive = prev.csiInactive
	prev.csiMu.Unlock()
	prev.mu.Lock()
	c.invisible = prev.invisible
	prev.mu.Unlock()
	slog.Debug("stream resumed", "jid", c.JID.String())
}

// setUpStream sets up a new stream, each step best-effort.
func (c *Client) setUpStream(ctx context.Context) {
	if err := c.enableStreamMgmt(ctx); err != nil {
		slog.Debug("enabling stream management", "jid", c.JID.String(), "err", err)
	}

	// Before presence, so the offline messages it brings on are timed by it.
	// Without it, Now is the local clock.
	clockCtx, cancelClock := context.WithTimeout(ctx, clockQueryTimeout)
	if err := c.measureClock(clockCtx); err != nil {
		slog.Debug("reading server time", "jid", c.JID.String(), "err", err)
	} else if off := time.Duration(c.clockOffset.Load()); off != 0 {
		slog.Info("local clock differs from server", "jid", c.JID.String(), "server_ahead", off)
	}
	cancelClock()

	// Carbons (XEP-0280), so we get our other devices' messages too.
	if err := c.enableCarbons(ctx); err != nil {
		slog.Warn("enabling message carbons", "err", err)
	}
}

const carbonsNS = "urn:xmpp:carbons:2"

func (c *Client) enableCarbons(ctx context.Context) error {
	ctx, cancel := c.bound(ctx)
	defer cancel()
	iq := stanza.IQ{Type: stanza.SetIQ, ID: randomID()}
	rc, err := c.session.SendIQElement(ctx, xmlstream.Wrap(nil, xml.StartElement{Name: xml.Name{Space: carbonsNS, Local: "enable"}}), iq)
	if err != nil {
		return err
	}
	defer rc.Close()
	// The reply is handed over as it came, a refusal too.
	return iqReplyError(rc)
}

// SetPresence sets our <show/> ("" for online), with our caps as Dial does.
func (c *Client) SetPresence(ctx context.Context, show string) error {
	// Logged here rather than at the call sites so every route to a status
	// change is covered by one line: the user toggling it, the initial
	// presence on connect, and the restore after a reconnect.
	slog.Debug("advertising own presence", "jid", c.JID.String(), "show", showOrOnline(show))
	c.mu.Lock()
	invisible := c.invisible
	c.mu.Unlock()
	if invisible {
		if err := c.setVisibility(ctx, "visible", nil); err != nil {
			return fmt.Errorf("becoming visible: %w", err)
		}
	}
	children := []xml.TokenReader{discoCaps().TokenReader(), c.photoUpdate()}
	if show != "" {
		children = append(children, xmlstream.Wrap(
			xmlstream.Token(xml.CharData(show)),
			xml.StartElement{Name: xml.Name{Local: "show"}},
		))
	}
	return c.session.Send(ctx, stanza.Presence{Type: stanza.AvailablePresence}.Wrap(xmlstream.MultiReader(children...)))
}

// invisibleNS is XEP-0186's, the feature a server that has it advertises.
const invisibleNS = "urn:xmpp:invisible:1"

// InvisibleSupported reports whether the server offers XEP-0186 invisible
// presence, caching the answer.
func (c *Client) InvisibleSupported(ctx context.Context) bool {
	ctx, cancel := c.bound(ctx)
	defer cancel()
	c.mu.Lock()
	if c.invisibleSupportedSet {
		supported := c.invisibleSupported
		c.mu.Unlock()
		return supported
	}
	c.mu.Unlock()

	info, err := disco.GetInfo(ctx, "", c.JID.Domain(), c.session)
	if err != nil {
		// Cached as "no" too, so a silent server isn't waited on again; a
		// reconnect asks anew.
		slog.Debug("checking invisible presence support", "jid", c.JID.String(), "err", err)
		c.mu.Lock()
		c.invisibleSupported, c.invisibleSupportedSet = false, true
		c.mu.Unlock()
		return false
	}
	supported := false
	for _, f := range info.Features {
		if f.Var == invisibleNS {
			supported = true
			break
		}
	}

	c.mu.Lock()
	c.invisibleSupported, c.invisibleSupportedSet = supported, true
	c.mu.Unlock()
	return supported
}

// InvisibleSupportedCached is what InvisibleSupported knows, without a round
// trip; ok is false if not asked yet.
func (c *Client) InvisibleSupportedCached() (supported, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.invisibleSupported, c.invisibleSupportedSet
}

// SetInvisible makes the stream invisible (XEP-0186 §3.1): contacts see us
// offline until SetPresence. Before any presence was sent, the server is
// asked to probe contacts' presence for us, which we'd otherwise not see
// till they change it; later, we already have it. Only after
// InvisibleSupported.
func (c *Client) SetInvisible(ctx context.Context, initial bool) error {
	slog.Debug("going invisible", "jid", c.JID.String())
	probe := "false"
	if initial {
		probe = "true"
	}
	if err := c.setVisibility(ctx, "invisible", []xml.Attr{{Name: xml.Name{Local: "probe"}, Value: probe}}); err != nil {
		return err
	}
	c.mu.Lock()
	c.invisible = true
	c.mu.Unlock()
	return nil
}

// setVisibility sends XEP-0186's <invisible/> or <visible/> command.
func (c *Client) setVisibility(ctx context.Context, command string, attrs []xml.Attr) error {
	ctx, cancel := c.bound(ctx)
	defer cancel()
	if err := c.session.UnmarshalIQElement(ctx, visibilityCommand(command, attrs), stanza.IQ{Type: stanza.SetIQ}, nil); err != nil {
		return err
	}
	if command == "visible" {
		c.mu.Lock()
		c.invisible = false
		c.mu.Unlock()
	}
	return nil
}

func visibilityCommand(command string, attrs []xml.Attr) xml.TokenReader {
	return xmlstream.Wrap(nil, xml.StartElement{Name: xml.Name{Space: invisibleNS, Local: command}, Attr: attrs})
}

// showOrOnline renders an empty <show/> as "online" for logging, so a plain
// available presence doesn't read as a missing value.
func showOrOnline(show string) string {
	if show == "" {
		return "online"
	}
	return show
}

// serve reads the stream until it closes; IQ responses need it read.
func (c *Client) serve() {
	defer c.closeEventQueue()
	defer c.endLife()
	err := c.session.Serve(xmpp.HandlerFunc(func(t xmlstream.TokenReadEncoder, start *xml.StartElement) error {
		survivePanic(c.JID.String(), start.Name.Local, func() { c.handleStanza(t, start) })
		return nil
	}))
	c.mu.Lock()
	c.err = err
	c.mu.Unlock()
}

// survivePanic runs handle, logging a panic instead of letting it end the
// process: what anyone sends us is parsed here. mellium skips the rest of
// the element and answers an unanswered IQ itself, so the stream reads on.
func survivePanic(account, element string, handle func()) {
	defer func() {
		if r := recover(); r != nil {
			slog.Error("panic handling a stanza", "jid", account, "element", element, "panic", r, "stack", string(debug.Stack()))
		}
	}()
	handle()
}

// SetReceiptPolicy has delivery receipts (XEP-0184) and pings (XEP-0199)
// answered only for senders allow lets have them, by bare JID: both tell
// that we're online. Until it's set, all are.
func (c *Client) SetReceiptPolicy(allow func(bareJID string) bool) {
	c.receiptsFor.Store(&allow)
}

func (c *Client) receiptAllowed(from jid.JID) bool {
	allow := c.receiptsFor.Load()
	return allow == nil || (*allow)(from.Bare().String())
}

// enqueue buffers ev for forwardEvents. Never blocks, see Client.evBuf.
func (c *Client) enqueue(ev Event) {
	c.evMu.Lock()
	if c.evClosed {
		c.evMu.Unlock()
		return
	}
	c.evBuf = append(c.evBuf, ev)
	c.evMu.Unlock()
	c.evCond.Signal()
}

// closeEventQueue marks the queue closed; forwardEvents drains whatever's
// left and then closes c.events.
func (c *Client) closeEventQueue() {
	c.evMu.Lock()
	c.evClosed = true
	c.evMu.Unlock()
	c.evCond.Signal()
}

// forwardEvents is the only goroutine that ever sends on c.events, and so
// the only one that can ever block waiting for a slow or absent consumer -
// deliberately isolated from serve()'s stream-reading loop via evBuf.
func (c *Client) forwardEvents() {
	defer close(c.events)
	for {
		c.evMu.Lock()
		for len(c.evBuf) == 0 && !c.evClosed {
			c.evCond.Wait()
		}
		if len(c.evBuf) == 0 {
			c.evMu.Unlock()
			return
		}
		ev := c.evBuf[0]
		c.evBuf = c.evBuf[1:]
		c.evMu.Unlock()
		c.events <- ev
	}
}

// Close ends the session, closing Events, and marks it closed on purpose.
func (c *Client) Close() error {
	c.closed.Store(true)
	// Gracefully unavailable first (RFC 6121 §4.5.1): contacts and rooms
	// get it as sent, not one the server makes up. Best-effort: a stream
	// stuck that long is killed.
	stuck := time.AfterFunc(closePresenceTimeout, c.Kill)
	defer stuck.Stop()
	ctx := context.Background()
	if err := c.session.Send(ctx, stanza.Presence{Type: stanza.UnavailablePresence}.Wrap(nil)); err != nil {
		slog.Debug("sending unavailable presence before closing", "jid", c.JID.String(), "err", err)
	}
	if c.sm != nil {
		c.sendFinalAck(ctx)
	}
	if err := c.session.Close(); err != nil {
		return err
	}
	return c.session.Conn().Close()
}

// closePresenceTimeout bounds how long Close waits to send unavailable
// presence on a stream that may be stuck.
const closePresenceTimeout = 2 * time.Second

// Closed reports whether Close was called on this client (as opposed to the
// connection having dropped unexpectedly).
func (c *Client) Closed() bool {
	return c.closed.Load()
}

// Kill closes the connection like a drop would, not marked closed on purpose,
// for a connection known dead without a read error (half-open), so it's
// reconnected.
func (c *Client) Kill() {
	_ = c.session.Conn().Close()
}

// Err returns the error that ended the background serve loop, if any. Only
// meaningful after the Events channel has closed.
func (c *Client) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

// Contact is a single roster entry.
type Contact struct {
	JID          string
	Name         string
	Subscription string
	// Ask is true while a subscription request we sent is still waiting
	// for the contact's approval (the item's ask="subscribe").
	Ask bool
}

// RosterResult is the server's answer to a roster fetch.
type RosterResult struct {
	Contacts []Contact
	// Ver is the roster's version (RFC 6121 §2.6), "" if the server
	// keeps none.
	Ver string
	// Unchanged is set when the server sent no roster: the version asked
	// for is current, any changes since come as roster pushes.
	Unchanged bool
}

// RosterVersioned reports whether the server offers roster versioning
// (RFC 6121 §2.6.1).
func (c *Client) RosterVersioned() bool {
	_, ok := c.session.Feature(roster.NSFeatures)
	return ok
}

// FetchRoster fetches the account's contact list from the server: if it
// does roster versioning, only what changed since version ver ("" for all
// of it) - the changes come as pushes, and Unchanged is set. Decoded here
// rather than through mellium's roster.Fetch for the same reason as roster
// pushes (see rosterPushItem): its Item drops the ask attribute.
func (c *Client) FetchRoster(ctx context.Context, ver string) (RosterResult, error) {
	ctx, cancel := c.bound(ctx)
	defer cancel()
	var q rosterPushQuery
	start := xml.StartElement{Name: rosterQueryName}
	// Never without the server's say-so (§2.6.2).
	if c.RosterVersioned() {
		start.Attr = []xml.Attr{{Name: xml.Name{Local: "ver"}, Value: ver}}
	}
	if err := c.session.UnmarshalIQElement(ctx, xmlstream.Wrap(nil, start), stanza.IQ{Type: stanza.GetIQ}, &q); err != nil {
		return RosterResult{}, fmt.Errorf("fetching roster: %w", err)
	}
	// Not to be taken for an empty roster, a query without items (§2.6.3).
	if q.XMLName != rosterQueryName {
		return RosterResult{Ver: ver, Unchanged: true}, nil
	}
	contacts := make([]Contact, 0, len(q.Items))
	for _, item := range q.Items {
		j, err := jid.Parse(item.JID)
		if err != nil || item.JID == "" {
			continue
		}
		contacts = append(contacts, Contact{
			JID:          j.String(),
			Name:         item.Name,
			Subscription: subscriptionValue(item.Subscription, false),
			Ask:          item.Ask == "subscribe",
		})
	}
	return RosterResult{Contacts: contacts, Ver: q.Ver}, nil
}

// SetRosterName sets addr's roster name, "" to clear it (RFC 6121).
func (c *Client) SetRosterName(ctx context.Context, addr, name string) error {
	ctx, cancel := c.bound(ctx)
	defer cancel()
	j, err := jid.Parse(addr)
	if err != nil {
		return fmt.Errorf("parsing JID %q: %w", addr, err)
	}
	return roster.Set(ctx, c.session, roster.Item{JID: j.Bare(), Name: name})
}

// AddContact adds addr to the roster and sends a subscription request, per
// the usual RFC 6121 add-a-contact flow: a roster set followed by
// presence type="subscribe" so the peer's server prompts them to approve.
func (c *Client) AddContact(ctx context.Context, addr, name string) error {
	ctx, cancel := c.bound(ctx)
	defer cancel()
	j, err := jid.Parse(addr)
	if err != nil {
		return fmt.Errorf("parsing JID %q: %w", addr, err)
	}
	if err := roster.Set(ctx, c.session, roster.Item{JID: j.Bare(), Name: name}); err != nil {
		return fmt.Errorf("adding roster item: %w", err)
	}
	return c.session.Send(ctx, subscriptionPresence(stanza.SubscribePresence, j))
}

// DenySubscription turns down addr's request for our presence (RFC 6121
// §3.2), or takes back presence we granted them.
func (c *Client) DenySubscription(ctx context.Context, addr string) error {
	j, err := jid.Parse(addr)
	if err != nil {
		return fmt.Errorf("parsing JID %q: %w", addr, err)
	}
	return c.session.Send(ctx, subscriptionPresence(stanza.UnsubscribedPresence, j))
}

// ApproveSubscription responds to an inbound subscription request from addr,
// granting it permission to see our presence.
func (c *Client) ApproveSubscription(ctx context.Context, addr string) error {
	j, err := jid.Parse(addr)
	if err != nil {
		return fmt.Errorf("parsing JID %q: %w", addr, err)
	}
	return c.session.Send(ctx, subscriptionPresence(stanza.SubscribedPresence, j))
}

// Ping pings our server (XEP-0199) and waits for its answer.
func (c *Client) Ping(ctx context.Context) error {
	ctx, cancel := c.bound(ctx)
	defer cancel()
	return ping.Send(ctx, c.session, jid.JID{})
}

// DeviceName is the client name fullJID advertises (XEP-0030, through its
// caps: see entityInfo), "" if none.
func (c *Client) DeviceName(ctx context.Context, fullJID string) (string, error) {
	ctx, cancel := c.bound(ctx)
	defer cancel()
	j, err := jid.Parse(fullJID)
	if err != nil {
		return "", fmt.Errorf("parsing JID %q: %w", fullJID, err)
	}
	info, err := c.entityInfo(ctx, j)
	if err != nil {
		return "", err
	}
	for _, id := range info.Identity {
		if id.Category == "client" && id.Name != "" {
			return id.Name, nil
		}
	}
	return "", nil
}

// Features lists what the entity fullJID says it supports (XEP-0030
// disco#info, through its caps: see entityInfo).
func (c *Client) Features(ctx context.Context, fullJID string) ([]string, error) {
	ctx, cancel := c.bound(ctx)
	defer cancel()
	j, err := jid.Parse(fullJID)
	if err != nil {
		return nil, fmt.Errorf("parsing JID %q: %w", fullJID, err)
	}
	info, err := c.entityInfo(ctx, j)
	if err != nil {
		return nil, err
	}
	features := make([]string, 0, len(info.Features))
	for _, f := range info.Features {
		features = append(features, f.Var)
	}
	return features, nil
}

// ResubscribeContact asks addr for their presence again, roster untouched.
func (c *Client) ResubscribeContact(ctx context.Context, addr string) error {
	j, err := jid.Parse(addr)
	if err != nil {
		return fmt.Errorf("parsing JID %q: %w", addr, err)
	}
	return c.session.Send(ctx, subscriptionPresence(stanza.SubscribePresence, j))
}

// RemoveContact removes addr from the roster and cancels both directions of
// the subscription, which the removal alone wouldn't.
func (c *Client) RemoveContact(ctx context.Context, addr string) error {
	ctx, cancel := c.bound(ctx)
	defer cancel()
	j, err := jid.Parse(addr)
	if err != nil {
		return fmt.Errorf("parsing JID %q: %w", addr, err)
	}
	if err := c.session.Send(ctx, subscriptionPresence(stanza.UnsubscribePresence, j)); err != nil {
		return fmt.Errorf("sending unsubscribe: %w", err)
	}
	if err := c.session.Send(ctx, subscriptionPresence(stanza.UnsubscribedPresence, j)); err != nil {
		return fmt.Errorf("sending unsubscribed: %w", err)
	}
	return roster.Delete(ctx, c.session, j.Bare())
}

// subscriptionPresence is a presence of subscription type typ to j's bare
// JID, with an id for tracking it (RFC 6121 §3.1.1, §3.1.4): never the id
// of the request it answers.
func subscriptionPresence(typ stanza.PresenceType, j jid.JID) xml.TokenReader {
	return stanza.Presence{Type: typ, To: j.Bare(), ID: randomID()}.Wrap(nil)
}

// FullJID is the address the server bound the stream to, resource and all.
func (c *Client) FullJID() string { return c.session.LocalAddr().String() }

// Ended reports whether the stream has ended, by whatever cause.
func (c *Client) Ended() bool {
	select {
	case <-c.Done():
		return true
	default:
		return false
	}
}

// Done is closed once the stream has ended.
func (c *Client) Done() <-chan struct{} {
	if c.life == nil {
		return nil
	}
	return c.life.Done()
}
