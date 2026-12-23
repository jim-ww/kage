# tcell rewrite plan

The TUI moves from Bubble Tea + Bubbles + lipgloss (ANSI strings) to tcell v3
(a cell buffer), and its pixels and behaviour stay **identical**. The daemon,
IPC, config and storage don't change, apart from type renames.

## Goals and non-goals

- Identical look: every cell (grapheme, fg, bg, attrs) matches the old build
  at every terminal size, checked in-process and in real tmux.
- Identical behaviour: every key, mouse gesture, paste, resize, focus event
  and daemon event does what it does now. Existing behaviour tests all keep
  passing, ported but not weakened.
- Config compatible: key names in `config.toml` (`ctrl+e`, `pgup`,
  `shift+tab`, ...) keep working unchanged.
- End state: no `charm.land/*` or `github.com/charmbracelet/*` imports
  anywhere, and one new direct dependency, `github.com/gdamore/tcell/v3`.
- Not in scope: new UI features, a redesign, or changes to the update/state
  architecture beyond what the port needs. Those are the optional cleanups
  in phase 7, after parity.

## Expected outcome (from the analysis)

- Production UI code goes from ~30.2k lines to ~26–27k. About 12–15k lines
  are touched.
- Deleted: `ui/frame.go`, `ui/cells`, `ui/zone`, the render caches
  (`lastFrame`, sidebar, viewport frame, chat list key, msg row cache,
  `renderedFor`, the line splicing in `viewport_refresh.go`) and every ANSI
  reset hack (`rowBackgroundTint`, `plainTextLine`, `padLinesToWidth` reset,
  `italicize`, the flash strip).
- New: `ui/draw` (canvas, styles, spans, wrap, hit regions), `ui/textarea`,
  `ui/textinput`, `ui/rowlist` (list + filter), `ui/runtime` (event loop,
  Msg/Cmd/Batch/Tick, tcell adapter), and a chroma→spans formatter.
- Removed dependencies: bubbletea, bubbles, lipgloss, x/ansi, ultraviolet,
  colorprofile, x/term, x/termios, x/windows, cancelreader, uniseg,
  xo/terminfo, and go-runewidth unless something else still uses it.

## Ground rules for every step

- Use jj only (`jj commit -m`, `--config signing.behavior=drop`). Each commit
  is one coherent step and the tree is **green** at every commit:
  `go build ./... && go vet ./... && go test ./...`, plus `go test -tags
  integration ./...` with devtest/prosody up whenever a commit touches IPC,
  the daemon side or `main.go`.
- No golden file is regenerated from the new renderer. Goldens are produced
  once from the old code (phase 0) and only ever compared against. A golden
  diff is a bug, unless it's a reviewed, intended correction; if so, list it
  in "Accepted visual diffs" at the bottom of this file, with the reason.
- Behaviour tests are never deleted to make something pass. Only the cache
  tests get deleted, together with the caches they guard.
- Keep `docs_test.go`, `site/` generation and the `config.example.toml` drift
  check green. `ui.Keybinds` keeps its shape for `config/` and `site/`.
- Update `CLAUDE.md` (architecture and UI sections) in the commit that
  changes what it describes.

## Strategy: strangler, not big bang

1. Capture the old behaviour and look first, as goldens plus a tmux harness.
2. Put test helpers between the tests and Bubble Tea.
3. Introduce `ui/draw`, a cell canvas, while **still on Bubble Tea**: the
   final frame is composed on a canvas and turned into one ANSI string for
   `tea.View`. Panes not ported yet are "legacy blitted", i.e. their old
   string is parsed into cells. Port pane by pane, keeping goldens green.
4. Replace the Bubbles widgets with our own canvas widgets, still on Bubble
   Tea.
5. Once nothing produces ANSI strings any more, swap Bubble Tea's loop for
   tcell. By then this is only the event loop and event translation.
6. Remove the dependencies, then the leftovers.

---

## Phase 0: capture the baseline (old code only, no production changes)

### 0.1 Cell grid snapshot format: `ui/uitest/grid`

- `type Grid struct { W, H int; Cells []Cell }`, where `Cell{Text string;
  Width int; Fg, Bg Color; Attrs uint16; URL string}`. Colours are
  normalised: default / palette index / RGB hex.
- `FromANSI(s string, w, h int) Grid` parses a rendered frame. Use
  ultraviolet's styled-string drawing (already in the graph); it's test-only
  and goes away with ultraviolet in phase 6, by which time the goldens are
  plain files.
- Golden file format, under `ui/testdata/golden/<name>.grid`, readable in
  diffs:
  - a header `W H`;
  - a text plane: H lines, wide cells written once with the following cell
    as `\0`;
  - a style plane: per row, run-length `col:len:styleID`;
  - a style table: `styleID fg bg attrs url`.
- `Diff(a, b Grid) string` reports which cells differ and how (text, fg,
  bg, attrs). `-update` only works when the env var `KAGE_GOLDEN_FROM_OLD=1`
  is set, and phase 0 is the only time it gets set.
