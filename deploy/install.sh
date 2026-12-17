#!/usr/bin/env bash
#
# saopanel installer — one command, idempotent, reversible (06 §3).
#
#   sudo bash install.sh --dry-run      # print the plan, change nothing
#   sudo bash install.sh --upgrade      # same command, idempotent
#   sudo bash install.sh --uninstall    # keep data
#   sudo bash install.sh --uninstall --purge
#
# Memory profile (standard / tiny) is a panel setting (panel.yaml memory_profile),
# not an install flag. Switch it in the panel under Settings -> Panel -> Memory
# profile; a panel restart applies it and node agents sync on reconnect.
#
# What this script installs: exactly two of our own binaries, saopanel and
# saopanel-agent. It does NOT install nginx / PHP / MySQL / Redis / Docker, does
# not touch SSH, iptables, firewalld or ufw, and never writes crontab (06 §3.4).
#
# P11 exception, explicit: it creates <root>/docker/{data,compose,binds,
# backups} and, when it is safe, merges "data-root": "<root>/docker/data" into
# /etc/docker/daemon.json, keeping every other key. It never restarts dockerd
# and never moves /var/lib/docker: an existing Docker with data keeps its root
# until the operator runs deploy/migrate-docker-data-root.sh in a maintenance
# window. --no-docker-data-root opts out of the daemon.json write.
#
# Safety rules this file is held to (06 §3.5):
#   * set -euo pipefail, every expansion quoted, temp dir removed on exit;
#   * https only, no redirect to http, checksum failure is fatal — no bypass;
#   * a supplied Ed25519 public key makes latest.txt and SHA256SUMS signatures
#     mandatory for network and offline installs; without one the install says
#     clearly it is UNSIGNED;
#   * an upgrade refuses to go backwards unless the operator explicitly allows
#     it; crossing a major version needs an extra acknowledgement;
#   * the node token is copied with install(1) and never printed.
#
set -euo pipefail
umask 022

PROG=${0##*/}
INSTALLER_VERSION="0.3.0"

# Release base. The network path accepts both layouts:
#
#   <base>/<channel>/latest.txt   a generic static mirror (scripts/mirror.sh)
#   <base>/latest.txt             flat GitHub Release assets
#
# The two layouts are tried as a set (latest + signature, package + SHA256SUMS
# + signature), never mixed, so a file from one origin cannot be paired with a
# signature from another. A published installer also carries the root it was
# built for (BUILTIN_RELEASE_BASE_URL). A GitHub asset and the mirror use the
# same flat/channel layouts, so either origin works without special cases.
# GitHub roots may fall back to the official mirrors under the same pinned
# signature trust according to --mirror-mode/SAOPANEL_MIRROR_MODE (default
# auto). BUILTIN_RELEASE_BASE_URL is baked into a published install.sh by
# scripts/release.sh, so the script downloads packages from the release it came
# from (or its official mirrors). Keep this assignment on one line: that is the
# injection point.
BUILTIN_RELEASE_BASE_URL="${SAOPANEL_BUILTIN_RELEASE_BASE_URL:-}"
# Some HubProxy mirrors rewrite URLs in text assets by prefixing a dead
# loopback origin (https://127.0.0.1/https://github.com/...). Recover the
# original GitHub root so mirror-mode fallback still sees a valid base.
case "$BUILTIN_RELEASE_BASE_URL" in
https://127.0.0.1/https://github.com/*)
	BUILTIN_RELEASE_BASE_URL="${BUILTIN_RELEASE_BASE_URL#https://127.0.0.1/}"
	;;
esac

BASE_URL="${SAOPANEL_BASE_URL:-${BUILTIN_RELEASE_BASE_URL:-https://github.com/Asunano/saopanel/releases/latest/download}}"
BASE_URL=${BASE_URL%/}
BASE_URL_EXPLICIT=false
[ -n "${SAOPANEL_BASE_URL:-}" ] && BASE_URL_EXPLICIT=true

# A pinned Ed25519 public key makes release metadata verification mandatory.
# Accepted forms are base64 of the raw 32-byte key, SubjectPublicKeyInfo DER, or
# PEM. The value itself is never printed. Without it the installer continues
# with SHA256 only, but prints an explicit UNSIGNED warning.
#
# BUILTIN_RELEASE_PUBKEY is a trust anchor baked into a published install.sh by
# scripts/release.sh. That line is the injection point; keep the assignment on
# one line with no leading whitespace. An explicit SAOPANEL_RELEASE_PUBKEY or
# --pubkey overrides it, and --pubkey-file is an alternative to a shell
# argument. The release-pubkey.txt asset is never trusted implicitly: fetching
# a key from the same origin as the signatures would only prove self-consistency.
BUILTIN_RELEASE_PUBKEY="${SAOPANEL_BUILTIN_RELEASE_PUBKEY:-}"
RELEASE_PUBKEY_EXPLICIT="${SAOPANEL_RELEASE_PUBKEY:-}"
RELEASE_PUBKEY_FILE="${SAOPANEL_RELEASE_PUBKEY_FILE:-}"
RELEASE_PUBKEY=""
PUBKEY_PEM=""

# One root holds everything the panel owns: binaries, config, state, site
# sources, logs, manifests and the unit bodies (docs/design/path-model.md §1).
# Only three pointers stay outside it (§5): the systemd unit directory, the host
# nginx include directory and /run.
#
# ROOT is the single knob. --root and SAOPANEL_ROOT override it; the derived
# paths below are filled in after the flags are parsed, so an override reaches
# every one of them.
ROOT="${SAOPANEL_ROOT:-/opt/saopanel}"

# Filled by derive_paths() once ROOT is final. BIN_DIR holds our two binaries;
# APP_MANIFEST_DIR is where a manifest lives. Both are root-owned and read-only
# for everyone else: the agent verifies what it installs against the manifest
# directory, so a manifest the panel (or the panel's user) could rewrite would be
# a signature that signs itself.
BIN_DIR=""
APP_MANIFEST_DIR=""
# ETC_DIR holds panel.yaml, agent/ (root-only) and nginx/ (the include body).
ETC_DIR=""
# STATE_DIR is the panel's own state: database, node token, certs, site configs.
STATE_DIR=""
# LOG_DIR splits site logs (log/sites) from application logs (log/apps).
LOG_DIR=""
# WEB_ROOT is where a site's files live (M3). The panel's unit lists it in
# ReadWritePaths with a "-" prefix so the unit still starts on a host that has
# no web root yet - and a path that is absent when the unit starts stays
# read-only under ProtectSystem=strict. So it has to exist before the panel
# starts, which is what ensure_dirs is for. The agent no longer needs a slot
# allowlist: P9-4 makes its terminal a full root shell.
WEB_ROOT=""
# APPS_DIR / APP_DATA_DIR are the store's immutable program trees and the
# applications' mutable data (uninstall keeps the latter).
APPS_DIR=""
APP_DATA_DIR=""
# UNIT_SRC_DIR holds the real unit files; UNIT_DIR (/etc/systemd/system) only
# gets symlinks pointing into it, because systemd reads nowhere else.
UNIT_SRC_DIR=""
AGENT_ETC_DIR=""
PANEL_CONFIG=""
AGENT_CONFIG=""
AGENT_TOKEN=""
NGINX_INCLUDE=""

# P11: the panel-owned Docker tree. data/ is dockerd's data-root, compose/ is
# the default Compose project root, binds/ is the default single-container bind
# root and backups/compose/ holds Compose file backups (plan 23 §12.1). The
# daemon file is outside the root on purpose: Docker owns it together with
# anything the operator configured there (registry mirrors, log-driver, proxy).
DOCKER_ROOT=""
DOCKER_DATA_DIR=""
DOCKER_COMPOSE_DIR=""
DOCKER_BINDS_DIR=""
DOCKER_BACKUPS_DIR=""
# Docker's own default, used only to decide whether a switch would hide data.
DOCKER_LOCAL_ROOT=/var/lib/docker
# SAOPANEL_DAEMON_JSON is a test seam (tests/docker-data-root-test.sh) and lets
# a hardened host keep the file elsewhere; the default is Docker's own path.
DAEMON_JSON=${SAOPANEL_DAEMON_JSON:-/etc/docker/daemon.json}
FORCE_DOCKER_DATA_ROOT=false
NO_DOCKER_DATA_ROOT=false
# Set by ensure_docker_data_root when it returns 3, so the caller can print the
# right next step ("migrate" vs "resolve the existing config").
DOCKER_DATA_ROOT_ACTION=""

# The three pointers outside the root (path-model §5). UNIT_DIR is where systemd
# looks; NGINX_CONF_DIR is the include directory of the host's own nginx, which
# the host, not us, decides.
UNIT_DIR=/etc/systemd/system
NGINX_CONF_DIR=/etc/nginx/conf.d
PANEL_SVC=saopanel
AGENT_SVC=saopanel-agent
UPDATE_SVC=saopanel-update
SVC_USER=saopanel
# WEB_USER is the account site PHP runs as. An app names it in its manifest
# (runtime.user) and the installer is the only thing that creates it: a package
# that could mint its own UID would be choosing its own privileges. No home (the
# path is a placeholder that is never created) and no login shell - nothing ever
# logs in as this account, it only runs php-fpm.
WEB_USER=www-php
WEB_HOME=/nonexistent
# DB_GROUP is the shared group between the panel account and the packaged
# database servers. It owns their sockets and data directories; www-php is
# deliberately not a member.
DB_GROUP=saopanel-db
MIN_DISK_KB=204800   # 200 MB

# ---- defaults -------------------------------------------------------------
PORT=""              # empty: pick a random port in 20000-31999 (06 §3.2.1)
ENTRANCE_PATH=""     # empty: generate ten characters from crypto/rand
NO_SECRET=false
CHANNEL=stable
MIRROR_MODE="${SAOPANEL_MIRROR_MODE:-auto}"
# Host printed in the login URLs. Empty means: probe the public IPv4 first,
# then fall back to the host's outbound interface address.
PUBLIC_IP="${SAOPANEL_PUBLIC_IP:-}"
WANT_VERSION=latest
TARGET_VERSION=""
VERSION_RELATION=unknown
PROXY=""
NO_AGENT=false
AGENT_ONLY=false
OFFLINE_PKG=""
DRY_RUN=false
ALLOW_DOWNGRADE=false
FORCE_DOWNGRADE=false
DO_UNINSTALL=false
PURGE=false
# FORCE_CLEAN overrides the old-layout refusal. It installs the new root and
# leaves the old tree untouched: 0.x has no migration, and deleting an
# operator's /www or /var/lib/saopanel is not the installer's call.
FORCE_CLEAN=false
AGENT_SERVER=""
PRINT_UNIT=""
VERBOSE=false
NO_CLEAR=false

WORK=""
RUN_LOG=""
# CONFIG_CHANGED is set when this run actually rewrote panel.yaml (a first
# install, or entrance_ensure filling in missing keys). A config change needs a
# restart even when the binary did not change, otherwise --no-secret would
# report success while the old process keeps gating "/".
CONFIG_CHANGED=false
# The UNSIGNED explanation is printed once per install; offline directories can
# otherwise produce the same three-line warning for latest.txt and SHA256SUMS.
UNSIGNED_WARNED=false

# ---- install task record --------------------------------------------------
# Every real install/upgrade records one task row plus its log under
# $STATE_DIR/install-tasks so the panel's 通知与任务 tray can show live progress
# and keep the log after success or failure. Paths and state are initialized by
# task_begin once the root/state slots are known; before that these helpers are
# harmless no-ops (dry-run, --print-unit, uninstall and non-root preflight never
# create a task).
TASK_ID="${SAOPANEL_TASK_ID:-}"
TASK_TRIGGER="${SAOPANEL_TASK_TRIGGER:-}"
TASK_DIR=""
TASK_JSON=""
TASK_LOG=""
TASK_KIND=""
TASK_TARGET=""
TASK_FROM=""
TASK_STATUS=""
TASK_PROGRESS=0
TASK_MESSAGE=""
TASK_CREATED=""
TASK_STARTED=""
TASK_FINISHED=""
TASK_EXIT=""
TASK_ERROR=""
TASK_DONE=false
TASK_RUNLOG_DONE=false

task_now() { date -u +%Y-%m-%dT%H:%M:%SZ; }

task_json_escape() {
	printf '%s' "$1" | tr '\n\r\t' '   ' | sed 's/\\/\\\\/g; s/"/\\"/g'
}

task_log() {
	[ -n "${TASK_LOG:-}" ] || return 0
	local level=${1:-info}
	shift || true
	printf '%s %s %s\n' "$(task_now)" "$level" "$*" >>"$TASK_LOG" 2>/dev/null || true
}

task_write_state() {
	[ -n "${TASK_JSON:-}" ] || return 0
	local tmp="$TASK_DIR/.${TASK_ID}.$$.tmp"
	local extra=""
	[ -n "${TASK_STARTED:-}" ] && extra="$extra,\"started_at\":\"$(task_json_escape "$TASK_STARTED")\""
	[ -n "${TASK_FINISHED:-}" ] && extra="$extra,\"finished_at\":\"$(task_json_escape "$TASK_FINISHED")\""
	[ -n "${TASK_EXIT:-}" ] && extra="$extra,\"exit_code\":${TASK_EXIT}"
	cat >"$tmp" 2>/dev/null <<JSON || return 0
{
  "id": "$(task_json_escape "$TASK_ID")",
  "kind": "$(task_json_escape "$TASK_KIND")",
  "target": "$(task_json_escape "${TASK_TARGET:-}")",
  "from_version": "$(task_json_escape "${TASK_FROM:-}")",
  "node_id": "panel",
  "status": "$(task_json_escape "${TASK_STATUS:-}")",
  "progress": ${TASK_PROGRESS:-0},
  "message": "$(task_json_escape "${TASK_MESSAGE:-}")",
  "trigger": "$(task_json_escape "${TASK_TRIGGER:-}")",
  "created_at": "$(task_json_escape "${TASK_CREATED:-}")"$extra
}
JSON
	chmod 0640 "$tmp" 2>/dev/null || true
	chown root:"$SVC_USER" "$tmp" 2>/dev/null || true
	mv -f "$tmp" "$TASK_JSON" 2>/dev/null || true
	chmod 0750 "$TASK_DIR" 2>/dev/null || true
	chown "$SVC_USER:$SVC_USER" "$TASK_DIR" 2>/dev/null || true
}

task_step() {
	[ -n "${TASK_JSON:-}" ] || return 0
	local label=$1 head cur tot pct
	head=${label%% *}
	case "$head" in
	*/*)
		cur=${head%%/*}
		tot=${head##*/}
		case "$cur$tot" in
		*[!0-9]*) ;;
		*)
			if [ "$tot" -gt 0 ] 2>/dev/null; then
				pct=$((cur * 100 / tot))
				[ "$pct" -gt 99 ] && pct=99
				TASK_PROGRESS=$pct
			fi
			;;
		esac
		;;
	esac
	TASK_MESSAGE="$label"
	task_write_state
}

task_begin() {
	$DRY_RUN && return 0
	$DO_UNINSTALL && return 0
	$AGENT_ONLY && return 0
	[ "$(id -u)" -eq 0 ] || return 0
	TASK_DIR="$STATE_DIR/install-tasks"
	mkdir -p "$TASK_DIR" 2>/dev/null || return 0
	chmod 0750 "$TASK_DIR" 2>/dev/null || true
	chown "$SVC_USER:$SVC_USER" "$TASK_DIR" 2>/dev/null || true
	local installed=""
	if [ -x "$BIN_DIR/saopanel" ]; then
		installed=$("$BIN_DIR/saopanel" -version 2>/dev/null | awk '{print $2}' || true)
	fi
	if [ -z "$installed" ] && [ -f "$ROOT/VERSION" ]; then
		installed=$(head -n 1 "$ROOT/VERSION" 2>/dev/null | tr -d '[:space:]' || true)
	fi
	TASK_FROM=$installed
	if [ -n "$installed" ] || [ -e "$BIN_DIR/saopanel" ]; then
		TASK_KIND=panel_update
	else
		TASK_KIND=panel_install
	fi
	local id="${TASK_ID:-}"
	case "$id" in
	"" | *[!A-Za-z0-9._-]* | *..*) id="" ;;
	esac
	if [ -z "$id" ]; then
		if [ "$TASK_KIND" = panel_update ]; then
			id="update-$(date -u +%Y%m%dT%H%M%SZ)-$$"
		else
			id="install-$(date -u +%Y%m%dT%H%M%SZ)-$$"
		fi
	fi
	TASK_ID=$id
	TASK_JSON="$TASK_DIR/$TASK_ID.json"
	TASK_LOG="$TASK_DIR/$TASK_ID.log"
	TASK_CREATED=$(task_now)
	TASK_STARTED=$TASK_CREATED
	TASK_STATUS=running
	TASK_PROGRESS=0
	TASK_MESSAGE="安装器启动"
	TASK_TARGET="${WANT_VERSION:-latest}"
	case "${TASK_TRIGGER:-}" in
	"" | *[!A-Za-z0-9._-]*) TASK_TRIGGER=cli ;;
	esac
	if [ "$TASK_KIND" = panel_install ] && [ "$TASK_TRIGGER" = cli ]; then
		TASK_TRIGGER=installer
	fi
	: >"$TASK_LOG" 2>/dev/null || true
	chmod 0640 "$TASK_LOG" 2>/dev/null || true
	chown root:"$SVC_USER" "$TASK_LOG" 2>/dev/null || true
	task_write_state
	task_log info "saopanel installer $INSTALLER_VERSION: $TASK_KIND -> ${TASK_TARGET} (task $TASK_ID)"
}

task_flush_runlog() {
	$TASK_RUNLOG_DONE && return 0
	TASK_RUNLOG_DONE=true
	[ -n "${TASK_LOG:-}" ] || return 0
	[ -n "${RUN_LOG:-}" ] && [ -s "$RUN_LOG" ] || return 0
	local line
	while IFS= read -r line || [ -n "$line" ]; do
		task_log info "$line"
	done < <(tail -n 1000 "$RUN_LOG" 2>/dev/null || true)
}

