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

# emit <flag> <suffix> — run the dry-run plan for one profile and turn the
# "would write /etc/systemd/system/<svc>.service" blocks into files.
emit() {
	local flag=$1 suffix=$2
	bash "$SH" --dry-run $flag 2>/dev/null | awk -v out="$OUT" -v suffix="$suffix" '
		/^    \[dry-run\] write \/etc\/systemd\/system\/[a-z-]+\.service / {
			name = $0
			sub(/^.*system\//, "", name)
			sub(/\.service .*$/, "", name)
			file = out "/" name suffix ".service"
			printf "" > file
			next
		}
		file != "" && /^        \|/ {
			line = $0
			sub(/^        \| ?/, "", line)
			print line >> file
			next
		}
		file != "" { file = "" }
		{ }
	'
}

emit "" ""
emit "--tiny" "-tiny"

echo ">> $OUT"
ls -l "$OUT"/*.service | awk '{printf "   %-40s %s bytes\n", $9, $5}'
