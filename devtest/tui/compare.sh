#!/usr/bin/env bash
# Runs every scenario (or those named) with the baseline build and the
# current tree's, at each size and keyboard mode, and diffs the captures
# cell by cell. Exits non-zero on any difference.
#
#   devtest/tui/compare.sh [scenario ...]
#
# KAGE_TUI_BASELINE  revision the baseline is built from (default below:
#                    the last one before the tcell rewrite)
# KAGE_TUI_AGAINST   a binary to compare in place of the current tree's
# KAGE_TUI_SIZES     default "120x40 80x24 50x20"
# KAGE_TUI_MODES     default "legacy csi-u"
# KAGE_TUI_SCRATCH   work directory, default $TMPDIR/kage-tui
#
# Port 5222 must be free: stop devtest/prosody first. Run in `nix develop`.
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
repo="$(cd "$here/../.." && pwd)"
baseline="${KAGE_TUI_BASELINE:-f9e50b26}"
sizes="${KAGE_TUI_SIZES:-120x40 80x24 50x20}"
modes="${KAGE_TUI_MODES:-legacy csi-u}"
scratch="${KAGE_TUI_SCRATCH:-${TMPDIR:-/tmp}/kage-tui}"
mkdir -p "$scratch"

# The baseline, built once per revision.
base_bin="$scratch/kage-$baseline"
if [[ ! -x "$base_bin" ]]; then
	src="$scratch/src-$baseline"
	rm -rf "$src"
	mkdir -p "$src"
	git -C "$repo" archive "$baseline" | tar -x -C "$src"
	(cd "$src" && go build -o "$base_bin" .)
	rm -rf "$src"
fi

cur_bin="${KAGE_TUI_AGAINST:-}"
if [[ -z "$cur_bin" ]]; then
	cur_bin="$scratch/kage-current"
	(cd "$repo" && go build -o "$cur_bin" .)
fi

eval "$("$here/prepare.sh" "$scratch")"
(cd "$repo" && go build -o "$scratch/compare" ./devtest/tui/compare)

if (($# > 0)); then
	scenarios=()
	for s in "$@"; do scenarios+=("$here/scenarios/${s%.txt}.txt"); done
else
	scenarios=("$here"/scenarios/*.txt)
fi

failed=0
for sc in "${scenarios[@]}"; do
	name="$(basename "$sc" .txt)"
	for size in $sizes; do
		w="${size%x*}" h="${size#*x}"
		for mode in $modes; do
			run="$name/$size-$mode"
			rm -rf "$scratch/want/$run" "$scratch/got/$run"
			ok=1
			"$here/run.sh" "$base_bin" "$sc" "$scratch/want/$run" "$w" "$h" "$mode" || ok=0
			"$here/run.sh" "$cur_bin" "$sc" "$scratch/got/$run" "$w" "$h" "$mode" || ok=0
			if ((ok)) && "$scratch/compare" "$scratch/want/$run" "$scratch/got/$run" >"$scratch/diff.txt"; then
				echo "ok   $run"
			else
				echo "FAIL $run"
				cat "$scratch/diff.txt"
				failed=1
			fi
		done
	done
done
exit $failed
