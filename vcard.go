package main

import (
	"context"
	"fmt"
	"time"

	"github.com/jim-ww/kage/ui"
	"mellium.im/xmpp/jid"
)

// vcardTimeout bounds fetching a contact's vCard for their info screen.
const vcardTimeout = 10 * time.Second

// ContactVCard fetches peer's vCard (XEP-0054).
func (a *adapter) ContactVCard(accountIdx int, peer string) (ui.VCardMsg, error) {
	_, client, err := a.online(accountIdx)
	if err != nil {
		return ui.VCardMsg{}, err
	}
	j, err := jid.Parse(peer)
	if err != nil {
		return ui.VCardMsg{}, fmt.Errorf("%q isn't an address", peer)
	}
	ctx, cancel := context.WithTimeout(context.Background(), vcardTimeout)
	defer cancel()
	card, err := client.FetchVCard(ctx, j)
	if err != nil {
		return ui.VCardMsg{}, err
	}
	return ui.VCardMsg{AccountIdx: accountIdx, JID: peer, Card: ui.VCard(card)}, nil
}

// SaveVCard changes the account's own vCard (see xmpp.Client.UpdateVCard).
func (a *adapter) SaveVCard(accountIdx int, changes map[string]string) error {
	_, client, err := a.online(accountIdx)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), vcardTimeout)
	defer cancel()
	return client.UpdateVCard(ctx, changes)
}
