package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/jim-ww/kage/config"
	"github.com/jim-ww/kage/crypto/gpg"
	"github.com/jim-ww/kage/crypto/localstore"
	"github.com/jim-ww/kage/daemon"
	"github.com/jim-ww/kage/ipc"
	"github.com/jim-ww/kage/storage"
	"github.com/jim-ww/kage/ui"
	"github.com/jim-ww/kage/ui/keyname"
	"github.com/jim-ww/kage/version"
	"github.com/spf13/cobra"
)

func nullString(s string) sql.NullString {
	return sql.NullString{String: s, Valid: s != ""}
}

// joinOOBURLs/splitOOBURLs (de)serialize a message's XEP-0066 attachment
// URLs for the messages.oobURLs column - newline-separated, since a URL
// itself can't contain one.
func joinOOBURLs(urls []string) sql.NullString {
	return nullString(strings.Join(urls, "\n"))
}

func splitOOBURLs(s sql.NullString) []string {
	if !s.Valid || s.String == "" {
		return nil
	}
	return strings.Split(s.String, "\n")
}

// setupLog wires slog's default logger to <config dir>/kage/debug.log —
// always, regardless of -debug — so it survives the TUI owning the terminal
// (stderr isn't visible while bubbletea's alt screen is active). -debug only
// lowers the level from Warn to Debug; the log file itself is always written.
func setupLog(debug bool) {
	level := slog.LevelWarn
	if debug {
		level = slog.LevelDebug
	}

	path, err := config.File("debug.log")
	if err != nil {
		fmt.Fprintf(os.Stderr, "warning: finding the log file: %v\n", err)
		return
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		fmt.Fprintf(os.Stderr, "warning: opening %s: %v\n", path, err)
		return
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(f, &slog.HandlerOptions{Level: level})))
	slog.Info("kage starting", "version", version.Version, "log_file", path)
}

// ensureGPGKeys fills in GPGKeyID for any account that doesn't have one set,
// using gpg.DefaultSecretKeyID (the keyring's configured default-key, or its
// sole secret key) — and persists whatever it finds back to cfg.Path so this
// only has to happen once. Accounts it can't resolve (no default, multiple
// keys) are left alone; connectAccounts already warns about those.
func ensureGPGKeys(cfg *config.Config) {
	for i := range cfg.Accounts {
		acct := &cfg.Accounts[i]
		if acct.GPGKeyID != "" {
			continue
		}
		keyID, err := gpg.DefaultSecretKeyID()
		if err != nil {
			fmt.Fprintf(os.Stderr, "note: couldn't auto-detect a gpg key for %s: %v\n", acct.JID, err)
			continue
		}
		acct.GPGKeyID = keyID
		if err := config.SetAccountGPGKeyID(cfg.Path, acct.JID, keyID); err != nil {
			fmt.Fprintf(os.Stderr, "warning: detected gpg key %s for %s but couldn't save it to %s: %v\n", keyID, acct.JID, cfg.Path, err)
			continue
		}
		fmt.Printf("Using gpg key %s for %s (saved to %s).\n", keyID, acct.JID, cfg.Path)
	}
}

// primeGPGAgent forces gpg-agent to unlock each configured account's own
// secret key once, synchronously, before the TUI takes over the terminal —
// a curses/tty pinentry prompt can't render once bubbletea owns the
// terminal, so any unlock needed for wire message crypto must happen here.
// Only accounts with at least one chat actually set to gpg mode are primed,
// so accounts that never touch gpg (the default is omemo) never trigger a
// keyring/pinentry prompt.
func primeGPGAgent(ctx context.Context, queries *storage.Queries, accounts []config.Account) {
	e := gpg.Encrypter{}
	for _, acct := range accounts {
		if acct.GPGKeyID == "" {
			continue
		}
		if used, err := queries.HasGPGChat(ctx, acct.JID); err != nil || !used {
			continue
		}
		slog.Debug("primeGPGAgent: signing probe", "jid", acct.JID, "key", acct.GPGKeyID)
		start := time.Now()
		ct, err := e.SignEncrypt([]byte("kage startup probe"), acct.GPGKeyID, nil)
		if err != nil {
			slog.Warn("primeGPGAgent: sign failed", "jid", acct.JID, "elapsed", time.Since(start), "err", err)
			fmt.Fprintf(os.Stderr, "warning: unlocking gpg key for %s: %v\n", acct.JID, err)
			continue
		}
		if _, err := e.DecryptVerify(ct); err != nil {
			slog.Warn("primeGPGAgent: decrypt failed", "jid", acct.JID, "elapsed", time.Since(start), "err", err)
			fmt.Fprintf(os.Stderr, "warning: unlocking gpg key for %s: %v\n", acct.JID, err)
		} else {
			slog.Debug("primeGPGAgent: unlocked", "jid", acct.JID, "elapsed", time.Since(start))
		}
	}
}

