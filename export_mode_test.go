package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/jim-ww/kage/daemon"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/jim-ww/kage/config"
	"github.com/jim-ww/kage/crypto/localstore"
	"github.com/jim-ww/kage/storage"
)

// exportSetup is a config with storage password hunter2 and the database
// runExport will read.
func exportSetup(t *testing.T) (cfgPath string, db *sql.DB, q *storage.Queries) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	cfgPath = filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(cfgPath, []byte("keyring_disabled = true\n[storage]\npassword = \"hunter2\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	dbPath, err := config.File("kage.db")
	if err != nil {
		t.Fatal(err)
	}
	db, q, err = storage.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return cfgPath, db, q
}

// A message whose body alone is sealed, its file link still in the clear as
// releases before sealing links left it, exports whole without a migration.
func TestExportReadsLinksNotYetSealed(t *testing.T) {
	cfgPath, _, q := exportSetup(t)
	keys, err := loadLocalKey(config.StorageConfig{Password: "hunter2"}, false, q)
	if err != nil {
		t.Fatal(err)
	}
	body, err := localstore.Seal(keys.key(1), "a cat")
	if err != nil {
		t.Fatal(err)
	}
	const link = "https://upload.example.com/f/cat.jpg"
	if _, err := q.InsertMessage(context.Background(), storage.InsertMessageParams{
		AccountJid: "me@example.com", IDAttr: nullString("m1"), Body: nullString(body), KeyGen: 1,
		OobUrls: nullString(link), StanzaType: "chat", RosterJid: nullString("bob@example.com"),
	}); err != nil {
		t.Fatal(err)
	}

	out := filepath.Join(t.TempDir(), "history.json")
	if err := runExport(cfgPath, nil, nil, out); err != nil {
		t.Fatalf("runExport: %v", err)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	var got exportFile
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Messages) != 1 || got.Messages[0].Body != "a cat" || !slices.Equal(got.Messages[0].OOBURLs, []string{link}) {
		t.Fatalf("exported %+v, want one message with body %q and link %q", got.Messages, "a cat", link)
	}
}

// Exporting writes nothing to the database: a message stored before there was
// a password stays in the clear, and no key is made for it.
func TestExportLeavesTheDatabaseAsItIs(t *testing.T) {
	cfgPath, db, q := exportSetup(t)
	ctx := context.Background()
	if _, err := q.InsertMessage(ctx, storage.InsertMessageParams{
		AccountJid: "me@example.com", IDAttr: nullString("m1"), Body: nullString("stored before the password"),
		StanzaType: "chat", RosterJid: nullString("bob@example.com"),
	}); err != nil {
		t.Fatal(err)
	}

	out := filepath.Join(t.TempDir(), "history.json")
	if err := runExport(cfgPath, nil, nil, out); err != nil {
		t.Fatalf("runExport: %v", err)
	}

	var gen int64
	if err := db.QueryRow("SELECT keyGen FROM messages").Scan(&gen); err != nil {
		t.Fatal(err)
	}
	if gen != 0 {
		t.Error("export sealed the stored message")
	}
	if _, err := q.GetStorageKeySlotSalt(ctx, currentKeySlot); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("GetStorageKeySlotSalt after export = %v, want no key stored", err)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "stored before the password") {
		t.Errorf("export lacks the stored message: %s", data)
	}
}

func TestExportIsReadableByTheUserAlone(t *testing.T) {
	for _, tc := range []struct {
		name  string
		older bool
	}{
		{name: "new file"},
		{name: "replacing an older export", older: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			cfgPath := filepath.Join(t.TempDir(), "config.toml")
			if err := os.WriteFile(cfgPath, []byte("keyring_disabled = true\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			old := syscall.Umask(0o022)
			t.Cleanup(func() { syscall.Umask(old) })

			out := filepath.Join(t.TempDir(), "history.json")
			if tc.older {
				if err := os.WriteFile(out, []byte("an older, longer export"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if err := runExport(cfgPath, nil, nil, out); err != nil {
				t.Fatalf("runExport: %v", err)
			}

			fi, err := os.Stat(out)
			if err != nil {
				t.Fatal(err)
			}
			if mode := fi.Mode().Perm(); mode != 0o600 {
				t.Errorf("export mode = %o, want 600", mode)
			}
			data, err := os.ReadFile(out)
			if err != nil {
				t.Fatal(err)
			}
			if !json.Valid(data) {
				t.Errorf("export isn't JSON: %q", data)
			}
		})
	}
}

// An import while the background service runs is refused: it seals rows
// under keys the service may be changing meanwhile.
func TestImportIsRefusedWhileTheServiceRuns(t *testing.T) {
	cfgPath, _, _ := exportSetup(t)
	out := filepath.Join(t.TempDir(), "export.json")
	if err := runExport(cfgPath, nil, nil, out); err != nil {
		t.Fatal(err)
	}

	release, err := daemon.KeepStopped() // as the service holds it
	if err != nil {
		t.Fatal(err)
	}
	if err := runImport(cfgPath, out, nil); !errors.Is(err, daemon.ErrRunning) {
		t.Fatalf("runImport = %v, want daemon.ErrRunning", err)
	}
	release()
	if err := runImport(cfgPath, out, nil); err != nil {
		t.Fatalf("runImport with no service running: %v", err)
	}
}
