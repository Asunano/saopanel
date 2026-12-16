#!/usr/bin/env bash
#
# Repeatable local test for the P11 Docker data-root deployment helpers.
# Nothing here installs a panel, restarts Docker, moves /var/lib/docker or
# writes /etc/docker/daemon.json: deploy/docker-data-root.sh is run against
# temporary roots and daemon.json fixtures, and the migration runbook is only
# run in plan mode against a temporary source.
#
# Run: bash tests/docker-data-root-test.sh
#
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
INSTALLER="$ROOT/deploy/install.sh"
HELPER="$ROOT/deploy/docker-data-root.sh"
MIGRATE="$ROOT/deploy/migrate-docker-data-root.sh"
cd "$ROOT"

TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT

pass() { printf 'PASS: %s\n' "$*"; }
fail() {
	printf 'FAIL: %s\n' "$*" >&2
	exit 1
}

# A JSON reader independent of the implementation under test.
json_read() { # file key
	if command -v python3 >/dev/null 2>&1; then
		python3 - "$1" "$2" <<'PY'
import json, sys
with open(sys.argv[1], encoding="utf-8") as fh:
    doc = json.load(fh)
value = doc.get(sys.argv[2], "<missing>")
if isinstance(value, (dict, list)):
    print(json.dumps(value, sort_keys=True))
else:
    print(value)
PY
	else
		jq -r --arg k "$2" '.[$k] // "<missing>" | if type == "object" or type == "array" then tojson else tostring end' "$1"
	fi
}

assert_eq() { # label want got
	[ "$2" = "$3" ] || fail "$1: want [$2], got [$3]"
	pass "$1"
}

assert_contains() { # label needle text
	case "$3" in
	*"$2"*) pass "$1" ;;
	*) fail "$1: output does not contain: $2
--- output ---
$3" ;;
	esac
}

assert_not_contains() { # label needle text
	case "$3" in
	*"$2"*) fail "$1: output contains: $2
--- output ---
$3" ;;
	*) pass "$1" ;;
	esac
}

assert_mode() { # path want
	[ -e "$1" ] || fail "missing path: $1"
	local got
	got=$(stat -c '%a' "$1")
	assert_eq "mode $1" "$2" "$got"
}

backup_count() { # file
	local n
	n=$(find "$(dirname "$1")" -maxdepth 1 -name "$(basename "$1").bak.*" | wc -l)
	printf '%s' "$n"
}

sha() { sha256sum "$1" | awk '{print $1}'; }

# ---- syntax (shellcheck is not installed on every host) -------------------
for f in "$INSTALLER" "$HELPER" "$MIGRATE"; do
	bash -n "$f" || fail "bash -n $f"
done
pass "bash -n: install.sh, docker-data-root.sh, migrate-docker-data-root.sh"
if command -v shellcheck >/dev/null 2>&1; then
	shellcheck -x "$HELPER" "$MIGRATE" || fail "shellcheck"
	pass "shellcheck: docker-data-root.sh, migrate-docker-data-root.sh"
else
	printf 'SKIP: shellcheck not installed (bash -n used instead)\n'
fi

# ---- JSON merge, through each available implementation --------------------
runtimes=""
command -v python3 >/dev/null 2>&1 && runtimes="$runtimes python3"
command -v jq >/dev/null 2>&1 && runtimes="$runtimes jq"
[ -n "$runtimes" ] || fail "need python3 or jq"