func main() {
	if err := newRootCmd().Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "kage:", err)
		os.Exit(1)
	}
}

// newRootCmd builds kage's whole command tree: the bare TUI (default, no
// subcommand), export/import, version, and the daemon group (see
// cmd_daemon.go). Built fresh rather than package-level vars so nothing
// leaks state between invocations.
func newRootCmd() *cobra.Command {
	var cfgPath string
	var debug bool
	var debugXML bool

	root := &cobra.Command{
		Use:           "kage",
		Short:         "Open kage, starting its background service if it isn't running",
		Version:       version.Version,
		SilenceUsage:  true,
		SilenceErrors: true,
		Args:          cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runTUI(cfgPath, debug, debugXML)
		},
	}
	root.PersistentFlags().StringVarP(&cfgPath, "config", "c", "", "the config `file` to use, in place of ~/.config/kage/config.toml")
	root.PersistentFlags().BoolVar(&debug, "debug", false, "log in detail to ~/.config/kage/debug.log, like config.toml's debug = true or the KAGE_DEBUG environment variable")
	root.PersistentFlags().BoolVar(&debugXML, "debug-xml", false, "log everything sent to and received from the server to ~/.config/kage/xml.log, messages included, for when kage and another client don't understand each other")

	root.AddCommand(newExportCmd(&cfgPath))
	root.AddCommand(newImportCmd(&cfgPath))
	root.AddCommand(newDaemonCmd(&cfgPath, &debug, &debugXML))

	return root
}

