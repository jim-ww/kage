#!/usr/bin/env bash
# Runs one scenario against a kage binary inside tmux, saving a capture of
# the screen at each `capture` step.
#
#   run.sh BINARY SCENARIO OUTDIR [WIDTH HEIGHT] [legacy|csi-u]
#
# Each run gets its own Prosody (fresh copy of the seeded data from
# prepare.sh), its own home/XDG directories and so its own kage daemon, and
# its own tmux server. Port 5222 must be free: stop devtest/prosody first.
# Needs `nix develop` (prosody) and tmux.
#
# Scenario lines (blank lines and # comments ignored):
#   key NAME...            keys as config.toml names them (enter, ctrl+e, shift+tab)
#   type TEXT              typed text
#   paste TEXT             bracketed paste (\n for newlines)
#   click X Y / rclick X Y / move X Y / drag X0 Y0 X1 Y1 / wheel up|down X Y
#   click-text TEXT / rclick-text TEXT / move-text TEXT   on where TEXT shows
#   drag-text DX DY TEXT   drag from where TEXT shows, by DX DY
#   wheel-text up|down TEXT
#   wheel-below up|down N TEXT   N rows below where TEXT shows
#   require-width N        skip the rest below width N (narrow mode has no
#                          sidebar to point at)
#   resize W H
#   focus in|out
#   incoming FROM BODY     FROM (bob, carol) sends BODY to alice
#   incoming-file FROM URL FROM sends the file at URL to alice
#   wait-for TEXT          until TEXT is on screen
#   sleep MS
#   capture NAME           settle, then save NAME.ansi, NAME.cursor, NAME.size
#   mask REGEX             compare ignores what REGEX matches (in every
#                          capture), for text made of the wall clock
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
repo="$(cd "$here/../.." && pwd)"
bin="$(realpath "$1")"
scenario="$(realpath "$2")"
out="$3"
width="${4:-120}"
height="${5:-40}"
mode="${6:-legacy}"

: "${KAGE_TUI_PRISTINE:?run prepare.sh and export KAGE_TUI_PRISTINE}"
helper="${KAGE_TUI_HELPER:?run prepare.sh and export KAGE_TUI_HELPER}"

rm -rf "$out"
mkdir -p "$out"
# A fixed path: the file picker shows the home directory. Runs can't
# overlap anyway, as each needs port 5222.
work="/tmp/kage-tui-run"
rm -rf "$work"
mkdir -p "$work"
sock="kage-tui-$$"
prosody_pid=""

home="$work/home"
cfg="$home/.config/kage/config.toml"
export KAGE_TUI_CERT="$repo/devtest/prosody/certs/localhost.crt"

app_env=(
	"HOME=$home"
	"XDG_CONFIG_HOME=$home/.config"
	"XDG_CACHE_HOME=$home/.cache"
	"XDG_DATA_HOME=$home/.local/share"
	"XDG_STATE_HOME=$home/.local/state"
	"XDG_RUNTIME_DIR=$work/run"
	"SSL_CERT_FILE=$KAGE_TUI_CERT"
	"COLORTERM=truecolor"
	"LANG=C.UTF-8"
	"LC_ALL=C.UTF-8"
	"TZ=UTC"
	"DBUS_SESSION_BUS_ADDRESS=disabled:"
	"DISPLAY="
	"WAYLAND_DISPLAY="
)

t() { tmux -L "$sock" "$@"; }

cleanup() {
	t kill-server 2>/dev/null || true
	env -i PATH="$PATH" "${app_env[@]}" "$bin" -c "$cfg" daemon stop >/dev/null 2>&1 || true
	if [[ -n "$prosody_pid" ]]; then
		kill "$prosody_pid" 2>/dev/null || true
		wait "$prosody_pid" 2>/dev/null || true
	fi
	rm -rf "$work"
}
trap cleanup EXIT

port_open() { (exec 3<>/dev/tcp/127.0.0.1/5222) 2>/dev/null; }

# ── Prosody, from the seeded copy
if port_open; then
	echo "run.sh: something already listens on 5222; stop devtest/prosody" >&2
	exit 1
fi
mkdir -p "$work/prosody"
cp -a "$KAGE_TUI_PRISTINE/." "$work/prosody/data"
sed "s#@DIR@#$work/prosody#g; s#$work/prosody/certs#$repo/devtest/prosody/certs#g" \
	"$repo/devtest/prosody/prosody.cfg.lua.tmpl" >"$work/prosody/prosody.cfg.lua"