for runtime in $runtimes; do
	case_dir="$TMP/$runtime"
	mkdir -p "$case_dir"
	root="$case_dir/root"
	daemon="$case_dir/daemon.json"
	export SAOPANEL_JSON_RUNTIME=$runtime
	export SAOPANEL_ROOT=$root
	export SAOPANEL_DAEMON_JSON=$daemon

	# layout
	bash "$HELPER" layout >/dev/null
	for d in docker docker/data docker/compose docker/binds docker/backups/compose; do
		[ -d "$root/$d" ] || fail "[$runtime] layout missing $d"
	done
	assert_mode "$root/docker" 711
	assert_mode "$root/docker/data" 700
	assert_mode "$root/docker/compose" 700
	assert_mode "$root/docker/binds" 755
	assert_mode "$root/docker/backups/compose" 700
	pass "[$runtime] layout modes (docker 0711, data/compose/backups 0700, binds 0755)"

	# a new daemon.json gets exactly data-root
	bash "$HELPER" merge >/dev/null
	[ -f "$daemon" ] || fail "[$runtime] merge did not create $daemon"
	assert_eq "[$runtime] new file data-root" "$root/docker/data" "$(json_read "$daemon" data-root)"
	assert_mode "$daemon" 644

	# existing keys survive, including nested objects and unknown keys
	cat >"$daemon" <<'JSON'
{
  "registry-mirrors": ["https://docker.1ms.run"],
  "log-driver": "json-file",
  "log-opts": {"max-size": "10m", "max-file": "3"},
  "features": {"buildkit": true},
  "data-root": "/var/lib/docker"
}
JSON
	pre_sha=$(sha "$daemon")
	rc=0
	bash "$HELPER" merge >/dev/null 2>&1 || rc=$?
	assert_eq "[$runtime] merge refuses a different data-root without --force" 3 "$rc"
	assert_eq "[$runtime] refused merge leaves the file unchanged" "$pre_sha" "$(sha "$daemon")"

	bash "$HELPER" merge --force >/dev/null
	assert_eq "[$runtime] merged data-root" "$root/docker/data" "$(json_read "$daemon" data-root)"
	assert_eq "[$runtime] registry-mirrors kept" '["https://docker.1ms.run"]' "$(json_read "$daemon" registry-mirrors)"
	assert_eq "[$runtime] log-driver kept" "json-file" "$(json_read "$daemon" log-driver)"
	assert_eq "[$runtime] log-opts kept" '{"max-file": "3", "max-size": "10m"}' "$(json_read "$daemon" log-opts)"
	assert_eq "[$runtime] features kept" '{"buildkit": true}' "$(json_read "$daemon" features)"
	[ "$(backup_count "$daemon")" -eq 1 ] || fail "[$runtime] expected one daemon.json backup, got $(backup_count "$daemon")"
	pass "[$runtime] existing keys preserved and one backup written"

	# idempotent: a second merge rewrites nothing and adds no backup
	merged_sha=$(sha "$daemon")
	bash "$HELPER" merge --force >/dev/null
	assert_eq "[$runtime] second merge leaves the file byte-identical" "$merged_sha" "$(sha "$daemon")"
	assert_eq "[$runtime] second merge creates no backup" 1 "$(backup_count "$daemon")"

	# dry-run writes nothing
	rm -f "$daemon"
	bash "$HELPER" merge --dry-run >/dev/null
	[ ! -e "$daemon" ] || fail "[$runtime] --dry-run created $daemon"
	pass "[$runtime] --dry-run writes nothing"

	# invalid JSON is refused, never replaced, and leaves no backup
	rm -f "$case_dir"/daemon.json.bak.*
	printf '{"registry-mirrors": [' >"$daemon"
	pre_sha=$(sha "$daemon")
	rc=0
	bash "$HELPER" merge --force >/dev/null 2>&1 || rc=$?
	[ "$rc" -ne 0 ] || fail "[$runtime] invalid JSON was accepted"
	assert_eq "[$runtime] invalid JSON left byte-identical" "$pre_sha" "$(sha "$daemon")"
	assert_eq "[$runtime] invalid JSON creates no backup" 0 "$(backup_count "$daemon")"
	printf '[]\n' >"$daemon"
	rc=0
	bash "$HELPER" merge --force >/dev/null 2>&1 || rc=$?
	[ "$rc" -ne 0 ] || fail "[$runtime] a JSON array was accepted as daemon.json"
	pass "[$runtime] invalid JSON / non-object refused"

	# an existing restrictive mode is preserved (proxy credentials)
	mode_file="$case_dir/private-daemon.json"
	printf '{"data-root": "/var/lib/docker", "proxies": {"https-proxy": "http://u:p@proxy:3128"}}\n' >"$mode_file"
	chmod 0600 "$mode_file"
	bash "$HELPER" merge --root "$case_dir/root-mode" --daemon-json "$mode_file" --force >/dev/null
	assert_mode "$mode_file" 600
	assert_eq "[$runtime] proxy settings kept" '{"https-proxy": "http://u:p@proxy:3128"}' "$(json_read "$mode_file" proxies)"
	pass "[$runtime] existing daemon.json mode preserved"

	# a symlinked daemon.json is edited through the link, not replaced
	link_target="$case_dir/real-daemon.json"
	link="$case_dir/link-daemon.json"
	printf '{"log-driver": "json-file"}\n' >"$link_target"
	ln -s "$(basename "$link_target")" "$link"
	bash "$HELPER" merge --root "$case_dir/root-link" --daemon-json "$link" >/dev/null
	[ -L "$link" ] || fail "[$runtime] merge replaced the daemon.json symlink"
	assert_eq "[$runtime] symlink target merged" "$case_dir/root-link/docker/data" "$(json_read "$link_target" data-root)"
	assert_eq "[$runtime] symlink keeps other keys" "json-file" "$(json_read "$link_target" log-driver)"
	assert_eq "[$runtime] symlink backup sits beside the target" 1 "$(backup_count "$link_target")"
	ln -s "$case_dir/no-such-target" "$case_dir/dangling.json"
	rc=0
	bash "$HELPER" merge --root "$case_dir/root-link" --daemon-json "$case_dir/dangling.json" >/dev/null 2>&1 || rc=$?
	[ "$rc" -ne 0 ] || fail "[$runtime] dangling daemon.json symlink was accepted"
	pass "[$runtime] symlinked daemon.json handled"

	# ensure on a host without Docker (test seam): layout + config, idempotent
	daemon2="$case_dir/daemon2.json"
	SAOPANEL_DOCKER_ASSUME_ABSENT=1 bash "$HELPER" ensure \
		--root "$case_dir/root2" --daemon-json "$daemon2" >/dev/null
	assert_eq "[$runtime] ensure (no Docker) data-root" "$case_dir/root2/docker/data" "$(json_read "$daemon2" data-root)"
	SAOPANEL_DOCKER_ASSUME_ABSENT=1 bash "$HELPER" ensure \
		--root "$case_dir/root2" --daemon-json "$daemon2" >/dev/null
	assert_eq "[$runtime] ensure is idempotent" 0 "$(backup_count "$daemon2")"
	SAOPANEL_DOCKER_ASSUME_ABSENT=1 bash "$HELPER" check \
		--root "$case_dir/root2" --daemon-json "$daemon2" >/dev/null ||
		fail "[$runtime] check should pass after ensure"
	pass "[$runtime] ensure/check on a fresh host"

	# check reports 3 before the file exists
	rc=0
	SAOPANEL_DOCKER_ASSUME_ABSENT=1 bash "$HELPER" check \
		--root "$case_dir/root3" --daemon-json "$case_dir/missing.json" >/dev/null 2>&1 || rc=$?
	assert_eq "[$runtime] check without data-root" 3 "$rc"

	# ensure leaves a broken daemon.json for its owner to fix
	printf '{"registry-mirrors": [' >"$case_dir/broken.json"
	broken_sha=$(sha "$case_dir/broken.json")
	rc=0
	SAOPANEL_DOCKER_ASSUME_ABSENT=1 bash "$HELPER" ensure \
		--root "$case_dir/root4" --daemon-json "$case_dir/broken.json" >/dev/null 2>&1 || rc=$?
	assert_eq "[$runtime] ensure reports a broken daemon.json as pending" 3 "$rc"
	assert_eq "[$runtime] ensure leaves broken JSON byte-identical" "$broken_sha" "$(sha "$case_dir/broken.json")"
