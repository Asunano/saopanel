#!/usr/bin/env bash
#
# Build the reference units in deploy/systemd/ from the single source of truth:
# the heredocs inside deploy/install.sh. The installer is what actually writes
# the units (it has to substitute paths and ports), so generating these from the
# dry-run plan is the only way to keep them from drifting apart.
#
#   scripts/gen-units.sh [outdir]     # default: deploy/systemd
#
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
OUT=${1:-$ROOT/deploy/systemd}
SH="$ROOT/deploy/install.sh"

[ -f "$SH" ] || {
	echo "gen-units: $SH not found" >&2
	exit 1
}
mkdir -p "$OUT"

# render <panel|agent> <output> [profile flag]
#
# install.sh writes exactly two unit filenames; --tiny changes the *content*
# of saopanel.service / saopanel-agent.service instead of selecting a second
# filename. The four committed files are therefore reference renders: two
# filenames x two profiles. --print-unit is the single seam that keeps them
# byte-identical to the installer.
render() {
	local kind=$1 out=$2
	shift 2
	bash "$SH" --print-unit "$kind" "$@" > "$OUT/$out"
}

render panel saopanel.service
render agent saopanel-agent.service
render panel saopanel-tiny.service --tiny
render agent saopanel-agent-tiny.service --tiny

echo ">> $OUT"
ls -l "$OUT"/*.service | awk '{printf "   %-40s %s bytes\n", $9, $5}'
