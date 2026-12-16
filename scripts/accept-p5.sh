#!/usr/bin/env bash
# P5 acceptance matrix: nothing here deletes legacy modules. The user decision
# of 2026-12-06 keeps Docker build/load/host, cron root, database trash/schema,
# file chown and logs lifecycle on their old surfaces, so this runner only
# proves the four migrated owners plus the identity/read-only paths.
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

if [ "${SKIP_GO:-0}" != 1 ]; then
	(
		umask 022
		export PATH=$ROOT/.toolchain/go/bin:$PATH
		export GOROOT=$ROOT/.toolchain/go GOPATH=$ROOT/.toolchain/gopath
		export GOCACHE=$ROOT/.toolchain/gocache GOMODCACHE=$ROOT/.toolchain/gopath/pkg/mod
		export GOPROXY=https://goproxy.cn,direct
		go test ./... -count=1
	)
else
	echo "SKIP go test"
fi

[ "${SKIP_P4:-0}" = 1 ] || run "P4 legacy surface/1C1G" bash scripts/accept-p4-rollback.sh
[ "${SKIP_P5A:-0}" = 1 ] || run "P5a enrollment" bash scripts/accept-p5a-enroll.sh
[ "${SKIP_P5B:-0}" = 1 ] || run "P5b second panel" bash scripts/accept-p5b-second-panel.sh
[ "${SKIP_P5C:-0}" = 1 ] || run "P5c appstore retirement" bash scripts/accept-p5c-appstore.sh

echo "-------------------------------------------"
if [ "$FAILED" -eq 0 ]; then
	echo "P5 ACCEPTANCE PASS"
	exit 0
fi
echo "P5 ACCEPTANCE FAIL ($FAILED)"
exit 1