done

# ---- --purge guard in install.sh ------------------------------------------
purge_root="$TMP/purge-root"
mkdir -p "$purge_root/docker/data/overlay2"
printf 'layer\n' >"$purge_root/docker/data/overlay2/layer"
rc=0
bash -c '
	set -euo pipefail
	export SAOPANEL_INSTALL_LIB_ONLY=1
	export SAOPANEL_ROOT="$1"
	installer=$2
	set --
	. "$installer"
	docker_purge_guard
' _ "$purge_root" "$INSTALLER" >/dev/null 2>&1 || rc=$?
[ "$rc" -ne 0 ] || fail "--purge guard accepted a non-empty Docker data-root"
pass "--purge refuses a non-empty Docker data-root"

mkdir -p "$TMP/empty-purge/docker/data"
bash -c '
	set -euo pipefail
	export SAOPANEL_INSTALL_LIB_ONLY=1
	export SAOPANEL_ROOT="$1"
	installer=$2
	set --
	. "$installer"
	docker_purge_guard
' _ "$TMP/empty-purge" "$INSTALLER" >/dev/null || fail "--purge guard rejected an empty data-root"
pass "--purge accepts an empty Docker data-root"

# ---- installer installs both helpers beside the cached installer ----------
helper_root="$TMP/helper-root"
helper_pkg="$TMP/helper-pkg"
mkdir -p "$helper_pkg/pkg" "$helper_root/etc"
cp "$HELPER" "$MIGRATE" "$INSTALLER" "$helper_pkg/pkg/"
bash -c '
	set -euo pipefail
	export SAOPANEL_INSTALL_LIB_ONLY=1
	export SAOPANEL_ROOT="$1"
	installer=$2
	work_root=$3
	set --
	. "$installer"
	WORK=$work_root
	install_docker_helpers