- Masks, for things that can't be held fixed: a `Mask` lists rectangles or
  regexes ignored by `Diff`, for the call timer, "today"-relative date
  labels and the cursor-blink cell (see 0.4).

### 0.2 In-process golden scenarios: `ui/golden_test.go`

Build models with the existing fixtures (`newTestModelWithMessages`,
`stubDaemon`, ...) and a fixed clock where code reads `time.Now()` for
display, through a package-level `now = time.Now` that tests override (it
already exists in spirit wherever dividers use `time.Now()`; add the seam
in a separate small commit before capturing). Render with `m.View()` →
`FromANSI` → golden.

Each scenario below is captured at 120×40, 80×24 and 50×20 (narrow mode),
plus 30×10 for overflow behaviour:

- **Startup:** no accounts (add-account form), connecting, snapshot load error.
- **Chat list:** unread counts, pinned/muted/blocked glyphs, presence dots,
  room glyphs, subscription request row, filter active with matches, hover
  row, selected and hovered row, scrolled with scrollbar, pagination with
  the scrollbar disabled, avatar panel, hidden sidebar, peeking sidebar,
  dragged width.
- **Account bar:** normal, hovered, open (accounts panel), key button,
  status row.
- **Messages:** own/theirs, long names truncated, reply with loaded target,
  reply with stored quote, edited, retracted, reactions (and a hovered
  chip), attachment name, image preview (half blocks), link preview card,
  fenced code with highlighting, inline code, bold/italic/strike, quote,
  `/me`, URLs, collapsed long message with show more/less (and hovered),
  call log, Jingle file transfer states, pending/failed/acked/delivered
  marks, date dividers, mention in a room, decrypt-failed placeholder,
  halfwidth katakana (the `termText` case), emoji, flags, CJK.
- **Selection:** selected, hovered, hovered reply/react keys, flash.
- **Compose:** empty with placeholder, single line, multi-line, wrapped,
  dragged height, expanded, edit hint, reply hint, staged attachment chips
  with one selected, attach/send buttons hovered, mouse disabled (no
  buttons).
- **Status bar:** contact, room (subject, typing nicks), private room chat,
  blocked labels, syncing history, sidebar toggle hovered.
- **Overlays:**
  - menus: message, chat, account, encryption, status, call;
  - prompts and confirms: confirm, ask, rename prompt, search prompt;
  - forms: add account (login/register, error, busy), storage password,
    account password;
  - screens: help (columns), message info, chat info with avatar, search
    results, chat files, file picker (sort/hidden/narrow), emoji picker
    (query, picked, hover), date picker (hover, disabled days), contacts,
    OMEMO devices, device trust, OpenPGP keys, participants, room settings,
    room registration, affiliations, profile, desktop volume, avatar menu,
    avatar preview, GPG unlock;
  - scrolled overflowing modal with hint row truncation, and hovered hint.
- **Floating:** notice toast (short, wrapped), transfer progress toast,
  device hover popup, jump-to-bottom button (and hovered).
- **Call bar:** ringing, connecting, connected, ended, narrow button
  dropping.
- **Footer:** hints per view, with attachments staged.
- **Options:** icons off, scrollbar off, encrypted icon on, custom
  `time_layout`, media preview names shown.

Expect ~120 scenarios × 4 sizes. That's fine: grids are small text files.

### 0.3 Behaviour trace goldens: `ui/trace_test.go`

For about 30 scripted interaction sequences, record after each step the
daemon calls made (a recording stub `Daemon`), the selected
view/chat/message, the compose value and cursor, the open modal stack
(titles) and the notice text. Store these as text goldens. They pin
behaviour independently of rendering. Sequences include:

- navigation: j/k/arrows, tab, enter, esc in every view;
- message actions: every keybinding on a selected message;
- the context menu by key, by click and by right click;
- sending: send, edit, reply, react;
- drafts: draft swap across chats, undo/redo draft, nick completion;
- history: paging at both ends, date jump, reply jump;
- input: paste (text, long, binary, dropped paths), double click,
  sidebar/input/scrollbar drags, wheel in each pane, click on each zone;
- events: incoming messages while scrolled, chat re-sorting, focus/blur/idle
  reporting, typing timers.

These are the safety net for phases 2–5.

### 0.4 tmux end-to-end harness: `devtest/tui/`

- `devtest/tui/run.sh <binary> <scenario> <outdir>` does the following:
  1. resets devtest/prosody state (`setup.sh`) and makes sure it and
     devtest/turn are serving;
  2. creates a fresh config dir with a fixed theme (no terminal-background
     detection: set `app_bg`), fixed accounts (alice, bob), fixed
     `keyboard_layouts`, and notifications off;
  3. preloads history from a checked-in fixture, `devtest/tui/fixture.export`
     (`kage import`), with fixed timestamps, so that the same rows render
     every run;
  4. starts `tmux -L kage-tui new-session -d -x W -y H` running `<binary>
     -c <config>` with an isolated `XDG_*`, so its own daemon and socket are
     used;
  5. drives the scenario script: `send-keys` for keys; `send-keys -H` with
     raw SGR mouse sequences (`\e[<0;x;yM` / `m`, motion `\e[<35;x;yM`,
     wheel 64/65) for clicks, drags, hover and wheel; `set-buffer` +
     `paste-buffer -p` for bracketed paste; `resize-window` for resize; and
     `set -g focus-events on` with pane switching for focus;
  6. after each step, waits for the screen to settle (poll `capture-pane`
     until two captures 100 ms apart are equal, 3 s timeout) and saves
     `capture-pane -p -e -N` to `<outdir>/<step>.ansi`;
  7. kills the session and stops the daemon (`kage daemon stop` with that
     config).
