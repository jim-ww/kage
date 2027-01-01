package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"encoding/pem"
	"encoding/xml"
	"fmt"
	"io"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	fakeDomain = "kage.test"
	fakeUser   = "alice@" + fakeDomain
)

// fakeStanza is one top-level element a client sent.
type fakeStanza struct {
	XMLName xml.Name
	To      string `xml:"to,attr"`
	Type    string `xml:"type,attr"`
	ID      string `xml:"id,attr"`
	H       uint32 `xml:"h,attr"`
	Inner   string `xml:",innerxml"`
}

// fakeServer is an XMPP server for fakeUser, found and spoken to as any real
// one is, whose answers a test decides: what a real one can't be made to do,
// such as leaving a request unanswered.
type fakeServer struct {
	// roster is the items of its answer to a roster request.
	roster string
	// managed offers stream management (XEP-0198), resumption included.
	managed bool
	// answer is asked first about each IQ, on its own goroutine: the reply,
	// "" for none, and whether it's what to do.
	answer func(iq fakeStanza) (reply string, ok bool)

	messages chan fakeStanza // the <message/>s received

	mu       sync.Mutex
	silentAt string   // the step (see goesSilent) at which a connection goes silent, once
	silent   bool     // one has
	refuse   int      // connections still to be dropped at once
	conn     net.Conn // the latest, nil once dropped
	online   net.Conn // conn, once its stream takes stanzas
	handled  uint32
	counting bool
	deaf     bool     // stanzas are neither counted nor, if a ping, answered
	statuses []string // what each presence sent or XEP-0186 command says
	jingle   []string // the Jingle IQs received
	refusals []string // the error answers to its IQs
	// register offers registration, answering each of its IQs: "" drops the
	// connection.
	register func(iq fakeStanza) string
}

func (srv *fakeServer) setRegister(register func(iq fakeStanza) string) {
	srv.mu.Lock()
	defer srv.mu.Unlock()
	srv.register = register
}

// setDeaf has the server take what's sent without confirming it, as a
// connection that's dead but not known to be does.
func (srv *fakeServer) setDeaf(deaf bool) {
	srv.mu.Lock()
	defer srv.mu.Unlock()
	srv.deaf = deaf
}

// toldStatuses are the statuses received so far: a <show/>, "online" for
// none, "invisible" or a presence's type, after the address of a directed one.
func (srv *fakeServer) toldStatuses() []string {
	srv.mu.Lock()
	defer srv.mu.Unlock()
	return slices.Clone(srv.statuses)
}

// noteStatus records the status st tells, if any. srv.mu is held.
func (srv *fakeServer) noteStatus(st fakeStanza) {
	status := "online"
	switch {
	case strings.Contains(st.Inner, "urn:xmpp:invisible:1"):
		_, status, _ = strings.Cut(st.Inner, "<")
		status, _, _ = strings.Cut(status, " ")
	case st.XMLName.Local != "presence":
		return
	case st.Type != "":
		status = st.Type
	default:
		if _, show, ok := strings.Cut(st.Inner, "<show>"); ok {
			status, _, _ = strings.Cut(show, "<")
		}
	}
	srv.statuses = append(srv.statuses, strings.TrimSpace(st.To+" "+status))
}

// fakeCert is what every fakeServer shows, trusted by the test process.
var fakeCert tls.Certificate

// TestMain has the process trust fakeCert: the system's roots are read once,
// at the first connection of any test.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "kage-test")
	if err != nil {
		panic(err)
	}
	if fakeCert, err = makeFakeCert(filepath.Join(dir, "roots.pem")); err != nil {
		panic(err)
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

func makeFakeCert(roots string) (tls.Certificate, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), DNSNames: []string{fakeDomain},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return tls.Certificate{}, err
	}
	if err := os.WriteFile(roots, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		return tls.Certificate{}, err
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, os.Setenv("SSL_CERT_FILE", roots)
}

func startFakeServer(t *testing.T) *fakeServer {
	t.Helper()
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{
		Certificates: []tls.Certificate{fakeCert},
		NextProtos:   []string{"xmpp-client"},
	})
	if err != nil {
		t.Fatal(err)
	}
	srv := &fakeServer{messages: make(chan fakeStanza, 100)}
	resolver := net.DefaultResolver
	net.DefaultResolver = fakeDNS(uint16(ln.Addr().(*net.TCPAddr).Port))
	t.Cleanup(func() {
		ln.Close()
		srv.drop()
		net.DefaultResolver = resolver
	})
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go srv.serve(conn)
		}
	}()
	return srv
}

// fakeDNS answers that any domain's direct TLS service is on port of this
// machine, and that it has no other.
func fakeDNS(port uint16) *net.Resolver {
	return &net.Resolver{PreferGo: true, Dial: func(context.Context, string, string) (net.Conn, error) {
		client, server := net.Pipe()
		go func() {
			defer server.Close()
			for {
				var size [2]byte
				if _, err := io.ReadFull(server, size[:]); err != nil {
					return
				}
				q := make([]byte, binary.BigEndian.Uint16(size[:]))
				if _, err := io.ReadFull(server, q); err != nil {
					return
				}
				reply := fakeDNSReply(q, port)
				if _, err := server.Write(append(binary.BigEndian.AppendUint16(nil, uint16(len(reply))), reply...)); err != nil {
					return
				}
			}
		}()
		return client, nil
	}}
}

