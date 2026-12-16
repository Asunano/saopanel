#!/usr/bin/env bash
# P5 identity/read-only security drill. Legacy modules are kept on purpose
# (2026-12-06 decision), so this script never deletes panel tables.
set -uo pipefail
ROOT=$(cd "$(dirname "$0")/.." && pwd)
cd "$ROOT" || exit 1

FAILED=0
run() {
	name=$1
	shift
	echo "=== $name ==="
	if "$@"; then
		echo "PASS $name"
	else
		echo "FAIL $name"
		FAILED=$((FAILED + 1))
	fi
}

[ "${SKIP_P5A:-0}" = 1 ] || run "P5a enrollment/reuse" bash scripts/accept-p5a-enroll.sh
[ "${SKIP_P5B_JWT:-0}" = 1 ] || run "P5b JWT read-only" bash scripts/accept-p5b-jwt.sh
[ "${SKIP_P5B_PANEL:-0}" = 1 ] || run "P5b second panel" bash scripts/accept-p5b-second-panel.sh

echo "-------------------------------------------"
if [ "$FAILED" -eq 0 ]; then
	echo "P5 SECURITY PASS"
	exit 0
fi
echo "P5 SECURITY FAIL ($FAILED)"
exit 1