- Scenarios live in `devtest/tui/scenarios/*.txt`, one action per line
  (`key ctrl+e`, `click 40 12`, `drag 30 5 45 5`, `wheel down 60 10`,
  `paste "text"`, `resize 80 24`, `capture name`, `sleep 200ms`,
  `incoming bob "hi"`). The last one is handled by a tiny Go helper,
  `devtest/tui/send`, that logs bob in with the repo's `xmpp` package and
  sends.
- `devtest/tui/compare.go` (go run, package main in its own dir) converts
  both `.ansi` captures to `Grid` with the same parser and prints a cell
  diff. It fails on any unmasked difference.
- `devtest/tui/compare.sh` builds the **baseline** binary from the
  pre-rewrite revision, once, into the scratch dir (`jj` revision noted
  below; `jj workspace add` or `git worktree` at that revision, then
  `go build`), builds the current binary, runs every scenario with both and
  compares.
- Run each scenario at 120×40, 80×24 and 50×20, under two tmux keyboard
  modes:
  - legacy: default;
  - extended keys: `set -s extended-keys always`, `set -s
    extended-keys-format csi-u`, which exercises the Kitty/CSI-u path and
    `keyname`.
- Cursor: Bubbles' textarea draws a **virtual** blinking cursor (a styled
  cell). The harness masks the compose cursor cell; separately, a dedicated
  check asserts the cursor's position matches (from the grid's
  reverse-video cell in the old build, and from tcell's cursor position or
  the same virtual cell in the new one; see phase 4.1).
- Write about 25 scenario scripts mirroring 0.3, plus visual-only ones
  (each modal, each size, narrow toggling, a call bar driven through the
  daemon if feasible, else skipped and covered in-process).
- Record the baseline jj revision here once phase 0 lands: `BASELINE = <rev>`.

**As built** (see `devtest/tui/README.md`):

- `BASELINE = f9e50b26` (jj `wssrvvzu`, "docs: tcell rewrite plan"), the
  last revision with only the old UI; `compare.sh` builds it with
  `git archive`.
