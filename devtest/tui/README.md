# tmux end-to-end harness

Runs kage for real (daemon, a throwaway Prosody, a terminal) inside tmux,
scripted by the scenarios in `scenarios/`, and compares the screens of two
builds cell by cell (character, colours, attributes). It checks that the
tcell rewrite (see `TCELL_PLAN.md`) looks and behaves like the Bubble Tea
build it replaces, through a real terminal: key encodings in both legacy
and CSI-u modes, mouse reports, bracketed paste, resizes, focus reports.

```sh
nix develop                       # prosody, openssl
devtest/tui/compare.sh            # every scenario, 3 sizes, 2 keyboard modes
devtest/tui/compare.sh send keys  # just these
KAGE_TUI_SIZES=100x30 KAGE_TUI_MODES=legacy devtest/tui/compare.sh
```

Port 5222 must be free (stop `devtest/prosody`): every run starts its own
Prosody on a fresh copy of the data `prepare.sh` seeds (alice, bob, carol;
bob and carol in alice's roster), its own home directory under
`/tmp/kage-tui-run` (so its own daemon) and its own tmux server. History
comes from `fixture.json` (`kage import`).

- `compare.sh`: builds the baseline (`KAGE_TUI_BASELINE`, by default the
  last revision before the rewrite) with `git archive`, and the current
  tree; runs both; diffs. `KAGE_TUI_AGAINST=binary` compares another build,
  e.g. the baseline against itself to check the harness is deterministic.
- `run.sh`: one scenario, one binary; the step syntax is at its top.
- `compare/`: the cell diff of two capture directories.
- `helper/`: bob's and carol's side (`send`), roster seeding, finding text
  on screen, and the settle check.

What the comparison overlooks, and why:

- invisible differences: the foreground colour and text attributes of a
  blank cell without reverse video, underline or strikethrough;
- a blinking virtual cursor caught in another phase: up to two cells that
  differ only by reverse video;
- what a scenario masks with `mask REGEX`: only for text made of the wall
  clock (times of messages sent or received during the run).

The chat list while filtering isn't captured: the old list mangles the
matches' colours into stray escape text, which tmux parses differently
depending on how the write is chunked. The in-process goldens
(`ui/testdata/golden`) cover it.