func fakeDNSReply(q []byte, port uint16) []byte {
	const typeA, typeSRV = 1, 33
	end := 12
	var labels []string
	for q[end] != 0 {
		n := int(q[end])
		labels = append(labels, string(q[end+1:end+1+n]))
		end += 1 + n
	}
	end += 5 // the root label, the type and the class
	qtype := binary.BigEndian.Uint16(q[end-4:])

	var data []byte
	flags := uint16(0x8180)
	switch {
	case qtype == typeSRV && labels[0] == "_xmpps-client":
		data = binary.BigEndian.AppendUint16([]byte{0, 0, 0, 0}, port)
		data = append(data, "\x04xmpp\x04kage\x04test\x00"...)
	case qtype == typeSRV:
		flags |= 3 // no such name
	case qtype == typeA:
		data = []byte{127, 0, 0, 1}
	}
	r := append([]byte{}, q[:2]...)
	r = binary.BigEndian.AppendUint16(r, flags)
	r = append(r, 0, 1, 0, 0, 0, 0, 0, 0)
	r = append(r, q[12:end]...)
	if data == nil {
		return r
	}
	r[7] = 1
	r = append(r, 0xc0, 12)
	r = binary.BigEndian.AppendUint16(r, qtype)
	r = append(r, 0, 1, 0, 0, 0, 0)
	r = binary.BigEndian.AppendUint16(r, uint16(len(data)))
	return append(r, data...)
}

// drop breaks the connection there is, with no goodbye.
func (srv *fakeServer) drop() {
	srv.mu.Lock()
	defer srv.mu.Unlock()
	if srv.conn != nil {
		srv.conn.Close()
		srv.conn = nil
	}
}

func (srv *fakeServer) isOnline() bool {
	srv.mu.Lock()
	defer srv.mu.Unlock()
	return srv.conn != nil && srv.online == srv.conn
}

func (srv *fakeServer) setOnline(conn net.Conn) {
	srv.mu.Lock()
	defer srv.mu.Unlock()
	srv.online = conn
}

// refuseNext drops the next n connections as they come.
func (srv *fakeServer) refuseNext(n int) {
	srv.mu.Lock()
	defer srv.mu.Unlock()
	srv.refuse = n
}

// push sends raw on the stream there is.
func (srv *fakeServer) push(raw string) {
	srv.mu.Lock()
	defer srv.mu.Unlock()
	if srv.conn != nil {
		_, _ = io.WriteString(srv.conn, raw)
	}
}

// goesSilent has conn say nothing more, though all it's sent is taken, if
// step contains silentAt; it returns once the client gives up. Only the
// first connection to get there does.
func (srv *fakeServer) goesSilent(conn net.Conn, step string) bool {
	srv.mu.Lock()
	silent := srv.silentAt != "" && strings.Contains(step, srv.silentAt)
	if silent {
		srv.silentAt, srv.silent, srv.conn = "", true, nil
	}
	srv.mu.Unlock()
	if silent {
		// Under TLS, so its handshake isn't answered either.
		_, _ = io.Copy(io.Discard, conn.(*tls.Conn).NetConn())
	}
	return silent
}

func (srv *fakeServer) setSilentAt(step string) {
	srv.mu.Lock()
	defer srv.mu.Unlock()
	srv.silentAt = step
}

func (srv *fakeServer) wentSilent() bool {
	srv.mu.Lock()
	defer srv.mu.Unlock()
	return srv.silent
}

func (srv *fakeServer) serve(conn net.Conn) {
	defer conn.Close()
	srv.mu.Lock()
	if srv.refuse > 0 {
		srv.refuse--
		srv.mu.Unlock()
		return
	}
	srv.conn, srv.counting = conn, false
	register := srv.register
	srv.mu.Unlock()
	if srv.goesSilent(conn, "TLS handshake") {
		return
	}

	const header = `<?xml version='1.0'?><stream:stream id='s' from='` + fakeDomain + `' version='1.0' xmlns='jabber:client' xmlns:stream='http://etherx.jabber.org/streams'><stream:features>`
	registering := ""
	if register != nil {
		registering = `<register xmlns='http://jabber.org/features/iq-register'/>`
	}
	d := xml.NewDecoder(conn)
	if !nextStream(d) || srv.goesSilent(conn, "stream start") {
		return
	}
	srv.push(header + `<mechanisms xmlns='urn:ietf:params:xml:ns:xmpp-sasl'><mechanism>PLAIN</mechanism></mechanisms>` + registering + `</stream:features>`)
	st, ok := nextStanza(d)
	for ok && st.XMLName.Local == "iq" && register != nil {
		reply := register(st)
		if reply == "" {
			return
		}
		srv.push(reply)
		st, ok = nextStanza(d)
	}
	if !ok || srv.goesSilent(conn, "authentication") {
		return
	}
	srv.push(`<success xmlns='urn:ietf:params:xml:ns:xmpp-sasl'/>`)
	d = xml.NewDecoder(conn)
	if !nextStream(d) {
		return
	}
	features := `<bind xmlns='urn:ietf:params:xml:ns:xmpp-bind'/>`
	if srv.managed {
		features += `<sm xmlns='urn:xmpp:sm:3'/>`
	}
	srv.push(header + features + `</stream:features>`)

	for {
		st, ok = nextStanza(d)
		if !ok || srv.goesSilent(conn, st.Inner) {
			return
		}
		srv.handle(conn, st)
	}
}