// runTUI is what kage does with no subcommand: load config, run the setup
// wizard if no accounts exist yet, make sure the background daemon is up,
// and launch the Bubble Tea program.
func runTUI(cfgPath string, debug bool, debugXML bool) error {
	launchStart := time.Now()
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return err
	}
	debug = debug || os.Getenv("KAGE_DEBUG") != "" || cfg.Debug
	setupLog(debug)
	slog.Debug("runTUI: config loaded", "elapsed", time.Since(launchStart))

	// No CLI setup wizard: with zero accounts configured, the TUI itself
	// opens straight into the add-account modal (login or register) so a
	// first-time user can set one up without ever leaving the app — see
	// startAddAccount below.

	// The background daemon always runs now — cfg.NotificationsDisabled only
	// gates whether it fires a desktop notification, not whether it starts at
	// all (see events.go's handleIncomingMessage).
	start := time.Now()
	if err := daemon.EnsureRunning(cfg.Path, debug, debugXML); err != nil {
		fmt.Fprintf(os.Stderr, "warning: starting kage's background service: %v\n", err)
	}
	slog.Debug("runTUI: daemon.EnsureRunning done", "elapsed", time.Since(start))
	if cfg.HistoryPageSize > 0 {
		historyPageSize = cfg.HistoryPageSize
	}

	sockPath, err := config.File("kage.sock")
	if err != nil {
		return err
	}
	client := newIPCClient()
	start = time.Now()
	conn, err := ipc.Dial(sockPath, client.handleEvent)
	if err != nil {
		if logPath, logErr := config.File("debug.log"); logErr == nil {
			return fmt.Errorf("connecting to kage's background service: %w (why it isn't running is in %s)", err, logPath)
		}
		return fmt.Errorf("connecting to kage's background service: %w", err)
	}
	slog.Debug("runTUI: ipc.Dial done", "elapsed", time.Since(start))
	client.conn = conn
	defer conn.Close()
	versionNotice, err := checkDaemonVersion(conn)
	if err != nil {
		return err
	}
	quitting := make(chan struct{})
	defer close(quitting)

	openLastChatAddress := ""
	startAccountIdx := cfg.DefaultAccountIndex()
	lastChatAccountIdx := cfg.LastChatAccountIndex()
	if !cfg.OpenLastChatDisabled && cfg.State.LastChatAddress != "" && lastChatAccountIdx < len(cfg.Accounts) {
		openLastChatAddress = cfg.State.LastChatAddress
		startAccountIdx = lastChatAccountIdx
	}
	ui.AttachmentsDir = cfg.AttachmentsDir
	if err := ui.SetContactColors(cfg.ContactColors); err != nil {
		// Not fatal: the rest of the colors still apply, and a typo in one
		// entry shouldn't stop the app from starting.
		fmt.Fprintf(os.Stderr, "warning: %v\n", err)
	}
	if !cfg.AvatarsDisabled {
		loadLocalAvatars()
	}
	if len(cfg.KeyboardLayouts) > 0 {
		if unknown := keyname.SetLayouts(cfg.KeyboardLayouts); len(unknown) > 0 {
			fmt.Fprintf(os.Stderr, "warning: unknown keyboard_layouts %q\n", unknown)
		}
	} else {
		go func() {
			layouts := keyname.Detect()
			unknown := keyname.SetLayouts(layouts)
			slog.Debug("keyboard layouts detected", "layouts", layouts, "unknown", unknown)
		}()
	}
	keyMap, err := cfg.ResolvedKeyMap()
	if err != nil {
		return err
	}
	display := ui.DisplayOptions{
		Icons:                   !cfg.IconsDisabled,
		UseGPG:                  !cfg.GPGDisabled,
		ShowEncryptedIcon:       cfg.ShowEncryptedIcon,
		DefaultEncryptionMode:   cfg.DefaultEncryptionMode,
		TimeLayout:              cfg.TimeLayout,
		MaxMessagesPerChat:      cfg.MaxMessagesPerChat,
		EditMaxHeight:           cfg.EditMaxHeight,
		NoticeDuration:          cfg.NoticeDurationValue(),
		FilePickerDirsFirst:     !cfg.FilePickerFilesFirst,
		FilePickerSortField:     cfg.State.FilePickerSortField,
		FilePickerSortAscending: cfg.State.FilePickerSortAscending,
		AvatarsDisabled:         cfg.AvatarsDisabled,
		AvatarsAnimated:         cfg.AvatarsAnimated,
		MediaPreviewsDisabled:   cfg.MediaPreviewsDisabled,
		MediaPreviewHeight:      cfg.MediaPreviewHeight,
		MediaPreviewNamesShown:  cfg.MediaPreviewNamesShown,
		LinkPreviews:            cfg.LinkPreviews,
		AutoUnhideDisabled:      cfg.AutoUnhideDisabled,
		HoverSelectDisabled:     cfg.HoverSelectDisabled,
		ScrollbarDisabled:       cfg.ScrollbarDisabled,
		Autofocus:               cfg.Autofocus,
		TransferProgressHidden:  cfg.TransferProgressHidden,
	}
	// Deliberately constructed with no accounts: fetching them is a round
	// trip to the daemon that reads and decrypts a page of history per chat
	// and can queue behind the daemon's own account connects, and nothing
	// can be drawn until tea.Program starts. Waiting for it here left the
	// terminal blank for as long as that took - seconds against a slow
	// server. The snapshot arrives as ui.AccountsSnapshotMsg below.
	theme := cfg.ResolvedTheme()
	if theme.AppBg == "" {
		// The terminal's background, for the shades a theme of its own
		// colors can't name (see ui.TerminalTheme) - asked before bubbletea
		// takes over the terminal and its replies.
		if bg, err := lipgloss.BackgroundColor(os.Stdin, os.Stdout); err == nil && bg != nil {
			r, g, b, _ := bg.RGBA()
			theme.AppBg = fmt.Sprintf("#%02x%02x%02x", r>>8, g>>8, b>>8)
		}
	}
	model := ui.New(nil, startAccountIdx, keyMap, theme, client, !cfg.MouseDisabled, cfg.State.SidebarWidth, cfg.State.SidebarHidden, openLastChatAddress, cfg.State.InputHeight, cfg.State.ReactionEmojiUsage, display, nil)
	model.SetGPGUnlock(gpg.UnlockCommand)
	if len(cfg.Accounts) == 0 {
		// First run, or every account was removed: open straight into the
		// add-account modal (defaults to login mode; ctrl+r switches to
		// register) instead of a dead empty sidebar with no obvious way in.
		// Decided from config rather than from the snapshot, which hasn't
		// been fetched yet - the two agree, since the daemon reports one
		// entry per configured account.
		model = model.OpenAddAccountForm()
	}
	p := tea.NewProgram(model)
	client.setProgram(p)

	// p.Send blocks until p.Run's loop is draining, so this goroutine simply
	// waits rather than dropping the snapshot if it wins the race.
	go func() {
		// Tell the daemon which chat this TUI is coming up in before asking
		// for anything else: ui.Model's own report can't name a chat until
		// the snapshot below lands (seconds against a slow server), and
		// until something names one the daemon rightly assumes nobody is
		// watching and fires a desktop notification for the chat the user is
		// in fact staring at. In this goroutine rather than inline above so
		// it stays off the path to the first frame.
		if openLastChatAddress != "" {
			if err := client.SetFocusState(cfg.Accounts[startAccountIdx].JID, openLastChatAddress, true); err != nil {
				slog.Warn("runTUI: reporting the starting chat to the daemon", "err", err)
			}
		}
		start := time.Now()
		uiAccounts, err := client.listAccounts()
		if err != nil {
			slog.Warn("runTUI: loading accounts", "err", err)
			// Say so in the UI: the model starts with no accounts, so a
			// dropped snapshot otherwise looks exactly like having none
			// configured.
			p.Send(ui.AccountsSnapshotMsg{StartAccount: startAccountIdx, Err: err.Error()})
			return
		}
		slog.Debug("runTUI: listAccounts done", "elapsed", time.Since(start))
		// Best-effort: a call already in progress on the daemon just means
		// the status bar shows up a moment later, via the next live
		// transition, rather than the snapshot not arriving at all.
		callStart := time.Now()
		initialCallState, err := client.callState()
		if err != nil {
			initialCallState = nil
		}
		slog.Debug("runTUI: callState done", "elapsed", time.Since(callStart))
		p.Send(ui.AccountsSnapshotMsg{
			Accounts:     uiAccounts,
			StartAccount: startAccountIdx,
			CallState:    initialCallState,
		})
		if versionNotice != "" {
			p.Send(ui.NoticeMsg{Text: versionNotice})
		}
	}()
	slog.Debug("runTUI: ready to start bubbletea program", "elapsed", time.Since(launchStart))

	// If the daemon goes away mid-session (crash, upgrade), don't leave the
	// TUI sitting on a dead connection — quit cleanly with a message rather
	// than hanging on every subsequent action. A live "reconnecting..."
	// banner is a nicer UX but out of scope for this pass.
	go func() {
		select {
		case <-conn.Done():
			slog.Warn("runTUI: ipc connection to daemon closed (read error/EOF); quitting")
			if versionNotice != "" {
				fmt.Fprintln(os.Stderr, "kage's background service, a different version, disconnected; "+daemonRestartHint)
			} else {
				fmt.Fprintln(os.Stderr, "kage's background service disconnected; please restart kage")
			}
			p.Send(tea.Quit())
		case <-quitting:
		}
	}()

	finalModel, err := p.Run()
	// Flush any not-yet-autosaved compose text before exiting - the periodic
	// debounce (see ui.draftSaveDebounce) only fires after a few idle
	// seconds, so quitting right after typing would otherwise lose it.
	if fm, ok := finalModel.(ui.Model); ok {
		fm.FlushDraft()
	}
	return err
}

