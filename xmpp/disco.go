package xmpp

import (
	_ "crypto/sha1" // registers SHA-1 so crypto.SHA1.HashFunc().New() works, per XEP-0115's mandated hash
	"encoding/xml"

	"mellium.im/xmlstream"
	"mellium.im/xmpp/crypto"
	"mellium.im/xmpp/disco"
	"mellium.im/xmpp/disco/info"
	"mellium.im/xmpp/mux"
	"mellium.im/xmpp/stanza"
)

// discoCapsNode identifies kage for XEP-0115 entity capabilities. It doesn't
// need to resolve to anything; it just needs to be a stable string unique to
// this client so the "node" half of the caps hash (node#ver) is meaningful.
const discoCapsNode = "https://github.com/jim-ww/kage"

// discoFeatures/discoIdentity are what kage advertises via XEP-0030 (Service
// Discovery) about itself. Without this, other clients have no way to learn
// we support OMEMO at all: entity capabilities (XEP-0115) and any direct
// disco#info query both depend on the responder actually answering, and
// before this file existed nothing did - incoming <iq/> queries got no
// mux at all, so disco#info requests for our JID silently went unanswered.
// The "...+notify" feature strings are also what tells a PEP publisher's own
// contacts to auto-subscribe to that node (device-list updates in
// particular), per XEP-0163.
var discoFeatures = append(featureList{
	"http://jabber.org/protocol/disco#info",
	"http://jabber.org/protocol/disco#items",
	"http://jabber.org/protocol/caps",
	"urn:xmpp:ping",
	"urn:xmpp:omemo:2:devices+notify",
	"eu.siacs.conversations.axolotl.devicelist+notify",
	"urn:xmpp:openpgp:0:public-keys+notify",
	OpenPGPIMFeature,
	"urn:xmpp:eme:0",
	"urn:xmpp:avatar:metadata+notify",
	"http://jabber.org/protocol/chatstates",
	receiptsNS,
	"urn:xmpp:message-correct:0",
	retractNS,
	"urn:xmpp:reactions:0",
	"urn:xmpp:reply:0",
	"urn:xmpp:fallback:0",
	"jabber:x:oob",
	stylingNS,
	"urn:xmpp:jingle:1",
	"urn:xmpp:jingle:apps:rtp:1",
	"urn:xmpp:jingle:apps:rtp:audio",
	"urn:xmpp:jingle:apps:rtp:video",
	"urn:xmpp:jingle:apps:dtls:0",
	"urn:xmpp:jingle:apps:rtp:ssma:0",
	"urn:xmpp:jingle:apps:rtp:rtcp-fb:0",
	"urn:xmpp:jingle:apps:rtp:rtp-hdrext:0",
	"urn:xmpp:jingle:transports:ice-udp:1",
	"urn:xmpp:jingle:apps:grouping:0",
	"urn:ietf:rfc:5888",
	"urn:xmpp:jingle-message:0",
	jingleFTNS,
	jingleIBBNS,
	dtlsSCTPNS,
	jetNS,
	jetOmemoNS,
	ibbNS,
	"http://jabber.org/protocol/muc",
	"jabber:x:conference",
	"urn:xmpp:bookmarks:1+notify",
}, HashFeatures()...)

var discoIdentity = identityList{
	{Category: "client", Type: "pc", Name: "kage"},
}

type featureList []string

type identityList []info.Identity

// newDiscoMux builds the ServeMux that answers incoming disco#info/disco#items
// queries (handleDisco) and, via mux's default fallback, replies with a
// service-unavailable error to any other IQ we don't handle.
//
// jingle, ibb, rosterPush, blockPush, servicesPush and ping are the client's own
// handlers for incoming XEP-0166 <jingle/>, XEP-0047 bytestream, RFC 6121 roster-push, XEP-0191
// blocklist push, XEP-0215 services push and XEP-0199 ping IQs (passed in rather than
// looked up, since the mux is built as part of constructing the Client that
// owns it).
func newDiscoMux(jingle, ibb, rosterPush, blockPush, servicesPush, ping mux.IQHandlerFunc) *mux.ServeMux {
	return mux.New("jabber:client",
		mux.IQFunc(stanza.GetIQ, xml.Name{Space: disco.NSInfo, Local: "query"}, handleDisco),
		mux.IQFunc(stanza.GetIQ, xml.Name{Space: disco.NSItems, Local: "query"}, handleDisco),
		mux.IQFunc(stanza.SetIQ, jingleIQName, jingle),
		mux.IQFunc(stanza.SetIQ, ibbOpenName, ibb),
		mux.IQFunc(stanza.SetIQ, ibbDataName, ibb),
		mux.IQFunc(stanza.SetIQ, ibbCloseName, ibb),
		mux.IQFunc(stanza.SetIQ, rosterQueryName, rosterPush),
		mux.IQFunc(stanza.SetIQ, blockName, blockPush),
		mux.IQFunc(stanza.SetIQ, unblockName, blockPush),
		mux.IQFunc(stanza.SetIQ, servicesName, servicesPush),
		mux.IQFunc(stanza.GetIQ, pingName, ping),
	)
}

// handleDisco answers disco#info and disco#items about us (XEP-0030): our
// identity and features, with no node or our caps node (XEP-0115 §6.2),
// and no items. A node we don't have gets item-not-found (§3.2, §4.2).
func handleDisco(iq stanza.IQ, t xmlstream.TokenReadEncoder, start *xml.StartElement) error {
	var node string
	for _, a := range start.Attr {
		if a.Name.Local == "node" {
			node = a.Value
		}
	}
	var reply xml.TokenReader
	switch {
	case start.Name.Space == disco.NSInfo && (node == "" || node == discoCapsNode+"#"+discoCaps().Ver):
		reply = iq.Result(disco.Info{
			InfoQuery: disco.InfoQuery{Node: node},
			Identity:  []info.Identity(discoIdentity),
			Features:  discoFeatures.asFeatures(),
		}.TokenReader())
	case start.Name.Space == disco.NSItems && node == "":
		reply = iq.Result(xmlstream.Wrap(nil, xml.StartElement{Name: xml.Name{Space: disco.NSItems, Local: "query"}}))
	default:
		reply = iq.Error(stanza.Error{Type: stanza.Cancel, Condition: stanza.ItemNotFound})
	}
	_, err := xmlstream.Copy(t, reply)
	return err
}

// discoCaps computes this client's XEP-0115 entity capabilities element, to
// be included in our outgoing presence. Without this, contacts have no
// signal that we support anything beyond plain messaging - disco#info to a
// bare JID is answered by the server itself (see Info's doc comment), not
// forwarded to us, so entity caps carried in presence are the only way a
// contact's client learns what a specific resource (us) supports and knows
// to go query it.
func discoCaps() disco.Caps {
	info := disco.Info{
		Features: []info.Feature(discoFeatures.asFeatures()),
		Identity: []info.Identity(discoIdentity),
	}
	return disco.Caps{
		Hash: crypto.SHA1,
		Node: discoCapsNode,
		Ver:  info.Hash(crypto.SHA1.HashFunc().New()),
	}
}

func (fl featureList) asFeatures() []info.Feature {
	out := make([]info.Feature, len(fl))
	for i, v := range fl {
		out[i] = info.Feature{Var: v}
	}
	return out
}
