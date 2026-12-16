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

# render <panel|agent> <output>
#
# install.sh writes exactly two unit filenames; the memory profile is a panel
# setting now, so there is one standard render per unit. --print-unit is the
# single seam that keeps the committed files byte-identical to the installer.
render() {
	local kind=$1 out=$2
	bash "$SH" --print-unit "$kind" > "$OUT/$out"
}

render panel saopanel.service
render agent saopanel-agent.service
rm -f "$OUT/saopanel-tiny.service" "$OUT/saopanel-agent-tiny.service"

echo ">> $OUT"
ls -l "$OUT"/*.service | awk '{printf "   %-40s %s bytes\n", $9, $5}'