task_prune() {
	[ -d "${TASK_DIR:-}" ] || return 0
	ls -1t "$TASK_DIR"/*.json 2>/dev/null | awk 'NR > 50 {print}' | while IFS= read -r f; do
		rm -f "$f" "${f%.json}.log" 2>/dev/null || true
	done
}

task_finish() {
	[ -n "${TASK_JSON:-}" ] || return 0
	[ "$TASK_DONE" = "true" ] && return 0
	local status=$1 rc=${2:-0} msg=${3:-}
	TASK_DONE=true
	TASK_STATUS=$status
	TASK_EXIT=$rc
	[ -n "$msg" ] && TASK_MESSAGE=$msg
	TASK_FINISHED=$(task_now)
	if [ "$status" = "succeeded" ]; then
		TASK_PROGRESS=100
		task_flush_runlog
		task_log info "任务完成：${TASK_MESSAGE:-$status}"
	else
		task_flush_runlog
		task_log error "任务失败（退出码 $rc）：${TASK_MESSAGE:-$status}"
	fi
	task_write_state
	chmod 0750 "$TASK_DIR" 2>/dev/null || true
	chown "$SVC_USER:$SVC_USER" "$TASK_DIR" 2>/dev/null || true
	chown root:"$SVC_USER" "$TASK_JSON" "$TASK_LOG" 2>/dev/null || true
	chmod 0640 "$TASK_JSON" "$TASK_LOG" 2>/dev/null || true
	task_prune
}

# ---- output ---------------------------------------------------------------
say()  { printf '%s\n' "$*"; task_log info "$*"; }
note() { printf '    %s\n' "$*"; task_log info "    $*"; }
warn() { printf 'warning: %s\n' "$*" >&2; task_log warn "warning: $*"; }
die()  { printf 'error: %s\n' "$*" >&2; TASK_ERROR="$*"; task_log error "error: $*"; task_finish failed 1 "$*"; exit 1; }
step() { printf '\n==> %s\n' "$*"; task_log info ""; task_log info "==> $*"; task_step "$*"; }

# run: execute, or print in dry-run. The plan must be readable, so dry-run
# prints the exact argv instead of a paraphrase.
#
# Interactive installs hide per-command output: it is captured and shown only
# when the command fails, or streamed live with --verbose. Steps and key facts
# still print, so the operator sees progress without a wall of systemctl noise.
run() {
	if $DRY_RUN; then
		printf '    [dry-run] %s\n' "$*"
		task_log info "    [dry-run] $*"
		return 0
	fi
	if $VERBOSE; then
		task_log info "+ $*"
		"$@"
		return $?
	fi
	if [ -z "$RUN_LOG" ]; then
		RUN_LOG=$(mktemp "${TMPDIR:-/tmp}/saopanel-install.XXXXXX.log") ||
			die "cannot create a log file for command output"
	fi
	printf '+ %s\n' "$*" >>"$RUN_LOG"
	if "$@" >>"$RUN_LOG" 2>&1; then
		return 0
	fi
	printf 'error: command failed: %s\n' "$*" >&2
	printf '       last output:\n' >&2
	tail -n 40 "$RUN_LOG" | sed 's/^/       /' >&2
	# Return instead of exit: callers that tolerate failure ("|| true") must
	# still be able to handle it; set -e aborts everyone else.
	return 1
}

cleanup() {
	local rc=$?
	set +e
	if [ -n "${TASK_JSON:-}" ] && [ "${TASK_DONE:-false}" != "true" ]; then
		if [ "$rc" -eq 0 ]; then
			local done_msg="升级完成"
			[ "${TASK_KIND:-}" = "panel_install" ] && done_msg="安装完成"
			task_finish succeeded 0 "$done_msg"
		else
			task_finish failed "$rc" "${TASK_ERROR:-安装/升级失败（退出码 $rc）}"
		fi
	fi
	if [ -n "$RUN_LOG" ] && [ -f "$RUN_LOG" ]; then
		rm -f "$RUN_LOG"
	fi
	if [ -n "$WORK" ] && [ -d "$WORK" ]; then
		rm -rf "$WORK"
	fi
}
trap cleanup EXIT

usage() {
	cat <<'EOF'
saopanel installer

usage: sudo bash install.sh [options]

  (--tiny has moved to the panel: Settings -> Panel -> Memory profile)
  --port <n>            listen port (default: random in 20000-31999)
  --path <segment>      one-time entrance path (default: random ten characters)
  --no-secret           disable the entrance gate: "/" is reachable directly
  --root <dir>          install root (default /opt/saopanel; SAOPANEL_ROOT works too)
  --data <dir>          alias of --root, kept for existing scripts
  --force-clean         install the new root even though an old layout exists
                        (nothing is migrated and the old tree is not deleted)
  --channel <c>         stable | beta (default stable)
  --version <v>         release version, default latest
  --base-url <url>      release root (or set SAOPANEL_BASE_URL); accepts
                        <base>/<channel>/ and flat <base>/ asset layouts
  --mirror-mode <m>     GitHub download policy: auto | direct | mirror
                        (default auto; SAOPANEL_MIRROR_MODE works too).
                        auto tries GitHub then the official mirrors; direct
                        and mirror force one side. Non-GitHub base URLs are
                        always used as given.
  --pubkey <base64>     Ed25519 release public key; verifies latest.txt and
                        SHA256SUMS signatures (or set SAOPANEL_RELEASE_PUBKEY)
  --pubkey-file <file>  read the same key from a file (SAOPANEL_RELEASE_PUBKEY_FILE)
  --proxy <url>         proxy for downloads, e.g. http://127.0.0.1:7890
  --offline <dir|tar.gz>
                        install from a local package or a release directory
  --no-agent            control plane only; the node agent is installed elsewhere
  --agent-only          node agent only (for container mode B / extra nodes)
  --no-docker-data-root do not write /etc/docker/daemon.json; the
                        <root>/docker/{data,compose,binds,backups} layout is
                        still created
  --force-docker-data-root
                        write data-root even though /var/lib/docker holds data;
                        only after deploy/migrate-docker-data-root.sh copied it,
                        or when the daemon is known to be unused
  --server <ws-url>     agent-only: panel endpoint (default ws://127.0.0.1:8080/agent)
  --public-ip <ip|host> host/IP printed in the login URLs (default: auto-detect
                        the public IPv4; SAOPANEL_PUBLIC_IP works too)
  --upgrade             same as a plain run: idempotent upgrade
  --allow-downgrade     allow a downgrade within the same major version
  --force-downgrade     allow a cross-major downgrade; prints an irreversible
                        data warning and does not make the data reversible
  --verbose             stream every command (default: steps and key facts only)
  --no-clear            keep the install log instead of clearing before the summary
                        (SAOPANEL_LANG=en prints the English summary)
  --dry-run             print every action, write nothing
  --print-unit <panel|agent>
                        print the reference unit content and exit
  --uninstall           remove binaries and units; data and config are kept
  --purge               with --uninstall: also delete data, logs and config
  -h, --help            this text

release trust:
  With --pubkey / --pubkey-file / SAOPANEL_RELEASE_PUBKEY, latest.txt.sig and
  SHA256SUMS.sig are mandatory for both network and --offline installs, and
  verified with OpenSSL before the package hash is trusted. A published
  install.sh can also carry a built-in key from scripts/release.sh. An offline
  directory with a pinned key must contain SHA256SUMS and SHA256SUMS.sig.
  Without a key, an explicit "未验签（UNSIGNED）" warning is printed and only
  TLS/SHA256 is checked.

upgrade policy:
  A lower target version is refused with downgrade_blocked. Same-major
  downgrades need --allow-downgrade; cross-major downgrades need
  --force-downgrade and warn that database migrations are not reversible.
  Installing the same version again is an idempotent no-op upgrade.

exit codes: 0 ok, 1 failure (nothing is left half-installed), 2 usage error.
EOF
}

# ---- argument parsing -----------------------------------------------------
need_value() { [ $# -ge 2 ] || die "$1 needs a value (see --help)"; }
validate_release_version() {
	[ "$1" != latest ] ||
		die "release version must be concrete, not 'latest'"
	[[ $1 =~ ^[A-Za-z0-9][A-Za-z0-9._+-]*$ ]] ||
		die "invalid release version (letters, digits, . _ + - only): $1"
}

# ---- version policy -------------------------------------------------------
# Versions are release tags such as 0.1.0, v0.1.0, 0.1.0-rc.2 or
# 0.1.0-local-20261201T110301Z. Ordering is semver-like: the leading v is
# ignored, the numeric dotted core is compared first, a prerelease sorts before
# the release, and build metadata (+...) is ignored. This is implemented in awk
# so the installer does not depend on GNU sort -V (BusyBox, BSD and mawk hosts
# all work).
version_has_numeric_core() {
	local v=${1#[vV]}
	[[ $v =~ ^[0-9]+(\.[0-9]+)*([-+._][A-Za-z0-9._+-]+)?$ ]]
}

version_display() {
	local v=${1#[vV]}
	printf '%s' "${v%%+*}"
}

version_major() {
	local v major
	v=${1#[vV]}
	major=${v%%.*}
	printf '%s' "$((10#$major))"
}

version_compare() {
	LC_ALL=C awk -v a="$1" -v b="$2" '
	function strip(s,   p) {
		sub(/^[vV]/, "", s)
		p = index(s, "+")
		if (p) s = substr(s, 1, p - 1)
		return s
	}
	function coreof(s,   p) {
		p = index(s, "-")
		return p ? substr(s, 1, p - 1) : s
	}
	function preof(s,   p) {
		p = index(s, "-")
		return p ? substr(s, p + 1) : ""
	}
	function cmpcore(x, y,   nx, ny, ax, ay, i, u, v) {
		nx = split(x, ax, ".")
		ny = split(y, ay, ".")
		for (i = 1; i <= nx || i <= ny; i++) {
			u = (i <= nx ? ax[i] + 0 : 0)
			v = (i <= ny ? ay[i] + 0 : 0)
			if (u < v) return -1
			if (u > v) return 1
		}
		return 0
	}
	function cmppre(x, y,   nx, ny, ax, ay, i, u, v) {
		if (x == "" && y == "") return 0
		if (x == "") return 1
		if (y == "") return -1
		nx = split(x, ax, "[.-]")
		ny = split(y, ay, "[.-]")
		for (i = 1; i <= nx || i <= ny; i++) {
			if (i > nx) return -1
			if (i > ny) return 1
			u = ax[i]
			v = ay[i]
			if (u ~ /^[0-9]+$/ && v ~ /^[0-9]+$/) {
				if (u + 0 < v + 0) return -1
				if (u + 0 > v + 0) return 1
			} else if (u ~ /^[0-9]+$/) {
				return -1
			} else if (v ~ /^[0-9]+$/) {
				return 1
			} else if (u < v) {
				return -1
			} else if (u > v) {
				return 1
			}
		}
		return 0
	}
	BEGIN {
		a = strip(a)
		b = strip(b)
		c = cmpcore(coreof(a), coreof(b))
		if (c != 0) {
			print c
			exit
		}
		print cmppre(preof(a), preof(b))
	}'
}

# versions_equal normalizes the optional v prefix and compares with the same
# ordering used by the downgrade policy.
versions_equal() {
	if version_has_numeric_core "$1" && version_has_numeric_core "$2"; then
		if [ "$(version_compare "$1" "$2")" -eq 0 ]; then
			return 0
		fi
		return 1
	fi
	if [ "$1" = "$2" ]; then
		return 0
	fi
	return 1
}

# installed_version reads what is actually on disk. The binary is authoritative
# because a failed install can leave VERSION ahead of the restored .prev binary;
# VERSION is the fallback for a cross-arch binary that cannot execute or an
# older install that predates the file. Output is empty on a fresh host.
installed_version() {
	local v="" bin bins=("$BIN_DIR/saopanel" "$BIN_DIR/saopanel-agent")
	if $AGENT_ONLY; then
		bins=("$BIN_DIR/saopanel-agent" "$BIN_DIR/saopanel")
	fi
	for bin in "${bins[@]}"; do
		[ -x "$bin" ] || continue
		v=$("$bin" -version 2>/dev/null | awk 'NR == 1 { print $2; exit }' || true)
		v=${v#[vV]}
		if version_has_numeric_core "$v"; then
			printf '%s' "$v"
			return 0
		fi
	done
	if [ -f "$ROOT/VERSION" ]; then
		v=$(head -n 1 "$ROOT/VERSION" 2>/dev/null | tr -d '[:space:]' || true)
		v=${v#[vV]}
		if version_has_numeric_core "$v"; then
			printf '%s' "$v"
		fi
	fi
	return 0
}

# version_from_package_name is the last-resort target version for a legacy
# package without a VERSION file. It only accepts the documented release
# naming, so a custom file name still needs --version.
version_from_package_name() {
	local base v
	base=$(basename "$1")
	case "$base" in
	saopanel_*_linux_"${ARCH}".tar.gz) ;;
	*) return 1 ;;
	esac
	v=${base#saopanel_}
	v=${v%_linux_"${ARCH}".tar.gz}
	version_has_numeric_core "$v" || return 1
	printf '%s' "$v"
}

# resolve_target_version fills TARGET_VERSION from the package's top-level
# VERSION file (release.sh writes one) or from an explicit --version. A package
# whose VERSION disagrees with --version is refused before any host path is
# touched.
resolve_target_version() {
	local pkgver=""
	if [ -f "$WORK/pkg/VERSION" ]; then
		pkgver=$(head -n 1 "$WORK/pkg/VERSION" 2>/dev/null | tr -d '[:space:]' || true)
	fi
	if [ -n "$pkgver" ]; then
		validate_release_version "$pkgver"
		if [ "$WANT_VERSION" != latest ] && ! versions_equal "$pkgver" "$WANT_VERSION"; then
			die "package VERSION ($pkgver) does not match requested version ($WANT_VERSION)"
		fi
		TARGET_VERSION=$pkgver
	elif [ "$WANT_VERSION" != latest ]; then
		TARGET_VERSION=$WANT_VERSION
	elif [ -n "${TGZ:-}" ]; then
		TARGET_VERSION=$(version_from_package_name "$TGZ" || true)
	fi
	if [ -n "$TARGET_VERSION" ]; then
		validate_release_version "$TARGET_VERSION"
		note "version : package $(version_display "$TARGET_VERSION")"
		if [ -n "${TASK_JSON:-}" ]; then
			TASK_TARGET=$TARGET_VERSION
			task_write_state
		fi
	else
		warn "version : package has no VERSION file and no --version; downgrade protection cannot run"
	fi
}

# enforce_downgrade_policy is the upgrade gate. It runs after the package is
# unpacked (so the version is the package's, not a server's claim) and before
# the database backup or any binary replacement.
enforce_downgrade_policy() {
	local installed target cmp imajor tmajor
	installed=$(installed_version)
	target=${TARGET_VERSION:-}
	if [ -z "$installed" ]; then
		VERSION_RELATION=unknown
		note "version : no installed version detected (fresh install or legacy); downgrade check skipped"
		return 0
	fi
	if [ -z "$target" ]; then
		VERSION_RELATION=unknown
		warn "version : target version unknown; downgrade check skipped"
		return 0
	fi
	if ! version_has_numeric_core "$installed" || ! version_has_numeric_core "$target"; then
		VERSION_RELATION=unknown
		warn "version : cannot compare '$installed' -> '$target'; downgrade check skipped"
		return 0
	fi
	note "version : installed $(version_display "$installed"), target $(version_display "$target")"
	cmp=$(version_compare "$target" "$installed")
	case "$cmp" in
	0)
		VERSION_RELATION=same
		note "version : same version; upgrade is idempotent"
		return 0
		;;
	1)
		VERSION_RELATION=upgrade
		return 0
		;;
	-1) VERSION_RELATION=downgrade ;;
	*) die "internal error: version comparison returned '$cmp'" ;;
	esac

	imajor=$(version_major "$installed")
	tmajor=$(version_major "$target")
	if [ "$imajor" != "$tmajor" ]; then
		if $FORCE_DOWNGRADE; then
			warn "强制降级（--force-downgrade）：$(version_display "$installed") -> $(version_display "$target")，跨大版本 $imajor -> $tmajor。"
			warn "数据库 schema 只前进不后退；新版本可能已经迁移数据，旧二进制读取新 schema 可能失败或损坏数据。"
			warn "这不可逆。继续前请确认已有 $STATE_DIR/saopanel.db 的独立备份；安装器随后还会再复制一份。"
			return 0
		fi
		die "downgrade_blocked: installed $(version_display "$installed") is newer than target $(version_display "$target") and the major version differs ($imajor -> $tmajor).
       Refusing a cross-major downgrade. Migrations are forward-only and data may already be in the new schema.
       If you accept that irreversible risk, re-run with --force-downgrade."
	fi
	if $ALLOW_DOWNGRADE || $FORCE_DOWNGRADE; then
		warn "downgrade allowed: $(version_display "$installed") -> $(version_display "$target") (same major $imajor)"
		warn "keep a backup of $STATE_DIR/saopanel.db; migrations are forward-only"
		return 0
	fi
	die "downgrade_blocked: installed $(version_display "$installed") is newer than target $(version_display "$target").
       Re-run with --allow-downgrade to accept a same-major downgrade, or pin the newer release."
}

while [ $# -gt 0 ]; do
	case "$1" in
	--tiny) die "--tiny 已移除：请在面板 设置 → 面板 → 内存档位 中切换" ;;
	--port) need_value "$@"; PORT=$2; shift ;;
	--port=*) PORT=${1#*=} ;;
	--path) need_value "$@"; ENTRANCE_PATH=$2; shift ;;
	--path=*) ENTRANCE_PATH=${1#*=} ;;
	--no-secret) NO_SECRET=true ;;
	--root) need_value "$@"; ROOT=$2; shift ;;
	--root=*) ROOT=${1#*=} ;;
	--data) need_value "$@"; ROOT=$2; shift ;;
	--data=*) ROOT=${1#*=} ;;
	--force-clean) FORCE_CLEAN=true ;;
	--base-url) need_value "$@"; BASE_URL=$2; BASE_URL_EXPLICIT=true; shift ;;
	--base-url=*) BASE_URL=${1#*=} ;;
	--mirror-mode) need_value "$@"; MIRROR_MODE=$2; shift ;;
	--mirror-mode=*) MIRROR_MODE=${1#*=} ;;
	--channel) need_value "$@"; CHANNEL=$2; shift ;;
	--channel=*) CHANNEL=${1#*=} ;;
	--version) need_value "$@"; WANT_VERSION=$2; shift ;;
	--version=*) WANT_VERSION=${1#*=} ;;
	--pubkey) need_value "$@"; RELEASE_PUBKEY_EXPLICIT=$2; shift ;;
	--pubkey=*) RELEASE_PUBKEY_EXPLICIT=${1#*=} ;;
	--pubkey-file) need_value "$@"; RELEASE_PUBKEY_FILE=$2; shift ;;
	--pubkey-file=*) RELEASE_PUBKEY_FILE=${1#*=} ;;
	--proxy) need_value "$@"; PROXY=$2; shift ;;
	--proxy=*) PROXY=${1#*=} ;;
	--offline) need_value "$@"; OFFLINE_PKG=$2; shift ;;
	--offline=*) OFFLINE_PKG=${1#*=} ;;
	--allow-downgrade) ALLOW_DOWNGRADE=true ;;
	--force-downgrade) FORCE_DOWNGRADE=true; ALLOW_DOWNGRADE=true ;;
	--server) need_value "$@"; AGENT_SERVER=$2; shift ;;
	--server=*) AGENT_SERVER=${1#*=} ;;
	--public-ip) need_value "$@"; PUBLIC_IP=$2; shift ;;
	--public-ip=*) PUBLIC_IP=${1#*=} ;;
	--print-unit) need_value "$@"; PRINT_UNIT=$2; shift ;;
	--print-unit=*) PRINT_UNIT=${1#*=} ;;
	--no-agent) NO_AGENT=true ;;
	--agent-only) AGENT_ONLY=true ;;
	--no-docker-data-root) NO_DOCKER_DATA_ROOT=true ;;
	--force-docker-data-root) FORCE_DOCKER_DATA_ROOT=true ;;
	--upgrade) : ;; # accepted for compatibility: a plain run already upgrades
	--verbose) VERBOSE=true ;;
	--no-clear) NO_CLEAR=true ;;
	--dry-run) DRY_RUN=true ;;
	--uninstall) DO_UNINSTALL=true ;;
	--purge) PURGE=true ;;
	-h | --help) usage; exit 0 ;;
	*) usage >&2; die "unknown argument: $1" ;;
	esac
	shift
done

if [ -n "$PORT" ]; then
	[[ $PORT =~ ^[0-9]+$ ]] && [ "$PORT" -ge 1 ] && [ "$PORT" -le 65535 ] ||
		die "invalid --port: $PORT"
fi
ENTRANCE_PATH=${ENTRANCE_PATH#/}
ENTRANCE_PATH=${ENTRANCE_PATH%/}
if [ -n "$ENTRANCE_PATH" ]; then
	[[ $ENTRANCE_PATH =~ ^[A-Za-z0-9]{6,32}$ ]] ||
		die "--path must be 6-32 letters/digits, no slashes: $ENTRANCE_PATH"
	case "$ENTRANCE_PATH" in
	*[O0Il1]*) die "--path must not contain O, 0, I, l or 1 (they are easy to mistype)" ;;
	esac
fi
# The root is the one path every other path is derived from, and --purge deletes
# it recursively: refuse the two spellings that would take the machine with it.
if [ "$ROOT" = "/" ]; then
	die "--root must not be /"
fi
ROOT=${ROOT%/}
case "$ROOT" in /*) ;; *) die "--root must be an absolute path: $ROOT" ;; esac
case "$ROOT" in *" "*) die "--root must not contain spaces: $ROOT" ;; esac
case "$ROOT" in / | /opt | /var | /var/lib | /usr | /etc) die "--root is too broad: $ROOT" ;; esac
case "$CHANNEL" in stable | beta) ;; *) die "--channel must be stable or beta, got: $CHANNEL" ;; esac
[ "$WANT_VERSION" = latest ] || validate_release_version "$WANT_VERSION"

BASE_URL=${BASE_URL%/}
case "$BASE_URL" in
https://127.0.0.1/https://github.com/*)
	BASE_URL="${BASE_URL#https://127.0.0.1/}"
	;;
esac
case "$BASE_URL" in
https://*) ;;
http://127.0.0.1 | http://127.0.0.1[:/]* | http://localhost | http://localhost[:/]* | \
	http://'[::1]' | http://'[::1]'[:/]*) ;;
*)
	die "--base-url/SAOPANEL_BASE_URL must use https (plain http is allowed only on loopback for tests): $BASE_URL"
	;;
esac
case "$BASE_URL" in
*[[:space:]]*) die "--base-url/SAOPANEL_BASE_URL must not contain whitespace" ;;
esac

case "$PUBLIC_IP" in
*[[:space:]/\\\"\']*) die "--public-ip/SAOPANEL_PUBLIC_IP must be a bare IP or hostname: $PUBLIC_IP" ;;
esac

MIRROR_MODE=$(printf '%s' "$MIRROR_MODE" | sed 's/^[[:space:]]*//; s/[[:space:]]*$//' | tr '[:upper:]' '[:lower:]')
case "$MIRROR_MODE" in
auto | direct | mirror) ;;
*) die "--mirror-mode/SAOPANEL_MIRROR_MODE must be auto, direct or mirror: $MIRROR_MODE" ;;
esac

