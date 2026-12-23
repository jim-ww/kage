#!/usr/bin/env bash
# Builds the harness helper and a seeded Prosody data directory (alice, bob
# and carol registered, bob and carol in alice's roster both ways) that
# run.sh copies for every run. Prints the variables run.sh needs, for eval:
#
#   eval "$(devtest/tui/prepare.sh SCRATCH)"
#
# Port 5222 must be free. Needs `nix develop` (prosody, openssl).
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
repo="$(cd "$here/../.." && pwd)"
scratch="$(realpath -m "${1:?usage: prepare.sh SCRATCH}")"
mkdir -p "$scratch"

# The certificate devtest/prosody generates, reused.
"$repo/devtest/prosody/setup.sh" >/dev/null

(cd "$repo" && go build -o "$scratch/helper" ./devtest/tui/helper)

dir="$scratch/prosody-seed"
rm -rf "$dir"
mkdir -p "$dir/data"
sed "s#@DIR@#$dir#g; s#$dir/certs#$repo/devtest/prosody/certs#g" \
	"$repo/devtest/prosody/prosody.cfg.lua.tmpl" >"$dir/prosody.cfg.lua"
for user in alice bob carol; do
	PROSODY_CONFIG="$dir/prosody.cfg.lua" prosodyctl register "$user" localhost "${user}pw" >/dev/null 2>&1
done

port_open() { (exec 3<>/dev/tcp/127.0.0.1/5222) 2>/dev/null; }
if port_open; then
	echo "prepare.sh: something already listens on 5222; stop devtest/prosody" >&2
	exit 1
fi
prosody --config "$dir/prosody.cfg.lua" -F >"$dir/out.log" 2>&1 &
pid=$!
trap 'kill $pid 2>/dev/null || true; wait $pid 2>/dev/null || true' EXIT
for _ in $(seq 100); do port_open && break; sleep 0.05; done
KAGE_TUI_CERT="$repo/devtest/prosody/certs/localhost.crt" "$scratch/helper" seed
kill $pid
wait $pid 2>/dev/null || true
trap - EXIT

echo "export KAGE_TUI_PRISTINE='$dir/data'"
echo "export KAGE_TUI_HELPER='$scratch/helper'"