- Every run has its own Prosody (fresh copy of data seeded by
  `prepare.sh`), home under `/tmp/kage-tui-run`, daemon and tmux server.
  History is `devtest/tui/fixture.json`; a saved last chat (bob) makes the
  landing chat deterministic (with none, it races the list's sorting).
- The pane runs with `TERM=xterm-256color` and `COLORTERM=truecolor`:
  under a `tmux*` TERM colorprofile ignores COLORTERM and downsamples to
  256 colours, which would hide small colour differences.
- Captures settle when the screen looks the same for 600ms. The
  comparison ignores invisible differences (fg/attrs of a blank cell
  without reverse, underline or strike), up to two cells differing only by
  reverse video (blinking virtual cursors), and scenario `mask`s, used only
  for wall-clock message times.
- The chat list while filtering isn't captured in tmux: the old list leaks
  its match colours as stray escape text (a bubbles bug), parsed by tmux
  differently by write timing. In-process goldens keep it.
- Mouse steps target text on screen (`click-text`, `drag-text`), so one
  script serves every size.

**Phase 0 exit:** goldens and traces are committed, the tmux harness runs
baseline vs baseline with zero diffs (proving it's deterministic), and 3
consecutive runs are stable.

Commits:
- `test: cell grid snapshot format`
- `test: fixed clock seam for rendered dates`
- `test: golden snapshots of the UI`
- `test: behaviour traces of UI interactions`
- `test: tmux harness comparing two builds`

---

## Phase 1: put a seam between the tests and Bubble Tea

- Add `ui/uitest` helpers (in package `ui` as `_test.go` helpers where they
  need internals):
  - `press(m, "ctrl+e")` parses binding-style names into the current event
    type; `typeText(m, "hello")`;
  - `click(m, x, y)`, `rightClick`, `release`, `move`, `wheel(m, dir, x, y)`,
    `drag(m, x0, y0, x1, y1)`, `clickZone(m, id)` (exists, generalise it);
  - `paste(m, s)`, `resize(m, w, h)`, `focus(m, bool)`;
  - `deliver(m, msg)`, which runs Update and executes the returned commands
    synchronously to a fixed point, with a budget, ignoring ticks unless
    asked;
  - `screen(m) Grid` and `screenText(m) string`, replacing
    `ansi.Strip(m.View().Content)`.
- Migrate all 144 test files to the helpers: no test outside `uitest`
  constructs `tea.*` messages or calls `ansi.Strip` directly. This is pure
  test churn and stays green throughout. Do it in a few commits by area.
- Benchmarks (`bench_*_test.go`) also go through the helpers. Record
  baseline numbers into `devtest/tui/bench-baseline.txt` (`go test -bench .
  -count 5 ./ui/...`).

**Phase 1 exit:** `grep -rn 'tea\.\|ansi\.\|lipgloss\.' ui --include=*_test.go`
only matches inside `uitest` helpers.

**As built:** `ui/events_test.go` makes every event tests send (`evKey("ctrl+e")`,
`evText`, `evRawKey`, `evClick`, `evMotion`, `evDrag`, `evWheelUp`,
`evPaste`, `evResize`, `evFocus`, ...) and `screenText`, `plainText`,
`textWidth`; `keyEvent` and `mousePoint` are the types tests name. Left for
later, as planned rather than churned twice: `tea.Msg`/`tea.Cmd`/`BatchMsg`/
`Tick`/`Quit` become plain renames with the aliases of 2.3; the lipgloss
and `ansi.Wrap` uses are tests of the string-rendering code itself
(`frame_test.go`, caches), rewritten or deleted with it in phase 3; the
widget packages (`modal`, `datepicker`, `emojipicker`, `filepicker`,
`viewport`, `zone`, `keyname`) move with their ports in phases 2-4.
Benchmarks weren't re-baselined: `go test -bench` numbers are recorded at
the end of each phase instead, against the BASELINE build.

---

## Phase 2: framework-independent groundwork (still Bubble Tea)

Each item is its own commit, with traces and goldens green.

1. **Own key type and binding.**
   - `ui/keyname` gets `type Key struct{Code, BaseCode, ShiftedCode rune;
     Mod Mod; Text string; Repeat bool}` and `String()` producing exactly
     today's names.
   - `type Binding struct{keys []string; help ...}` replaces
     `bubbles/key.Binding` in `KeyMap`, `config`, `site`.
   - Add a conversion from `tea.KeyPressMsg` at the single entry point.
   - Test: every name in `DefaultKeyMap` and in the docs round-trips, and a
     table of terminal sequences → names matches the old `msg.String()`
     (captured from the old code in this commit).
   - *As built:* `ui/key` mirrors `bubbles/key`'s API (so call sites only
     changed their import); `keyname.Key` has Bubble Tea's codes, so
     `FromTea`/`Tea` copy fields, and its naming is tested against tea's
     over ~230k keys. `keyname.Parse` turns a binding name into a key.
     `keyname.Matches/Of/Physical` still take tea key messages, as thin
     wrappers over `MatchesKey/Name/PhysicalKey`: they flip to `Key` with
     the loop in phase 5. The Bubbles widgets' own keymaps (list, text
     input, textarea) stay Bubbles bindings until phase 4, bridged by
     `fromBubbles`. `ui/testdata/input_sequences.txt` is the old reader's
     decoding of ~240 raw key, mouse and focus sequences, for phase 5.
2. **Own mouse and paste event types.** `ui.MouseEvent{X, Y, Button,
   Action(press/release/motion/wheel), Mod}` and `ui.PasteEvent`, converted
   at the entry point. All handlers switch on these.
   - *As built:* `ui/event` (a leaf package, as the widget packages need
     it) mirrors tea's shapes instead of one event with an action field, so
     the switch was renames: `event.MouseClick`, `MouseRelease`,
     `MouseMotion`, `MouseWheel`, the `event.MouseMsg` interface, buttons,
     and `event.Paste`. `Model.Update` converts on entry (`event.FromTea`);
     the five places a message reaches a Bubbles widget (compose box, list,
     its filter, modal inputs, emoji query) convert back with `event.ToTea`
     until phase 4.
3. **`ui.Msg`/`ui.Cmd`/`Batch`/`Tick`/`Quit`/`Exec`.** These are type
   aliases at first (`type Cmd = tea.Cmd`) so the change is a rename; the
   Daemon interface, `ipc_client.go` and `ipc_events.go` use them. Later
   (phase 5) they become our own types without touching callers again.
   - *As built:* the aliases live in `ui/runtime` (Msg, Cmd, BatchMsg,
     QuitMsg, Batch, Sequence, Tick, Quit, Exec), a leaf package the widget
     packages use too; `ui` re-exports them, and the main package's
     `ipc_client.go`/`ipc_events.go` use `ui.Msg`/`ui.Cmd`.
4. **`Chat` out of `list.Item`.** `Account.Chats []Chat` (`account.go`
   too). The chat list widget wraps it until 4.3.
   - *Re-scoped:* items 5 and 6 moved to phase 7. Each is a few hundred
     lines of state handling that the port doesn't need, and either one
     risks behaviour drift; the index remapping they'd replace is one
     function (`remapChatIndices`). Item 7 is done with the message
     rendering port in 3.3.6, where the draw pass collects the requests.
5. **Key state by address, not index.** `Messages`, `HistoryMore`,
   `HistoryNewer`, `loadingHistoryWindow`, `pendingWindowAnchor`, the
   hidden-chat stash and the typing gens are keyed by chat address. Remove
   `remapChatIndices` and the "looked up again after re-sort" dances. The
   account index stays for now (the IPC uses it); note it as a follow-up.
