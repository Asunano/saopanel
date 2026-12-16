#!/usr/bin/env bash
#
# migrate-docker-data-root.sh — one-time maintenance-window runbook for moving
# /var/lib/docker to <root>/docker/data (P11, plan 23 §12.2).
#
#   sudo bash deploy/migrate-docker-data-root.sh            # print the plan
#   sudo bash deploy/migrate-docker-data-root.sh --execute  # do it
#
# The default is a plan: it checks the source, disk space, target directory and
# daemon configuration, prints every command and changes nothing. --execute
# performs the window:
#
#   1. stop saopanel-agent and saopanel (only if active)
#   2. stop every running container, then docker.socket and docker
#   3. rsync -aHAX /var/lib/docker/ <root>/docker/data/
#   4. merge data-root into daemon.json (backup kept; other keys preserved)
#   5. start Docker, verify DockerRootDir and the container/image/volume counts
#   6. start the panel/agent again (only the units that were active)
#
# On any failure after step 2 the script restores the pre-migration daemon.json
# and starts Docker on the old root again. The old /var/lib/docker is only read:
# the forward path never deletes or moves it. Delete it manually after a full
# acceptance period.
#
# The target is always <root>/docker/data. deploy/docker-data-root.sh,
# install.sh, internal/paths and the installer's --purge guard all derive that
# one location, so this runbook has no --data-root switch: accepting one here
# would stop Docker, copy the whole tree and then write the wrong data-root,
# and step 5 would roll back after the whole maintenance window.
#
# This script never edits Compose projects, user files, /opt/saopanel/www or
# /opt/saopanel/data. It is not for Compose project migration (plan 23 §11.8 A).
#
set -euo pipefail

PROG=${0##*/}
SELF_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
HELPER="$SELF_DIR/docker-data-root.sh"
ROOT_DIR=${SAOPANEL_ROOT:-/opt/saopanel}
SOURCE_ROOT=/var/lib/docker
# DATA_ROOT is derived from ROOT_DIR after the flags are parsed; there is no
# option for it because the rest of P11 hard-codes <root>/docker/data.
DAEMON_JSON=${SAOPANEL_DAEMON_JSON:-/etc/docker/daemon.json}
PANEL_SVC=${SAOPANEL_SERVICE:-saopanel}
AGENT_SVC=${SAOPANEL_AGENT_SERVICE:-saopanel-agent}
EXECUTE=false

# Recorded by preflight and used by rollback.
PANEL_WAS_ACTIVE=false
AGENT_WAS_ACTIVE=false
CONFIG_EXISTED=false
CONFIG_BACKUP=""
# Set just before the first destructive step; a preflight failure must not
# stop or restart anything.
MIGRATION_STARTED=false
DOCKER_STOPPED=false
ROLLBACK_CONTAINERS=""
PRE_CONTAINERS=""
PRE_IMAGES=""
PRE_VOLUMES=""

say() { printf '%s\n' "$*"; }
note() { printf '    %s\n' "$*"; }
warn() { printf 'warning: %s\n' "$*" >&2; }
die() {
	printf 'error: %s\n' "$*" >&2
	exit 2
}

usage() {
	cat <<'EOF'
migrate-docker-data-root.sh — move Docker engine data in a maintenance window

usage: sudo bash migrate-docker-data-root.sh [options]

  --execute            perform the migration (default: print the plan only)
  --source <dir>       current Docker root (default /var/lib/docker)
  --root <dir>         install root (default /opt/saopanel, SAOPANEL_ROOT)
  --daemon-json <file> daemon.json path (default /etc/docker/daemon.json)
  -h, --help           this text

The target is fixed at <root>/docker/data. There is no --data-root option:
deploy/docker-data-root.sh, install.sh, the panel's path layout and the
--purge guard all derive that one location. Use --root to move the whole tree.

Without --execute nothing is written, stopped, started or rsync'd. The plan
still checks that the source exists, that the target is empty, and that the
target filesystem has room for the whole copy plus headroom.

Preconditions for --execute:
  * root, systemd, docker, rsync, and python3 or jq
  * the target directory is empty (except lost+found)
  * free space on the target filesystem >= source size + 10% + 64 MiB
  * a backup window: every running container and the panel/agent stop

Rollback: on failure the pre-migration daemon.json is restored and Docker is
started on the old root. /var/lib/docker is never modified by the forward path.
After a successful migration keep the old root for one acceptance period, then
remove it manually: rm -rf /var/lib/docker (only after docker info and the
panel's container/compose lists agree).
EOF
}

while [ $# -gt 0 ]; do
	case "$1" in
	--execute) EXECUTE=true ;;
	--source)
		[ $# -ge 2 ] || die "--source needs a value"
		SOURCE_ROOT=$2
		shift
		;;
	--root)
		[ $# -ge 2 ] || die "--root needs a value"
		ROOT_DIR=$2
		shift
		;;
	--data-root | --data-root=*)
		# F2: refuse before the preflight or any stop/copy. The helper has no
		# custom target, so accepting this would migrate into one directory and
		# write another.
		die "--data-root is not supported: the target is always <root>/docker/data (use --root to move the whole tree)"
		;;
	--daemon-json)
		[ $# -ge 2 ] || die "--daemon-json needs a value"
		DAEMON_JSON=$2
		shift
		;;
	-h | --help) usage; exit 0 ;;
	*) usage >&2; die "unknown argument: $1" ;;
	esac
	shift
