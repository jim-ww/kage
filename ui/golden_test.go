package ui

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jim-ww/kage/ui/uitest/grid"
)

// Golden frames of the UI, captured from the Bubble Tea renderer before
// the tcell rewrite (see TCELL_PLAN.md) and compared cell by cell ever
// since. Written only with KAGE_GOLDEN_FROM_OLD=1.

// goldenSizes are the terminal sizes every scenario is captured at: wide,
// classic, narrow mode, and overflowing.
var goldenSizes = [][2]int{{120, 40}, {80, 24}, {50, 20}, {30, 10}}

// goldenWorld is what a scenario's model starts from.
type goldenWorld struct {
	accounts  []Account
	startAcct int
	display   DisplayOptions
	theme     *Theme
	mouseOff  bool
	// openChat is the chat opened at startup ("" for none).
	openChat string
	// sidebarWidth / sidebarHidden / inputHeight are saved UI state.
	// daemon is the model's, goldenDaemon{} when nil.
	daemon Daemon
	// before runs ahead of the model: package-level state such as
	// pictures (avatars, downloaded attachments, link cards).
	before func(t testing.TB)
	// inList focuses the chat list after startup, which lands in a chat.
	inList bool
	// loading leaves the daemon's snapshot of the accounts still to come.
	loading       bool
	sidebarWidth  int
	sidebarHidden bool
	inputHeight   int
}

type goldenScenario struct {
	name  string
	world func() goldenWorld
	// steps run after the model is up at the scenario's size.
	steps func(d *driver)
	// sizes overrides goldenSizes.
	sizes [][2]int
	masks []grid.Mask
}

func ts(day, hour, minute int) time.Time {
	return time.Date(2026, 3, day, hour, minute, 0, 0, time.UTC)
}

func goldenDisplay() DisplayOptions {
	return DisplayOptions{Icons: true, UseGPG: true, FilePickerDirsFirst: true}
}

// bobMessages is the open chat's history: a spread of what messages show.
func bobMessages() []Message {
	return []Message{
		{ID: "b1", StoreID: 1, Author: "Bob", Content: "hey, are you around?", SentAt: ts(12, 9, 30), Encrypted: true, EncMethod: "omemo-v1"},
		{ID: "a1", StoreID: 2, Author: "alice@example.test", IsMe: true, Content: "yes! what's up", SentAt: ts(12, 9, 31), Delivered: true, ServerAcked: true, Encrypted: true, EncMethod: "omemo-v1"},
		{ID: "b2", StoreID: 3, Author: "Bob", Content: "look at this *bold* and _italic_ and ~strike~ and `code`", SentAt: ts(13, 18, 2), Encrypted: true, EncMethod: "omemo-v1"},
		{ID: "b3", StoreID: 4, Author: "Bob", Content: "```go\nfunc main() {\n\tfmt.Println(\"hi\")\n}\n```", SentAt: ts(13, 18, 3)},
		{ID: "a2", StoreID: 5, Author: "alice@example.test", IsMe: true, Content: "nice, replying", ReplyToID: "b2", SentAt: ts(14, 8, 0), ServerAcked: true, Edited: true},
		{ID: "b4", StoreID: 6, Author: "Bob", Content: "> quoted line\nanswer below https://example.org/page", SentAt: ts(14, 8, 5), Reactions: []Reaction{{Emoji: "👍", Count: 2, Mine: true}, {Emoji: "🎉", Count: 1}}},
		{ID: "b5", StoreID: 7, Author: "Bob", Content: "this one was taken back", SentAt: ts(14, 8, 6), Retracted: true},
		{ID: "b6", StoreID: 8, Author: "Bob", Content: "日本語のテキスト and emoji 🇺🇦 👩‍💻 ｶﾀｶﾅ", SentAt: ts(14, 12, 40)},
		{ID: "a3", StoreID: 9, Author: "alice@example.test", IsMe: true, Content: "pending one", SentAt: ts(14, 15, 1), Pending: true},
		{ID: "a4", StoreID: 10, Author: "alice@example.test", IsMe: true, Content: "failed one", SentAt: ts(14, 15, 2), Failed: true},
	}
}