6. **`updateMessage` helper** for the repeated find/mutate/last-preview/
   refresh pattern in `update_messages.go`.
7. **Render side effects out of rendering.** Media thumbnail and link
   preview requests found during a draw are collected in a request list on
   the model's frame state, not package globals drained in a defer. Display
   options move from package atomics into a `display` struct on the Model,
   passed to renderers.

---

## Phase 3: `ui/draw`, canvas composition on Bubble Tea

### 3.1 The package

- `Style{Fg, Bg Color; Attrs; UL UnderlineStyle; URL string}`, where
  `Color` is default / palette / RGB, mapped 1:1 to what lipgloss emits
  today. Theme → `uiColors` → `draw.Style` values (`styles.go` becomes
  plain `draw.Style` fields).
- `Canvas` interface: `Size() (w, h)`, `Set(x, y int, grapheme string,
  width int, st Style)`, `Get`, `Fill(rect, st)`.
- `Region` is a clipped, translated view onto a Canvas, with `Sub(rect)`.
  Writing outside is clipped.
- Text and spans:
  - `Span{Text string; Style Style}`, and `Line []Span`;
  - `Region.Print(x, y, Line) (cols int)`, iterating graphemes with
    `uax29` / `displaywidth`, **the same width tables tcell uses**;
  - `Truncate(line, w, "…")`, `Wrap(line, w)` (word wrap matching
    `ansi.Wrap(…, " ")` semantics; port its test cases first, captured from
    `ansi.Wrap` output), `Width(line)`.
- `Hits` is a hit registry: while drawing, `hits.Add(id, rect, priority)`;
  `hits.At(x, y)` returns the topmost id. It replaces `zone` and makes
  `zoneUnderMouse`/`handleLeftClick` share one source of truth. Priority
  equals draw order, overlays last.
- `Grid` canvas implementation (also used by tests), and `Grid.ANSI()`
  producing a minimal SGR string for `tea.View` during the transition.
- Width parity check: a test over all characters in the golden fixtures
  (CJK, emoji, flags, ZWJ sequences, combining marks, halfwidth katakana)
  that `draw.Width` == the old `cells.Width` result. Any mismatch is
  decided explicitly (match the old one, or record an accepted diff).
  `termText` stays until proven unnecessary.

### 3.2 Legacy blit

- `draw.Blit(region, ansiString)` parses an old pane string into cells (the
  same parser as `FromANSI`).
- `zone.Manager.ScanAt(s, x, y)` records the zones of a blitted pane at its
  offset, so mouse handling keeps working on mixed frames.
- `render()` becomes: make a Grid of the terminal size → draw or blit each
  pane into its region → overlays → `tea.NewView(grid.ANSI())`.

**Exit for 3.1/3.2:** the whole UI is blitted via the canvas, and goldens
and tmux comparisons are identical.

### 3.3 Port panes, one commit each

Draw natively and delete that pane's string code, its caches and its
`zone.Mark`s. After each commit, run goldens, traces and the tmux compare.

1. footer, call bar
2. account bar and accounts list
3. chat status bar and sidebar toggle
4. scrollbars (messages, chat list)
5. notice/transfer toasts, device hover popup, jump-to-bottom
6. message rendering:
   - `formatContent` / XEP-0393 styling → `Line`s;
   - a chroma formatter → spans (new; port `code_highlight` tests);
   - link preview card, attachment lines;
   - half-block images: `renderImageBlocks` → cells (the colour per half
     cell identical, the same box averaging);
   - row tint, selection bar and flash as styles on the region, not string
     rewriting.

   The message viewport draws only the visible rows. It keeps per-message
   heights (computed by wrapping) for scrolling, offsets and history
   anchoring; the heights are cached by (message key, width, expanded),
   invalidated on content change, as the only cache left. Remove
   `msgRowCache`, `viewportLines`, the splicing, `renderedFor` and
   `viewportFrameCache`.
7. avatar panel
8. compose box chrome: hint row, attachment chips, buttons (the textarea is
   still blitted)
9. modal frame (title/hints in the border, scroll, bordered/borderless) and
   `Text`, `Menu`, `Confirm`, `Columns`, `Tabs`, `Form` with `Toggle` and
   `Choice`
10. filepicker, emojipicker, datepicker views (their logic stays)
11. remove `frame.go`, `cells`, `lastFrame`, `sidebarRenderCache`,
    `chatListViewCache` once unused, and drop `logSlowFrame`'s view half
    only if `View` no longer exists separately (keep timing the draw)

---

## Phase 4: own widgets (still Bubble Tea)

### 4.1 `ui/textarea` (compose box)

