package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/jim-ww/kage/storage"
)

// resealStored brings what is stored under the target key generation:
// sealed under it, or in the clear for target 0. It runs, once, the
// migration sealing the attachment URLs and quotes left in the clear
// (sealExtrasOnce), reseals in batches, each its own transaction, so a run
// cut short picks up where it stopped, and drops the data keys nothing is
// under any more.
//
// Text written meanwhile is sealed under the target already, and a row
// changed since it was read is left for the next pass: passes repeat until
// one finds nothing more to move. A row its key doesn't open is left where
// it is, with its key.
func resealStored(ctx context.Context, q *storage.Queries, keys *storeKeys) error {
	if len(keys.all()) == 0 {
		// Nothing can be opened or sealed.
		return nil
	}
	if err := sealExtrasOnce(ctx, q, keys); err != nil {
		return fmt.Errorf("sealing attachment URLs and quotes: %w", err)
	}
	var moved, unopened int64
	for {
		pass, err := resealPass(ctx, q, keys)
		if err != nil {
			return err
		}
		moved += pass.moved
		unopened = pass.unopened
		if pass.moved == 0 && pass.changed == 0 {
			break
		}
	}
	if moved > 0 {
		slog.Info("resealed stored text under the current storage key", "count", moved, "target", keys.targetGen())
	}
	if unopened > 0 {
		slog.Warn("stored text its key doesn't open is left as it is", "count", unopened)
	}
	return dropUnusedStorageKeys(ctx, q, keys)
}

type resealCount struct {
	moved    int64 // rows rewritten under the target
	changed  int64 // rows changed since they were read, for another pass
	unopened int64 // rows their key doesn't open
}

// resealed is how many rows resealing has moved since the daemon started:
// its progress.
var resealed atomic.Int64

// add counts b, a batch committed.
func (c *resealCount) add(b resealCount) {
	c.moved += b.moved
	c.changed += b.changed
	c.unopened += b.unopened
	resealed.Add(b.moved)
}

// resealPass reseals, once over, every row under a generation other than the
// target that there's a key for (or in the clear, for a target there's one
// for).
func resealPass(ctx context.Context, q *storage.Queries, keys *storeKeys) (resealCount, error) {
	var c resealCount
	target := keys.targetGen()
	from := slices.Sorted(maps.Keys(keys.all()))
	if target != 0 {
		from = append([]int64{0}, from...)
	}
	for _, gen := range from {
		if gen == target {
			continue
		}
		if err := resealMessages(ctx, q, keys, gen, &c); err != nil {
			return c, err
		}
		if err := resealOmemoPreKeys(ctx, q, keys, gen, &c); err != nil {
			return c, err
		}
		if err := resealOmemoSessions(ctx, q, keys, gen, &c); err != nil {
			return c, err
		}
	}
	var batch resealCount
	err := sealBatch(ctx, q, func(tx *storage.Queries) error {
		if err := resealQueuedAndDrafts(ctx, tx, keys, &batch); err != nil {
			return err
		}
		return resealOmemoIdentities(ctx, tx, keys, &batch)
	})
	if err == nil {
		c.add(batch)
	}
	return c, err
}

// reseal is t, under gen, opened and sealed under target; ok false if gen's
// key doesn't open it.
func reseal(keys *storeKeys, t storedText, target int64) (out storedText, ok bool, err error) {
	open, err := keys.openText(t)
	if err != nil {
		if errors.Is(err, errNoStorageKey) {
			return t, false, err
		}
		return t, false, nil
	}
	out, err = keys.sealTextUnder(target, open)
	return out, err == nil, err
}

// resealSecret is an OMEMO secret, under gen, opened and sealed under
// target; ok false if gen's key doesn't open it.
func resealSecret(keys *storeKeys, sealed []byte, gen, target int64) (out []byte, ok bool, err error) {
	plain, err := keys.open(gen, string(sealed))
	if err != nil {
		if errors.Is(err, errNoStorageKey) {
			return nil, false, err
		}
		return nil, false, nil
	}
	resealed, err := keys.sealUnder(target, plain)
	return []byte(resealed), err == nil, err
}