// versionCheckTimeout bounds waiting for a daemon that can't answer
// checkDaemonVersion: one speaking an older protocol may never reply.
var versionCheckTimeout = 3 * time.Second

// daemonRestartHint tells the user how to get a daemon of this build.
const daemonRestartHint = "restart it with: kage daemon stop"

// checkDaemonVersion asks the daemon which build it is, returning a notice
// for the user if it isn't this one. A daemon that can't answer at all is an
// error: it doesn't speak this build's protocol, so nothing would work.
func checkDaemonVersion(conn *ipc.Conn) (notice string, err error) {
	reply := make(chan buildVersion, 1)
	go func() {
		if v, err := do(conn, versionReq{}); err == nil {
			reply <- v
		}
		close(reply)
	}()
	select {
	case v, ok := <-reply:
		if !ok {
			break
		}
		if v == thisBuild {
			return "", nil
		}
		slog.Warn("daemon is a different build", "daemon", v, "tui", thisBuild)
		return fmt.Sprintf("daemon is %s, this is %s - restart it: kage daemon stop", v, thisBuild), nil
	case <-time.After(versionCheckTimeout):
	}
	return "", fmt.Errorf("the background service doesn't understand this version - %s", daemonRestartHint)
}

// loadLocalKey resolves the local storage password (config.ResolveStoragePassword:
// password_cmd, then plaintext config, then OS keyring) and derives the
// AES-256 key message bodies are sealed under at rest — one key, shared by
// every account, never itself persisted anywhere. The salt is not secret;
// it's stored in queries and generated once on first run. Returns a nil key
// (not an error) when no password is configured at all — messages are then
// stored in plain text; a configured-but-failing password_cmd, or a password
// that opens nothing stored, is a real error. Sealing what is stored in the
// clear is not: a start that can't write gets the key and retries next time.
func loadLocalKey(cfg config.StorageConfig, useKeyring bool, queries *storage.Queries) ([]byte, error) {
	key, unsavedSalt, err := deriveLocalKey(cfg, useKeyring, queries)
	if err != nil || key == nil {
		return key, err
	}
	ctx := context.Background()
	if unsavedSalt != nil {
		if err := queries.SetLocalKeySalt(ctx, unsavedSalt); err != nil {
			return nil, fmt.Errorf("persisting local storage salt: %w", err)
		}
	}
	if err := sealStoredInTheClear(ctx, queries, key); err != nil {
		slog.Warn("encrypting what is stored in the clear, retried at the next start", "err", err)
	}
	return key, nil
}