func (srv *fakeServer) handle(conn net.Conn, st fakeStanza) {
	const sm = `xmlns='urn:xmpp:sm:3'`
	srv.mu.Lock()
	switch st.XMLName.Local {
	case "message", "presence", "iq":
		srv.noteStatus(st)
		if st.Type == "set" && strings.HasPrefix(st.Inner, "<jingle ") {
			srv.jingle = append(srv.jingle, st.Inner)
		}
		if st.XMLName.Local == "iq" && st.Type == "error" {
			srv.refusals = append(srv.refusals, st.Inner)
		}
		if srv.counting && !srv.deaf {
			srv.handled++
		}
	case "enable":
		srv.handled, srv.counting = 0, true
	case "resume":
		srv.counting = true
	}
	handled, deaf := srv.handled, srv.deaf
	srv.mu.Unlock()

	switch st.XMLName.Local {
	case "enable":
		srv.push(`<enabled ` + sm + ` id='smid' resume='true'/>`)
	case "resume":
		srv.push(fmt.Sprintf(`<resumed %s previd='smid' h='%d'/>`, sm, handled))
		srv.setOnline(conn)
	case "r":
		srv.push(fmt.Sprintf(`<a %s h='%d'/>`, sm, handled))
	case "message":
		srv.messages <- st
	case "presence":
		if st.To == "" && st.Type == "" {
			srv.setOnline(conn)
		}
		if strings.Contains(st.Inner, "http://jabber.org/protocol/muc") && st.Type == "" {
			srv.push(`<presence from='` + st.To + `' to='` + fakeUser + `/kage'><x xmlns='http://jabber.org/protocol/muc#user'>` +
				`<item affiliation='member' role='participant'/><status code='110'/></x></presence>`)
		}
	case "iq":
		if deaf && strings.Contains(st.Inner, "urn:xmpp:ping") {
			return
		}
		if strings.HasPrefix(st.Inner, "<invisible ") {
			srv.setOnline(conn)
		}
		if st.Type == "get" || st.Type == "set" {
			go srv.answerIQ(st)
		}
	}
}

func (srv *fakeServer) answerIQ(st fakeStanza) {
	if srv.answer != nil {
		if reply, ok := srv.answer(st); ok {
			srv.push(reply)
			return
		}
	}
	switch {
	case strings.Contains(st.Inner, "urn:ietf:params:xml:ns:xmpp-bind"):
		srv.push(st.result(`<bind xmlns='urn:ietf:params:xml:ns:xmpp-bind'><jid>` + fakeUser + `/kage</jid></bind>`))
	case strings.Contains(st.Inner, "jabber:iq:roster"):
		srv.push(st.result(`<query xmlns='jabber:iq:roster'>` + srv.roster + `</query>`))
	case st.Type == "set", strings.Contains(st.Inner, "urn:xmpp:ping"):
		srv.push(st.result(""))
	default:
		srv.push(st.fail("item-not-found"))
	}
}

func (st fakeStanza) result(inner string) string {
	return st.reply("result", inner)
}

func (st fakeStanza) fail(condition string) string {
	return st.reply("error", `<error type='cancel'><`+condition+` xmlns='urn:ietf:params:xml:ns:xmpp-stanzas'/></error>`)
}

func (st fakeStanza) reply(typ, inner string) string {
	from := ""
	if st.To != "" {
		from = ` from='` + st.To + `'`
	}
	return `<iq type='` + typ + `' id='` + st.ID + `'` + from + `>` + inner + `</iq>`
}

// nextStream reads up to and with a stream's opening tag.
func nextStream(d *xml.Decoder) bool {
	for {
		tok, err := d.Token()
		if err != nil {
			return false
		}
		if _, ok := tok.(xml.StartElement); ok {
			return true
		}
	}
}

func nextStanza(d *xml.Decoder) (fakeStanza, bool) {
	for {
		tok, err := d.Token()
		if err != nil {
			return fakeStanza{}, false
		}
		if _, ended := tok.(xml.EndElement); ended {
			return fakeStanza{}, false // the stream: nothing after it counts
		}
		start, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		var st fakeStanza
		return st, d.DecodeElement(&st, &start) == nil
	}
}
