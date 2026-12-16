#!/usr/bin/env bash
#
# docker-data-root.sh — ensure Docker's engine data lives under
# <root>/docker/data without discarding the operator's daemon.json.
#
#   sudo bash deploy/docker-data-root.sh ensure
#   sudo bash deploy/docker-data-root.sh check
#   sudo bash deploy/docker-data-root.sh layout --dry-run
#   sudo bash deploy/docker-data-root.sh merge --force
#
# ensure  create the layout and write "data-root" when it is safe. A running
#         daemon with data in /var/lib/docker is never switched: that needs the
#         maintenance window in deploy/migrate-docker-data-root.sh. Exit 3 says
#         a deliberate step is pending.
# layout  only create <root>/docker/{data,compose,binds,backups/compose}.
# merge   write data-root into daemon.json, keeping every other key. Refuses an
#         existing different data-root unless --force.
# check   print configured/running/expected roots; exit 3 when not applied.
#
# The implementation is deliberately single-sourced: this script sources
# deploy/install.sh through its library seam (the same seam the tests use) and
# calls the real installer functions. Keep the two files in one directory.
#
# This script never starts or restarts dockerd and never moves data.
#
set -euo pipefail

PROG=${0##*/}
SELF_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
INSTALLER="$SELF_DIR/install.sh"

MODE=ensure
ROOT_ARG=${SAOPANEL_ROOT:-/opt/saopanel}
DAEMON_ARG=${SAOPANEL_DAEMON_JSON:-/etc/docker/daemon.json}
DRY_RUN_ARG=false
FORCE_ARG=false

say() { printf '%s\n' "$*"; }
note() { printf '    %s\n' "$*"; }
warn() { printf 'warning: %s\n' "$*" >&2; }
die() {
	printf 'error: %s\n' "$*" >&2
	exit 2
}

usage() {
	cat <<'EOF'
docker-data-root.sh — keep Docker engine data under <root>/docker/data

usage: sudo bash docker-data-root.sh [ensure|layout|merge|check] [options]

  ensure   create the layout; merge data-root into daemon.json when safe
           (default). Exit 3 means the operator has to migrate or resolve an
           existing data-root first.
  layout   create <root>/docker/{data,compose,binds,backups/compose} only.
  merge    write data-root into daemon.json, keeping other keys. Refuses to
           replace a different data-root unless --force is given.
  check    print configured, running and expected roots; exit 3 if not applied.

  --root <dir>          install root (default /opt/saopanel, SAOPANEL_ROOT)
  --daemon-json <file>  daemon.json path (default /etc/docker/daemon.json,
                        SAOPANEL_DAEMON_JSON; used by the tests)
  --force               write data-root although daemon.json names another
                        root or /var/lib/docker still holds data. Use only
                        after deploy/migrate-docker-data-root.sh copied it.
  --dry-run             print what would change; write nothing
  -h, --help            this text

The tree: <root>/docker/{data,compose,binds,backups/compose}
  data/  dockerd data-root (0700 root:root)
  compose/  default Compose projects (0700)
  binds/  default single-container bind root (0755)
  backups/compose/  Compose file backups (0700)
EOF
}

while [ $# -gt 0 ]; do
	case "$1" in
	ensure | layout | merge | check) MODE=$1 ;;
	--root)
		[ $# -ge 2 ] || die "--root needs a value"
		ROOT_ARG=$2
		shift
		;;
	--daemon-json)
		[ $# -ge 2 ] || die "--daemon-json needs a value"
		DAEMON_ARG=$2
		shift
		;;
	--force) FORCE_ARG=true ;;
	--dry-run) DRY_RUN_ARG=true ;;
	-h | --help) usage; exit 0 ;;
	*) usage >&2; die "unknown argument: $1" ;;
	esac
	shift
done

case "$ROOT_ARG" in
/*) ;;
*) die "--root must be an absolute path: $ROOT_ARG" ;;
esac
case "$DAEMON_ARG" in
/*) ;;
*) die "--daemon-json must be an absolute path: $DAEMON_ARG" ;;
esac
[ "$DAEMON_ARG" != "/" ] || die "--daemon-json must name a file, not /"
[ -f "$INSTALLER" ] ||
	die "$INSTALLER is missing; docker-data-root.sh must stay beside install.sh (the panel keeps both in <root>/etc)"

# install.sh parses its own argv at top level and derives ROOT from
# SAOPANEL_ROOT. Give it no arguments and the values this script settled on,
# then use its library seam so nothing is installed or restarted.
export SAOPANEL_ROOT=$ROOT_ARG
export SAOPANEL_DAEMON_JSON=$DAEMON_ARG
set --
SAOPANEL_INSTALL_LIB_ONLY=1
# shellcheck source=install.sh
. "$INSTALLER"
DRY_RUN=$DRY_RUN_ARG
FORCE_DOCKER_DATA_ROOT=$FORCE_ARG
NO_DOCKER_DATA_ROOT=false

docker_check() {
	local live cfg
	live=$(docker_current_root)
	cfg=""
	if [ -e "$DAEMON_JSON" ]; then
		daemon_json_validate "$DAEMON_JSON"
		cfg=$(daemon_json_data_root "$DAEMON_JSON")
	fi
	say "root        : $ROOT"
	say "data-root   : $DOCKER_DATA_DIR"
	say "daemon.json : $DAEMON_JSON"
	say "configured  : ${cfg:-<unset>}"
	say "running     : ${live:-<daemon not reachable>}"
	if [ "$live" = "$DOCKER_DATA_DIR" ] ||
		{ [ "$cfg" = "$DOCKER_DATA_DIR" ] && { [ -z "$live" ] || [ "$live" = "$DOCKER_DATA_DIR" ]; }; }; then
		say "state       : ok"
		return 0
	fi
	if [ "$cfg" = "$DOCKER_DATA_DIR" ]; then
		warn "daemon.json is correct but the running daemon still uses ${live:-its old root}; restart docker to apply"
	else
		warn "data-root is not applied"
	fi
	return 3
}

case "$MODE" in
layout)
	docker_layout_ensure
	;;
merge)
	rc=0
	daemon_json_merge "$DAEMON_JSON" "$DOCKER_DATA_DIR" "$FORCE_ARG" || rc=$?
	exit "$rc"
	;;
check)
	docker_check
	;;
ensure)
	rc=0
	ensure_docker_data_root || rc=$?
	case "$rc" in
	3)
		case "$DOCKER_DATA_ROOT_ACTION" in
		migrate)
			note "next: sudo bash $SELF_DIR/migrate-docker-data-root.sh --execute"
			;;
		conflict)
			note "next: inspect $DAEMON_JSON, or pass --force after deciding"
			;;
		esac
		;;
	esac
	exit "$rc"
	;;
esac