// readLocalKey is loadLocalKey writing nothing to queries, for reading alone.
func readLocalKey(cfg config.StorageConfig, useKeyring bool, queries *storage.Queries) ([]byte, error) {
	key, _, err := deriveLocalKey(cfg, useKeyring, queries)
	return key, err
}

// deriveLocalKey is the key loadLocalKey returns, checked against what is
// stored. unsavedSalt is the salt it was derived from when none is stored yet.
func deriveLocalKey(cfg config.StorageConfig, useKeyring bool, queries *storage.Queries) (key, unsavedSalt []byte, err error) {
	password, configured, err := config.ResolveStoragePassword(cfg, useKeyring)
	if err != nil {
		return nil, nil, fmt.Errorf("resolving local storage password: %w", err)
	}
	if !configured {
		return nil, nil, nil
	}

	ctx := context.Background()
	salt, err := queries.GetLocalKeySalt(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		salt, err = localstore.NewSalt()
		unsavedSalt = salt
	}
	if err != nil {
		return nil, nil, fmt.Errorf("reading local storage salt: %w", err)
	}

	key = localstore.DeriveKey(password, salt)
	if err := checkLocalKey(ctx, queries, key); err != nil {
		return nil, nil, err
	}
	return key, unsavedSalt, nil
}

// sealBatchSize is how many rows a pass sealing what is stored in the clear
// reads and writes at a time, in one transaction. A body is at most what the
// server lets a stanza carry (256 KiB by default on Prosody and ejabberd),
// held about three times over while sealed, so a batch stays under ~75 MiB
// at worst; a typical one is a few KiB.
const sealBatchSize = 100

// sealExtrasMigration names the one-time migration sealing the attachment
// URLs and quotes that releases before they were sealed with the body left
// in the clear beside a sealed one.
const sealExtrasMigration = "seal-attachment-urls-and-quotes"