func goldenAccounts() []Account {
	chats := []Chat{
		Chat{Name: "Bob", Address: "bob@example.test", LastMessage: "failed one", LastActivity: ts(14, 15, 2), Presence: PresenceOnline, Subscription: "both"},
		Chat{Name: "Carol Longname-Hyphenated", Address: "carol@example.test", LastMessage: "see you tomorrow then", LastActivity: ts(14, 11, 0), Presence: PresenceAway, Unread: 3, Muted: true, Subscription: "both"},
		Chat{Name: "dev", Address: "dev@conference.example.test", LastMessage: "dave: merged", LastActivity: ts(14, 10, 0), Room: true, Joined: true, Nick: "alice", Subject: "kage development", Pinned: true},
		Chat{Name: "erin@example.test", Address: "erin@example.test", SubscriptionRequest: true, LastActivity: ts(13, 10, 0)},
		Chat{Name: "Frank", Address: "frank@example.test", LastMessage: "ok", LastActivity: ts(10, 10, 0), Presence: PresenceDND, Blocked: true},
	}
	return []Account{{
		Name:     "alice@example.test",
		Chats:    chats,
		Messages: map[int][]Message{0: bobMessages()},
		Status:   PresenceOnline,
	}, {
		Name:   "alice@work.example",
		Alias:  "work",
		Status: PresenceAway,
	}}
}

func defaultWorld() goldenWorld {
	return goldenWorld{accounts: goldenAccounts(), display: goldenDisplay(), inList: true}
}

func chatWorld() goldenWorld {
	w := defaultWorld()
	w.openChat = "bob@example.test"
	w.inList = false
	return w
}

// start builds the scenario's model at size and runs it up to its first
// frame, the way runTUI does.
func (w goldenWorld) start(t testing.TB, width, height int) *driver {
	t.Helper()
	goldenHome = makeGoldenHome(t)
	resetRenderGlobals(t)
	offline(t)
	if w.before != nil {
		w.before(t)
	}
	theme := DefaultTheme()
	if w.theme != nil {
		theme = *w.theme
	}
	var daemon Daemon = goldenDaemon{}
	if w.daemon != nil {
		daemon = w.daemon
	}
	m := New(nil, w.startAcct, DefaultKeyMap, theme, daemon, !w.mouseOff, w.sidebarWidth, w.sidebarHidden, w.openChat, w.inputHeight, nil, w.display, nil)
	if len(w.accounts) == 0 && !w.loading {
		m = m.OpenAddAccountForm()
	}
	d := newDriver(t, m)
	d.resize(width, height)
	if w.accounts != nil {
		d.send(AccountsSnapshotMsg{Accounts: w.accounts, StartAccount: w.startAcct})
	}
	if w.inList {
		d.key("esc")
	}
	return d
}

var goldenScenarios = concatScenarios(
	baseScenarios,
	overlayScenarios,
)

func concatScenarios(lists ...[]goldenScenario) []goldenScenario {
	var out []goldenScenario
	for _, l := range lists {
		out = append(out, l...)
	}
	return out
}

func TestGoldenFrames(t *testing.T) {
	for _, sc := range goldenScenarios {
		sizes := sc.sizes
		if sizes == nil {
			sizes = goldenSizes
		}
		for _, sz := range sizes {
			t.Run(sc.name+"/"+goldenSizeName(sz), func(t *testing.T) {
				fixClock(t)
				d := sc.world().start(t, sz[0], sz[1])
				if sc.steps != nil {
					sc.steps(d)
				}
				grid.Golden(t, goldenPath(sc.name, sz[0], sz[1]), d.screen(), sc.masks...)
			})
		}
	}
}

func goldenSizeName(sz [2]int) string { return fmt.Sprintf("%dx%d", sz[0], sz[1]) }

