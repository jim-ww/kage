#!/usr/bin/env bash
# Runs the throwaway local prosody instance in the foreground, set up first if
# it isn't, or if the template changed since. Ctrl-C to stop.
set -euo pipefail

dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
if [[ "$dir/prosody.cfg.lua.tmpl" -nt "$dir/prosody.cfg.lua" ]]; then
	"$dir/setup.sh"
fi
exec prosody --config "$dir/prosody.cfg.lua" -F