prosody --config "$work/prosody/prosody.cfg.lua" -F >"$work/prosody/out.log" 2>&1 &
prosody_pid=$!
for _ in $(seq 100); do port_open && break; sleep 0.05; done
port_open || { echo "run.sh: prosody didn't start" >&2; cat "$work/prosody/out.log" >&2; exit 1; }

# ── kage's home: config and history
mkdir -p "$(dirname "$cfg")" "$work/run" "$home/.cache"
chmod 700 "$work/run"
# What the file picker lists, with times that read the same on any day.
mkdir -p "$home/Documents"
printf 'notes\n' >"$home/notes.txt"
head -c 345678 /dev/zero >"$home/photo.png"
head -c 1048576 /dev/zero >"$home/report.pdf"
printf 'letter\n' >"$home/Documents/letter.odt"
touch -d 2019-05-01T12:00:00Z "$home/notes.txt" "$home/photo.png" "$home/report.pdf" "$home/Documents/letter.odt" "$home/Documents"
cat >"$cfg" <<EOF
keyring_disabled = true

[[accounts]]
jid = "alice@localhost"
password = "alicepw"

[ui]
keyboard_layouts = ["us"]

[desktop]
notifications_disabled = true

[encryption]
default_mode = "none"
gpg_disabled = true

[theme]
preset = "tokyonight"
EOF
# A last open chat: with none, kage lands in whichever chat is first when
# the account comes up, which races with the list's sorting.
cat >"$(dirname "$cfg")/state.toml" <<EOF
last_chat_account = "alice@localhost"
last_chat_address = "bob@localhost"
EOF
env -i PATH="$PATH" "${app_env[@]}" "$bin" -c "$cfg" import "$here/fixture.json" >/dev/null

# ── tmux
# Up at 120x40, where the account's status shows, then the scenario's size.
t -u -f /dev/null new-session -d -s k -x 120 -y 40 "sleep 100000"
t set -g status off
# xterm, not tmux-256color: colorprofile ignores COLORTERM under a tmux TERM.
t set -g default-terminal xterm-256color
t set -g focus-events on
t set -s escape-time 10
if [[ "$mode" == "csi-u" ]]; then
	t set -s extended-keys always
	t set -s extended-keys-format csi-u
fi
t set -g window-size manual
t resize-window -t k -x 120 -y 40
envargs=()
for e in "${app_env[@]}"; do envargs+=(-e "$e"); done
t respawn-pane -k -t k "${envargs[@]}" "exec '$bin' -c '$cfg'"

capture_plain() { t capture-pane -p -N -t k; }
capture_ansi() { t capture-pane -p -e -N -t k; }

# settle waits until the screen has looked the same for 600ms, a blinking
# cursor aside (10s at most).
settle() {
	local same=0 size
	size="$(t display -p -t k '#{pane_width} #{pane_height}')"
	capture_ansi >"$work/settle.prev"
	for _ in $(seq 100); do
		sleep 0.1
		capture_ansi >"$work/settle.cur"
		if "$helper" same $size "$work/settle.prev" "$work/settle.cur"; then
			same=$((same + 1))
			((same >= 6)) && return 0
		else
			same=0
			mv "$work/settle.cur" "$work/settle.prev"
		fi
	done
	echo "run.sh: $(basename "$scenario"): the screen never settled" >&2
	capture_plain >&2
	return 1
}

wait_for() {
	for _ in $(seq 150); do
		capture_plain | grep -qF -- "$1" && return 0
		sleep 0.1
	done
	echo "run.sh: $(basename "$scenario"): \"$1\" never showed" >&2
	capture_plain >&2
	return 1
}

# key_name maps a config.toml key name to tmux's.
key_name() {
	local k="$1" mods="" base
	while [[ "$k" == *+?* ]]; do
		case "${k%%+*}" in
		ctrl) mods+="C-" ;;
		alt) mods+="M-" ;;
		shift) mods+="S-" ;;
		*) echo "run.sh: bad key $1" >&2; return 1 ;;
		esac
		k="${k#*+}"
	done
	case "$k" in
	enter) base=Enter ;; esc) base=Escape ;; tab) base=Tab ;; space) base=Space ;;
	backspace) base=BSpace ;; delete) base=DC ;; insert) base=IC ;;
	up) base=Up ;; down) base=Down ;; left) base=Left ;; right) base=Right ;;
	home) base=Home ;; end) base=End ;; pgup) base=PPage ;; pgdown) base=NPage ;;
	f[0-9]*) base="F${k#f}" ;;
	*) base="$k" ;;
	esac
	if [[ "$mods" == "S-" && "$base" == Tab ]]; then
		echo BTab
		return
	fi
	echo "$mods$base"
}