// TestGoldenFilesHaveScenarios fails on a golden no scenario compares
// against any more, so dropping or renaming one is a visible change.
func TestGoldenFilesHaveScenarios(t *testing.T) {
	want := map[string]bool{}
	for _, sc := range goldenScenarios {
		sizes := sc.sizes
		if sizes == nil {
			sizes = goldenSizes
		}
		for _, sz := range sizes {
			p := goldenPath(sc.name, sz[0], sz[1])
			if want[p] {
				t.Errorf("two scenarios write %s", p)
			}
			want[p] = true
		}
	}
	err := filepath.WalkDir("testdata/golden", func(p string, e os.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		if !want[filepath.ToSlash(p)] {
			t.Errorf("%s: no scenario", p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestGoldenPreview prints the frames of the scenarios whose name starts
// with KAGE_GOLDEN_PREVIEW, as plain text (KAGE_GOLDEN_PREVIEW_ANSI=1 for
// the styled frame), at KAGE_GOLDEN_PREVIEW_SIZE (default 80x24):
// KAGE_GOLDEN_PREVIEW=chat/ go test ./ui -run GoldenPreview -v
func TestGoldenPreview(t *testing.T) {
	prefix := os.Getenv("KAGE_GOLDEN_PREVIEW")
	if prefix == "" {
		t.Skip("KAGE_GOLDEN_PREVIEW not set")
	}
	w, h := 80, 24
	if s := os.Getenv("KAGE_GOLDEN_PREVIEW_SIZE"); s != "" {
		fmt.Sscanf(s, "%dx%d", &w, &h)
	}
	for _, sc := range goldenScenarios {
		if !strings.HasPrefix(sc.name, prefix) {
			continue
		}
		fixClock(t)
		d := sc.world().start(t, w, h)
		if sc.steps != nil {
			sc.steps(d)
		}
		out := d.screen().Text()
		if os.Getenv("KAGE_GOLDEN_PREVIEW_ANSI") == "1" {
			out = d.m.View()
		}
		t.Logf("── %s\n%s", sc.name, out)
	}
}

// goldenHome is the home directory scenarios run with, the file picker's
// start: a few files with fixed times. A directory of its own per scenario,
// so test runs at the same time don't share one.
var goldenHome string

// goldenHomeShown stands for goldenHome in goldens and traces, as long as
// it, so what's cut and padded around it is the same.
const goldenHomeShown = "/tmp/kage-golden-home"

// showGoldenHome is s with goldenHome as goldenHomeShown, also where its
// start is cut off.
func showGoldenHome(s string) string {
	if goldenHome == "" {
		return s
	}
	const kept = len("golden-home")
	return strings.ReplaceAll(s, goldenHome[len(goldenHome)-kept:], goldenHomeShown[len(goldenHomeShown)-kept:])
}

// makeHomeDir makes a directory for goldenHome.
func makeHomeDir(t testing.TB) string {
	t.Helper()
	prefix := strings.TrimSuffix(goldenHomeShown, "home")
	for {
		dir := prefix + fmt.Sprintf("%04x", rand.IntN(1<<16))
		switch err := os.Mkdir(dir, 0o755); {
		case err == nil:
			return dir
		case !errors.Is(err, os.ErrExist):
			t.Fatal(err)
		}
	}
}

func makeGoldenHome(t testing.TB) string {
	t.Helper()
	dir := makeHomeDir(t)
	t.Cleanup(func() { os.RemoveAll(dir) })
	t.Setenv("HOME", dir)
	files := []struct {
		name string
		size int
		age  time.Duration
	}{
		{"Documents/", 0, 30 * 24 * time.Hour},
		{"Documents/letter.odt", 2048, 40 * 24 * time.Hour},
		{"notes.txt", 120, 2 * time.Hour},
		{"photo.png", 345678, 26 * time.Hour},
		{"report.pdf", 1 << 20, 9 * 24 * time.Hour},
		{".hidden", 10, time.Hour},
	}
	for _, f := range files {
		p := filepath.Join(dir, f.name)
		if strings.HasSuffix(f.name, "/") {
			if err := os.MkdirAll(p, 0o755); err != nil {
				t.Fatal(err)
			}
		} else if err := os.WriteFile(p, make([]byte, f.size), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// Times last: writing a file changes its directory's.
	for _, f := range files {
		at := goldenNow.Add(-f.age)
		if err := os.Chtimes(filepath.Join(dir, f.name), at, at); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// offline makes every HTTP request fail at once for the test, so what a
// frame shows never waits on, or depends on, the network (attachment sizes,
// link cards).
func offline(t testing.TB) {
	t.Helper()
	old := http.DefaultClient.Transport
	http.DefaultClient.Transport = failingTransport{}
	t.Cleanup(func() { http.DefaultClient.Transport = old })
}

type failingTransport struct{}

func (failingTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("offline")
}