# GitHub Releases is the default origin. In auto mode it is tried first and
# the official mirrors take over after a failure/timeout under the same pinned
# signature trust; direct and mirror force one origin class. Non-GitHub base
# URLs (custom static mirrors, loopback tests) are never rewritten.
BASES=("$BASE_URL")
case "$BASE_URL" in
https://github.com/*)
	case "$MIRROR_MODE" in
	direct) BASES=("$BASE_URL") ;;
	mirror)
		BASES=("https://mirror-axis.drxian.qzz.io/$BASE_URL" "https://v4.gh-proxy.org/$BASE_URL")
		;;
	auto)
		BASES=("$BASE_URL" "https://mirror-axis.drxian.qzz.io/$BASE_URL" "https://v4.gh-proxy.org/$BASE_URL")
		;;
	esac
	;;
esac

if [ -n "$RELEASE_PUBKEY_FILE" ]; then
	[ -z "$RELEASE_PUBKEY_EXPLICIT" ] ||
		die "set only one of --pubkey, --pubkey-file and SAOPANEL_RELEASE_PUBKEY"
	[ -f "$RELEASE_PUBKEY_FILE" ] ||
		die "release public key file not found: $RELEASE_PUBKEY_FILE"
	RELEASE_PUBKEY=$(tr -d '[:space:]' <"$RELEASE_PUBKEY_FILE")
	[ -n "$RELEASE_PUBKEY" ] || die "release public key file is empty: $RELEASE_PUBKEY_FILE"
else
	RELEASE_PUBKEY=$RELEASE_PUBKEY_EXPLICIT
fi
[ -n "$RELEASE_PUBKEY" ] || RELEASE_PUBKEY=$BUILTIN_RELEASE_PUBKEY

$PURGE && ! $DO_UNINSTALL && die "--purge only makes sense with --uninstall"
$AGENT_ONLY && $NO_AGENT && die "--no-agent and --agent-only contradict each other"
if [ -n "$AGENT_SERVER" ] && ! $AGENT_ONLY; then
	die "--server is only meaningful with --agent-only"
fi

# ---- derived paths --------------------------------------------------------
# Everything below is a slot of the root (path-model §2). Deriving them here,
# after --root has had its say, is what keeps a test root self-contained.
BIN_DIR=$ROOT/bin
ETC_DIR=$ROOT/etc
STATE_DIR=$ROOT/state
LOG_DIR=$ROOT/log
WEB_ROOT=$ROOT/www
APP_MANIFEST_DIR=$ROOT/share/manifests
APPS_DIR=$ROOT/apps
APP_DATA_DIR=$ROOT/data
UNIT_SRC_DIR=$ROOT/units
AGENT_ETC_DIR=$ETC_DIR/agent
PANEL_CONFIG=$ETC_DIR/panel.yaml
AGENT_CONFIG=$AGENT_ETC_DIR/agent.yaml
AGENT_TOKEN=$AGENT_ETC_DIR/token
# The include body lives in the root; the host nginx gets a symlink to it (§5).
NGINX_INCLUDE=$ETC_DIR/nginx/saopanel.conf
# P11 Docker tree (plan 23 §12.1). Keep these four slots and the daemon file in
# one place: install.sh, deploy/docker-data-root.sh and the migration runbook
# all derive from ROOT, so --root moves the whole tree including the data-root.
DOCKER_ROOT=$ROOT/docker
DOCKER_DATA_DIR=$DOCKER_ROOT/data
DOCKER_COMPOSE_DIR=$DOCKER_ROOT/compose
DOCKER_BINDS_DIR=$DOCKER_ROOT/binds
DOCKER_BACKUPS_DIR=$DOCKER_ROOT/backups/compose

# ---- small helpers --------------------------------------------------------

# arch maps uname -m onto the release naming (06 §3.3 step 1).
arch() {
	case "$(uname -m)" in
	x86_64 | amd64) echo amd64 ;;
	aarch64 | arm64) echo arm64 ;;
	armv7l | armv6l) echo armv7 ;;
	*) die "unsupported architecture: $(uname -m) (need amd64, arm64 or armv7)" ;;
	esac
}

# existing_parent walks up until an existing directory is found, so the disk
# check works before the install root exists.
existing_parent() {
	local p=$1
	while [ ! -d "$p" ]; do p=$(dirname "$p"); done
	printf '%s\n' "$p"
}

unit_active() { systemctl is-active --quiet "$1" 2>/dev/null; }

port_busy() {
	local p=$1
	(exec 3<>"/dev/tcp/127.0.0.1/$p") 2>/dev/null
}

# rand_port: a port in the 20000-31999 window, below the kernel's ephemeral
# range (32768+). /dev/urandom is the shell's crypto/rand.
rand_port() {
	local n
	n=$(od -An -N2 -tu2 /dev/urandom | awk '{print $1}')
	printf '%s' $((20000 + n % 12000))
}

# pick_port draws at most three times (06 §3.2.1). The bind is probed with
# /dev/tcp rather than parsing `ss -lnt`: same kernel answer, no iproute2
# dependency.
pick_port() {
	local i p
	for i in 1 2 3; do
		p=$(rand_port)
		if ! port_busy "$p"; then
			printf '%s' "$p"
			return 0
		fi
	done
	return 1
}

# rand_path: ten characters, crypto/rand, excluding O/0/I/l/1.
rand_path() {
	local s=""
	while [ ${#s} -lt 10 ]; do
		s+=$(head -c 64 /dev/urandom | LC_ALL=C tr -dc 'ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789')
	done
	printf '%s' "${s:0:10}"
}

# cfg_path FILE a.b.c — reads a dotted YAML value. Deliberately tiny: it only
# ever reads the file this script writes, and a full YAML parser is not
# something a shell installer should pretend to be. Indentation defines the
# nesting, which is exactly how our own config is written.
cfg_path() {
	awk -v want="$2" '
		function trim(s) { sub(/^[[:space:]]+/, "", s); sub(/[[:space:]]+$/, "", s); return s }
		{
			line = $0
			sub(/#.*/, "", line)
			if (line ~ /^[[:space:]]*$/) next
			indent = 0
			while (substr(line, indent + 1, 1) == " ") indent++
			body = substr(line, indent + 1)
			if (body !~ /^[A-Za-z_][A-Za-z0-9_.-]*:/) next
			key = body; sub(/:.*/, "", key)
			val = body; sub(/^[^:]*:/, "", val); val = trim(val)
			gsub(/^"|"$/, "", val)
			while (n > 0 && stack_indent[n] >= indent) n--
			path = ""
			for (i = 1; i <= n; i++) path = path stack_key[i] "."
			path = path key
			if (path == want) { print val; exit }
			if (val == "") { n++; stack_indent[n] = indent; stack_key[n] = key }
		}
	' "$1"
}

# existing_port reads what a previous install persisted: http.port first, then
# the legacy listen: ":8080" spelling from M0-6.
existing_port() {
	local f="$PANEL_CONFIG" p
	[ -f "$f" ] || return 0
	p=$(cfg_path "$f" http.port)
	if [ -z "$p" ]; then
		p=$(awk '/^listen:/ { v=$0; sub(/^[^:]*:[[:space:]]*/, "", v); gsub(/["[:space:]]/, "", v); print v; exit }' "$f" | sed 's/.*://')
	fi
	printf '%s' "$p"
}

# existing_path reads the documented key first and the M0-6b spelling second,
# so an upgrade keeps the entrance before `entrance ensure` migrates the file.
existing_path() {
	local f="$PANEL_CONFIG" p=""
	if [ -f "$f" ]; then
		p=$(cfg_path "$f" security.entrance.path)
		[ -n "$p" ] || p=$(cfg_path "$f" http.path)
	fi
	printf '%s' "$p"
}

# write_file PATH MODE OWNER CONTENT — atomic, and in dry-run it prints what
# would be written, which is the whole point of --dry-run.
write_file() {
	local path=$1 mode=$2 owner=$3 content=$4 tmp
	if $DRY_RUN; then
		printf '    [dry-run] write %s (mode %s, owner %s)\n' "$path" "$mode" "$owner"
		printf '%s\n' "$content" | sed -e 's/^/        | /' -e 's/[[:space:]]*$//'
		return 0
	fi
	tmp=$(mktemp "${path}.tmp.XXXXXX")
	printf '%s\n' "$content" >"$tmp"
	chmod "$mode" "$tmp"
	chown "$owner" "$tmp"
	mv -f "$tmp" "$path"
}

file_equals() { # path content
	[ -f "$1" ] && [ "$(cat "$1")" = "$2" ]
}

# ---- old layout -----------------------------------------------------------
# check_old_layout is the one thing 0.x refuses to do: migrate. The old layout
# kept the database and everything else in /var/lib/saopanel, and the site
# sources in /www. Nothing here moves them, so installing on top would leave a
# panel reading a tree that is half new and half old (path-model-fix-plan §8).
# The operator backs up and deletes them, or passes --force-clean to install the
# new root beside them without touching the old tree.
check_old_layout() {
	local old="" p
	for p in /var/lib/saopanel /www; do
		if [ -e "$p" ]; then
			old="${old:+$old, }$p"
		fi
	done
	if [ -z "$old" ]; then
		return 0
	fi
	if [ -e "$ROOT" ]; then
		note "layout  : old tree present ($old); $ROOT already exists, treating this as an upgrade"
		return 0
	fi
	if $FORCE_CLEAN; then
		warn "--force-clean: installing $ROOT beside the old layout ($old); nothing is migrated, nothing old is deleted"
		return 0
	fi
	if $DRY_RUN; then
		warn "old layout detected ($old): a real run would stop here"
		return 0
	fi
	die "检测到旧版布局，请备份后删除 /var/lib/saopanel 与 /www 再重装
       old layout detected ($old) and $ROOT does not exist yet.
       0.x does not migrate. Back up the old tree, delete it, then re-run.
       --force-clean installs the new root beside it instead (nothing is moved)."
}

# ---- preflight ------------------------------------------------------------
preflight() {
	step "1/12 preflight"

	if [ "$(id -u)" -ne 0 ]; then
		if $DRY_RUN; then
			warn "not root: a real run would stop here (it needs root to install units)"
		else
			die "must run as root: sudo bash $PROG"
		fi
	fi

	if [ ! -d /run/systemd/system ]; then
		if $DRY_RUN; then
			warn "systemd is not running here (PID 1 is not systemd); a real run would stop at this check"
		else
			die "systemd is required (no /run/systemd/system). Docker/image or other init: use the manual binary or the container (06 §1)"
		fi
	fi

	for bin in tar sha256sum systemctl; do
		command -v "$bin" >/dev/null 2>&1 || die "missing required command: $bin"
	done
	command -v curl >/dev/null 2>&1 || true # only needed for network installs
	if [ -n "$RELEASE_PUBKEY" ]; then
		command -v openssl >/dev/null 2>&1 ||
			die "openssl is required to verify release signatures (or omit --pubkey and accept the UNSIGNED warning)"
	fi
	command -v useradd >/dev/null 2>&1 || command -v adduser >/dev/null 2>&1 ||
		die "missing useradd/adduser"

	ARCH=$(arch)
	if [ -r /etc/os-release ]; then
		# shellcheck disable=SC1091
		. /etc/os-release
		note "os      : ${PRETTY_NAME:-unknown}"
	else
		note "os      : unknown (/etc/os-release missing)"
	fi
	note "arch    : $ARCH"
	note "profile : standard (可在面板 设置 → 面板 → 内存档位 切换)"
	note "root    : $ROOT"

	check_old_layout

	local free_kb
	free_kb=$(df -Pk "$(existing_parent "$ROOT")" | awk 'NR==2 {print $4}')
	[ -n "${free_kb:-}" ] && [ "$free_kb" -ge "$MIN_DISK_KB" ] ||
		die "not enough disk space: ${free_kb:-0} KB free, need $MIN_DISK_KB KB"
	note "disk    : $((free_kb / 1024)) MB free"

	step "2/12 port and entrance"

	# A reinstall reuses what the previous install persisted; only a first
	# install (or an explicit flag) draws new values (06 §3.2.1 "持久化").
	local saved
	if [ -z "$PORT" ]; then
		saved=$(existing_port)
		if [ -n "$saved" ]; then
			PORT=$saved
			note "port    : $PORT (kept from panel.yaml)"
		fi
	fi
	if [ -z "$PORT" ]; then
		PORT=$(pick_port) || die "no free port in 20000-31999 after 3 tries; pass --port"
		note "port    : $PORT (random)"
	fi

	if [ -n "$ENTRANCE_PATH" ]; then
		note "entrance: /$ENTRANCE_PATH (from --path)"
	else
		ENTRANCE_PATH=$(existing_path)
		if [ -n "$ENTRANCE_PATH" ]; then
			note "entrance: /$ENTRANCE_PATH (kept from panel.yaml)"
		else
			ENTRANCE_PATH=$(rand_path)
			note "entrance: /$ENTRANCE_PATH (random)"
		fi
	fi
	$NO_SECRET && note "gate    : disabled (--no-secret)"

	if port_busy "$PORT"; then
		if unit_active "$PANEL_SVC" && "$BIN_DIR/saopanel" healthcheck -addr "127.0.0.1:$PORT" -quiet -timeout 1s 2>/dev/null; then
			note "port $PORT is held by the running panel: this is an upgrade"
		elif $DRY_RUN; then
			warn "port $PORT is already in use; a real run would stop here"
		else
			die "port $PORT is already in use. Pick another port explicitly (the script never changes it for you):
       sudo bash $PROG --port 8081 ..."
		fi
	else
		note "port $PORT is free"
	fi
}

# ---- 3/12 package: signed metadata, then package hash ---------------------
warn_unverified() {
	warn "未验签（UNSIGNED）：$1"
	if $UNSIGNED_WARNED; then
		return 0
	fi
	UNSIGNED_WARNED=true
	warn "  TLS/SHA256 alone do not prove who published this release."
	warn "  Pass --pubkey <base64> or set SAOPANEL_RELEASE_PUBKEY to verify Ed25519 signatures."
}

# prepare_release_pubkey accepts base64 of raw 32-byte Ed25519, of
# SubjectPublicKeyInfo DER, or of a PEM public key. It writes a PEM into WORK and
# never echoes the supplied value.
prepare_release_pubkey() {
	PUBKEY_PEM=""
	[ -n "$RELEASE_PUBKEY" ] || return 0
	command -v openssl >/dev/null 2>&1 ||
		die "openssl is required to verify release signatures"

	local raw b64 size spki
	b64="$WORK/release-pubkey.b64"
	raw="$WORK/release-pubkey.raw"
	spki="$WORK/release-pubkey-spki.der"
	printf '%s' "$RELEASE_PUBKEY" | tr -d '[:space:]' >"$b64"
	[ -s "$b64" ] || die "empty release public key"
	openssl base64 -d -A -in "$b64" -out "$raw" 2>/dev/null ||
		die "release public key is not valid base64"
	size=$(wc -c <"$raw")
	if [ "$size" -eq 32 ]; then
		# Ed25519 SubjectPublicKeyInfo prefix followed by the raw public key.
		{
			printf '\060\052\060\005\006\003\053\145\160\003\041\000'
			cat "$raw"
		} >"$spki"
		openssl pkey -pubin -inform DER -in "$spki" -out "$WORK/release-pubkey.pem" 2>/dev/null ||
			die "invalid raw Ed25519 public key"
	elif grep -aq '^-----BEGIN ' "$raw"; then
		openssl pkey -pubin -in "$raw" -out "$WORK/release-pubkey.pem" 2>/dev/null ||
			die "invalid PEM release public key"
	else
		openssl pkey -pubin -inform DER -in "$raw" -out "$WORK/release-pubkey.pem" 2>/dev/null ||
			die "invalid release public key (expected raw/DER/PEM Ed25519)"
	fi
	openssl pkey -pubin -in "$WORK/release-pubkey.pem" -text -noout >"$WORK/release-pubkey.info" 2>/dev/null ||
		die "cannot inspect the release public key"
	grep -q '^ED25519 ' "$WORK/release-pubkey.info" ||
		die "release public key is not Ed25519"
	PUBKEY_PEM="$WORK/release-pubkey.pem"
	note "trust   : Ed25519 public key pinned; signatures are mandatory"
}

verify_release_signature() {
	local file=$1 sig=$2 label=$3
	[ -n "$PUBKEY_PEM" ] || die "internal error: release public key not prepared"
	[ -f "$sig" ] ||
		die "signature missing for $label: $(basename "$sig") (refusing unsigned install)"
	tr -d '\r\n' <"$sig" >"$WORK/release-signature.b64"
	[ "$(wc -c <"$WORK/release-signature.b64")" -eq 88 ] ||
		die "signature for $label is not one-line base64 of 64 bytes"
	grep -Eq '^[A-Za-z0-9+/]{86}==$' "$WORK/release-signature.b64" ||
		die "signature for $label is not valid Ed25519 base64"
	openssl base64 -d -A -in "$WORK/release-signature.b64" \
		-out "$WORK/release-signature.bin" 2>/dev/null ||
		die "signature for $label is not valid base64"
	[ "$(wc -c <"$WORK/release-signature.bin")" -eq 64 ] ||
		die "signature for $label is not 64 bytes"
	openssl pkeyutl -verify -pubin -inkey "$PUBKEY_PEM" -rawin -in "$file" \
		-sigfile "$WORK/release-signature.bin" >/dev/null 2>&1 ||
		die "Ed25519 signature verification FAILED for $label (refusing to install)"
	note "signature: $label ok"
}

# offline_dir accepts the two documented --offline shapes: a package file or a
# release/channel directory. It always prints an absolute directory so the
# checksum and signature lookups stay next to the package.
offline_dir() {
	local path=$1
	if [ -d "$path" ]; then
		(cd "$path" && pwd)
		return 0
	fi
	if [ -f "$path" ]; then
		(cd "$(dirname "$path")" && pwd)
		return 0
	fi
	die "offline package path not found: $path"
}

# offline_resolve sets OFFLINE_DIR and TGZ. A directory with latest.txt is
# resolved like a channel directory, and with a pinned key that pointer is
# verified before it is parsed. A plain package file is used as-is.
offline_resolve() {
	local path=$1 dir latest latest_ver f alt matches=()
	dir=$(offline_dir "$path")
	OFFLINE_DIR=$dir

	if [ -d "$path" ]; then
		latest="$dir/latest.txt"
		if [ -f "$latest" ]; then
			if [ -n "$RELEASE_PUBKEY" ]; then
				[ -f "${latest}.sig" ] ||
					die "offline latest.txt.sig is missing (refusing unsigned version metadata)"
				verify_release_signature "$latest" "${latest}.sig" "latest.txt"
			else
				warn_unverified "offline latest.txt is not signature-verified (no --pubkey)"
			fi
			latest_ver=$(head -n 1 "$latest" 2>/dev/null | tr -d '[:space:]' || true)
			[ -n "$latest_ver" ] || die "offline latest.txt is empty"
			validate_release_version "$latest_ver"
			if [ "$WANT_VERSION" = latest ]; then
				WANT_VERSION=$latest_ver
			elif ! versions_equal "$WANT_VERSION" "$latest_ver"; then
				die "offline latest.txt says $latest_ver but --version is $WANT_VERSION"
			fi
			note "offline : latest = $(version_display "$latest_ver")"
		fi

		if [ "$WANT_VERSION" != latest ]; then
			TGZ="$dir/saopanel_${WANT_VERSION}_linux_${ARCH}.tar.gz"
			if [ ! -f "$TGZ" ]; then
				case "$WANT_VERSION" in
				[vV]*) alt="$dir/saopanel_${WANT_VERSION#[vV]}_linux_${ARCH}.tar.gz" ;;
				*) alt="$dir/saopanel_v${WANT_VERSION}_linux_${ARCH}.tar.gz" ;;
				esac
				if [ -f "$alt" ]; then
					TGZ=$alt
				fi
			fi
			[ -f "$TGZ" ] || die "offline package not found: $TGZ"
		else
			for f in "$dir"/saopanel_*_linux_"${ARCH}".tar.gz; do
				if [ -f "$f" ]; then
					matches+=("$f")
				fi
			done
			case ${#matches[@]} in
			1) TGZ=${matches[0]} ;;
			0)
				die "offline directory has no saopanel_*_linux_${ARCH}.tar.gz package: $dir (pass the package file explicitly for a custom name)"
				;;
			*)
				die "offline directory has ${#matches[@]} packages and no latest.txt; pass --version or the package file"
				;;
			esac
		fi
	else
		TGZ="$dir/$(basename "$path")"
	fi
	[ -f "$TGZ" ] || die "offline package not found: $TGZ"
	note "offline : $TGZ"
}