' _ "$helper_root" "$INSTALLER" "$helper_pkg" >/dev/null
for f in docker-data-root.sh migrate-docker-data-root.sh; do
	[ -x "$helper_root/etc/$f" ] || fail "installer did not install $f into <root>/etc"
done
pass "installer installs both operator scripts into <root>/etc"

# ---- migration runbook: plan mode only -----------------------------------
mig="$TMP/migration"
mkdir -p "$mig/src/overlay2" "$mig/src/containers"
head -c 1048576 /dev/zero >"$mig/src/overlay2/blob"
out=$(bash "$MIGRATE" --source "$mig/src" --root "$mig/root" --daemon-json "$mig/daemon.json" 2>&1) ||
	fail "migration plan failed: $out"
assert_contains "migration plan shows rsync" 'rsync -aHAX --numeric-ids' "$out"
assert_contains "migration plan shows daemon merge" 'docker-data-root.sh ensure' "$out"
assert_contains "migration plan shows the verify start" 'systemctl start docker' "$out"
assert_contains "migration plan is explicit about not executing" 'plan only' "$out"
[ ! -e "$mig/root/docker/data" ] || fail "migration plan created the target directory"
pass "migration plan prints the window without writing"

# F2: the target is fixed. deploy/docker-data-root.sh, install.sh, the panel's
# path layout and the --purge guard all derive <root>/docker/data, so the
# runbook must not advertise or accept anything else. A trailing-slash --root
# must not leak a double slash into the step-5 DockerRootDir comparison either.
assert_not_contains "help does not advertise a custom target" \
	'--data-root <dir>' "$(bash "$MIGRATE" --help 2>&1)"
out=$(bash "$MIGRATE" --source "$mig/src" --root "$mig/root/" --daemon-json "$mig/daemon.json" 2>&1) ||
	fail "migration plan with a trailing-slash root failed: $out"
assert_contains "migration plan canonicalises the target" \
	"data-root   : $mig/root/docker/data" "$out"
SAOPANEL_ROOT="$mig/root/" SAOPANEL_DAEMON_JSON="$mig/daemon.json" \
	bash "$HELPER" merge >/dev/null || fail "helper merge failed"
assert_eq "helper merge target matches the runbook target" \
	"$mig/root/docker/data" "$(json_read "$mig/daemon.json" data-root)"

rc=0
out=$(bash "$MIGRATE" --source "$mig/src" --root "$mig/root" \
	--data-root "$mig/custom" 2>&1) || rc=$?
[ "$rc" -ne 0 ] || fail "migration accepted --data-root"
assert_contains "migration explains the unsupported target" \
	'--data-root is not supported' "$out"
assert_not_contains "unsupported --data-root fails before the plan" 'steps:' "$out"
assert_not_contains "unsupported --data-root stops nothing" 'systemctl stop' "$out"
[ ! -e "$mig/custom" ] || fail "unsupported --data-root created its target"
pass "migration rejects --data-root before stopping or copying"

rc=0
bash "$MIGRATE" --source "$mig/src" --root "$mig/root" \
	--data-root="$mig/custom" >/dev/null 2>&1 || rc=$?
[ "$rc" -ne 0 ] || fail "migration accepted --data-root=<value>"
pass "migration rejects --data-root=<value>"

# The remaining target guards stay reachable through --source: the canonical
# target is <root>/docker/data, so a source at, around or below it is refused.
rc=0
bash "$MIGRATE" --source "$mig/root/docker/data" --root "$mig/root" >/dev/null 2>&1 || rc=$?
[ "$rc" -ne 0 ] || fail "migration accepted source == data-root"
pass "migration refuses source == the canonical target"

rc=0
bash "$MIGRATE" --source "$mig" --root "$mig/root" >/dev/null 2>&1 || rc=$?
[ "$rc" -ne 0 ] || fail "migration accepted a data-root inside the source"
pass "migration refuses the canonical target inside the source"

rc=0
bash "$MIGRATE" --source "$mig/root/docker/data/nested" --root "$mig/root" >/dev/null 2>&1 || rc=$?
[ "$rc" -ne 0 ] || fail "migration accepted a source inside the data-root"
pass "migration refuses a source inside the target"

mkdir -p "$mig/root/docker/data"
printf 'x\n' >"$mig/root/docker/data/junk"
rc=0
bash "$MIGRATE" --source "$mig/src" --root "$mig/root" --daemon-json "$mig/daemon.json" >/dev/null 2>&1 || rc=$?
[ "$rc" -ne 0 ] || fail "migration plan accepted a non-empty target"
pass "migration refuses a non-empty target"

printf '\nall docker data-root deployment tests passed\n'