// resealMessages reseals the messages under gen in batches, each under the
// target as it is when the batch starts: one switched meanwhile is picked up
// by the next pass.
func resealMessages(ctx context.Context, q *storage.Queries, keys *storeKeys, gen int64, c *resealCount) error {
	var after int64
	for {
		var n int
		var batch resealCount
		err := sealBatch(ctx, q, func(tx *storage.Queries) error {
			target := keys.targetGen()
			if keys.key(gen) == nil && gen != 0 {
				return nil // dropped meanwhile: nothing is under it
			}
			rows, err := tx.ListMessageTextsUnderGenAfter(ctx, storage.ListMessageTextsUnderGenAfterParams{KeyGen: gen, AfterID: after, BatchSize: sealBatchSize})
			if err != nil {
				return err
			}
			n = len(rows)
			for _, m := range rows {
				after = m.ID
				text, ok, err := reseal(keys, storedText{body: m.Body, attachments: m.Ooburls, quote: m.Replyquotepreview, gen: gen}, target)
				if err != nil {
					return fmt.Errorf("resealing message %d: %w", m.ID, err)
				}
				if !ok {
					batch.unopened++
					continue
				}
				written, err := tx.SetMessageTextIfUnchanged(ctx, storage.SetMessageTextIfUnchangedParams{
					ID: m.ID, KeyGen: target, Body: text.body, OobUrls: text.attachments, ReplyQuotePreview: text.quote,
					OldKeyGen: gen, OldBody: m.Body, OldOobUrls: m.Ooburls, OldReplyQuotePreview: m.Replyquotepreview,
				})
				if err != nil {
					return err
				}
				batch.moved += written
				batch.changed += 1 - written
			}
			return nil
		})
		if err != nil {
			return err
		}
		c.add(batch)
		if n < sealBatchSize {
			return nil
		}
	}
}

// resealQueuedAndDrafts reseals every queued send and draft not under the
// target: a handful, at once.
func resealQueuedAndDrafts(ctx context.Context, tx *storage.Queries, keys *storeKeys, c *resealCount) error {
	target := keys.targetGen()
	canOpen := func(gen int64) bool { return gen == 0 || keys.key(gen) != nil }

	queued, err := tx.ListOutboxTextsNotUnderGen(ctx, target)
	if err != nil {
		return err
	}
	for _, o := range queued {
		if !canOpen(o.Keygen) {
			continue
		}
		text, ok, err := reseal(keys, storedText{body: sql.NullString{String: o.Body, Valid: true}, attachments: o.Ooburls, quote: o.Quotedbody, gen: o.Keygen}, target)
		if err != nil {
			return fmt.Errorf("resealing queued message %d: %w", o.ID, err)
		}
		if !ok {
			c.unopened++
			continue
		}
		written, err := tx.SetOutboxTextIfUnchanged(ctx, storage.SetOutboxTextIfUnchangedParams{
			ID: o.ID, KeyGen: target, Body: text.body.String, OobUrls: text.attachments, QuotedBody: text.quote,
			OldKeyGen: o.Keygen, OldBody: o.Body, OldOobUrls: o.Ooburls, OldQuotedBody: o.Quotedbody,
		})
		if err != nil {
			return err
		}
		c.moved += written
		c.changed += 1 - written
	}

	drafts, err := tx.ListChatDraftsNotUnderGen(ctx, target)
	if err != nil {
		return err
	}
	for _, d := range drafts {
		if !canOpen(d.Keygen) {
			continue
		}
		text, ok, err := reseal(keys, storedText{body: sql.NullString{String: d.Body, Valid: true}, gen: d.Keygen}, target)
		if err != nil {
			return fmt.Errorf("resealing the draft for %s: %w", d.Rosterjid, err)
		}
		if !ok {
			c.unopened++
			continue
		}
		written, err := tx.SetChatDraftIfUnchanged(ctx, storage.SetChatDraftIfUnchangedParams{
			AccountJid: d.Accountjid, RosterJid: d.Rosterjid, KeyGen: target, Body: text.body.String,
			OldKeyGen: d.Keygen, OldBody: d.Body,
		})
		if err != nil {
			return err
		}
		c.moved += written
		c.changed += 1 - written
	}
	return nil
}

