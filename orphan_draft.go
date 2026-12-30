package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/jim-ww/kage/config"
	"github.com/jim-ww/kage/daemon"
	"github.com/jim-ww/kage/ipc"
)

// orphanDraftWait bounds saving a draft once the daemon this TUI was
// attached to is gone: stopping, it takes a few seconds to let the database
// go.
const orphanDraftWait = 10 * time.Second

const orphanDraftRetry = 100 * time.Millisecond

// saveOrphanDraft is SaveDraft without the daemon this TUI was attached to:
// written to the database here, or by the daemon running in its place.
func saveOrphanDraft(cfgPath, accountJID, chatAddress, text string) error {
	deadline := time.Now().Add(orphanDraftWait)
	for {
		err := saveDraftHere(cfgPath, accountJID, chatAddress, text)
		if !errors.Is(err, daemon.ErrRunning) {
			return err
		}
		if err = saveDraftThere(deadline, accountJID, chatAddress, text); err == nil {
			return nil
		}
		if time.Now().After(deadline) {
			return err
		}
		time.Sleep(orphanDraftRetry)
	}
}

// saveDraftHere writes the draft to the database, daemon.ErrRunning if a
// daemon has it.
func saveDraftHere(cfgPath, accountJID, chatAddress, text string) error {
	release, err := daemon.KeepStopped()
	if err != nil {
		return err
	}
	defer release()
	_, queries, keys, closeDB, err := openStorageForCLI(cfgPath, openLocalKey)
	if err != nil {
		return err
	}
	defer closeDB()

	// A keyring that's gone, as on logging out, looks like no password set.
	st, err := queries.GetStorageKeyState(context.Background())
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("reading the storage key state: %w", err)
	}
	if st.Target != 0 && keys.targetGen() == 0 {
		return errors.New("the storage password isn't available to encrypt it")
	}
	return (&adapter{queries: queries, keys: keys}).SaveDraft(accountJID, chatAddress, text)
}

// saveDraftThere has the daemon running now save the draft, by deadline: one
// of another version may never answer.
func saveDraftThere(deadline time.Time, accountJID, chatAddress, text string) error {
	sockPath, err := config.File("kage.sock")
	if err != nil {
		return err
	}
	conn, err := ipc.Dial(sockPath, nil)
	if err != nil {
		return err
	}
	defer conn.Close()
	defer time.AfterFunc(time.Until(deadline), func() { conn.Close() }).Stop()
	_, err = do(conn, saveDraftReq{AccountJID: accountJID, ChatAddress: chatAddress, Text: text})
	return err
}