- Feature parity with how kage uses bubbles' textarea:
  - dynamic height with min/max (dragged / edit max), a prompt on the first
    line only, a placeholder, soft wrap by grapheme width;
  - every `InputAreaKeys` binding (word left/right, line start/end, delete
    word back/forward, kill line, newline keys, …);
  - `Line()`, `Column()`, `LineInfo()`, `ScrollYOffset()`, `SetValue`,
    `Value`, `SetCursorColumn`, `MoveToBegin`, `CursorUp`/`CursorDown`
    over wrapped rows;
  - **positioning at a screen cell directly**, replacing the walking in
    `positionInputCursorAt`;
  - the textinput-style blink is dropped only if it's visually matched (see
    the cursor decision below).
- Fix the cases the workarounds cover (word-left at column 0, down on an
  exactly-full wrapped row, the long draft freeze) and delete those
  workarounds; their tests stay as regression tests.
- The cursor decision is made in this commit: by default, keep a virtual
  cursor cell rendered identically (reverse with the accent colour) so the
  goldens match. Also set the real terminal cursor position, hidden or as a
  bar, so IME popups land correctly. Record the choice here.
- Property tests: random edit sequences, comparing `Value()` and the cursor
  against the old bubbles textarea run side by side in the test (the old
  dependency is still present in this phase). This is the strongest parity
  check for the editor.

### 4.2 `ui/textinput` (single-line fields, echo password mode)

Used by `modal.Input`, the list filter and the emoji query. Parity with the
same side-by-side property tests.

### 4.3 `ui/rowlist` (chat list)

Two-row items, pagination when the scrollbar is disabled, infinite
scrolling, cursor, filter (fuzzy via `sahilm/fuzzy` with the same match
highlighting), and `GlobalIndex`-equivalent mapping while filtering. Remove
`ptrDelegate`, `zoneChatListDelegate` and `renderHoverChatRow`.

**Phase 4 exit:** nothing imports `charm.land/bubbles`, there is no
`lipgloss` in `ui/` except `FromANSI` test code, and nothing produces ANSI
strings.

---

## Phase 5: swap the loop to tcell

*Reordered:* done before the rest of phase 3 and phase 4. With the frame
already a cell grid and keys convertible both ways (`keyname.Key.Tea`), the
loop doesn't need the remaining string renderers or Bubbles widgets gone:
the widgets get Bubble Tea key messages converted from tcell's events, and
string parts stay blitted. Doing it early puts the riskiest part (real
terminal input and output) under the tmux comparison sooner. Phases 3 (the
rest), 4 and 6 then remove lipgloss, Bubbles and x/ansi.

1. **`ui/runtime`.**
   - Our own `Msg`, `Cmd`, `Batch`, `Sequence`, `Tick`, `Quit`.
   - `Program` with `Post(Msg)` (non-blocking from any goroutine, an
     unbounded queue like `eventQueue`) and `Run()`.
   - The loop is: one goroutine owns the Model; it drains tcell events and
     posted messages, runs Update, runs returned Cmds on goroutines
     (Bubble Tea semantics, so `sendQueue`/`orderedSender` keep working
     unchanged), then draws when dirty, coalescing up to the frame rate.
   - Draw is: `Model.Draw(region)` into tcell's screen, then `Show()`.
     tcell diffs cells itself.
   - `Exec(cmd, fn)` = `screen.Suspend()`, run, `screen.Resume()`,
     `Sync()`, for gpg pinentry.
2. **tcell setup** mirroring today's `tea.View` flags:
   - `NewScreen(OptAdvancedKeys(true))`, alt screen, `EnableFocus()`,
     `EnablePaste()`;
   - `EnableMouse(MouseMotionEvents|MouseDragEvents|MouseButtonEvents)`
     when the mouse is on;
   - Kitty flags 31 (disambiguate, events, alternate keys, all keys,
     associated text) match `ReportAlternateKeys`,
     `ReportAllKeysAsEscapeCodes` and `ReportAssociatedText`;
   - the default style is the theme fg/bg as today.
3. **Event translation**, unit-tested against tables captured in phase 2.1:
   - `EventKey` → `keyname.Key`: `Str()` → Text/Code, `Physical()` →
     BaseCode, `Modifiers()` → Mod, Repeat; and `Pressed()==false` events
     are dropped.
   - Special cases verified by test:
     - shift+backspace normalisation;
     - `ctrl+_` / the C0 table (`keybinds.go:180`);
     - enter vs shift+enter under plain tmux;
     - backtab;
     - the alt prefix, and esc timing (tcell's 50 ms default; check
       esc-then-key under tmux in the harness).
   - `EventMouse` → `ui.MouseEvent`: tcell reports button **masks**, so
     keep the previous mask and derive press/release/motion/drag; wheel
     buttons become wheel events; modifiers pass through.
   - `EventPaste` start/end with content accumulation → `PasteEvent`.
   - `EventFocus` → focus/blur. `EventResize` → resize, then a full `Sync`.
4. **`main.go`.** Swap `tea.NewProgram` for `runtime.NewProgram`;
   `client.setProgram` takes the runtime program; daemon-disconnect posts
   Quit; `FlushDraft` runs after `Run`. Replace
   `lipgloss.BackgroundColor(os.Stdin, os.Stdout)` with a small OSC 11
   query on the tty before tcell starts (`ui/termbg`), tested with a fake
   tty; it returns the same hex as before for the same reply.