// dropUnusedStorageKeys drops, from the database and from keys, every data
// key but the target's that nothing stored is under, while there's a target. storageKeyGate held for
// writing keeps anything from being sealed under one meanwhile.
func dropUnusedStorageKeys(ctx context.Context, q *storage.Queries, keys *storeKeys) error {
	storageKeyAdmin.Lock()
	defer storageKeyAdmin.Unlock()
	storageKeyGate.Lock()
	defer storageKeyGate.Unlock()

	all := keys.all()
	target := keys.targetGen()
	if target == 0 {
		// Turning encryption off drops the keys with their slots.
		return nil
	}
	var dropped []int64
	err := q.InTx(ctx, func(tx *storage.Queries) error {
		for gen := range all {
			if gen == target {
				continue
			}
			used, err := tx.KeyGenInUse(ctx, gen)
			if err != nil {
				return err
			}
			if used {
				continue
			}
			if err := tx.DeleteStorageKeyGen(ctx, gen); err != nil {
				return err
			}
			dropped = append(dropped, gen)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("dropping unused storage keys: %w", err)
	}
	for _, gen := range dropped {
		delete(all, gen)
	}
	if len(dropped) > 0 {
		keys.set(all, target)
		slog.Info("dropped storage keys nothing is under any more", "generations", dropped)
	}
	return nil
}

// storageJob runs resealStored in the background, one run at a time: one
// asked for while another runs follows it, with what it was asked with.
var storageJob struct {
	sync.Mutex
	running bool
	err     error // the last run's, nil if it finished
	next    func()
	idle    *sync.Cond
}

// startStorageJob starts resealStored in the background, or has it run
// again once the running one is done. Encryption being turned off (keys
// but no target) is then finished, clearing the saved password with save.
func startStorageJob(q *storage.Queries, keys *storeKeys, save func(string) error) {
	run := func() {
		ctx := context.Background()
		err := resealStored(ctx, q, keys)
		if err != nil {
			slog.Warn("resealing stored text, retried at the next start", "err", err)
		} else if err = finishTurningOff(ctx, q, keys, save); err != nil {
			slog.Warn("turning local storage encryption off", "err", err)
		}
		storageJob.Lock()
		storageJob.err = err
		storageJob.Unlock()
	}
	storageJob.Lock()
	defer storageJob.Unlock()
	if storageJob.running {
		storageJob.next = run
		return
	}
	storageJob.running = true
	go func() {
		for run != nil {
			run()
			storageJob.Lock()
			run, storageJob.next = storageJob.next, nil
			if run == nil {
				storageJob.running = false
				if storageJob.idle != nil {
					storageJob.idle.Broadcast()
				}
			}
			storageJob.Unlock()
		}
	}()
}

// storageJobState is whether a run of the background job is running, and
// what the last one failed with.
func storageJobState() (running bool, err error) {
	storageJob.Lock()
	defer storageJob.Unlock()
	return storageJob.running, storageJob.err
}

// waitForStorageJob returns once no run of the background job is running.
func waitForStorageJob() {
	storageJob.Lock()
	defer storageJob.Unlock()
	if storageJob.idle == nil {
		storageJob.idle = sync.NewCond(&storageJob.Mutex)
	}
	for storageJob.running {
		storageJob.idle.Wait()
	}
}

// resealOmemoPreKeys reseals the OMEMO one-time prekeys under gen in
// batches, as resealMessages does messages.
func resealOmemoPreKeys(ctx context.Context, q *storage.Queries, keys *storeKeys, gen int64, c *resealCount) error {
	var after storage.ListOmemoPreKeysUnderGenAfterRow
	for {
		var n int
		var batch resealCount
		err := sealBatch(ctx, q, func(tx *storage.Queries) error {
			target := keys.targetGen()
			if keys.key(gen) == nil && gen != 0 {
				return nil // dropped meanwhile: nothing is under it
			}
			rows, err := tx.ListOmemoPreKeysUnderGenAfter(ctx, storage.ListOmemoPreKeysUnderGenAfterParams{
				KeyGen: gen, AfterAccountJid: after.Accountjid, AfterProtocol: after.Protocol, AfterID: after.ID, BatchSize: sealBatchSize,
			})
			if err != nil {
				return err
			}
			n = len(rows)
			for _, r := range rows {
				after = r
				private, ok, err := resealSecret(keys, r.Private, gen, target)
				if err != nil {
					return fmt.Errorf("resealing omemo prekey %d: %w", r.ID, err)
				}
				if !ok {
					batch.unopened++
					continue
				}
				written, err := tx.SetOmemoPreKeyIfUnchanged(ctx, storage.SetOmemoPreKeyIfUnchangedParams{
					AccountJid: r.Accountjid, Protocol: r.Protocol, ID: r.ID, KeyGen: target, Private: private,
					OldKeyGen: gen, OldPrivate: r.Private,
				})
				if err != nil {
					return err
				}
				batch.moved += written
				batch.changed += 1 - written
			}
			return nil
		})
		if err != nil {
			return err
		}
		c.add(batch)
		if n < sealBatchSize {
			return nil
		}
	}
}

// resealOmemoSessions reseals the OMEMO sessions under gen in batches, as
// resealMessages does messages.
func resealOmemoSessions(ctx context.Context, q *storage.Queries, keys *storeKeys, gen int64, c *resealCount) error {
	var after storage.ListOmemoSessionsUnderGenAfterRow
	for {
		var n int
		var batch resealCount
		err := sealBatch(ctx, q, func(tx *storage.Queries) error {
			target := keys.targetGen()
			if keys.key(gen) == nil && gen != 0 {
				return nil // dropped meanwhile: nothing is under it
			}
			rows, err := tx.ListOmemoSessionsUnderGenAfter(ctx, storage.ListOmemoSessionsUnderGenAfterParams{
				KeyGen: gen, AfterAccountJid: after.Accountjid, AfterProtocol: after.Protocol,
				AfterPeerJid: after.Peerjid, AfterDeviceID: after.Deviceid, BatchSize: sealBatchSize,
			})
			if err != nil {
				return err
			}
			n = len(rows)
			for _, r := range rows {
				after = r
				data, ok, err := resealSecret(keys, r.Data, gen, target)
				if err != nil {
					return fmt.Errorf("resealing the omemo session with %s's device %d: %w", r.Peerjid, r.Deviceid, err)
				}
				if !ok {
					batch.unopened++
					continue
				}
				written, err := tx.SetOmemoSessionIfUnchanged(ctx, storage.SetOmemoSessionIfUnchangedParams{
					AccountJid: r.Accountjid, Protocol: r.Protocol, PeerJid: r.Peerjid, DeviceID: r.Deviceid,
					KeyGen: target, Data: data, OldKeyGen: gen, OldData: r.Data,
				})
				if err != nil {
					return err
				}
				batch.moved += written
				batch.changed += 1 - written
			}
			return nil
		})
		if err != nil {
			return err
		}
		c.add(batch)
		if n < sealBatchSize {
			return nil
		}
	}
}

// resealOmemoIdentities reseals every OMEMO identity and signed prekey not
// under the target: a few per account, at once.
func resealOmemoIdentities(ctx context.Context, tx *storage.Queries, keys *storeKeys, c *resealCount) error {
	target := keys.targetGen()
	canOpen := func(gen int64) bool { return gen == 0 || keys.key(gen) != nil }

	identities, err := tx.ListOmemoIdentitiesNotUnderGen(ctx, target)
	if err != nil {
		return err
	}
	for _, i := range identities {
		if !canOpen(i.Keygen) {
			continue
		}
		private, ok, err := resealSecret(keys, i.Privatekey, i.Keygen, target)
		if err != nil {
			return fmt.Errorf("resealing the omemo-%s identity of %s: %w", i.Protocol, i.Accountjid, err)
		}
		if !ok {
			c.unopened++
			continue
		}
		written, err := tx.SetOmemoIdentityKeyIfUnchanged(ctx, storage.SetOmemoIdentityKeyIfUnchangedParams{
			AccountJid: i.Accountjid, Protocol: i.Protocol, KeyGen: target, PrivateKey: private,
			OldKeyGen: i.Keygen, OldPrivateKey: i.Privatekey,
		})
		if err != nil {
			return err
		}
		c.moved += written
		c.changed += 1 - written
	}

	signed, err := tx.ListOmemoSignedPreKeysNotUnderGen(ctx, target)
	if err != nil {
		return err
	}
	for _, k := range signed {
		if !canOpen(k.Keygen) {
			continue
		}
		private, ok, err := resealSecret(keys, k.Private, k.Keygen, target)
		if err != nil {
			return fmt.Errorf("resealing omemo-%s signed prekey %d of %s: %w", k.Protocol, k.ID, k.Accountjid, err)
		}
		if !ok {
			c.unopened++
			continue
		}
		written, err := tx.SetOmemoSignedPreKeyIfUnchanged(ctx, storage.SetOmemoSignedPreKeyIfUnchangedParams{
			AccountJid: k.Accountjid, Protocol: k.Protocol, ID: k.ID, KeyGen: target, Private: private,
			OldKeyGen: k.Keygen, OldPrivate: k.Private,
		})
		if err != nil {
			return err
		}
		c.moved += written
		c.changed += 1 - written
	}
	return nil
}