# verify_sha256_from_sums trusts only the named SHA256SUMS file. The caller must
# verify its detached signature first when a key is pinned.
verify_sha256_from_sums() {
	local tgz=$1 sums=$2 base line want got
	[ -f "$sums" ] || die "checksum file not found: $sums"
	base=$(basename "$tgz")
	line=$(awk -v f="$base" '{
		n = $2; sub(/^\*/, "", n); sub(/^\.\//, "", n); sub(/\r$/, "", n);
		if (n == f) { print; exit }
	}' "$sums")
	[ -n "$line" ] || die "no entry for $base in $sums"
	want=${line%% *}
	got=$(sha256sum "$tgz" | awk '{print $1}')
	[ "$want" = "$got" ] ||
		die "checksum mismatch for $base: want $want, got $got (refusing to install)"
}

# verify_offline_metadata is the offline counterpart of the network signature
# order: verify SHA256SUMS.sig before the package hash. With a pinned key the
# metadata is mandatory, so a lone package + .sha256 cannot silently downgrade
# the trust model. Without a key the install stays usable but says UNSIGNED.
verify_offline_metadata() {
	local sums="$OFFLINE_DIR/SHA256SUMS"
	if [ -n "$RELEASE_PUBKEY" ]; then
		[ -f "$sums" ] ||
			die "offline install with --pubkey requires $sums (refusing unsigned package)"
		[ -f "${sums}.sig" ] ||
			die "offline install with --pubkey requires ${sums}.sig (refusing unsigned package)"
		verify_release_signature "$sums" "${sums}.sig" "SHA256SUMS"
		verify_sha256_from_sums "$TGZ" "$sums"
	else
		warn_unverified "offline install is using SHA256 only; pass --pubkey to verify SHA256SUMS.sig"
		verify_sha256 "$TGZ"
	fi
}

has_fetch() {
	command -v curl >/dev/null 2>&1 || command -v wget >/dev/null 2>&1
}

# fetch_to downloads one file. curl is preferred (TLS floor, redirect policy);
# wget keeps minimal images working, which is why Baota's script accepts either.
# A non-zero return means "this base does not have it"; the caller moves on.
fetch_to() {
	local url=$1 out=$2
	case "$url" in
	https://*) ;;
	http://127.0.0.1 | http://127.0.0.1[:/]* | http://localhost | http://localhost[:/]* | \
		http://'[::1]' | http://'[::1]'[:/]*) ;;
	*) return 1 ;;
	esac
	if command -v curl >/dev/null 2>&1; then
		local args=(-fsSL --tlsv1.2 --connect-timeout 5 --speed-time 15 --speed-limit 1 --retry 1 --retry-delay 1)
		case "$url" in
		http://127.0.0.1 | http://127.0.0.1[:/]* | http://localhost | http://localhost[:/]* | \
			http://'[::1]' | http://'[::1]'[:/]*) ;;
		*) args+=(--proto '=https' --proto-redir '=https') ;;
		esac
		[ -n "$PROXY" ] && args+=(--proxy "$PROXY")
		args+=(-o "$out")
		curl "${args[@]}" "$url"
		return
	fi
	if command -v wget >/dev/null 2>&1; then
		local wargs=(-q --timeout=10 --tries=2 -O "$out")
		case "$url" in
		http://127.0.0.1 | http://127.0.0.1[:/]* | http://localhost | http://localhost[:/]* | \
			http://'[::1]' | http://'[::1]'[:/]*) ;;
		*) wargs+=(--https-only) ;;
		esac
		if [ -n "$PROXY" ]; then
			wargs+=(-e use_proxy=yes -e "https_proxy=$PROXY" -e "http_proxy=$PROXY")
		fi
		wget "${wargs[@]}" "$url"
		return
	fi
	return 1
}

fetch_package() {
	if $DRY_RUN; then
		WORK="/tmp/saopanel-install.XXXXXX"
		note "[dry-run] would fetch saopanel_${WANT_VERSION}_linux_${ARCH}.tar.gz + SHA256SUMS"
		if [ -n "$OFFLINE_PKG" ]; then
			if [ -n "$RELEASE_PUBKEY" ]; then
				note "[dry-run] would verify offline latest.txt.sig (when present) and SHA256SUMS.sig; a missing signature is fatal"
			else
				warn_unverified "offline install would use SHA256 only"
			fi
		elif [ -n "$RELEASE_PUBKEY" ]; then
			note "[dry-run] would verify latest.txt.sig (when resolving latest) and SHA256SUMS.sig before SHA256"
		else
			warn_unverified "latest.txt and SHA256SUMS would not be signature-verified"
		fi
		if [ "$WANT_VERSION" != latest ]; then
			TARGET_VERSION=$WANT_VERSION
			enforce_downgrade_policy
		else
			note "[dry-run] would check the target version against the installed version after resolving it"
		fi
		if [ -z "$OFFLINE_PKG" ]; then
			note "[dry-run] package roots: ${BASES[*]}"
		fi
		note "[dry-run] would verify the checksum and unpack into a temp dir, then copy only our own files"
		return 0
	fi

	WORK=$(mktemp -d)
	mkdir -p "$WORK/pkg"

	local name sums latest latest_sig base pkg_ok latest_ok
	if [ -n "$OFFLINE_PKG" ]; then
		if [ -n "$RELEASE_PUBKEY" ]; then
			prepare_release_pubkey
		fi
		offline_resolve "$OFFLINE_PKG"
		verify_offline_metadata
	else
		has_fetch || die "curl or wget is required for a network install (or use --offline)"
		if [ -n "$RELEASE_PUBKEY" ]; then
			prepare_release_pubkey
		else
			warn_unverified "latest.txt and SHA256SUMS are not signature-verified"
		fi

		if [ "$WANT_VERSION" = "latest" ]; then
			latest="$WORK/latest.txt"
			latest_sig="${latest}.sig"
			latest_ok=false
			# Try every origin, in the channel layout first and the flat release
			# layout second. latest.txt and its signature come from the same base;
			# a bad signature is fatal and is never retried against another origin.
			for root in "${BASES[@]}"; do
				for base in "$root/$CHANNEL" "$root"; do
					rm -f "$latest" "$latest_sig"
					if ! fetch_to "$base/latest.txt" "$latest" 2>/dev/null; then
						continue
					fi
					if [ -n "$RELEASE_PUBKEY" ]; then
						if ! fetch_to "$base/latest.txt.sig" "$latest_sig" 2>/dev/null; then
							rm -f "$latest" "$latest_sig"
							continue
						fi
						verify_release_signature "$latest" "$latest_sig" "latest.txt"
					fi
					note "resolved: $base/latest.txt"
					latest_ok=true
					break 2
				done
			done
			$latest_ok ||
				die "cannot resolve latest.txt under ${BASES[*]} (a pinned key also requires latest.txt.sig)"
			WANT_VERSION=$(tr -d '[:space:]' <"$latest")
			[ -n "$WANT_VERSION" ] || die "empty version from latest.txt"
			validate_release_version "$WANT_VERSION"
		fi

		name="saopanel_${WANT_VERSION}_linux_${ARCH}.tar.gz"
		note "download: $name (from ${BASES[*]})"
		TGZ="$WORK/$name"
		sums="$WORK/SHA256SUMS"
		pkg_ok=false
		# Package and SHA256SUMS are a pair from one base. The signature is
		# checked before the package hash is trusted; a missing signature moves on
		# to the next origin, a bad one is fatal.
		for root in "${BASES[@]}"; do
			for base in "$root/$CHANNEL" "$root"; do
				rm -f "$TGZ" "$sums" "${sums}.sig"
				if ! fetch_to "$base/$name" "$TGZ" 2>/dev/null; then
					continue
				fi
				if ! fetch_to "$base/SHA256SUMS" "$sums" 2>/dev/null; then
					continue
				fi
				if [ -n "$RELEASE_PUBKEY" ]; then
					if ! fetch_to "$base/SHA256SUMS.sig" "${sums}.sig" 2>/dev/null; then
						continue
					fi
					verify_release_signature "$sums" "${sums}.sig" "SHA256SUMS"
				fi
				note "download: $base/$name"
				pkg_ok=true
				break 2
			done
		done
		$pkg_ok ||
			die "download failed: $name under ${BASES[*]} (use --proxy or --offline; a pinned key also requires SHA256SUMS.sig)"
		verify_sha256 "$TGZ"
	fi

	note "sha256  : ok"

	unpack "$TGZ"
	resolve_target_version
	enforce_downgrade_policy
}

# verify_sha256 is deliberately strict: no sidecar and no SHA256SUMS means the
# install stops. "Skip the check" is not an option (06 §3.5).
verify_sha256() {
	local tgz=$1 dir base
	dir=$(dirname "$tgz")
	base=$(basename "$tgz")

	if [ -f "$tgz.sha256" ]; then
		(cd "$dir" && sha256sum -c --status "$base.sha256") ||
			die "checksum mismatch for $base (refusing to install)"
		return 0
	fi
	if [ -f "$dir/SHA256SUMS" ]; then
		verify_sha256_from_sums "$tgz" "$dir/SHA256SUMS"
		return 0
	fi
	die "no checksum next to $base: put $base.sha256 or SHA256SUMS beside the package (checks are never skipped)"
}

unpack() {
	local tgz=$1
	tar tzf "$tgz" >"$WORK/manifest.txt" 2>/dev/null || die "not a readable .tar.gz: $tgz"
	if grep -Eq '(^/|(^|/)\.\./)' "$WORK/manifest.txt"; then
		die "refusing package with absolute or parent-traversing paths"
	fi
	tar xzf "$tgz" -C "$WORK/pkg" --no-same-owner
	note "unpacked: $(wc -l <"$WORK/manifest.txt") entries"

	local needed=()
	$AGENT_ONLY || needed+=("saopanel")
	$AGENT_ONLY || $NO_AGENT || needed+=("saopanel-agent")
	$AGENT_ONLY && needed+=("saopanel-agent")
	local f
	for f in "${needed[@]}"; do
		[ -f "$WORK/pkg/$f" ] || die "package is missing $f (expected at the archive top level)"
	done
	# Only our own files are copied out of the archive: an unknown top-level
	# entry stays in the temp dir and never lands on the system.
}

# ---- 6/12 user and directories -------------------------------------------
ensure_user() {
	if id -u "$SVC_USER" >/dev/null 2>&1; then
		note "user    : $SVC_USER already exists (not recreated)"
		return 0
	fi
	if command -v useradd >/dev/null 2>&1; then
		run useradd --system --no-create-home --home-dir "$STATE_DIR" \
			--shell "$(command -v nologin || echo /sbin/nologin)" "$SVC_USER"
	else
		run adduser -S -H -h "$STATE_DIR" -s /sbin/nologin "$SVC_USER"
	fi
	note "user    : $SVC_USER created (control plane only)"
}

# ensure_web_user creates the account the manifests name in runtime.user. The
# app package never creates it, so this is the one place it comes from - on a
# fresh install and on every upgrade alike.
#
# Uninstall keeps it on purpose: the site files under $WEB_ROOT stay owned by
# this account after --purge, and an account with no home and no login has
# nothing in it worth losing. Deleting it would orphan the operator's files.
ensure_web_user() {
	# The group is created explicitly instead of trusting useradd's same-name
	# default: that default follows USERGROUPS_ENAB, and both the usermod below
	# and the 0770 site roots need the group to exist on every distribution.
	if getent group "$WEB_USER" >/dev/null 2>&1 ||
		grep -q "^${WEB_USER}:" /etc/group 2>/dev/null; then
		note "group   : $WEB_USER already exists (not recreated)"
	else
		if command -v groupadd >/dev/null 2>&1; then
			run groupadd --system "$WEB_USER"
		else
			run addgroup -S "$WEB_USER"
		fi
		note "group   : $WEB_USER created (site files)"
	fi

	if id -u "$WEB_USER" >/dev/null 2>&1; then
		note "user    : $WEB_USER already exists (not recreated)"
	else
		if command -v useradd >/dev/null 2>&1; then
			run useradd --system --no-create-home --home-dir "$WEB_HOME" \
				--gid "$WEB_USER" \
				--shell "$(command -v nologin || echo /sbin/nologin)" "$WEB_USER"
		else
			run adduser -S -H -h "$WEB_HOME" -G "$WEB_USER" -s /sbin/nologin "$WEB_USER"
		fi
		note "user    : $WEB_USER created (site PHP only: no home, no login)"
	fi

	# The panel writes site files through the group, not as their owner:
	# www/<site> is www-php:www-php 0770 and saopanel is a member (path-model §4),
	# so the panel's file module can write what PHP wrote. The restart in 9/12 is
	# what hands the new group to an already-running process.
	local groups
	groups=$(id -nG "$SVC_USER" 2>/dev/null || true)
	case " $groups " in
	*" $WEB_USER "*)
		note "group   : $SVC_USER is already in $WEB_USER (not re-added)"
		return 0
		;;
	esac
	if command -v usermod >/dev/null 2>&1; then
		run usermod -aG "$WEB_USER" "$SVC_USER" ||
			die "could not add $SVC_USER to group $WEB_USER (usermod failed)"
	else
		run gpasswd -a "$SVC_USER" "$WEB_USER" ||
			die "could not add $SVC_USER to group $WEB_USER (gpasswd failed)"
	fi
	note "group   : $SVC_USER added to $WEB_USER"
}

# ensure_db_group creates the group the database packages share with the panel.
# The panel joins it so it can dial a unix socket whose directory is 0770; the
# database account owns the socket but the group is allowed to traverse.
#
# Idempotent: an upgrade reuses the group and does not duplicate the membership.
# www-php is never added here - a site's PHP must not reach a database socket it
# was not granted through a site-specific account.
ensure_db_group() {
	if getent group "$DB_GROUP" >/dev/null 2>&1 ||
		grep -q "^${DB_GROUP}:" /etc/group 2>/dev/null; then
		note "group   : $DB_GROUP already exists (not recreated)"
	elif command -v groupadd >/dev/null 2>&1; then
		run groupadd --system "$DB_GROUP"
	else
		run addgroup -S "$DB_GROUP"
	fi

	if ! id -u "$SVC_USER" >/dev/null 2>&1; then
		note "group   : $SVC_USER is absent (agent-only node), skipped $DB_GROUP membership"
		return 0
	fi
	local groups
	groups=$(id -nG "$SVC_USER" 2>/dev/null || true)
	case " $groups " in
	*" $DB_GROUP "*)
		note "group   : $SVC_USER is already in $DB_GROUP (not re-added)"
		return 0
		;;
	esac
	if command -v usermod >/dev/null 2>&1; then
		run usermod -aG "$DB_GROUP" "$SVC_USER" ||
			die "could not add $SVC_USER to group $DB_GROUP (usermod failed)"
	else
		run gpasswd -a "$SVC_USER" "$DB_GROUP" ||
			die "could not add $SVC_USER to group $DB_GROUP (gpasswd failed)"
	fi
	note "group   : $SVC_USER added to $DB_GROUP"
}