done

SOURCE_ROOT=${SOURCE_ROOT%/}
ROOT_DIR=${ROOT_DIR%/}
# Derive the target only after --root lost its trailing slash: "<root>/" plus
# "docker/data" would otherwise keep a double slash, and the step-5 comparison
# against dockerd's canonical DockerRootDir would fail after the copy.
DATA_ROOT=$ROOT_DIR/docker/data

case "$SOURCE_ROOT" in /*) ;; *) die "--source must be absolute: $SOURCE_ROOT" ;; esac
case "$DATA_ROOT" in /*) ;; *) die "target data-root must be absolute: $DATA_ROOT" ;; esac
case "$ROOT_DIR" in /*) ;; *) die "--root must be absolute: $ROOT_DIR" ;; esac
case "$DAEMON_JSON" in /*) ;; *) die "--daemon-json must be absolute: $DAEMON_JSON" ;; esac
[ "$SOURCE_ROOT" != "/" ] || die "--source must not be /"
[ "$DATA_ROOT" != "/" ] || die "target data-root must not be /"
[ "$SOURCE_ROOT" != "$DATA_ROOT" ] || die "--source and the target <root>/docker/data are the same directory"
case "$DATA_ROOT/" in
"$SOURCE_ROOT"/*) die "the target <root>/docker/data must not be inside --source ($DATA_ROOT is under $SOURCE_ROOT)" ;;
esac
case "$SOURCE_ROOT/" in
"$DATA_ROOT"/*) die "--source must not be inside the target <root>/docker/data ($SOURCE_ROOT is under $DATA_ROOT)" ;;
esac
[ -x "$HELPER" ] || die "$HELPER is missing; keep docker-data-root.sh and install.sh beside this runbook"

if $EXECUTE; then
	[ "$(id -u)" -eq 0 ] || die "--execute needs root: sudo bash $PROG --execute"
	for bin in rsync docker systemctl; do
		command -v "$bin" >/dev/null 2>&1 || die "--execute needs $bin"
	done
	command -v python3 >/dev/null 2>&1 || command -v jq >/dev/null 2>&1 ||
		die "--execute needs python3 or jq to merge daemon.json"
fi

existing_parent() {
	local p=$1
	while [ ! -d "$p" ]; do p=$(dirname "$p"); done
	printf '%s\n' "$p"
}

docker_root_now() {
	local root=""
	if command -v docker >/dev/null 2>&1; then
		root=$(docker info --format '{{.DockerRootDir}}' 2>/dev/null) || root=""
	fi
	printf '%s' "$root"
}

docker_count() {
	local n=""
	if command -v docker >/dev/null 2>&1 && docker info >/dev/null 2>&1; then
		case "$1" in
		containers) n=$(docker ps -aq 2>/dev/null | wc -l) ;;
		images) n=$(docker images -q 2>/dev/null | wc -l) ;;
		volumes) n=$(docker volume ls -q 2>/dev/null | wc -l) ;;
		esac
	fi
	printf '%s' "${n:-unknown}"
}

unit_active() { systemctl is-active --quiet "$1" 2>/dev/null; }

# run executes a critical command, or prints it in plan mode. A failure after
# --execute triggers rollback; nothing after that point is allowed to continue.
run() {
	printf '  + %s\n' "$*"
	$EXECUTE || return 0
	"$@" || fail "command failed: $*"
}

# maybe is for commands whose absence is tolerable (docker.socket on a host
# that starts docker.service directly).
maybe() {
	printf '  + %s\n' "$*"
	$EXECUTE || return 0
	"$@" 2>/dev/null || warn "optional command failed: $*"
}

wait_for() {
	local what=$1 tries=${2:-60} i
	for i in $(seq 1 "$tries"); do
		case "$what" in
		docker-running)
			docker info >/dev/null 2>&1 && return 0
			;;
		docker-stopped)
			! systemctl is-active --quiet docker 2>/dev/null && return 0
			;;
		esac
		sleep 1
	done
	return 1
}

rollback() {
	local reason=$1 root=""
	warn "migration failed: $reason"
	if ! $EXECUTE || ! $MIGRATION_STARTED; then
		return 0
	fi
	if $DOCKER_STOPPED; then
		warn "rolling back daemon.json and starting Docker on $SOURCE_ROOT"
		systemctl stop docker.socket docker >/dev/null 2>&1 || true
		if $CONFIG_EXISTED; then
			if [ -n "$CONFIG_BACKUP" ] && [ -f "$CONFIG_BACKUP" ]; then
				cp -p "$CONFIG_BACKUP" "$DAEMON_JSON" ||
					warn "could not restore $DAEMON_JSON from $CONFIG_BACKUP"
			fi
		else
			rm -f "$DAEMON_JSON"
		fi
		systemctl start docker.socket >/dev/null 2>&1 || true
		systemctl start docker >/dev/null 2>&1 || true
		if wait_for docker-running 30; then
			root=$(docker_root_now)
			if [ "$root" = "$SOURCE_ROOT" ]; then
				warn "Docker is running on the old root again: $root"
			else
				warn "Docker started but reports DockerRootDir=$root (expected $SOURCE_ROOT)"
			fi
		else
			warn "Docker did not come back; investigate: systemctl status docker"
		fi
	fi
	# Restart the containers this run stopped, whether dockerd was restarted or
	# never reached the stop step. Already-running containers are a no-op.
	if [ -n "$ROLLBACK_CONTAINERS" ] && docker info >/dev/null 2>&1; then
		# Word splitting is intended: one container id per argument.
		# shellcheck disable=SC2086
		docker start $ROLLBACK_CONTAINERS >/dev/null 2>&1 || true
	fi
	if $PANEL_WAS_ACTIVE; then
		systemctl start "$PANEL_SVC" >/dev/null 2>&1 || warn "$PANEL_SVC did not restart"
	fi
	if $AGENT_WAS_ACTIVE; then
		systemctl start "$AGENT_SVC" >/dev/null 2>&1 || warn "$AGENT_SVC did not restart"
	fi
	warn "the copy at $DATA_ROOT is left in place; $SOURCE_ROOT was only read and is intact"
}

fail() {
	rollback "$*"
	exit 1
}

say "Docker data-root migration — P11"
say "  source      : $SOURCE_ROOT"
say "  data-root   : $DATA_ROOT"
say "  daemon.json : $DAEMON_JSON"
say "  root        : $ROOT_DIR"
say "  mode        : $($EXECUTE && echo execute || echo plan)"
say ""

# ---- preflight (read-only even with --execute) ----------------------------
[ -d "$SOURCE_ROOT" ] || die "source does not exist: $SOURCE_ROOT"
[ -r "$SOURCE_ROOT" ] || die "source is not readable: $SOURCE_ROOT"

live_root=$(docker_root_now)
if [ -n "$live_root" ] && [ "$live_root" = "$DATA_ROOT" ] &&
	[ -n "$(find "$DATA_ROOT" -mindepth 1 -maxdepth 1 -print -quit 2>/dev/null)" ]; then
	say "already migrated: DockerRootDir is $DATA_ROOT"
	say "nothing to do."
	exit 0
fi

if [ -e "$DATA_ROOT" ]; then
	extra=$(find "$DATA_ROOT" -mindepth 1 -maxdepth 1 ! -name lost+found -print -quit 2>/dev/null || true)
	if [ -n "$extra" ]; then
		die "target is not empty: $DATA_ROOT ($extra). Move it away; this runbook only fills an empty <root>/docker/data and never merges into an existing root."
	fi
fi

need_kb=$(du -sk "$SOURCE_ROOT" 2>/dev/null | awk '{print $1}')
[ -n "$need_kb" ] || die "cannot measure $SOURCE_ROOT"
parent=$(existing_parent "$DATA_ROOT")
avail_kb=$(df -Pk "$parent" 2>/dev/null | awk 'NR==2 {print $4}')
[ -n "$avail_kb" ] || die "cannot read free space for $parent"
# Need the full copy plus 10% and 64 MiB headroom (metadata, logs, in-flight
# images). The old root is retained, so the target filesystem pays twice.
need_with_slack=$((need_kb + need_kb / 10 + 65536))
say "  source size : $((need_kb / 1024)) MiB"
say "  free space  : $((avail_kb / 1024)) MiB on $(df -Pk "$parent" | awk 'NR==2 {print $6}')"
say "  required    : $((need_with_slack / 1024)) MiB (copy + 10% + 64 MiB)"
[ "$avail_kb" -ge "$need_with_slack" ] ||
	die "not enough free space: $((avail_kb / 1024)) MiB free, need $((need_with_slack / 1024)) MiB on $parent"

if [ ! -f "$HELPER" ]; then
	die "helper is missing: $HELPER"
fi
if ! $EXECUTE; then
	for bin in rsync docker systemctl; do
		command -v "$bin" >/dev/null 2>&1 ||
			warn "$bin is missing: --execute will fail until it is installed"
	done
	command -v python3 >/dev/null 2>&1 || command -v jq >/dev/null 2>&1 ||
		warn "python3/jq is missing: --execute cannot merge daemon.json"
fi

if unit_active "$AGENT_SVC"; then AGENT_WAS_ACTIVE=true; fi
if unit_active "$PANEL_SVC"; then PANEL_WAS_ACTIVE=true; fi
if [ -f "$DAEMON_JSON" ]; then CONFIG_EXISTED=true; fi

PRE_CONTAINERS=$(docker_count containers)
PRE_IMAGES=$(docker_count images)
PRE_VOLUMES=$(docker_count volumes)
say ""
say "  running containers : $PRE_CONTAINERS"
say "  images             : $PRE_IMAGES"
say "  named volumes      : $PRE_VOLUMES"
say "  panel active       : $PANEL_WAS_ACTIVE"
say "  agent active       : $AGENT_WAS_ACTIVE"
say ""

if $EXECUTE; then
	for n in "$PRE_CONTAINERS" "$PRE_IMAGES" "$PRE_VOLUMES"; do
		case "$n" in
		'' | *[!0-9]*) fail "cannot count Docker objects before the migration (is dockerd running?)" ;;
		esac
	done
fi

# ---- plan / execute -------------------------------------------------------
say "steps:"
MIGRATION_STARTED=true
if $AGENT_WAS_ACTIVE; then
	run systemctl stop "$AGENT_SVC"
fi
if $PANEL_WAS_ACTIVE; then
	run systemctl stop "$PANEL_SVC"
fi

running_ids=""
if command -v docker >/dev/null 2>&1 && docker info >/dev/null 2>&1; then
	running_ids=$(docker ps -q 2>/dev/null || true)
fi
if [ -n "$running_ids" ]; then
	ROLLBACK_CONTAINERS=$running_ids
	# Word splitting is intended: one container id per argument.
	# shellcheck disable=SC2086
	run docker stop --time 30 $running_ids
else
	note "no running containers to stop"
fi

maybe systemctl stop docker.socket
# From here a failure must bring the old root back, even if the stop itself
# failed half-way (start is idempotent).
DOCKER_STOPPED=true
run systemctl stop docker
if $EXECUTE; then
	wait_for docker-stopped 60 || fail "dockerd did not stop within 60s"
fi

run mkdir -p "$DATA_ROOT"
run rsync -aHAX --numeric-ids "$SOURCE_ROOT/" "$DATA_ROOT/"

if $EXECUTE; then
	copied_kb=$(du -sk "$DATA_ROOT" | awk '{print $1}')
	say "  copied size : $((copied_kb / 1024)) MiB"
	[ "$copied_kb" -ge $((need_kb - need_kb / 100)) ] ||
		fail "copy looks short: $copied_kb KiB vs $need_kb KiB"
	CONFIG_BACKUP="$ROOT_DIR/docker/backups/daemon-json-pre-migration.$(date -u +%Y%m%dT%H%M%SZ).json"
	run mkdir -p "$(dirname "$CONFIG_BACKUP")"
	if $CONFIG_EXISTED; then
		run cp -p "$DAEMON_JSON" "$CONFIG_BACKUP"
	else
		note "no existing $DAEMON_JSON; rollback will remove the file this run creates"
	fi
fi

run bash "$HELPER" ensure --root "$ROOT_DIR" --daemon-json "$DAEMON_JSON" --force

maybe systemctl start docker.socket
run systemctl start docker
if $EXECUTE; then
	wait_for docker-running 60 || fail "dockerd did not start within 60s"
	actual_root=$(docker_root_now)
	[ "$actual_root" = "$DATA_ROOT" ] ||
		fail "DockerRootDir is ${actual_root:-<empty>}, expected $DATA_ROOT"
	after_containers=$(docker_count containers)
	after_images=$(docker_count images)
	after_volumes=$(docker_count volumes)
	say "  containers : $PRE_CONTAINERS -> $after_containers"
	say "  images     : $PRE_IMAGES -> $after_images"
	say "  volumes    : $PRE_VOLUMES -> $after_volumes"
	[ "$after_containers" = "$PRE_CONTAINERS" ] ||
		fail "container count changed during migration ($PRE_CONTAINERS -> $after_containers)"
	[ "$after_images" = "$PRE_IMAGES" ] ||
		fail "image count changed during migration ($PRE_IMAGES -> $after_images)"
	[ "$after_volumes" = "$PRE_VOLUMES" ] ||
		fail "volume count changed during migration ($PRE_VOLUMES -> $after_volumes)"
fi

if [ "$PANEL_WAS_ACTIVE" = true ]; then
	run systemctl start "$PANEL_SVC"
fi
if [ "$AGENT_WAS_ACTIVE" = true ]; then
	run systemctl start "$AGENT_SVC"
fi

if ! $EXECUTE; then
	say ""
	say "plan only: nothing was stopped, copied or written."
	say "re-run with --execute inside the maintenance window."
	exit 0
fi

say ""
say "migration finished."
say "  DockerRootDir : $DATA_ROOT"
say "  old root      : $SOURCE_ROOT (kept; delete manually after acceptance)"
say "  daemon backup : ${CONFIG_BACKUP:-<no daemon.json before this run>}"
say ""
say "verify:"
say "  docker info --format '{{.DockerRootDir}}'"
say "  docker ps -a && docker volume ls"
say "  panel: Docker status, container list, compose list"
say ""
say "Compose projects: re-run 'docker compose up -d' (or the panel's save-and-start)"
say "to refresh the working_dir label; project files under docker/compose are unchanged."