// sealStoredInTheClear seals what is stored in the clear: messages stored
// while there was no key (before a password was set, or at a start that
// couldn't get it), and, once, the attachment URLs and quotes of messages and
// queued sends whose body alone was sealed. Each batch commits on its own,
// so a run cut short picks up where it stopped.
func sealStoredInTheClear(ctx context.Context, queries *storage.Queries, key []byte) error {
	keys := newStoreKeys(key)
	if err := sealPlaintextMessages(ctx, queries, keys); err != nil {
		return err
	}
	return sealExtrasOnce(ctx, queries, keys)
}

// sealPlaintextMessages seals every message stored in the clear. A row
// written since it was read is left as it is.
func sealPlaintextMessages(ctx context.Context, queries *storage.Queries, keys *storeKeys) error {
	var after, sealed int64
	for {
		var n int
		err := queries.InTx(ctx, func(tx *storage.Queries) error {
			rows, err := tx.ListPlaintextMessageTextsAfter(ctx, storage.ListPlaintextMessageTextsAfterParams{AfterID: after, BatchSize: sealBatchSize})
			if err != nil {
				return err
			}
			n = len(rows)
			for _, m := range rows {
				text, err := keys.sealTextUnder(keys.targetGen(), storedText{body: m.Body, attachments: m.Ooburls, quote: m.Replyquotepreview})
				if err != nil {
					return err
				}
				written, err := tx.SealMessageTextIfUnchanged(ctx, storage.SealMessageTextIfUnchangedParams{
					ID: m.ID, KeyGen: text.gen, Body: text.body, OobUrls: text.attachments, ReplyQuotePreview: text.quote,
					OldBody: m.Body, OldOobUrls: m.Ooburls, OldReplyQuotePreview: m.Replyquotepreview,
				})
				if err != nil {
					return err
				}
				sealed += written
				after = m.ID
			}
			return nil
		})
		if err != nil {
			return err
		}
		if n < sealBatchSize {
			break
		}
	}
	if sealed > 0 {
		slog.Info("encrypted messages stored in the clear", "count", sealed)
	}
	return nil
}