# manifest_runtime_field prints one field of a manifest's runtime block.
# The manifests are simple generated YAML: a top-level runtime: block followed
# by scalar fields, so an indentation-aware scan is enough and keeps the
# installer free of a YAML dependency.
manifest_runtime_field() {
	local file=$1 key=$2
	awk -v key="$key" '
		/^runtime:[[:space:]]*$/ { rt = 1; next }
		/^[^[:space:]#]/ { rt = 0 }
		rt && $1 == key ":" { print $2; exit }
	' "$file" | tr -d "\"\047\r[:space:]"
}

# ensure_app_accounts creates the accounts service packages name in
# runtime.user. MySQL, PostgreSQL and Redis refuse or must not run as root, and
# running them as the panel's account would hand the panel's database and keys
# to the service; each gets its own account, created here and only here.
#
# The shipped manifests are the source of truth: newer packages add their own
# runtime.user (memcached, www-node). The built-in list is kept as a fallback
# for an agent-only install that has no manifest directory yet, and the shared
# DB group is derived from runtime.group as well as the historical three.
ensure_app_accounts() {
	local name accounts=" mysql postgres redis memcached www-node "
	local db_accounts=" mysql postgres redis " seen=" "
	local file user group
	if [ -d "$APP_MANIFEST_DIR" ]; then
		for file in "$APP_MANIFEST_DIR"/*.yaml; do
			[ -f "$file" ] || continue
			user=$(manifest_runtime_field "$file" user)
			[ -n "$user" ] || continue
			case "$user" in root | 0) continue ;; esac
			case "$accounts" in
			*" $user "*) ;;
			*) accounts="$accounts$user " ;;
			esac
			group=$(manifest_runtime_field "$file" group)
			if [ "$group" = "$DB_GROUP" ]; then
				case "$db_accounts" in
				*" $user "*) ;;
				*) db_accounts="$db_accounts$user " ;;
				esac
			fi
		done
	fi

	for name in $accounts; do
		case "$seen" in
		*" $name "*) continue ;;
		esac
		seen="$seen$name "
		if getent group "$name" >/dev/null 2>&1 ||
			grep -q "^${name}:" /etc/group 2>/dev/null; then
			note "group   : $name already exists (not recreated)"
		elif command -v groupadd >/dev/null 2>&1; then
			run groupadd --system "$name"
		else
			run addgroup -S "$name"
		fi
		if id -u "$name" >/dev/null 2>&1; then
			note "user    : $name already exists (not recreated)"
			continue
		fi
		if command -v useradd >/dev/null 2>&1; then
			run useradd --system --no-create-home --home-dir /nonexistent \
				--gid "$name" \
				--shell "$(command -v nologin || echo /sbin/nologin)" "$name"
		else
			run adduser -S -H -h /nonexistent -G "$name" -s /sbin/nologin "$name"
		fi
		note "user    : $name created (service runtime only: no home, no login)"
	done

	for name in $db_accounts; do
		case "$seen" in
		*" $name "*) ;;
		*) continue ;;
		esac
		if id -u "$name" >/dev/null 2>&1; then
			case " $(id -nG "$name" 2>/dev/null || true) " in
			*" $DB_GROUP "*)
				note "group   : $name is already in $DB_GROUP (not re-added)"
				;;
			*)
				if command -v usermod >/dev/null 2>&1; then
					run usermod -aG "$DB_GROUP" "$name" ||
						die "could not add $name to group $DB_GROUP (usermod failed)"
				else
					run gpasswd -a "$name" "$DB_GROUP" ||
						die "could not add $name to group $DB_GROUP (gpasswd failed)"
				fi
				note "group   : $name added to $DB_GROUP"
				;;
			esac
		fi
	done
}

ensure_dirs() {
	# The tree from path-model §2. Every path a unit lists in ReadWritePaths has
	# to exist before the unit starts: a path that is absent when the unit
	# starts stays read-only under ProtectSystem=strict, and the first write
	# then fails with EROFS three layers down. That is why the web root, the
	# state slot and the log slot are created here rather than on first use.
	run mkdir -p "$BIN_DIR" "$ETC_DIR" "$AGENT_ETC_DIR" "$ETC_DIR/nginx" \
		"$APP_MANIFEST_DIR" "$UNIT_SRC_DIR" "$APPS_DIR" "$APP_DATA_DIR" \
		"$STATE_DIR/ai" "$STATE_DIR/secrets" "$STATE_DIR/site-conf" \
		"$STATE_DIR/site-trash" "$STATE_DIR/certs" "$STATE_DIR/acme" \
		"$STATE_DIR/backups" "$STATE_DIR/snapshots" "$STATE_DIR/work" \
		"$LOG_DIR/sites" "$LOG_DIR/apps" "$WEB_ROOT" \
		"$DOCKER_ROOT" "$DOCKER_DATA_DIR" "$DOCKER_COMPOSE_DIR" \
		"$DOCKER_BINDS_DIR" "$(dirname "$DOCKER_BACKUPS_DIR")" "$DOCKER_BACKUPS_DIR"
	docker_layout_perms
	if $DRY_RUN; then
		note "[dry-run] chown root:root $ROOT bin etc share units apps data www"
		note "[dry-run] chown $SVC_USER:$SVC_USER $STATE_DIR $LOG_DIR (0750)"
		note "[dry-run] write $ROOT/.layout (0644, content 1)"
		return 0
	fi

	# The root itself: readable, not writable. Only the slots below change hands.
	chown root:root "$ROOT"
	chmod 0755 "$ROOT"

	# .layout is the integer the panel checks at startup (path-model §7). A
	# mismatch means the tree is not the one this binary was built for, and the
	# panel says so instead of running against a half-old tree.
	if ! file_equals "$ROOT/.layout" "1"; then
		write_file "$ROOT/.layout" 0644 root:root "1"
		note "layout  : $ROOT/.layout = 1"
	fi

	# Root-owned, read-only for everyone else. Manifests are 0644 files the
	# panel reads to draw the store and the agent re-reads before it installs
	# anything; a writable manifest would be a signature that signs itself.
	chown root:root "$BIN_DIR" "$ETC_DIR" "$ETC_DIR/nginx" "$APP_MANIFEST_DIR" \
		"$UNIT_SRC_DIR" "$APPS_DIR" "$APP_DATA_DIR"
	chmod 0755 "$BIN_DIR" "$ETC_DIR" "$ETC_DIR/nginx" "$APP_MANIFEST_DIR" \
		"$UNIT_SRC_DIR" "$APPS_DIR" "$APP_DATA_DIR"

	# Agent credentials and config. 1770 root:saopanel: the panel enters the
	# directory because it reads the agent's api.token (0640, group-readable) and
	# creates panel_ed25519.pub there. agent.yaml and the node token inside stay
	# 0600 root:root (write_agent_config below, wire_agent for the token), so the
	# panel can read the credential but cannot rewrite the node identity. The
	# sticky bit closes the remaining hole: in a group-writable directory the
	# panel could rename or unlink the root-owned files it may not write, and a
	# replaced agent.yaml or token is a taken-over node. With 1770 only root (the
	# owner of the files and of the directory) may delete or rename an entry.
	chown root:"$SVC_USER" "$AGENT_ETC_DIR"
	chmod 1770 "$AGENT_ETC_DIR"

	# The panel's own state. 0750 saopanel:saopanel: www-php is deliberately not
	# in the group, so a site's PHP cannot read the database or a key - that is
	# the invariant every path change has to re-check (path-model §4).
	# Only the directories change hands, not their contents: the agent writes into
	# state/ as root too, and an upgrade must not hand the panel a file root
	# created (the node id, a job's scratch).
	chown "$SVC_USER:$SVC_USER" "$STATE_DIR" \
		"$STATE_DIR"/{ai,secrets,site-conf,site-trash,certs,acme,backups,snapshots,work}
	chmod 0750 "$STATE_DIR" \
		"$STATE_DIR"/{ai,secrets,site-conf,site-trash,certs,acme,backups,snapshots,work}
	# Certificates and DSN files are secrets even inside the state slot.
	chmod 0700 "$STATE_DIR/certs" "$STATE_DIR/secrets"

	# Logs: nginx and the panel write here, the agent may chown a site's log.
	# log/ is traversable by the web group because log/apps is written by
	# php-fpm as www-php; log/sites stays owned by the nginx service account.
	chown "$SVC_USER:$WEB_USER" "$LOG_DIR" "$LOG_DIR/apps"
	chown "$SVC_USER:$SVC_USER" "$LOG_DIR/sites"
	chmod 0750 "$LOG_DIR" "$LOG_DIR/sites" "$LOG_DIR/apps"

	# Site sources. The top level is root:root 0755 and the agent creates the
	# per-site directory inside it, owned by www-php with 2770 (path-model §4):
	# nginx reads them, the panel writes through the group, PHP writes as owner.
	chown root:root "$WEB_ROOT"
	chmod 0755 "$WEB_ROOT"
}

# ensure_agent_dirs is the agent-only slice of the tree: no panel account and no
# panel config, but every slot the agent's unit writes to, plus etc/agent for its
# config and token. There is no panel on this box, so state/ and log/ stay
# root-owned here; ensure_dirs hands them to saopanel:saopanel on a panel host.
ensure_agent_dirs() {
	run mkdir -p "$BIN_DIR" "$ETC_DIR" "$ETC_DIR/nginx" "$AGENT_ETC_DIR" \
		"$STATE_DIR/site-conf" \
		"$STATE_DIR/site-trash" "$STATE_DIR/certs" "$STATE_DIR/acme" \
		"$LOG_DIR/sites" "$LOG_DIR/apps" "$WEB_ROOT" "$APPS_DIR" "$APP_DATA_DIR" \
		"$UNIT_SRC_DIR" "$DOCKER_ROOT" "$DOCKER_DATA_DIR" "$DOCKER_COMPOSE_DIR" \
		"$DOCKER_BINDS_DIR" "$(dirname "$DOCKER_BACKUPS_DIR")" "$DOCKER_BACKUPS_DIR"
	docker_layout_perms
	if $DRY_RUN; then
		note "[dry-run] chown root:root $ROOT and its slots; etc/agent stays 1770"
		note "[dry-run] write $ROOT/.layout (0644, content 1)"
		return 0
	fi
	chown root:root "$ROOT" "$BIN_DIR" "$ETC_DIR" "$ETC_DIR/nginx" \
		"$STATE_DIR" "$LOG_DIR" "$WEB_ROOT" "$APPS_DIR" "$APP_DATA_DIR" "$UNIT_SRC_DIR"
	chmod 0755 "$ROOT" "$BIN_DIR" "$ETC_DIR" "$ETC_DIR/nginx" "$WEB_ROOT" \
		"$APPS_DIR" "$APP_DATA_DIR" "$UNIT_SRC_DIR"
	chmod 0755 "$STATE_DIR" "$LOG_DIR"
	# 1770 root:root: no panel account exists on an agent-only node, so nothing
	# local needs to read the node token or the agent's api.token. The mode is the
	# same 1770 the panel side uses so `saopanel paths --check` has one
	# expectation; here the group is root, so the group bit and the sticky bit
	# grant nothing beyond what root already had. ensure_dirs moves the directory
	# to root:saopanel when the machine also runs the panel.
	chown root:root "$AGENT_ETC_DIR"
	chmod 1770 "$AGENT_ETC_DIR"
	if ! file_equals "$ROOT/.layout" "1"; then
		write_file "$ROOT/.layout" 0644 root:root "1"
		note "layout  : $ROOT/.layout = 1"
	fi
}

# ---- docker data-root (P11) ----------------------------------------------
# Docker's engine data is global: image layers, containers, named volumes and
# container logs all live under one data-root, whichever project created them.
# Plan 23 §12.1 puts that root at <root>/docker/data so panel-owned data stays
# under one tree, while user-supplied Compose files and absolute binds stay
# where the user put them.
#
# daemon.json is merged, never replaced: registry-mirrors, log-driver, proxies
# and keys this installer does not know belong to the operator. A daemon that
# already serves /var/lib/docker with data is never switched silently - that
# would hide every existing image, container and named volume behind a new
# empty root. Moving that data is a maintenance window with dockerd stopped;
# see deploy/migrate-docker-data-root.sh.

# json_runtime names the JSON implementation this host has. python3 is
# preferred (no extra package, keeps key order); jq is the fallback.
json_runtime() {
	# SAOPANEL_JSON_RUNTIME is a test seam: the merge is exercised through both
	# implementations on a host that has both, instead of only the preferred one.
	case "${SAOPANEL_JSON_RUNTIME:-}" in
	python3)
		command -v python3 >/dev/null 2>&1 || return 1
		printf 'python3\n'
		return 0
		;;
	jq)
		command -v jq >/dev/null 2>&1 || return 1
		printf 'jq\n'
		return 0
		;;
	esac
	if command -v python3 >/dev/null 2>&1; then
		printf 'python3\n'
	elif command -v jq >/dev/null 2>&1; then
		printf 'jq\n'
	else
		return 1
	fi
}

# daemon_json_valid FILE is the non-fatal form: it answers whether the file is
# one JSON object, without deciding what the caller should do about it.
daemon_json_valid() {
	local file=$1 runtime
	[ -f "$file" ] || return 1
	runtime=$(json_runtime) || return 1
	case "$runtime" in
	python3)
		python3 - "$file" >/dev/null 2>&1 <<'PY'
import json, sys
try:
    with open(sys.argv[1], encoding="utf-8") as fh:
        doc = json.load(fh)
except Exception as exc:
    raise SystemExit("invalid JSON: %s" % exc)
if not isinstance(doc, dict):
    raise SystemExit("top-level value is not a JSON object")
PY
		;;
	jq)
		jq -e 'type == "object"' "$file" >/dev/null 2>&1
		;;
	esac
}

# daemon_json_validate FILE refuses anything dockerd would not read as one JSON
# object (truncated write, array, scalar). A broken file is never "fixed" by
# replacing it: the operator's other keys would be lost.
daemon_json_validate() {
	local file=$1 runtime err
	[ -f "$file" ] || die "daemon.json is missing: $file"
	runtime=$(json_runtime) || die "merging $file needs python3 or jq"
	if daemon_json_valid "$file"; then
		return 0
	fi
	case "$runtime" in
	python3)
		err=$(
			python3 - "$file" 2>&1 <<'PY'
import json, sys
try:
    with open(sys.argv[1], encoding="utf-8") as fh:
        doc = json.load(fh)
except Exception as exc:
    raise SystemExit("invalid JSON: %s" % exc)
if not isinstance(doc, dict):
    raise SystemExit("top-level value is not a JSON object")
PY
		) || true
		;;
	jq)
		err=$(jq -e 'type == "object"' "$file" 2>&1 >/dev/null) || true
		;;
	esac
	die "$file is not a usable daemon.json: $err"
}

# daemon_json_data_root prints the configured data-root (empty when unset). The
# caller must validate the file first.
daemon_json_data_root() {
	local file=$1 runtime
	runtime=$(json_runtime) || die "reading $file needs python3 or jq"
	case "$runtime" in
	python3)
		python3 - "$file" <<'PY'
import json, sys
with open(sys.argv[1], encoding="utf-8") as fh:
    doc = json.load(fh)
value = doc.get("data-root", "")
print(value if isinstance(value, str) else "")
PY
		;;
	jq)
		jq -r '."data-root" // "" | if type == "string" then . else "" end' "$file"
		;;
	esac
}

# daemon_json_merged FILE TARGET prints the next file. Every existing key is
# kept; only data-root is added or replaced.
daemon_json_merged() {
	local file=$1 target=$2 runtime
	runtime=$(json_runtime) || return 1
	case "$runtime" in
	python3)
		python3 - "$file" "$target" <<'PY'
import json, os, sys
path, target = sys.argv[1], sys.argv[2]
doc = {}
if os.path.exists(path):
    with open(path, encoding="utf-8") as fh:
        doc = json.load(fh)
if not isinstance(doc, dict):
    raise SystemExit("top-level value is not a JSON object")
doc["data-root"] = target
json.dump(doc, sys.stdout, indent=2, ensure_ascii=False)
sys.stdout.write("\n")
PY
		;;
	jq)
		if [ -f "$file" ]; then
			jq --indent 2 --arg dr "$target" '. + {"data-root": $dr}' "$file"
		else
			jq -n --indent 2 --arg dr "$target" '{"data-root": $dr}'
		fi
		;;
	esac
}

# daemon_json_write publishes the merged document atomically. The existing mode
# and owner are preserved (a 0600 daemon.json may carry proxy credentials); a
# new file is 0644 root:root. The chown is skipped when the tests run
# unprivileged against a temporary file, but a real install always runs as root.
daemon_json_write() {
	local file=$1 content=$2 tmp mode=0644 owner=""
	if [ -e "$file" ]; then
		mode=$(stat -c '%a' "$file" 2>/dev/null || printf '0644')
		owner=$(stat -c '%u:%g' "$file" 2>/dev/null || true)
	fi
	tmp=$(mktemp "${file}.tmp.XXXXXX") || die "cannot create a temporary file beside $file"
	printf '%s\n' "$content" >"$tmp"
	chmod "$mode" "$tmp"
	if [ "$(id -u)" -eq 0 ]; then
		if [ -n "$owner" ]; then
			chown "$owner" "$tmp"
		else
			chown root:root "$tmp"
		fi
	fi
	mv -f "$tmp" "$file" || die "cannot replace $file"
}

# daemon_json_backup keeps the pre-change file. Timestamped names never collide;
# five are kept, and a hand-made daemon.json.bak (no timestamp) is untouched.
daemon_json_backup() {
	local file=$1 ts bak i=1 old
	ts=$(date -u +%Y%m%dT%H%M%SZ)
	bak="${file}.bak.${ts}"
	while [ -e "$bak" ]; do
		bak="${file}.bak.${ts}-${i}"
		i=$((i + 1))
	done
	run cp -p "$file" "$bak" || die "cannot back up $file"
	note "daemon  : backup $bak"
	while IFS= read -r old; do
		[ -n "$old" ] || continue
		rm -f "$old"
	done <<EOF
$(ls -1t "${file}".bak.* 2>/dev/null | tail -n +6 || true)
EOF
}

# daemon_json_merge FILE TARGET [force]
#   0 changed or already correct; 3 an existing data-root differs and force is
#   off (or the file cannot be parsed -> die). Returns the target unchanged when
#   it is already set, so a second install creates no new backup.
#
# A symlinked daemon.json (configuration management) is edited through the
# symlink: the target file is replaced atomically and the link stays in place.
daemon_json_merge() {
	local file=$1 target=$2 force=${3:-false} current content real=$1
	if [ -L "$file" ]; then
		real=$(readlink -f "$file" 2>/dev/null || true)
		[ -n "$real" ] || die "daemon.json symlink is dangling: $file"
		[ -f "$real" ] || die "daemon.json symlink does not resolve to a file: $file -> $real"
		note "daemon  : $file -> $real (editing the target, keeping the symlink)"
	fi
	if [ -e "$real" ]; then
		daemon_json_validate "$real"
		current=$(daemon_json_data_root "$real")
		if [ "$current" = "$target" ]; then
			note "daemon  : data-root already $target (not rewritten)"
			return 0
		fi
		if [ -n "$current" ] && [ "$current" != "$target" ] && ! $force; then
			warn "daemon  : $file sets data-root=$current; refusing to overwrite it (re-run with --force after the migration)"
			return 3
		fi
	fi
	content=$(daemon_json_merged "$real" "$target") ||
		die "cannot merge $file (need python3 or jq)"
	if $DRY_RUN; then
		local mode=0644
		if [ -e "$real" ]; then
			note "[dry-run] would back up $real to $real.bak.<UTC>"
			mode=$(stat -c '%a' "$real" 2>/dev/null || printf '0644')
		fi
		write_file "$real" "$mode" root:root "$content"
		return 0
	fi
	run mkdir -p "$(dirname "$real")"
	if [ -e "$real" ]; then
		daemon_json_backup "$real"
	fi
	daemon_json_write "$real" "$content"
	daemon_json_validate "$real"
	note "daemon  : data-root = $target (other keys preserved)"
	return 0
}

# docker_layout_perms applies the P11 modes. docker/ is 0711, not 0700: a bind
# mount under binds/ needs traverse permission on every ancestor for the
# container's non-root user, and 0711 grants that without letting a site account
# list the projects. data/ (dockerd's root), compose/ and backups/ stay 0700.
docker_layout_perms() {
	if $DRY_RUN; then
		note "[dry-run] chown root:root $DOCKER_ROOT (0711); data, compose, backups 0700; binds 0755"
		return 0
	fi
	chown root:root "$DOCKER_ROOT" "$DOCKER_DATA_DIR" "$DOCKER_COMPOSE_DIR" \
		"$DOCKER_BINDS_DIR" "$(dirname "$DOCKER_BACKUPS_DIR")" "$DOCKER_BACKUPS_DIR"
	chmod 0711 "$DOCKER_ROOT"
	chmod 0700 "$DOCKER_DATA_DIR" "$DOCKER_COMPOSE_DIR" \
		"$(dirname "$DOCKER_BACKUPS_DIR")" "$DOCKER_BACKUPS_DIR"
	chmod 0755 "$DOCKER_BINDS_DIR"
}

docker_layout_ensure() {
	run mkdir -p "$DOCKER_ROOT" "$DOCKER_DATA_DIR" "$DOCKER_COMPOSE_DIR" \
		"$DOCKER_BINDS_DIR" "$(dirname "$DOCKER_BACKUPS_DIR")" "$DOCKER_BACKUPS_DIR"
	docker_layout_perms
}

# docker_present is deliberately generous: a stopped Docker still owns
# daemon.json and /var/lib/docker, and both must be respected.
docker_present() {
	# SAOPANEL_DOCKER_ASSUME_ABSENT is a test seam: it makes ensure follow the
	# fresh-host path without depending on the machine running the tests.
	if [ "${SAOPANEL_DOCKER_ASSUME_ABSENT:-}" = "1" ]; then
		return 1
	fi
	if command -v docker >/dev/null 2>&1 || command -v dockerd >/dev/null 2>&1; then
		return 0
	fi
	if [ -S /run/docker.sock ] || [ -e "$DAEMON_JSON" ]; then
		return 0
	fi
	return 1
}

# docker_current_root prints the running daemon's DockerRootDir, or nothing when
# no daemon answers. Read-only: the installer never starts or restarts dockerd.
docker_current_root() {
	local root=""
	if [ "${SAOPANEL_DOCKER_ASSUME_ABSENT:-}" = "1" ]; then
		return 0
	fi
	if command -v docker >/dev/null 2>&1; then
		if command -v timeout >/dev/null 2>&1; then
			root=$(timeout 5 docker info --format '{{.DockerRootDir}}' 2>/dev/null) || root=""
		else
			root=$(docker info --format '{{.DockerRootDir}}' 2>/dev/null) || root=""
		fi
	fi
	printf '%s' "$root"
}

docker_dir_has_data() {
	local dir=$1 first
	[ -d "$dir" ] || return 1
	# lost+found is what a freshly mounted filesystem has, not Docker data.
	first=$(ls -A "$dir" 2>/dev/null | grep -vx 'lost+found' | head -n 1) || true
	[ -n "$first" ]
}

# docker_local_has_data reports whether /var/lib/docker has been initialised.
# An untouched host has no such directory (or an empty one); a dockerd that has
# ever run leaves image/overlay2 metadata, volumes or containers behind.
docker_local_has_data() {
	local d
	if [ "${SAOPANEL_DOCKER_ASSUME_ABSENT:-}" = "1" ]; then
		return 1
	fi
	for d in overlay2 image containers volumes; do
		if docker_dir_has_data "$DOCKER_LOCAL_ROOT/$d"; then
			return 0
		fi
	done
	return 1
}

# docker_helper_path is what the warnings tell the operator to run. The helper
# is installed next to the cached installer, so both spellings agree.
docker_helper_path() {
	if [ -x "$ETC_DIR/docker-data-root.sh" ]; then
		printf '%s' "$ETC_DIR/docker-data-root.sh"
	else
		printf '%s' "deploy/docker-data-root.sh"
	fi
}

docker_runbook_path() {
	if [ -x "$ETC_DIR/migrate-docker-data-root.sh" ]; then
		printf '%s' "$ETC_DIR/migrate-docker-data-root.sh"
	else
		printf '%s' "deploy/migrate-docker-data-root.sh"
	fi
}

# ensure_docker_data_root creates the layout and, when it is safe, writes the
# data-root. Returns 0 applied/not-needed, 3 a deliberate manual step is needed
# (DOCKER_DATA_ROOT_ACTION says migrate or conflict). It never restarts Docker.
ensure_docker_data_root() {
	local live cfg
	DOCKER_DATA_ROOT_ACTION=""
	docker_layout_ensure
	if $NO_DOCKER_DATA_ROOT; then
		note "docker  : --no-docker-data-root; $DAEMON_JSON left unchanged"
		return 0
	fi
	# A data-root nested inside Docker's own old root would make the next
	# migration copy a directory into itself. Only a custom --root can do this.
	case "$DOCKER_DATA_DIR" in
	"$DOCKER_LOCAL_ROOT" | "$DOCKER_LOCAL_ROOT"/*)
		DOCKER_DATA_ROOT_ACTION=conflict
		warn "docker  : data-root would be $DOCKER_DATA_DIR, inside $DOCKER_LOCAL_ROOT; refusing"
		return 3
		;;
	esac

	live=$(docker_current_root)
	cfg=""
	# Without a JSON runtime the merge cannot be done safely. This is a pending
	# manual step, not an install failure: the panel itself does not need it.
	if ! json_runtime >/dev/null; then
		DOCKER_DATA_ROOT_ACTION=conflict
		warn "docker  : neither python3 nor jq is installed; cannot merge $DAEMON_JSON"
		return 3
	fi
	if [ -e "$DAEMON_JSON" ]; then
		if ! daemon_json_valid "$DAEMON_JSON"; then
			DOCKER_DATA_ROOT_ACTION=conflict
			warn "docker  : $DAEMON_JSON is not one JSON object; leaving it untouched"
			return 3
		fi
		cfg=$(daemon_json_data_root "$DAEMON_JSON")
	fi

	# Already applied. A config-only match still needs a dockerd restart, which
	# this installer must not perform behind the operator's back.
	if [ "$live" = "$DOCKER_DATA_DIR" ]; then
		daemon_json_merge "$DAEMON_JSON" "$DOCKER_DATA_DIR" true || return $?
		note "docker  : running daemon already uses $DOCKER_DATA_DIR"
		return 0
	fi
	if [ "$cfg" = "$DOCKER_DATA_DIR" ]; then
		note "docker  : $DAEMON_JSON already sets data-root=$DOCKER_DATA_DIR; restart docker to apply"
		return 0
	fi

	# Fresh host: no daemon has initialised /var/lib/docker. Writing the file now
	# means the first dockerd start creates the root at the target, so there is
	# nothing to copy. This path is also why installing before Docker is safe.
	if ! docker_present; then
		if docker_local_has_data; then
			warn "docker  : Docker is not installed but $DOCKER_LOCAL_ROOT has data; it is left untouched and the next dockerd will start on $DOCKER_DATA_DIR"
		fi
		daemon_json_merge "$DAEMON_JSON" "$DOCKER_DATA_DIR" true || return $?
		note "docker  : not installed yet; data-root prepared for the first start"
		return 0
	fi

	# A different explicit root (dockerd -g, a mounted data disk, the operator's
	# own daemon.json) is never overwritten: it may hold data elsewhere.
	if [ -n "$live" ] && [ "$live" != "$DOCKER_LOCAL_ROOT" ]; then
		DOCKER_DATA_ROOT_ACTION=conflict
		warn "docker  : the running daemon uses $live, not $DOCKER_LOCAL_ROOT or $DOCKER_DATA_DIR; leaving $DAEMON_JSON alone"
		return 3
	fi
	if [ -n "$cfg" ] && [ "$cfg" != "$DOCKER_LOCAL_ROOT" ] && [ "$cfg" != "$DOCKER_DATA_DIR" ]; then
		DOCKER_DATA_ROOT_ACTION=conflict
		warn "docker  : $DAEMON_JSON sets data-root=$cfg; refusing to overwrite it"
		return 3
	fi

	# Switching away from /var/lib/docker while it holds images/containers/volumes
	# would not delete them, but they would disappear from `docker ps` until the
	# operator ran the real migration. Refuse unless the operator says so.
	if docker_local_has_data; then
		if $FORCE_DOCKER_DATA_ROOT; then
			warn "docker  : --force-docker-data-root: writing data-root=$DOCKER_DATA_DIR while $DOCKER_LOCAL_ROOT still holds data"
		else
			DOCKER_DATA_ROOT_ACTION=migrate
			warn "docker  : $DOCKER_LOCAL_ROOT holds data; not switching data-root automatically"
			return 3
		fi
	fi

	daemon_json_merge "$DAEMON_JSON" "$DOCKER_DATA_DIR" true || return $?
	note "docker  : $DAEMON_JSON sets data-root=$DOCKER_DATA_DIR (dockerd restart applies it)"
	return 0
}

# ensure_docker_data_root_step adapts the helper result to an install step: a
# pending migration is a warning with the exact next command, not a failed
# install, because the panel itself is fine on the old root.
ensure_docker_data_root_step() {
	local rc=0
	ensure_docker_data_root || rc=$?
	case "$rc" in
	0) ;;
	3)
		case "$DOCKER_DATA_ROOT_ACTION" in
		migrate)
			warn "docker  : migration required; this installer did not move $DOCKER_LOCAL_ROOT"
			note "          runbook: $(docker_runbook_path)"
			note "          check  : $(docker_helper_path) check"
			;;
		conflict)
			warn "docker  : an existing Docker data-root is kept; change it deliberately if that is intended"
			note "          check  : $(docker_helper_path) check"
			;;
		esac
		;;
	*) die "docker data-root setup failed (exit $rc)" ;;
	esac
}

# docker_purge_guard: --purge deletes the whole root and P11 puts dockerd's data
# inside it. Deleting that would take every image, container and named volume on
# the host, including ones the panel never created. Refuse while it has data;
# the operator stops Docker and moves it out first.
docker_purge_guard() {
	if docker_dir_has_data "$DOCKER_DATA_DIR"; then
		die "--purge would delete Docker engine data at $DOCKER_DATA_DIR (images, containers, named volumes). Stop dockerd and move that directory out first; --purge never deletes Docker data."
	fi
	if [ "$(docker_current_root)" = "$DOCKER_DATA_DIR" ]; then
		die "dockerd is running with data-root=$DOCKER_DATA_DIR; stop Docker and move it off this root before --purge."
	fi
}

# install_docker_helpers puts the P11 operator scripts next to the cached
# installer. docker-data-root.sh sources install.sh from the same directory, so
# the two must travel together; the migration runbook calls the helper.
install_docker_helpers() {
	local helper
	if $DRY_RUN; then
		note "[dry-run] install docker-data-root.sh and migrate-docker-data-root.sh in $ETC_DIR"
		return 0
	fi
	for helper in docker-data-root.sh migrate-docker-data-root.sh; do
		if [ -f "$WORK/pkg/$helper" ]; then
			run install -m 0755 "$WORK/pkg/$helper" "$ETC_DIR/$helper"
			note "docker  : $ETC_DIR/$helper"
		fi
	done
}

# install_manifests copies the shipped manifests next to the binaries. They come
# from the release package, not from the panel, and an existing file is replaced
# only when it differs.
install_manifests() {
	local src="${1:-}"
	local found=0
	if [ -n "$src" ] && [ -d "$src" ]; then
		# The directory belongs to the installer, not to whatever happened to be
		# on the machine before. A fresh Debian has no $ROOT, and the first
		# install died here with "cannot create regular file": the second install
		# worked because the first one's mkdir had run.
		run mkdir -p "$APP_MANIFEST_DIR"
		for f in "$src"/*.yaml; do
			[ -e "$f" ] || continue
			found=1
			if file_equals "$APP_MANIFEST_DIR/$(basename "$f")" "$(cat "$f")"; then
				note "manifest: $(basename "$f") unchanged"
				continue
			fi
			run install -m 0644 -o root -g root "$f" "$APP_MANIFEST_DIR/$(basename "$f")"
		done
	fi
	if [ "$found" -eq 0 ]; then
		note "manifest: no packages in this release (the store will be empty)"
	fi
}

# ---- 7/12 config ----------------------------------------------------------
# entrance_ensure repairs a config written before the entrance existed (M0-6
# had only listen:). It fills missing keys and never replaces an existing path:
# that is what makes a reinstall keep the same entrance.
entrance_ensure() {
	local path=$1 out out_path out_port
	if $DRY_RUN; then
		note "[dry-run] would run: saopanel entrance ensure -config $path --path $ENTRANCE_PATH --port $PORT"
		return 0
	fi
	[ -x "$BIN_DIR/saopanel" ] || die "saopanel binary is missing; cannot repair $path"
	out=$("$BIN_DIR/saopanel" entrance ensure -config "$path" \
		--path "$ENTRANCE_PATH" --port "$PORT" --enabled "$($NO_SECRET && echo false || echo true)") ||
		die "cannot update $path (see the error above)"
	# The binary echoes what it settled on. A silent or malformed echo must not
	# blank the port we are holding: the health check, the rollback, and the
	# agent URL are all built from $PORT after this point, and an empty port
	# turns "the new version is broken" into "the rollback also failed and the
	# service was stopped while it was serving" (found by the rollback drill).
	out_path=$(printf '%s\n' "$out" | sed -n 's/^path=//p')
	out_port=$(printf '%s\n' "$out" | sed -n 's/^port=//p')
	[ -n "$out_path" ] && ENTRANCE_PATH=$out_path
	[ -n "$out_port" ] && PORT=$out_port
	note "entrance: /$ENTRANCE_PATH (panel.yaml)"
}

update_pubkey_ensure() {
	local path=$1 key=$2 tmp
	[ -n "$key" ] || return 0
	# An unsigned build has no key; leave the operator's file alone.
	if awk -v key="$key" '
		BEGIN { in_update = 0; found = 0 }
		/^update:[[:space:]]*$/ { in_update = 1; next }
		in_update && /^[^[:space:]#]/ { in_update = 0 }
		in_update && /^[[:space:]]+pubkey:/ {
			v = $0
			sub(/^[[:space:]]+pubkey:[[:space:]]*/, "", v)
			gsub(/["\047]/, "", v)
			if (v == key) found = 1
		}
		END { exit(found ? 0 : 1) }
	' "$path"; then
		return 0
	fi
	tmp=$(mktemp) || die "cannot create a temporary config file"
	awk -v key="$key" '
		BEGIN { in_update = 0; inserted = 0 }
		function emit_pubkey() {
			print "  pubkey: \"" key "\""
			inserted = 1
		}
		/^update:[[:space:]]*$/ {
			print
			in_update = 1
			if (!inserted) emit_pubkey()
			next
		}
		in_update && /^[^[:space:]#]/ { in_update = 0 }
		in_update && /^[[:space:]]+pubkey:/ { next }
		{ print }
		END {
			if (!inserted) {
				print ""
				print "update:"
				print "  enabled: true"
				print "  channel: stable"
				emit_pubkey()
			}
		}
	' "$path" >"$tmp" || {
		rm -f "$tmp"
		die "cannot update update.pubkey in $path"
	}
	write_file "$path" 0600 "$SVC_USER:$SVC_USER" "$(cat "$tmp")"
	rm -f "$tmp"
	note "config  : update.pubkey pinned"
}

write_config() {
	local path="$PANEL_CONFIG" content enabled before="" after=""
	if [ -f "$path" ]; then
		before=$(sha256sum "$path" | awk '{print $1}')
		note "config  : $path exists, keeping it (upgrades never rewrite it)"
		# The panel writes its non-sensitive settings back through the API.
		# Older installs left this file root-owned and read-only, which made
		# every Settings save return save_failed. Repair it on upgrade.
		chown "$SVC_USER:$SVC_USER" "$path" 2>/dev/null || true
		chmod 0600 "$path" 2>/dev/null || true
		entrance_ensure "$path"
		update_pubkey_ensure "$path" "$RELEASE_PUBKEY"
		after=$(sha256sum "$path" | awk '{print $1}')
		if [ "$before" != "$after" ]; then
			CONFIG_CHANGED=true
			note "config  : updated (port, entrance or gate settings)"
		fi
		return 0
	fi
	$NO_SECRET && enabled=false || enabled=true
	# data_dir is the installation root, not the state slot: the panel derives
	# every path from it (paths.SetRoot), so this one line is what makes the
	# database land in state/, the logs in log/ and the sites in www/. The file it
	# is written in lives in etc/ and is written once.
	local update_block=""
	if [ -n "$RELEASE_PUBKEY" ]; then
		update_block="
update:
  enabled: true
  auto_install: false
  channel: stable
  pubkey: \"$RELEASE_PUBKEY\""
	fi
	content="# saopanel configuration (path-model §2).
# Written once by install.sh; upgrades never rewrite it (06 §3.3 step 7).
# http.port and security.entrance.* are persisted here so a reinstall keeps the
# same random port and the same entrance (06 §3.2.1). Environment overrides:
# SAOPANEL_DATA, SAOPANEL_LISTEN, SAOPANEL_ENTRANCE_PATH, SAOPANEL_ENTRANCE_TTL,
# SAOPANEL_ACME_EMAIL, SAOPANEL_ACME_DIRECTORY.
data_dir: \"$ROOT\"
log_level: info
http:
  port: $PORT
security:
  entrance:
    enabled: $enabled
    path: \"$ENTRANCE_PATH\"
    gate_ttl: 24h
    path_epoch: 1
  acme:
    email: \"\"
    directory: \"\"$update_block"
	write_file "$path" 0600 "$SVC_USER:$SVC_USER" "$content"
	CONFIG_CHANGED=true
	note "config  : $path created (0600, port $PORT, entrance /$ENTRANCE_PATH)"
}

# write_agent_config: the agent gets its own file, next to its token, because it
# has a different job than the panel: it runs as root and writes the sites, the
# unit bodies and the host nginx include. Both files sit in etc/agent (1770
# root:saopanel: the panel enters it for api.token and its public key, and the
# sticky bit keeps it from renaming either file), and both are written 0600
# root:root, so a compromised panel can read the credential but cannot rewrite
# the node identity or the token.
#
# data_dir is the installation root for the agent too: both halves derive every
# path from one root (docs/design/path-model.md). The agent keeps its node id
# next to this file, in etc/agent, which the unit grants it below.
#
# The site.* block spells out the layout's slots so that a --root install works
# even before every default is derived from the root; on the default root they
# are exactly what the binary computes anyway. include_path is deliberately
# absent: the include body is paths.NginxInclude(), which this installer writes
# and /etc/nginx/conf.d/saopanel.conf points at.
write_agent_config() {
	local path="$AGENT_CONFIG" content
	if [ -f "$path" ]; then
		note "agent cfg: $path exists, keeping it as-is"
		return 0
	fi
	content="# saopanel node agent configuration.
# Separate from panel.yaml on purpose: the panel owns the database, the agent
# only keeps a node id and job scratch. The node token lives next to this file
# in token (0600 root:root); neither file is readable by the panel user.
data_dir: \"$ROOT\"
server: \"$AGENT_URL\"
site:
  site_conf_dir: \"$STATE_DIR/site-conf\"
  web_root: \"$WEB_ROOT\"
  log_dir: \"$LOG_DIR/sites\"
  site_trash_dir: \"$STATE_DIR/site-trash\"
  cert_dir: \"$STATE_DIR/certs\"
  acme_root: \"$STATE_DIR/acme\""
	write_file "$path" 0600 root:root "$content"
	note "agent cfg: $path created (0600 root:root)"
}

# ---- 8/12 units -----------------------------------------------------------
# The bodies are written under $ROOT/units; /etc/systemd/system only gets a
# symlink, because systemd reads nowhere else (path-model §5).
#
# The systemd cgroup ceilings are the standard pair from 01 §1.2 and 06 §3.6.
# The memory profile (standard / tiny) is selected in panel settings instead;
# only the kernel can enforce the cgroup cap.
panel_unit() {
	cat <<EOF
[Unit]
Description=saopanel control plane
Documentation=https://saopanel.com/docs
After=network-online.target
Wants=network-online.target
StartLimitIntervalSec=60
StartLimitBurst=5

[Service]
Type=simple
# The control plane is unprivileged on purpose; everything that needs root is
# done by saopanel-agent.
User=$SVC_USER
Group=$SVC_USER
# journalctl is the panel's only log reader. Without this group, a correctly
# running panel gets "No journal files were opened due to insufficient
# permissions" and the AI logs tools return only "exit status 1".
# saopanel-db is the group the packaged database sockets use: membership is
# what lets the panel dial /run/saopanel/<app> without root.
SupplementaryGroups=systemd-journal $DB_GROUP
UMask=0077
ExecStart=$BIN_DIR/saopanel serve -config $PANEL_CONFIG
# Memory profile (GOGC/GOMEMLIMIT/GOMAXPROCS, sampling, history) comes from
# panel.yaml memory_profile (panel Settings -> Memory profile) and is applied
# by profile.Apply at startup. Do not pin SAOPANEL_GOGC/SAOPANEL_GOMEMLIMIT
# here: environment overrides would defeat the panel setting.
Restart=always
RestartSec=2

# Resource ceiling (06 §3.6). standard: 96M / 160M
MemoryHigh=96M
MemoryMax=160M
CPUQuota=100%
IOWeight=100
TasksMax=256
LimitNOFILE=8192

# Filesystem protection
ProtectSystem=strict
ProtectHome=read-only
PrivateTmp=true
# "-" keeps the unit startable when a managed path does not exist yet; the
# installer creates them before enabling the service (path-model §2).
#
# The panel gets the slots the path model grants it (§4):
#   state/  the database, the node token it issues, certs, site configs
#   log/    the logs it reads back to the operator
#   www/    the site sources, through the www-php group
#   etc/agent/  its approval public key (panel_ed25519.pub) and, through the
#               saopanel group, the agent's api.token (0640, read-only). The
#               node token and agent.yaml there are 0600 root:root and stay
#               unwritable: a compromised panel cannot rewrite the node identity.
#               The directory is 1770 root:saopanel, so the sticky bit denies it
#               the rename/unlink of those files too — group write buys "create
#               my own file", not "replace theirs".
# Everything else in the root is read-only to it. etc/nginx is not a writable
# tree: a process that could write it would be able to change what nginx serves.
# The files it must write in the agent directory are its own public key and its
# own config (the entrance reset), so those two are granted below — not the whole
# of etc/.
# The panel does not install anything, does not write units and does not write
# site config: all of that belongs to the agent (M2-A2/A3). A process that can
# write a unit can ask systemd to run anything as root, and a process that can
# write a site include can serve anything — so this unit gets neither the unit
# directory nor the nginx include directory, and never deploy/ or its own unit.
ReadWritePaths=-$STATE_DIR -$LOG_DIR -$WEB_ROOT -$ETC_DIR/panel.yaml -$AGENT_ETC_DIR
NoNewPrivileges=true

[Install]
WantedBy=multi-user.target
EOF
}

agent_unit() {
	cat <<EOF
[Unit]
Description=saopanel node agent
Documentation=https://saopanel.com/docs
After=network-online.target
Wants=network-online.target
StartLimitIntervalSec=60
StartLimitBurst=5

[Service]
Type=simple
# Root on purpose: the agent is the only component that edits host files (sites,
# units, packages) on request from the panel.
ExecStart=$BIN_DIR/saopanel-agent -config $AGENT_CONFIG -token-file $AGENT_TOKEN
# Signed app-store index defaults (Asunano/saopanel-apps via jsDelivr). Baking
# the public URL + Ed25519 public key means a fresh install never starts in
# "签名索引尚未配置" mode; a systemd drop-in may override either value (set
# SAOPANEL_APPSTORE_INDEX_URL=local to use only the local packaged manifests).
Environment="SAOPANEL_APPSTORE_INDEX_URL=https://cdn.jsdelivr.net/gh/Asunano/saopanel-apps@master/index.json"
Environment="SAOPANEL_APPSTORE_INDEX_PUBKEY=E6oDf+l5FlJpce2MW+RVsZ2qY5/dtjJUzJTmoeQe8+o="
Restart=always
RestartSec=2

# P9-4 (L-2): the agent unit deliberately has **no** MemoryHigh/MemoryMax or
# TasksMax. The terminal is a child in this cgroup, so the old 48M/96M
# ceilings OOM-killed apt, builds and other host-scale work started from the
# root shell. The agent's own Go heap follows the profile pushed by the panel
# (GOGC/GOMEMLIMIT via profile.Apply on reconnect) and one core by CPUQuota;
# the shell shares the host's memory and task budget by design (plan 21 §1.1).
CPUQuota=100%
IOWeight=100
LimitNOFILE=8192

# P9-4: the administrator's terminal is a full root shell. The agent used to
# run under ProtectSystem=strict with a fixed ReadWritePaths allowlist, which
# made the rest of the host read-only even for root: mkdir outside those slots,
# apt and most systemctl operations failed from the advertised root shell. The
# panel administrator is root by design (plan 21 §1.1), so the sandbox is
# removed instead of pretending: a shell that cannot write /etc is not root.
# CPU and file-descriptor ceilings remain; the service's own start and restart
# policy also remains. Memory and process-count are host-scale on purpose.
ProtectSystem=no
ProtectHome=no
PrivateTmp=no
NoNewPrivileges=false

[Install]
WantedBy=multi-user.target
EOF
}

# install_unit NAME CONTENT — writes the body under units/ and points
# /etc/systemd/system at it. Returns 0 when the unit or its symlink changed, 1
# when both were already right; the caller uses that to decide whether the
# running service has to be restarted.
update_runner_script() {
	cat <<EOF
#!/usr/bin/env bash
set -euo pipefail
ROOT="$ROOT"
REQ="\$ROOT/state/update.request"
INSTALLER="\$ROOT/etc/install.sh"
TASK_DIR="\$ROOT/state/install-tasks"
panel_mirror_mode() {
	local mode=""
	if [ -r "\$ROOT/etc/panel.yaml" ]; then
		mode=\$(awk '
			BEGIN { in_mirror = 0 }
			/^mirror:[[:space:]]*\$/ { in_mirror = 1; next }
			in_mirror && /^[^[:space:]#]/ { in_mirror = 0 }
			in_mirror && /^[[:space:]]+mode:/ {
				v = \$0
				sub(/^[[:space:]]+mode:[[:space:]]*/, "", v)
				sub(/[[:space:]]*#.*\$/, "", v)
				gsub(/["\047]/, "", v)
				gsub(/[[:space:]]/, "", v)
				print tolower(v)
				exit
			}
		' "\$ROOT/etc/panel.yaml" 2>/dev/null || true)
	fi
	case "\$mode" in
	auto | direct | mirror) printf '%s' "\$mode" ;;
	*) printf auto ;;
	esac
}
# Old installers (before task recording) leave the panel-queued row open.
# Close it from here so the upgrade still gets a terminal history entry.
finish_open_task() {
	local id=\$1 version=\$2 status=\$3 msg=\$4 rc=\$5 file now esc
	[ -n "\$id" ] || return 0
	file="\$TASK_DIR/\$id.json"
	if [ -f "\$file" ] && grep -qE '"status": "(succeeded|failed|canceled|timeout)"' "\$file" 2>/dev/null; then
		return 0
	fi
	mkdir -p "\$TASK_DIR" 2>/dev/null || true
	now=\$(date -u +%Y-%m-%dT%H:%M:%SZ)
	esc=\$(printf '%s' "\$msg" | tr '\\n\\r\\t' '   ' | sed 's/\\\\/\\\\\\\\/g; s/"/\\\\"/g')
	cat >"\$file" 2>/dev/null <<JSON || true
{
  "id": "\$id",
  "kind": "panel_update",
  "target": "\$version",
  "from_version": "",
  "node_id": "panel",
  "status": "\$status",
  "progress": \$([ "\$status" = succeeded ] && printf 100 || printf 0),
  "message": "\$esc",
  "trigger": "panel",
  "created_at": "\$now",
  "started_at": "\$now",
  "finished_at": "\$now",
  "exit_code": \$rc
}
JSON
	printf '%s %s %s\n' "\$now" "\$([ "\$status" = succeeded ] && printf info || printf error)" "\$msg" >>"\$TASK_DIR/\$id.log" 2>/dev/null || true
	chmod 0640 "\$file" "\$TASK_DIR/\$id.log" 2>/dev/null || true
	chown root:saopanel "\$file" "\$TASK_DIR/\$id.log" 2>/dev/null || true
	chmod 0750 "\$TASK_DIR" 2>/dev/null || true
	chown saopanel:saopanel "\$TASK_DIR" 2>/dev/null || true
}
[ -f "\$REQ" ] || exit 0
version=\$(head -n 1 "\$REQ" | tr -d '[:space:]')
case "\$version" in
'' | *[!A-Za-z0-9._+-]*)
	rm -f "\$REQ"
	echo "update-runner: invalid version" >&2
	exit 64
	;;
esac
task_id=\$(sed -n '2p' "\$REQ" | tr -d '[:space:]' || true)
case "\$task_id" in
"" | *[!A-Za-z0-9._-]* | *..*) task_id="update-\$(date -u +%Y%m%dT%H%M%SZ)-\$\$" ;;
esac
rm -f "\$REQ"
if [ ! -x "\$INSTALLER" ]; then
	finish_open_task "\$task_id" "\$version" failed "update-runner: \$INSTALLER is missing" 65
	echo "update-runner: \$INSTALLER is missing" >&2
	exit 65
fi
echo "update-runner: installing \$version (task \$task_id)"
export SAOPANEL_TASK_ID="\$task_id"
export SAOPANEL_TASK_TRIGGER=panel
rc=0
/bin/bash "\$INSTALLER" --upgrade --version "\$version" --no-clear --mirror-mode "\$(panel_mirror_mode)" || rc=\$?
if [ "\$rc" -eq 0 ]; then
	finish_open_task "\$task_id" "\$version" succeeded "升级完成（旧版安装器未记录详细日志）" 0
else
	finish_open_task "\$task_id" "\$version" failed "升级失败（退出码 \$rc）" "\$rc"
fi
exit "\$rc"
EOF
}
update_service_unit() {
	cat <<EOF
[Unit]
Description=saopanel updater
Wants=network-online.target
After=network-online.target

[Service]
Type=oneshot
ExecStart=$BIN_DIR/update-runner
TimeoutStartSec=900
Nice=10
EOF
}

update_path_unit() {
	cat <<EOF
[Unit]
Description=Watch for saopanel update requests

[Path]
PathExists=$STATE_DIR/update.request
Unit=$UPDATE_SVC.service

[Install]
WantedBy=multi-user.target
EOF
}

# install_path_unit mirrors install_unit for a .path unit; install_unit hardcodes
# the .service suffix.
install_path_unit() { # name content
	local name=$1 content=$2
	local body="$UNIT_SRC_DIR/$name.path" link="$UNIT_DIR/$name.path"
	if file_equals "$body" "$content"; then
		note "unit    : $name.path unchanged"
	else
		write_file "$body" 0644 root:root "$content"
		note "unit    : $body written"
	fi
	if [ -L "$link" ] && [ "$(readlink "$link")" = "$body" ]; then
		note "unit    : $link -> $body (unchanged)"
	else
		run rm -f "$link"
		run ln -s "$body" "$link"
		note "unit    : $link -> $body"
		return 0
	fi
	return 1
}

install_update_units() {
	local changed=false
	write_file "$BIN_DIR/update-runner" 0755 root:root "$(update_runner_script)"
	if install_unit "$UPDATE_SVC" "$(update_service_unit)"; then changed=true; fi
	if install_path_unit "$UPDATE_SVC" "$(update_path_unit)"; then changed=true; fi
	$changed && return 0 || return 1
}

install_unit() { # name content
	local name=$1 content=$2
	local body="$UNIT_SRC_DIR/$name.service" link="$UNIT_DIR/$name.service"
	local changed=false

	if file_equals "$body" "$content"; then
		note "unit    : $name.service unchanged"
	else
		if [ -f "$body" ]; then
			run cp -a "$body" "$body.prev"
		fi
		write_file "$body" 0644 root:root "$content"
		note "unit    : $body written"
		changed=true
	fi

	# One body, one pointer. An older install (or a hand-installed unit) left a
	# regular file here; it is kept as .prev before the symlink replaces it, so
	# the rollback in 10/12 still has the file it expects.
	if [ -L "$link" ] && [ "$(readlink "$link")" = "$body" ]; then
		note "unit    : $link -> $body (unchanged)"
	elif [ -e "$link" ] || [ -L "$link" ]; then
		if [ ! -L "$link" ]; then
			run cp -a "$link" "$link.prev"
		fi
		run rm -f "$link"
		run ln -s "$body" "$link"
		note "unit    : $link -> $body (relinked)"
		changed=true
	else
		run ln -s "$body" "$link"
		note "unit    : $link -> $body"
		changed=true
	fi

	if $changed; then
		return 0
	fi
	return 1
}

# ---- 8b/12 host nginx include ---------------------------------------------
# When the host runs its own nginx, /etc/nginx/conf.d is how site configs reach
# it. The body lives inside the root and the host directory gets a symlink to it
# (path-model §5), so the one file nginx reads is versioned with everything else
# and disappears with the root.
#
# The body is byte-identical to what the agent writes when it finds no file
# there (agentcore's includeBody), so an agent that reads it through the symlink
# decides it is already correct and does not try to rewrite it — a write through
# the symlink would land in etc/, which the agent's unit does not grant.
install_nginx_include() {
	local body="$NGINX_INCLUDE" link="$NGINX_CONF_DIR/saopanel.conf"
	local content="# Managed by saopanel; do not edit. Site files live in $STATE_DIR/site-conf.
include $STATE_DIR/site-conf/*.conf;"

	if $DRY_RUN; then
		note "[dry-run] write $body (0644 root:root)"
		if [ -d "$NGINX_CONF_DIR" ]; then
			note "[dry-run] ln -s $body $link"
		else
			note "[dry-run] $NGINX_CONF_DIR does not exist (no host nginx): would skip the include"
		fi
		return 0
	fi

	if file_equals "$body" "$content"; then
		note "nginx   : $body unchanged"
	else
		write_file "$body" 0644 root:root "$content"
		note "nginx   : $body written"
	fi

	# No host nginx, no include directory: site configs are served by the store's
	# own nginx, which includes the site-conf directory from its own config.
	if [ ! -d "$NGINX_CONF_DIR" ]; then
		note "nginx   : $NGINX_CONF_DIR missing (no host nginx); skipped the include symlink"
		return 0
	fi

	if [ -L "$link" ] && [ "$(readlink "$link")" = "$body" ]; then
		note "nginx   : $link -> $body (unchanged)"
	elif [ -e "$link" ] || [ -L "$link" ]; then
		# A regular file here is the pre-0.1 layout or an operator's own copy.
		# Keep it beside the symlink before replacing it: nginx's conf.d/*.conf
		# glob does not match *.prev, so the copy is inert.
		if [ ! -L "$link" ]; then
			run cp -a "$link" "$link.prev"
			note "nginx   : previous $link kept as $link.prev"
		fi
		run rm -f "$link"
		run ln -s "$body" "$link"
		note "nginx   : $link -> $body (relinked)"
	else
		run ln -s "$body" "$link"
		note "nginx   : $link -> $body"
	fi
}

# install_logrotate writes the host's daily fallback. The panel rotates
# in-process (works in a container); this file is for a normal host where the
# distribution's logrotate timer already exists. copytruncate is deliberate:
# nginx and php-fpm may hold an open descriptor, and a reload is not ours to
# trigger from this unprivileged unit.
install_logrotate() {
	local conf=/etc/logrotate.d/saopanel
	local content
	if ! command -v logrotate >/dev/null 2>&1; then
		note "logrotate: not installed; the panel's in-process lifecycle remains active"
		return 0
	fi
	if [ ! -d /etc/logrotate.d ]; then
		note "logrotate: /etc/logrotate.d missing; skipped the system fallback"
		return 0
	fi
	content="# Managed by saopanel; do not edit.
$LOG_DIR/*.log $LOG_DIR/apps/*.log $LOG_DIR/sites/*.log {
    daily
    rotate 7
    maxsize 10M
    missingok
    notifempty
    compress
    delaycompress
    copytruncate
    su root root
}"
	if $DRY_RUN; then
		note "[dry-run] write $conf (0644 root:root)"
		return 0
	fi
	if file_equals "$conf" "$content"; then
		note "logrotate: $conf unchanged"
		return 0
	fi
	write_file "$conf" 0644 root:root "$content"
	note "logrotate: $conf written (copytruncate fallback)"
}

# ---- 9/12 start + health --------------------------------------------------
# health_wait uses our own binary, so a box without curl (or with a broken
# curl) can still prove the panel serves.
health_wait() {
	local i
	for i in $(seq 1 20); do
		if "$BIN_DIR/saopanel" healthcheck -addr "127.0.0.1:$PORT" -quiet -timeout 1s 2>/dev/null; then
			return 0
		fi
		sleep 0.5
	done
	return 1
}

start_panel() {
	run systemctl daemon-reload
	run systemctl enable --quiet "$PANEL_SVC"
	run systemctl restart "$PANEL_SVC"
	if $DRY_RUN; then
		note "[dry-run] would then poll /healthz for up to 10s"
		return 0
	fi
	health_wait
}

# ---- database backup before migrations -----------------------------------
# The new binary runs migrations on start; a failed upgrade must not be the
# first time anyone notices there is no database copy. state/backups is the
# documented location (06 §5), and only the five newest installer backups are
# kept. sqlite3 .backup is used when available; otherwise the panel is stopped
# for a consistent file copy (WAL included) and restarted immediately.
prune_db_backups() {
	local dir=$1 old f
	old=$(ls -1t "$dir"/saopanel-*.db 2>/dev/null | tail -n +6 || true)
	[ -n "$old" ] || return 0
	while IFS= read -r f; do
		[ -n "$f" ] || continue
		if ! rm -f "$f" "${f}-wal" "${f}-shm"; then
			warn "database: could not prune $(basename "$f")"
			continue
		fi
		note "database: pruned $(basename "$f")"
	done <<EOF
$old
EOF
}

backup_panel_db() {
	local db="$STATE_DIR/saopanel.db" dir="$STATE_DIR/backups"
	local ver ts dest tmp was_active=false i=1
	[ -f "$db" ] || {
		note "database: fresh install (no $db); nothing to back up"
		return 0
	}
	if [ "$VERSION_RELATION" = same ]; then
		note "database: same version; no migration, skipping backup"
		return 0
	fi
	ver=$(installed_version)
	[ -n "$ver" ] || ver=unknown
	ts=$(date -u +%Y%m%dT%H%M%SZ)
	dest="$dir/saopanel-${ver}-${ts}.db"
	while [ -e "$dest" ]; do
		dest="$dir/saopanel-${ver}-${ts}-${i}.db"
		i=$((i + 1))
	done
	if $DRY_RUN; then
		note "[dry-run] would copy $db to $dest (keep 5)"
		return 0
	fi
	mkdir -p "$dir" || die "cannot create database backup directory: $dir"

	if command -v sqlite3 >/dev/null 2>&1; then
		tmp="${dest}.tmp.$$"
		rm -f "$tmp"
		sqlite3 "$db" ".timeout 5000" ".backup '$tmp'" || {
			rm -f "$tmp"
			die "database backup failed: sqlite3 .backup did not finish"
		}
		[ -s "$tmp" ] || {
			rm -f "$tmp"
			die "database backup failed: sqlite3 produced an empty file"
		}
		mv -f "$tmp" "$dest" || die "database backup failed: cannot publish $dest"
	else
		# No sqlite3 CLI: stop the panel so WAL is checkpointed and copy the
		# database (plus any remaining WAL/SHM) as one consistent set.
		if command -v systemctl >/dev/null 2>&1 && unit_active "$PANEL_SVC"; then
			systemctl stop "$PANEL_SVC" ||
				die "cannot stop $PANEL_SVC for a consistent database copy"
			was_active=true
		fi
		tmp="${dest}.tmp.$$"
		rm -f "$tmp" "${tmp}-wal" "${tmp}-shm"
		if ! cp -p "$db" "$tmp"; then
			rm -f "$tmp"
			$was_active && systemctl start "$PANEL_SVC" || true
			die "database backup failed: cannot copy $db"
		fi
		if [ -f "${db}-wal" ] && ! cp -p "${db}-wal" "${tmp}-wal"; then
			rm -f "$tmp" "${tmp}-wal"
			$was_active && systemctl start "$PANEL_SVC" || true
			die "database backup failed: cannot copy ${db}-wal"
		fi
		if [ -f "${db}-shm" ] && ! cp -p "${db}-shm" "${tmp}-shm"; then
			rm -f "$tmp" "${tmp}-wal" "${tmp}-shm"
			$was_active && systemctl start "$PANEL_SVC" || true
			die "database backup failed: cannot copy ${db}-shm"
		fi
		mv -f "$tmp" "$dest" || {
			rm -f "$tmp" "${tmp}-wal" "${tmp}-shm"
			$was_active && systemctl start "$PANEL_SVC" || true
			die "database backup failed: cannot publish $dest"
		}
		if [ -f "${tmp}-wal" ] && ! mv -f "${tmp}-wal" "${dest}-wal"; then
			rm -f "$dest" "${dest}-wal" "${dest}-shm" "${tmp}-wal" "${tmp}-shm"
			$was_active && systemctl start "$PANEL_SVC" || true
			die "database backup failed: cannot publish the WAL sidecar"
		fi
		if [ -f "${tmp}-shm" ] && ! mv -f "${tmp}-shm" "${dest}-shm"; then
			rm -f "$dest" "${dest}-wal" "${dest}-shm" "${tmp}-shm"
			$was_active && systemctl start "$PANEL_SVC" || true
			die "database backup failed: cannot publish the SHM sidecar"
		fi
		if $was_active; then
			systemctl start "$PANEL_SVC" ||
				warn "database backup finished but $PANEL_SVC did not restart"
		fi
	fi

	if [ "${SAOPANEL_INSTALL_LIB_ONLY:-}" != "1" ]; then
		chown "$SVC_USER:$SVC_USER" "$dest" 2>/dev/null || true
		[ -f "${dest}-wal" ] && chown "$SVC_USER:$SVC_USER" "${dest}-wal" 2>/dev/null || true
		[ -f "${dest}-shm" ] && chown "$SVC_USER:$SVC_USER" "${dest}-shm" 2>/dev/null || true
	fi
	chmod 0600 "$dest" 2>/dev/null || true
	[ -f "${dest}-wal" ] && chmod 0600 "${dest}-wal" 2>/dev/null || true
	[ -f "${dest}-shm" ] && chmod 0600 "${dest}-shm" 2>/dev/null || true
	note "database: $dest"
	prune_db_backups "$dir"
}

write_version_file() {
	local v=${1:-}
	[ -n "$v" ] || return 0
	if $DRY_RUN; then
		note "[dry-run] would write $ROOT/VERSION = $v"
		return 0
	fi
	if ! write_file "$ROOT/VERSION" 0644 root:root "$v"; then
		warn "version : could not write $ROOT/VERSION; future checks will read the binary"
		return 0
	fi
	note "version : $ROOT/VERSION = $v"
}

# ---- 10/12 rollback -------------------------------------------------------
rollback() {
	warn "saopanel did not answer /healthz within 10s"
	if $DRY_RUN; then
		note "[dry-run] would restore the previous binary/unit and re-check"
		return 1
	fi
	if [ -f "$UNIT_SRC_DIR/$PANEL_SVC.service.prev" ]; then
		# Restore the body; the symlink in /etc/systemd/system already points
		# at it, so re-linking would only risk a window without a unit.
		note "restoring the previous unit"
		install -m 0644 "$UNIT_SRC_DIR/$PANEL_SVC.service.prev" "$UNIT_SRC_DIR/$PANEL_SVC.service"
		systemctl daemon-reload || true
	fi
	if [ -f "$BIN_DIR/saopanel.prev" ]; then
		note "restoring the previous binary"
		install -m 0755 "$BIN_DIR/saopanel.prev" "$BIN_DIR/saopanel"
		# The failed start burned StartLimitBurst, so systemd refuses to start
		# the unit again ("start request repeated too quickly") until the failed
		# state is cleared. Without this the rollback cannot succeed.
		systemctl reset-failed "$PANEL_SVC" 2>/dev/null || true
		systemctl restart "$PANEL_SVC" || true
		if health_wait; then
			warn "install failed; the previous version is running again"
		else
			warn "rollback also failed to become healthy — service left stopped"
			systemctl stop "$PANEL_SVC" || true
		fi
	else
		# Fresh install: there is nothing to go back to. Stop the unit and keep
		# the data dir — deleting it would be data loss on a failed install.
		systemctl stop "$PANEL_SVC" || true
		warn "fresh install failed and there is no previous binary; service stopped"
	fi
	printf '\n' >&2
	warn "diagnose with: journalctl -u $PANEL_SVC -n 50 --no-pager"
	warn "logs may also be under $LOG_DIR"
	exit 1
}

# ---- 11/12 local agent ----------------------------------------------------
# panel_token_file prints where the panel keeps the node token it issued:
# state/node.token (path-model §8). Only the path is printed, never the value
# (06 §3.5).
panel_token_file() {
	if [ -s "$STATE_DIR/node.token" ]; then
		printf '%s\n' "$STATE_DIR/node.token"
		return 0
	fi
	printf '%s\n' "$STATE_DIR/node.token"
}

wire_agent() {
	step "11/12 local node agent"

	local src dst="$AGENT_TOKEN" i
	src=$(panel_token_file)
	if ! $DRY_RUN; then
		for i in $(seq 1 20); do
			src=$(panel_token_file)
			[ -s "$src" ] && break
			sleep 0.5
		done
		if [ ! -s "$src" ]; then
			warn "the panel has not written $src yet; the agent unit is installed but not started"
			return 0
		fi
	fi

	# install(1) copies without echoing: the token never reaches stdout, a log
	# file or the shell history (06 §3.5).
	if [ -f "$dst" ] && cmp -s "$src" "$dst"; then
		note "token   : unchanged"
	elif $DRY_RUN; then
		note "[dry-run] copy the panel-issued token to $dst (0600 root:root, never printed)"
	else
		install -m 0600 -o root -g root "$src" "$dst"
		note "token   : installed at $dst (0600, value not printed)"
	fi

	run systemctl daemon-reload
	run systemctl enable --quiet "$AGENT_SVC"
	run systemctl restart "$AGENT_SVC"
	if $DRY_RUN; then
		note "[dry-run] would wait for the node to appear online"
		return 0
	fi

	for i in $(seq 1 30); do
		if "$BIN_DIR/saopanel" healthcheck -addr "127.0.0.1:$PORT" -quiet 2>/dev/null &&
			curl -fsS "http://127.0.0.1:$PORT/api/health" 2>/dev/null | grep -q '"nodes_online":[1-9]'; then
			note "node    : local agent connected"
			return 0
		fi
		sleep 0.5
	done
	# Not fatal: the panel is healthy, the agent can be fixed without touching it.
	warn "the local agent has not connected yet; check: journalctl -u $AGENT_SVC -n 50 --no-pager"
}

# ---- print ----------------------------------------------------------------
# url_lines prints the two addresses of 06 §3.2.1. The entrance is shown once
# at install time and written to a 0600 file: it is not repeated in the journal
# or in any later log line.
url_lines() {
	local ip=$1
	if $NO_SECRET; then
		printf '  panel     : http://%s:%s/\n' "$ip" "$PORT"
		printf '  entrance  : disabled (--no-secret)%s\n' ""
	else
		printf '  entrance  : http://%s:%s/%s   (first visit only)\n' "$ip" "$PORT" "$ENTRANCE_PATH"
		printf '  panel     : http://%s:%s/                 (after the gate)\n' "$ip" "$PORT"
	fi
}

write_url_file() {
	local content=$1 file=$ETC_DIR/url.txt
	if $DRY_RUN; then
		note "[dry-run] would write $file (0600)"
		return 0
	fi
	(
		umask 077
		printf '# saopanel — private. The entrance is a door, not a password, but it\n# should still not be pasted into chat or tickets.\n%s\n' "$content" >"$file"
	)
	chmod 0600 "$file"
	note "url file: $file (0600)"
}

# firewall_advice detects a running host firewall and prints the exact command,
# but never changes it: the installer's contract is to leave host security
# policy alone. Baota opens the port for you; this panel asks first.
firewall_advice() {
	local cmds=() cmd
	if command -v ufw >/dev/null 2>&1 && ufw status 2>/dev/null | grep -qi '^Status: active'; then
		cmds+=("ufw allow $PORT/tcp")
	fi
	if command -v firewall-cmd >/dev/null 2>&1 && firewall-cmd --state 2>/dev/null | grep -q running; then
		cmds+=("firewall-cmd --permanent --add-port=$PORT/tcp && firewall-cmd --reload")
	fi
	[ "${#cmds[@]}" -gt 0 ] || return 0
	say ""
	say "  firewall  : an active firewall was detected; this script did not change it."
	for cmd in "${cmds[@]}"; do
		say "              $cmd"
	done
}

clear_screen() {
	$NO_CLEAR && return 0
	$DRY_RUN && return 0
	$VERBOSE && return 0
	[ -t 1 ] || return 0
	if command -v clear >/dev/null 2>&1 && [ -n "${TERM:-}" ]; then
		clear 2>/dev/null || true
	else
		printf '\033[H\033[2J'
	fi
}

# url_host wraps an IPv6 literal for use in an http/ws URL.
url_host() {
	case "$1" in
	*:*) printf '[%s]' "$1" ;;
	*) printf '%s' "$1" ;;
	esac
}

# is_public_ipv4 rejects loopback, RFC1918, CGNAT, link-local and reserved
# ranges so a transparent proxy returning a private address is not mistaken
# for the server's public IPv4.
is_public_ipv4() {
	local ip=$1 o1 o2 o3 o4 o
	[[ "$ip" =~ ^([0-9]{1,3}\.){3}[0-9]{1,3}$ ]] || return 1
	IFS=. read -r o1 o2 o3 o4 <<<"$ip"
	for o in "$o1" "$o2" "$o3" "$o4"; do
		[ "$((10#$o))" -le 255 ] || return 1
	done
	o1=$((10#$o1))
	o2=$((10#$o2))
	case "$o1" in 0 | 10 | 127) return 1 ;; esac
	[ "$o1" -lt 224 ] || return 1
	[ "$o1" -eq 169 ] && [ "$o2" -eq 254 ] && return 1
	[ "$o1" -eq 172 ] && [ "$o2" -ge 16 ] && [ "$o2" -le 31 ] && return 1
	[ "$o1" -eq 192 ] && [ "$o2" -eq 168 ] && return 1
	[ "$o1" -eq 100 ] && [ "$o2" -ge 64 ] && [ "$o2" -le 127 ] && return 1
	return 0
}

# probe_public_ipv4 asks several plain-IP echo services in parallel. Each
# request is bounded to 2s connect / 3s total and the whole probe waits at most
# 3.5s, so an offline install still reaches its summary quickly.
probe_public_ipv4() {
	local tmp i=0 f ip n=0
	local urls=(
		https://api.ipify.org
		https://ipv4.icanhazip.com
		https://4.ipw.cn
		https://ifconfig.me/ip
		https://ipinfo.io/ip
	)
	command -v curl >/dev/null 2>&1 || command -v wget >/dev/null 2>&1 || return 1
	tmp=$(mktemp -d 2>/dev/null) || return 1
	for url in "${urls[@]}"; do
		i=$((i + 1))
		(
			if command -v curl >/dev/null 2>&1; then
				curl -4 -fsS --connect-timeout 2 --max-time 3 "$url" 2>/dev/null >"$tmp/$i"
			else
				wget -q -T 3 -t 1 -O "$tmp/$i" "$url" 2>/dev/null
			fi
		) &
	done
	while [ "$n" -lt 7 ]; do
		for f in "$tmp"/*; do
			[ -f "$f" ] || continue
			ip=$(tr -d '[:space:]' <"$f" 2>/dev/null || true)
			if is_public_ipv4 "$ip"; then
				wait 2>/dev/null || true
				rm -rf "$tmp"
				printf '%s' "$ip"
				return 0
			fi
		done
		sleep 0.5
		n=$((n + 1))
	done
	wait 2>/dev/null || true
	rm -rf "$tmp"
	return 1
}

detect_server_ip() {
	local ip=""
	if [ -n "$PUBLIC_IP" ]; then
		printf '%s' "$PUBLIC_IP"
		return 0
	fi
	if ip=$(probe_public_ipv4); then
		printf '%s' "$ip"
		return 0
	fi
	ip=$(ip route get 1.1.1.1 2>/dev/null | awk '{for (i = 1; i < NF; i++) if ($i == "src") {print $(i + 1); exit}}') || true
	case "$ip" in '' | 127.*) ip="" ;; esac
	if [ -z "$ip" ]; then
		ip=$(hostname -I 2>/dev/null | tr ' ' '\n' | awk 'NF && $0 !~ /^127\./ {print; exit}') || true
	fi
	[ -n "$ip" ] || ip="<this-box-ip>"
	printf '%s' "$ip"
}

print_next() {
	local ip="" host="" access version profile node_installer summary_en=false
	ip=$(detect_server_ip)
	host=$(url_host "$ip")

	access=$(url_lines "$host")
	write_url_file "$access"

	version=${TARGET_VERSION:-}
	[ -n "$version" ] || version=$(tr -d '[:space:]' <"$ROOT/VERSION" 2>/dev/null || true)
	[ -n "$version" ] || version="unknown"
	profile=standard
	case "${SAOPANEL_LANG:-zh}" in
	en*) summary_en=true ;;
	esac

	# The install log is long; a fresh screen with just the facts is what an
	# operator needs after the health check passes. --verbose keeps the log.
	clear_screen

	node_installer="$ETC_DIR/install.sh"
	[ -f "$node_installer" ] || node_installer="<path-to-install.sh>"

	if $summary_en; then
		if $NO_SECRET; then
			first_hint="open the panel now and set the administrator account. The gate is OFF."
		else
			first_hint="open the entrance once and set the administrator account; the path expires after first use."
		fi
		say ""
		say "  saopanel $version installed"
		say "  =================================================="
		say ""
		say "  version   : $version  (installer $INSTALLER_VERSION, $profile)"
		say "  root      : $ROOT"
		say "  url file  : $ETC_DIR/url.txt (0600)"
		say ""
		printf '%s\n' "$access" | sed 's/^/  /'
		say ""
		say "  first run : $first_hint"
		say ""
		say "  manage    : sp                     (status/restart/logs/update/uninstall)"
		say "              systemctl status $PANEL_SVC"
		say "              journalctl -u $PANEL_SVC -f"
		say ""
		say "  other node: sudo bash $node_installer --agent-only --server ws://$host:$PORT/agent"
		say "              then copy $AGENT_TOKEN from this host (0600)"
		say ""
		say "  firewall  : allow TCP $PORT; this script never touches iptables/firewalld/ufw."
		say "  https     : plain HTTP; put a TLS reverse proxy in front before exposing."
		say "  uninstall : sp uninstall            (keeps data; --purge deletes it)"
		say ""
		firewall_advice
		return 0
	fi

	say ""
	say "  saopanel $version 安装完成"
	say "  =================================================="
	say ""
	say "  版本      : $version（安装器 $INSTALLER_VERSION，$profile）"
	say "  根目录    : $ROOT"
	say "  URL 文件  : $ETC_DIR/url.txt（0600）"
	say ""
	if $NO_SECRET; then
		say "  面板地址  : http://$host:$PORT/"
		say "  首次访问  : 打开上面的面板，立即设置管理员账号；入口门禁当前是关闭的。"
	else
		say "  入口地址  : http://$host:$PORT/$ENTRANCE_PATH   （仅首次访问）"
		say "  面板地址  : http://$host:$PORT/                 （通过入口后）"
		say "  首次访问  : 打开上面的入口，设置管理员账号；入口路径首次使用后失效。"
	fi
	say ""
	say "  管理      : sp（状态/重启/日志/更新/卸载）"
	say "              systemctl status $PANEL_SVC"
	say "              journalctl -u $PANEL_SVC -f"
	say ""
	say "  其他节点  : sudo bash $node_installer --agent-only --server ws://$host:$PORT/agent"
	say "              然后从本机复制 $AGENT_TOKEN（0600）"
	say ""
	say "  防火墙    : 如需外部访问，请放行 TCP $PORT；安装器不会修改防火墙。"
	say "  HTTPS     : 当前是 HTTP；公网使用前请加 TLS 反向代理。"
	say "  卸载      : sp uninstall（保留数据；--purge 删除数据）"
	say ""
	firewall_advice
}
# ---- main install path ----------------------------------------------------
install_panel() {
	preflight
	# Start the task record only after preflight: creating $STATE_DIR earlier
	# would make $ROOT exist and defeat check_old_layout's fresh-host refusal.
	task_begin

	step "3/12 package"
	fetch_package

	local new_panel new_agent old_ver=""
	new_panel="$WORK/pkg/saopanel"
	new_agent="$WORK/pkg/saopanel-agent"

	step "4/12 backup"
	backup_panel_db
	if [ -x "$BIN_DIR/saopanel" ]; then
		old_ver=$("$BIN_DIR/saopanel" -version 2>/dev/null || true)
		run cp -a "$BIN_DIR/saopanel" "$BIN_DIR/saopanel.prev"
		note "kept    : $BIN_DIR/saopanel.prev"
	else
		note "fresh install: nothing to back up"
	fi
	if ! $DRY_RUN && ! $NO_AGENT && [ ! -f "$new_agent" ]; then
		die "package has no saopanel-agent (use --no-agent if that is intended)"
	fi

	step "5/12 install binaries"
	# bin/ is a slot of the root, so on a fresh host it does not exist yet and
	# install(1) would fail with "No such file or directory". ensure_dirs (6/12)
	# sets its ownership; creating it here is what puts the binaries in it.
	run mkdir -p "$BIN_DIR"
	run install -m 0755 "$new_panel" "$BIN_DIR/saopanel"
	if ! $NO_AGENT; then
		run install -m 0755 "$new_agent" "$BIN_DIR/saopanel-agent"
	fi
	# sp is the panel's management command (status/start/stop/update/uninstall).
	# Older packages do not carry it; the installer still works without it.
	if [ -f "$WORK/pkg/sp" ]; then
		run install -m 0755 "$WORK/pkg/sp" "$BIN_DIR/sp"
		run ln -sfn "$BIN_DIR/sp" /usr/local/bin/sp
	else
		note "sp      : not in this package (older release)"
	fi

	step "5b/12 app manifests"
	# The package ships its manifests under share/apps; an operator can point at
	# a different directory when installing from a checkout.
	install_manifests "${PKG_APPS_DIR:-$WORK/pkg/share/apps}"

	step "6/12 user and directories"
	ensure_user
	ensure_db_group
	ensure_web_user
	ensure_app_accounts
	ensure_dirs
	# Keep the installer next to the config so "sp update" / "sp uninstall"
	# work offline and use the same trust anchor this release was installed with.
	if [ -f "$WORK/pkg/install.sh" ]; then
		run install -m 0755 "$WORK/pkg/install.sh" "$ETC_DIR/install.sh"
	fi

	step "6b/12 docker data-root"
	install_docker_helpers
	ensure_docker_data_root_step

	step "7/12 config"
	write_config

	step "8/12 systemd unit"
	AGENT_URL=${AGENT_SERVER:-ws://127.0.0.1:$PORT/agent}
	if ! $NO_AGENT; then write_agent_config; fi
	local unit_changed=false
	if install_unit "$PANEL_SVC" "$(panel_unit)"; then unit_changed=true; fi
	if ! $NO_AGENT; then
		if install_unit "$AGENT_SVC" "$(agent_unit)"; then unit_changed=true; fi
	fi
	if install_update_units; then unit_changed=true; fi

	step "8b/12 host nginx include"
	install_nginx_include
	install_logrotate

	step "9/12 start and health check"
	if $DRY_RUN; then
		run systemctl daemon-reload
		run systemctl enable --quiet "$PANEL_SVC"
		run systemctl enable --quiet "$UPDATE_SVC.path"
		run systemctl restart "$PANEL_SVC"
		note "[dry-run] would then poll /healthz for up to 10s and roll back if it stays down"
	else
		systemctl daemon-reload
		systemctl enable --quiet "$PANEL_SVC"
		systemctl enable --quiet "$UPDATE_SVC.path" 2>/dev/null || true
		systemctl start "$UPDATE_SVC.path" 2>/dev/null || warn "update path unit did not start; web update will stay unavailable"
		# Re-running with nothing changed must not bounce a working service;
		# only a new binary or a rewritten unit earns a restart.
		local new_ver
		new_ver=$("$BIN_DIR/saopanel" -version 2>/dev/null || true)
		if unit_active "$PANEL_SVC" && [ -n "$old_ver" ] && [ "$old_ver" = "$new_ver" ] &&
			! $unit_changed && ! $CONFIG_CHANGED; then
			note "service : already running $new_ver, not restarted"
		else
			systemctl reset-failed "$PANEL_SVC" 2>/dev/null || true
			systemctl restart "$PANEL_SVC"
		fi
		health_wait || rollback
		write_version_file "${TARGET_VERSION:-}"
	fi

	if ! $NO_AGENT; then wire_agent; fi
	print_next
	if $DRY_RUN; then
		say ""
		say "dry run: nothing was written, installed or restarted."
	fi
}

# ---- agent-only -----------------------------------------------------------
install_agent_only() {
	step "1/6 preflight (agent only)"
	if [ "$(id -u)" -ne 0 ] && ! $DRY_RUN; then
		die "must run as root: sudo bash $PROG"
	fi
	if [ ! -d /run/systemd/system ] && ! $DRY_RUN; then
		die "systemd is required for --agent-only"
	fi
	ARCH=$(arch)
	note "root    : $ROOT"
	check_old_layout
	AGENT_URL=${AGENT_SERVER:-ws://127.0.0.1:$PORT/agent}

	step "2/6 package"
	fetch_package

	step "3/6 backup and binary"
	run mkdir -p "$BIN_DIR"
	if [ -x "$BIN_DIR/saopanel-agent" ]; then
		run cp -a "$BIN_DIR/saopanel-agent" "$BIN_DIR/saopanel-agent.prev"
	fi
	run install -m 0755 "$WORK/pkg/saopanel-agent" "$BIN_DIR/saopanel-agent"
	write_version_file "${TARGET_VERSION:-}"

	step "4/6 directories"
	ensure_agent_dirs
	# Site code runs as its own account on a node too: the roots this agent
	# creates are chowned to it, and a node without it falls back to root-owned
	# roots that PHP cannot write.
	ensure_web_user
	ensure_db_group
	ensure_app_accounts
	# The helper sources the cached installer, so an agent-only node keeps both.
	if [ -f "$WORK/pkg/install.sh" ]; then
		run install -m 0755 "$WORK/pkg/install.sh" "$ETC_DIR/install.sh"
	fi

	step "4b/6 docker data-root"
	install_docker_helpers
	ensure_docker_data_root_step
	note "token   : expected at $AGENT_TOKEN (0600, copied from the panel host)"

	step "5/6 unit"
	write_agent_config
	install_nginx_include
	install_logrotate
	install_unit "$AGENT_SVC" "$(agent_unit)" || true
	if [ ! -f "$AGENT_TOKEN" ] && ! $DRY_RUN; then
		warn "no token at $AGENT_TOKEN yet: copy it from the panel host, then: systemctl restart $AGENT_SVC"
	fi

	step "6/6 start"
	run systemctl daemon-reload
	run systemctl enable --quiet "$AGENT_SVC"
	run systemctl restart "$AGENT_SVC"
	if ! $DRY_RUN; then
		sleep 1
		unit_active "$AGENT_SVC" &&
			note "agent   : running, dialling $AGENT_URL" ||
			warn "agent is not running; see journalctl -u $AGENT_SVC -n 50 --no-pager"
	fi
}

# ---- uninstall ------------------------------------------------------------
do_uninstall() {
	step "uninstall"
	if [ "$(id -u)" -ne 0 ] && ! $DRY_RUN; then
		die "must run as root: sudo bash $PROG --uninstall"
	fi
	if $PURGE; then
		docker_purge_guard
		warn "--purge deletes the whole install root $ROOT (state/, www/, data/ included)"
	else
		note "binaries and units are removed; state/, www/, data/, etc/ and log/ are kept"
	fi

	# Stop the path watcher first: otherwise a leftover update.request could
	# retrigger the updater while the rest of the tree is being removed.
	run systemctl disable --now "$UPDATE_SVC.path" 2>/dev/null || true

	# Units that were never installed are not an error here: uninstall must work
	# on a half-installed box too. /etc/systemd/system only holds the symlinks —
	# the bodies go with units/ below.
	for svc in "$AGENT_SVC" "$PANEL_SVC"; do
		run systemctl stop "$svc" 2>/dev/null || true
		run systemctl disable --quiet "$svc" 2>/dev/null || true
		run rm -f "$UNIT_DIR/$svc.service" "$UNIT_DIR/$svc.service.prev"
	done
	# Apps from the store have units of their own (saopanel-nginx.service and
	# friends). They have to go before the tree they were started from does: a
	# master left running from a deleted binary keeps :80 open. Found on the test
	# host, where --purge left nginx serving sites from a directory that no
	# longer existed.
	for u in "$UNIT_DIR"/saopanel-*.service; do
		[ -e "$u" ] || continue
		name=$(basename "$u" .service)
		case "$name" in
		"$PANEL_SVC" | "$AGENT_SVC") continue ;;
		esac
		note "app unit: stopping $name"
		run systemctl stop "$name" 2>/dev/null || true
		run systemctl disable --quiet "$name" 2>/dev/null || true
		run rm -f "$u"
	done
	run systemctl daemon-reload 2>/dev/null || true

	# The host nginx include is a symlink into the root: drop the pointer before
	# the root goes away, so nginx never includes a path that no longer exists.
	# The body stays where it is until --purge, next to the site configs.
	run rm -f "$NGINX_CONF_DIR/saopanel.conf"
	run rm -f /etc/logrotate.d/saopanel

	run rm -f "$UNIT_DIR/$UPDATE_SVC.path" "$UNIT_SRC_DIR/$UPDATE_SVC.path"
	run rm -f "$BIN_DIR/update-runner"
	run rm -f "$BIN_DIR/saopanel" "$BIN_DIR/saopanel.prev"
	run rm -f "$BIN_DIR/saopanel-agent" "$BIN_DIR/saopanel-agent.prev"
	run rm -f "$BIN_DIR/sp" /usr/local/bin/sp

	if $PURGE; then
		# ${ROOT:?} rather than "$ROOT": an empty value here would make this an
		# rm -rf of the current directory.
		run rm -rf "${ROOT:?}"
		note "removed : $ROOT"
	else
		# A unit body without its symlink is dead weight; everything else in the
		# root is either operator data or state a reinstall reuses.
		run rm -rf "$UNIT_SRC_DIR"
		note "kept    : $STATE_DIR (database, node token, certs, site configs)"
		note "kept    : $WEB_ROOT and $APP_DATA_DIR (operator data)"
		note "kept    : $ETC_DIR (panel.yaml, agent/, nginx/) — a reinstall reuses them"
		note "kept    : $LOG_DIR"
		note "kept    : $DOCKER_ROOT (Docker engine data, Compose projects, binds)"
		note "kept    : $DAEMON_JSON (host Docker config; uninstall never edits it)"
		note "removed : the $NGINX_CONF_DIR pointer; a host nginx stops including"
		note "          $NGINX_INCLUDE (the body is still there)"
	fi

	# Accounts are kept in both modes. Site files outside the root are owned by
	# www-php, and a re-created account would come back with a new UID, leaving
	# every one of them unowned. Neither account has a home or a login, so there
	# is nothing in them to leak.
	note "kept    : the $SVC_USER and $WEB_USER accounts (no home, no login)"

	if $DRY_RUN; then
		say ""
		say "dry run: nothing was removed."
	fi
	say ""
	say "uninstall finished."
}

if [ "${SAOPANEL_VERBOSE:-0}" = "1" ]; then
	VERBOSE=true
fi
if [ "${SAOPANEL_NO_CLEAR:-0}" = "1" ]; then
	NO_CLEAR=true
fi

# ---- entry ---------------------------------------------------------------
# Test-only source seam: tests/release-signature-test.sh sources this file to
# exercise the real key parser and signature verifier without installing.
if [ "${SAOPANEL_INSTALL_LIB_ONLY:-}" = "1" ] &&
	[ "${BASH_SOURCE[0]}" != "$0" ]; then
	return 0
fi

# The reference units under deploy/systemd are rendered from these same
# functions; --print-unit is the seam scripts/gen-units.sh uses because the
# installer writes the unit bodies with host-specific paths substituted.
if [ -n "$PRINT_UNIT" ]; then
	case "$PRINT_UNIT" in
	panel) panel_unit ;;
	agent) agent_unit ;;
	*) usage >&2; die "unknown --print-unit: $PRINT_UNIT" ;;
	esac
	exit 0
fi

say "saopanel installer script $INSTALLER_VERSION"
$DRY_RUN && say "mode: dry run (no writes, no restarts)"
if ! $VERBOSE && ! $DRY_RUN; then
	say "output    : steps only; add --verbose to stream every command"
fi

if $DO_UNINSTALL; then
	do_uninstall
	exit 0
fi
if $AGENT_ONLY; then
	install_agent_only
else
	install_panel
fi