5. **Turn the aliases from 2.3 into the runtime types.** Callers don't
   change.
6. **Harness:** the tmux compare in both keyboard modes, all scenarios and
   all sizes. Any diff, whether visual or a trace difference from the
   in-process traces run against the runtime, blocks.

---

## Phase 6: remove the old stack

- Delete the remaining Bubble Tea glue, the old event conversions and the
  ultraviolet-based `FromANSI` (goldens are plain files; the comparison now
  reads tcell's buffer or our Grid; the tmux compare keeps its own ANSI
  parser in `devtest/tui`, which may stay on a small hand-written SGR
  parser so it doesn't keep any charm dependency).
- `go mod tidy`; confirm with `go list -deps ./... | grep -E
  'charm|lipgloss|bubble|muesli|uniseg|terminfo'` that nothing is left.
- Cross-compile check: `GOOS=windows`, `GOOS=darwin` with `CGO_ENABLED=0`
  (goreleaser path) builds; `nix build` works (update `vendorHash` in
  `flake.nix`).
- Update `CLAUDE.md` (the "Bubble Tea" line, the architecture section, the
  UI section and the `ui/` description), `README.md` mentions, and site
  pages if any mention Bubble Tea.

---

## Phase 7: optional cleanups after parity (each separately approved)

- Chat state keyed by address instead of list index (moved from 2.5).
- The `updateMessage` helper for the event handlers (moved from 2.6).

- Cancellable timers (`time.AfterFunc` + post) replacing the generation
  counters (typing pause, peer typing, flash, chat switch, hover devices,
  draft save, idle, notice).
- Model by pointer; drop `(tea.Model, tea.Cmd)` type assertions and the
  defers in Update.
- Account identity by JID across the IPC.
- Partial message invalidation instead of `refreshViewport()` everywhere
  (with draw-visible-only this mostly falls out already).

---

## Test matrix (all must pass before phase 6 is committed)

| Layer | What | When |
|---|---|---|
| Unit | draw (width, wrap, truncate, spans, hits), textarea/textinput/rowlist (incl. side-by-side property tests in phase 4), keyname names, event translation tables, termbg | every commit |
| Golden grids | ~120 scenarios × 4 sizes vs phase-0 goldens | every commit from phase 3 |
| Traces | ~30 interaction traces vs phase-0 traces | every commit from phase 2 |
| Behaviour | all existing `ui` tests via `uitest` helpers | every commit |
| Integration | `go test -tags integration ./...` incl. `multi_instance_live_test.go` | IPC/main/daemon-touching commits, and end of each phase |
| tmux e2e | baseline binary vs current, ~25 scenarios × 3 sizes × 2 keyboard modes, cell diff | end of phase 3, 4, 5, 6, and any commit touching input/drawing |
| Bench | `bench_*_test.go` vs `bench-baseline.txt`; new must be ≤ old (keys, scroll, mouse motion, large message, avatar, filepicker) | end of each phase |
| Manual | real kitty terminal with a Russian layout (physical keys), foot/alacritty, plain xterm (legacy keys), GNOME terminal; GPG pinentry-tty unlock; image previews/avatars by eye; IME input; drag-and-drop file onto terminal; ssh session | end of phase 5 and 6 |

## Risk register

- **Width tables differ** (tcell `displaywidth` vs `x/ansi`). Mitigation:
  the parity test in 3.1, decided case by case before any pane is ported.
- **Virtual cursor/blink appearance.** Mitigation: the decision in 4.1;
  masked in tmux, explicit position check.
- **Esc timeout and alt sequences differ** under tmux. Mitigation: harness
  scenarios with esc followed by keys and alt+key in both keyboard modes.
- **Mouse button mask derivation bugs** (missed releases end drags late).
  Mitigation: translation tests, and drag scenarios in tmux.
- **Kitty key reporting differences** (ShiftedCode isn't exposed by tcell).
  Mitigation: `keyname.Physical` only needs BaseCode + Text; table tests
  from real captured sequences.
- **Editor regressions.** Mitigation: the side-by-side property tests
  against bubbles while it's still a dependency.
- **Goldens too brittle.** Mitigation: masks only for genuinely volatile
  cells; never mask whole rows to get green.
- **Hidden behaviour in Bubbles we rely on** (list paging keys, textarea
  keymap defaults). Mitigation: traces, and keymap tables captured from the
  old code in phase 2.

## Progress

- [x] Phase 0: baseline (BASELINE = `f9e50b26`); tmux harness stable
      against itself (hard tabs in old captures expanded, wall-clock
      times masked)
- [x] Phase 1: test seam
- [x] Phase 2: groundwork (2.1-2.4; 2.5-2.6 moved to phase 7, 2.7 into 3.3.6)
- [ ] Phase 3: canvas composition, panes ported
  - [x] 3.1 `ui/draw`; 3.2 frame on a grid, floating panels blitted onto it
  - [x] footer, call bar; sidebar frame and account bar; chat status row;
        viewport frame (scrollbar, zone, jump button)
  - [x] modal frame and bodies (`Text`, `Menu`, `Confirm`, `Columns`,
        `Tabs`) as cells; forms' fields and the date picker still blitted
  - [ ] compose box chrome; messages (lines still blitted); avatar panel,
        toasts and device popup (still blitted); pickers; chat and
        accounts lists drawn natively
  - Native panes record zones with `zone.Manager.Set`; string parts still
    blitted have their markers scanned where they land (`ScanAt`).
    `padStyle` is lipgloss's padding (colours and reverse, no text
    attributes); `PrintANSI` is lipgloss nesting (an inner reset drops the
    outer style).
- [x] Phase 4: own widgets, each with a side-by-side property test against
      the Bubbles one it replaced (removed with Bubbles in phase 6):
  - `ui/textinput` + `ui/cursor` (prompts, form fields, emoji query)
  - `ui/textarea` (compose box; Bubbles' behaviour, line numbers dropped
    as kage never showed them; the word-left guard removed, the editor
    stops at the first line's start itself)
  - `ui/rowlist` (chat list; paging is history-dependent as Bubbles' was:
    the page count from the last layout decides whether the pagination
    row is counted, so it's made at 0x0 and sized after, as before)
  - keys are `keyname.Key` end to end; `ui/runtime` owns `Msg`, `Cmd`,
    `Batch`, `Sequence`, `Tick`, size and focus messages
  - `ui/sty` styles text as lipgloss did (side-by-side tested); nothing in
    `ui/` imports lipgloss
- [x] Phase 5: tcell loop
- [x] Phase 6: old stack removed
  - [x] `ui/termbg` asks for the background (OSC 11) in place of
        `lipgloss.BackgroundColor`
  - [x] `ui/runtime` decodes input itself (ultraviolet's reader ported:
        legacy keys and its key table, modifyOtherKeys, Kitty protocol,
        SGR/X10 mouse, focus, bracketed paste, escape timeout); reproduces
        `input_sequences.txt`; side-by-side tests per sequence and per read
  - [x] `ui/ansi` is what kage used of x/ansi (state machine, width,
        truncate, wrap, strip, decode, SGR) plus ultraviolet's
        styled-string-to-cells layout; side-by-side tests
  - [x] no production package imports charm.land or charmbracelet;
        cross-compiles for windows and darwin with cgo off
  - [x] parity tests and `ui/uitest/teaconv` deleted after the final runs
        (key names kept as a digest recorded while they matched Bubble
        Tea's); `go mod tidy`: nothing from charm.land or charmbracelet is
        left in go.mod; `vendorHash` updated, `nix build` OK
  - Final checks: unit tests, `go test -tags integration ./...` (prosody +
    TURN) all pass; tmux compare vs BASELINE 94/102, the 8 left being the
    accepted ZWJ-row diff; benchmarks above.
- [ ] Phase 7: cleanups (optional)

## Performance notes

- The loop paints `Model.Frame()`; benchmarks time it (they timed the
  view's text before, which the old renderer then laid out on its own cell
  buffer every frame: the fair old number is view + that layout).
- What still goes through text (most panes) is laid out straight onto the
  frame's cells (`draw.Blit`, streaming `ansi.RenderFunc`); a frame draws
  into the last one's cells; the frame's own layout and the sidebar's come
  from a small `draw.BlitCache` when unchanged.
- A modal body's view is taken once per frame (`modal.Stack.Frame`).
- Native drawing of the remaining panes (messages above all) is what's
  left to make a frame cheaper still.
- Measured (`-count 5`, BASELINE view + its cell layout vs current frame):
  geomean -32% time; every pipeline benchmark faster (key navigation
  -13..-23%, mouse sweeps -22..-91%, compose typing -33..-71%, message
  rendering -40%, file picker -24%/-28% after the modal memo). Update-only
  benchmarks unchanged or faster. The avatar picture micro-benchmarks
  (code untouched) move within noise.

## Accepted visual diffs

- Rows with emoji ZWJ sequences (the emoji picker's grid, a message
  quoting them) keep their right edge in tmux: Bubble Tea moved the cursor
  relatively after them, and a terminal measuring the sequence wider than
  kage does (tmux) pushed the row's last cells (border, tint, scrollbar)
  off the screen; tcell places every cell. Seen in the tmux compare as
  `react/*` and `mouse`/`paste` at 120x40.

Known bugs in the old UI, captured as they are, to list here once fixed:

- the chat list's filter matches leak their colours as stray escape text
  (`chatlist/filter-applied`).
- tab-indented code is laid out with tabs as no columns but rendered as
  four spaces, so the viewport frame comes out four columns too wide and
  the scrollbar (and the jump button's centring, the toast's position and
  the scrollbar's hit column) shift with it, the scrollbar out of sight
  (`chat/open` and every frame showing the fixture's Go snippet).
  `drawViewport` reproduces it until message rendering is native.
- on resize the old render caches can keep a message laid out at the old
  width: a wrapped line loses its padding and the scrollbar lands mid-row
  (seen in tmux at 50x20 after starting at 120x40). The harness starts each
  TUI at its size to avoid it.
