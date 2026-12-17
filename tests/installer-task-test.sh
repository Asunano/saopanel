#!/usr/bin/env bash
#
# Installer task history: live/running state, terminal success/failure and log
# retention under state/install-tasks (the notification & task tray reads it).
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
INSTALLER="$ROOT/deploy/install.sh"
TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT

pass() { printf 'PASS: %s\n' "$*"; }
fail() {
	printf 'FAIL: %s\n' "$*" >&2
	exit 1
}

run_installer_lib() {
	local root=$1 script=$2
	bash -c '
		set -euo pipefail
		root=$1
		script=$2
		installer=$3
		export SAOPANEL_INSTALL_LIB_ONLY=1
		set --
		. "$installer"
		ROOT=$root
		BIN_DIR=$ROOT/bin
		STATE_DIR=$ROOT/state
		SVC_USER=saopanel
		INSTALLER_VERSION=test
		TASK_ID=${SAOPANEL_TASK_ID:-}
		TASK_TRIGGER=${SAOPANEL_TASK_TRIGGER:-}
		eval "$script"
	' _ "$root" "$script" "$INSTALLER"
}

# upgrade: existing VERSION -> 0.7.5, step progress and final success
up="$TMP/up"
mkdir -p "$up/bin" "$up/state"
printf '0.7.4\n' >"$up/VERSION"
SAOPANEL_TASK_ID="update-fixed" SAOPANEL_TASK_TRIGGER=panel run_installer_lib "$up" '
	WANT_VERSION=0.7.5
	task_begin
	say "upgrade started"
	step "3/12 package"
	RUN_LOG=$(mktemp)
	printf "+ make\nbuilt ok\n" >"$RUN_LOG"
	task_finish succeeded 0 "升级完成"
'
json="$up/state/install-tasks/update-fixed.json"
[ -f "$json" ] || fail "upgrade task JSON missing"
for needle in '"kind": "panel_update"' '"status": "succeeded"' '"progress": 100' '"exit_code":0' '"from_version": "0.7.4"' '"target": "0.7.5"'; do
	grep -q "$needle" "$json" || fail "upgrade JSON missing $needle: $(cat "$json")"
done
log="$up/state/install-tasks/update-fixed.log"
grep -q "upgrade started" "$log" || fail "task log missing say output"
grep -q "3/12 package" "$log" || fail "task log missing step output"
grep -q "built ok" "$log" || fail "task log missing command output"
pass "upgrade task records progress, success and logs"

# fresh install: no VERSION -> panel_install
fresh="$TMP/fresh"
mkdir -p "$fresh/bin" "$fresh/state"
run_installer_lib "$fresh" '
	WANT_VERSION=latest
	task_begin
	step "1/12 preflight"
	task_finish succeeded 0 "安装完成"
'
fjson=$(ls "$fresh"/state/install-tasks/*.json | head -1)
grep -q '"kind": "panel_install"' "$fjson" || fail "fresh install kind wrong"
grep -q '"status": "succeeded"' "$fjson" || fail "fresh install success missing"
pass "fresh install records panel_install task"

# failure via die -> failed + exit code + error log
bad="$TMP/bad"
mkdir -p "$bad/bin" "$bad/state"
rc=0
SAOPANEL_TASK_ID="update-fail" SAOPANEL_TASK_TRIGGER=panel run_installer_lib "$bad" '
	WANT_VERSION=0.7.5
	task_begin
	say "before failure"
	die "boom failed"
' >/dev/null 2>&1 || rc=$?
[ "$rc" -ne 0 ] || fail "failing installer returned 0"
bjson="$bad/state/install-tasks/update-fail.json"
grep -q '"status": "failed"' "$bjson" || fail "failed status missing: $(cat "$bjson")"
grep -q '"exit_code":1' "$bjson" || fail "failed exit_code missing"
grep -q 'boom failed' "$bjson" || fail "failed message missing"
grep -q 'error: boom failed' "$bad/state/install-tasks/update-fail.log" || fail "failure log missing"
pass "failed install records failure and error log"

# dry-run must not create a task
dry="$TMP/dry"
bash deploy/install.sh --root "$dry" --dry-run >/dev/null 2>&1
[ ! -e "$dry/state/install-tasks" ] || fail "dry-run created a task record"
pass "dry-run does not record a task"

# update-runner generator consumes the task id on request line 2
inner="$TMP/inner"
mkdir -p "$inner/etc"
printf '#!/bin/sh\nexit 0\n' >"$inner/etc/install.sh"
chmod +x "$inner/etc/install.sh"
bash -c '
	set -e
	export SAOPANEL_INSTALL_LIB_ONLY=1
	installer=$1
	set --
	. "$installer"
	update_runner_script
' _ "$INSTALLER" >"$TMP/update-runner"
bash -n "$TMP/update-runner" || fail "generated update-runner has syntax errors"
grep -q 'sed -n .2p.' "$TMP/update-runner" || fail "update-runner does not read task id line"
grep -q 'SAOPANEL_TASK_ID=' "$TMP/update-runner" || fail "update-runner does not pass task id"
pass "update-runner passes the queued task id to install.sh"

echo "installer-task-test: all checks passed"