# mouse sends an SGR mouse report: button code, 0-based x y, M (press) or m.
mouse() {
	local seq
	seq=$(printf '\033[<%d;%d;%d%s' "$1" $(($2 + 1)) $(($3 + 1)) "$4")
	t send-keys -t k -H $(printf '%s' "$seq" | od -An -tx1)
}

text_at() {
	capture_ansi | "$helper" find "$1"
}

do_line() {
	local cmd="$1" rest="$2"
	case "$cmd" in
	key)
		for k in $rest; do t send-keys -t k "$(key_name "$k")"; done ;;
	type) t send-keys -t k -l -- "$rest" ;;
	paste)
		t set-buffer -b scenario -- "$(printf '%b' "$rest")"
		t paste-buffer -p -d -b scenario -t k ;;
	click) set -- $rest; mouse 0 "$1" "$2" M; mouse 0 "$1" "$2" m ;;
	rclick) set -- $rest; mouse 2 "$1" "$2" M; mouse 2 "$1" "$2" m ;;
	move) set -- $rest; mouse 35 "$1" "$2" M ;;
	drag) set -- $rest; mouse 0 "$1" "$2" M; mouse 32 "$3" "$4" M; mouse 0 "$3" "$4" m ;;
	wheel)
		set -- $rest
		if [[ "$1" == up ]]; then mouse 64 "$2" "$3" M; else mouse 65 "$2" "$3" M; fi ;;
	click-text) do_line click "$(text_at "$rest")" ;;
	rclick-text) do_line rclick "$(text_at "$rest")" ;;
	move-text) do_line move "$(text_at "$rest")" ;;
	drag-text)
		local dx dy text x y
		dx="${rest%% *}" rest="${rest#* }"
		dy="${rest%% *}" text="${rest#* }"
		read -r x y <<<"$(text_at "$text")"
		do_line drag "$x $y $((x + dx)) $((y + dy))" ;;
	wheel-text) do_line wheel "${rest%% *} $(text_at "${rest#* }")" ;;
	wheel-below)
		local dir n text x y
		dir="${rest%% *}" rest="${rest#* }"
		n="${rest%% *}" text="${rest#* }"
		read -r x y <<<"$(text_at "$text")"
		do_line wheel "$dir $x $((y + n))" ;;
	resize) set -- $rest; t resize-window -t k -x "$1" -y "$2" ;;
	focus)
		if [[ "$rest" == in ]]; then t send-keys -t k -H 1b 5b 49; else t send-keys -t k -H 1b 5b 4f; fi ;;
	incoming)
		local from="${rest%% *}" body="${rest#* }"
		"$helper" send "$from" alice "$body" ;;
	incoming-file)
		local from="${rest%% *}" url="${rest#* }"
		"$helper" sendfile "$from" alice "$url" ;;
	wait-for) wait_for "$rest" ;;
	mask) printf '%s\n' "$rest" >>"$out/masks" ;;
	sleep) sleep "$(awk "BEGIN{print $rest/1000}")" ;;
	capture)
		settle
		capture_ansi >"$out/$rest.ansi"
		t display -p -t k '#{cursor_x} #{cursor_y} #{cursor_flag}' >"$out/$rest.cursor"
		t display -p -t k '#{pane_width} #{pane_height}' >"$out/$rest.size" ;;
	*) echo "run.sh: unknown step: $cmd $rest" >&2; return 1 ;;
	esac
	[[ "$cmd" == capture || "$cmd" == wait-for || "$cmd" == sleep || "$cmd" == mask ]] || settle
}

# Up: the account online and bob's chat in.
wait_for "online"
wait_for "last one from me"
settle
if [[ "$width" != 120 || "$height" != 40 ]]; then
	# A fresh TUI at the scenario's size, on the daemon that's online: a
	# resize would leave the old build's caches holding the old width.
	t resize-window -t k -x "$width" -y "$height"
	t respawn-pane -k -t k "${envargs[@]}" "exec '$bin' -c '$cfg'"
	wait_for "last one from me"
	settle
fi

while IFS= read -r line || [[ -n "$line" ]]; do
	line="${line#"${line%%[![:space:]]*}"}"
	[[ -z "$line" || "$line" == \#* ]] && continue
	cmd="${line%% *}"
	rest=""
	[[ "$line" == *" "* ]] && rest="${line#* }"
	if [[ "$cmd" == require-width ]]; then
		((width >= rest)) || break
		continue
	fi
	do_line "$cmd" "$rest"
done <"$scenario"