// sealExtrasOnce runs sealExtrasMigration unless it has run already, and
// records it once it has finished.
func sealExtrasOnce(ctx context.Context, queries *storage.Queries, keys *storeKeys) error {
	done, err := queries.DataMigrationApplied(ctx, sealExtrasMigration)
	if err != nil || done {
		return err
	}

	var after int64
	for {
		var n int
		err := queries.InTx(ctx, func(tx *storage.Queries) error {
			rows, err := tx.ListEncryptedMessageExtrasAfter(ctx, storage.ListEncryptedMessageExtrasAfterParams{AfterID: after, BatchSize: sealBatchSize})
			if err != nil {
				return err
			}
			n = len(rows)
			for _, m := range rows {
				after = m.ID
				urls, sealedURLs, err := sealIfInTheClear(keys, m.Keygen, m.Ooburls)
				if err != nil {
					return err
				}
				quote, sealedQuote, err := sealIfInTheClear(keys, m.Keygen, m.Replyquotepreview)
				if err != nil {
					return err
				}
				if !sealedURLs && !sealedQuote {
					continue
				}
				if _, err := tx.SetMessageExtrasIfUnchanged(ctx, storage.SetMessageExtrasIfUnchangedParams{
					ID: m.ID, KeyGen: m.Keygen, OobUrls: urls, ReplyQuotePreview: quote,
					OldOobUrls: m.Ooburls, OldReplyQuotePreview: m.Replyquotepreview,
				}); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
		if n < sealBatchSize {
			break
		}
	}

	// The outbox holds what waits to be sent: a handful of rows.
	err = queries.InTx(ctx, func(tx *storage.Queries) error {
		queued, err := tx.ListEncryptedOutboxTexts(ctx)
		if err != nil {
			return err
		}
		for _, q := range queued {
			urls, sealedURLs, err := sealIfInTheClear(keys, q.Keygen, q.Ooburls)
			if err != nil {
				return err
			}
			quote, sealedQuote, err := sealIfInTheClear(keys, q.Keygen, q.Quotedbody)
			if err != nil {
				return err
			}
			if !sealedURLs && !sealedQuote {
				continue
			}
			if _, err := tx.SetOutboxExtrasIfUnchanged(ctx, storage.SetOutboxExtrasIfUnchangedParams{
				ID: q.ID, KeyGen: q.Keygen, OobUrls: urls, QuotedBody: quote,
				OldOobUrls: q.Ooburls, OldQuotedBody: q.Quotedbody,
			}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	return queries.MarkDataMigrationApplied(ctx, sealExtrasMigration)
}

// sealIfInTheClear seals v, of a row under generation gen, unless that
// generation's key opens it already: GCM opens nothing that wasn't sealed
// under the key.
func sealIfInTheClear(keys *storeKeys, gen int64, v sql.NullString) (sql.NullString, bool, error) {
	if v.String == "" {
		return v, false, nil
	}
	if _, err := keys.open(gen, v.String); err == nil {
		return v, false, nil
	}
	sealed, err := keys.sealOptional(gen, v)
	return sealed, err == nil, err
}

// errWrongStoragePassword is a storage password that opens none of what is
// stored encrypted. Going on with it would store new messages under a key
// the rest of the history isn't under.
var errWrongStoragePassword = errors.New("the local storage password doesn't open the newest stored messages: " +
	"start kage with the password it last ran with (storage.password, storage.password_cmd or the keyring), " +
	"then set the one you want under Storage password in the account menu")

// localKeySamples is how many of the newest encrypted messages key is tried
// on: any one opening is enough, so a damaged row doesn't lock the history.
const localKeySamples = 8

// checkLocalKey fails with errWrongStoragePassword unless key opens one of
// the newest encrypted messages, drafts or queued sends, or there are none.
func checkLocalKey(ctx context.Context, queries *storage.Queries, key []byte) error {
	var sealed []string
	msgs, err := queries.NewestEncryptedMessageBodies(ctx, localKeySamples)
	if err != nil {
		return fmt.Errorf("reading stored messages: %w", err)
	}
	for _, m := range msgs {
		if m.Keygen == 1 {
			sealed = append(sealed, m.Body.String)
		}
	}
	drafts, err := queries.ListEncryptedChatDrafts(ctx)
	if err != nil {
		return fmt.Errorf("reading stored drafts: %w", err)
	}
	for _, d := range drafts {
		if d.Keygen == 1 {
			sealed = append(sealed, d.Body)
		}
	}
	queued, err := queries.ListEncryptedOutboxTexts(ctx)
	if err != nil {
		return fmt.Errorf("reading queued messages: %w", err)
	}
	for _, q := range queued {
		if q.Keygen == 1 {
			sealed = append(sealed, q.Body)
		}
	}

	if len(sealed) == 0 {
		return nil
	}
	for _, s := range sealed {
		if _, err := localstore.Open(key, s); err == nil {
			return nil
		}
	}
	return errWrongStoragePassword
}

// loadLocalAvatars seeds the avatar store from disk at startup, from two
// directories: $KAGE_AVATAR_DIR (default devtest/avatars) for local
// overrides and the personal default.* fallback, and then the daemon's
// avatar cache, which holds what was actually fetched over XMPP (see
// avatars.go) and so wins where both have a file for the same contact.
//
// Failures are logged and ignored — no avatar just means the swatch color
// comes from the JID hash instead.
func loadLocalAvatars() {
	dir := os.Getenv("KAGE_AVATAR_DIR")
	if dir == "" {
		dir = filepath.Join("devtest", "avatars")
	}
	dirs := []string{dir}
	if cache, err := avatarCacheDir(); err == nil {
		dirs = append(dirs, cache)
	} else {
		slog.Debug("resolving avatar cache dir", "err", err)
	}
	for _, d := range dirs {
		n, err := ui.LoadAvatarDir(d)
		if err != nil {
			slog.Debug("loading avatars", "dir", d, "err", err)
			continue
		}
		slog.Debug("loaded avatars", "dir", d, "count", n)
	}
}
