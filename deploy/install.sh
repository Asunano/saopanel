#!/usr/bin/env bash
#
# saopanel installer — one command, idempotent, reversible (06 §3).
#
#   sudo bash install.sh --dry-run      # print the plan, change nothing
#   sudo bash install.sh --tiny         # 1C1G / low-memory install
#   sudo bash install.sh --upgrade      # same command, idempotent
#   sudo bash install.sh --uninstall    # keep data
#   sudo bash install.sh --uninstall --purge
#
# What this script installs: exactly two of our own binaries, saopanel and
# saopanel-agent. It does NOT install nginx / PHP / MySQL / Redis / Docker, does
# not touch SSH, iptables, firewalld or ufw, and never writes crontab (06 §3.4).
#
# Safety rules this file is held to (06 §3.5):
#   * set -euo pipefail, every expansion quoted, temp dir removed on exit;
#   * https only, no redirect to http, checksum failure is fatal — no bypass;
#   * the node token is copied with install(1) and never printed.
#
set -euo pipefail
umask 022

PROG=${0##*/}
INSTALLER_VERSION="0.1.0"

# Release base. `latest` is resolved through <base>/<channel>/latest.txt, which
# is the one-line version pointer the release job publishes (M5 makes it live).
BASE_URL="${SAOPANEL_BASE_URL:-https://get.saopanel.com}"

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
# WEB_ROOT is where a site's files live (M3). The agent's unit lists it in
# ReadWritePaths with a "-" prefix so the unit still starts on a host that has
# no web root yet - and a path that is absent when the unit starts stays
# read-only under ProtectSystem=strict. So it has to exist before the agent
# starts, which is what ensure_dirs is for.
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

# The three pointers outside the root (path-model §5). UNIT_DIR is where systemd
# looks; NGINX_CONF_DIR is the include directory of the host's own nginx, which
# the host, not us, decides.
UNIT_DIR=/etc/systemd/system
NGINX_CONF_DIR=/etc/nginx/conf.d
PANEL_SVC=saopanel
AGENT_SVC=saopanel-agent
SVC_USER=saopanel
# WEB_USER is the account site PHP runs as. An app names it in its manifest
# (runtime.user) and the installer is the only thing that creates it: a package
# that could mint its own UID would be choosing its own privileges. No home (the
# path is a placeholder that is never created) and no login shell - nothing ever
# logs in as this account, it only runs php-fpm.
WEB_USER=www-php
WEB_HOME=/nonexistent
MIN_DISK_KB=204800   # 200 MB

# ---- defaults -------------------------------------------------------------
TINY=false
PORT=""              # empty: pick a random port in 20000-31999 (06 §3.2.1)
ENTRANCE_PATH=""     # empty: generate ten characters from crypto/rand
NO_SECRET=false
CHANNEL=stable
WANT_VERSION=latest
PROXY=""
NO_AGENT=false
AGENT_ONLY=false
OFFLINE_PKG=""
DRY_RUN=false
DO_UNINSTALL=false
PURGE=false
# FORCE_CLEAN overrides the old-layout refusal. It installs the new root and
# leaves the old tree untouched: 0.x has no migration, and deleting an
# operator's /www or /var/lib/saopanel is not the installer's call.
FORCE_CLEAN=false
AGENT_SERVER=""
PRINT_UNIT=""

WORK=""
# CONFIG_CHANGED is set when this run actually rewrote panel.yaml (a first
# install, or entrance_ensure filling in missing keys). A config change needs a
# restart even when the binary did not change, otherwise --no-secret would
# report success while the old process keeps gating "/".
CONFIG_CHANGED=false

# ---- output ---------------------------------------------------------------
say()  { printf '%s\n' "$*"; }
note() { printf '    %s\n' "$*"; }
warn() { printf 'warning: %s\n' "$*" >&2; }
die()  { printf 'error: %s\n' "$*" >&2; exit 1; }
step() { printf '\n==> %s\n' "$*"; }

# run: execute, or print in dry-run. The plan must be readable, so dry-run
# prints the exact argv instead of a paraphrase.
run() {
	if $DRY_RUN; then
		printf '    [dry-run] %s\n' "$*"
		return 0
	fi
	"$@"
}

cleanup() {
	if [ -n "$WORK" ] && [ -d "$WORK" ]; then
		rm -rf "$WORK"
	fi
}
trap cleanup EXIT

usage() {
	cat <<'EOF'
saopanel installer

usage: sudo bash install.sh [options]

  --tiny                low-memory profile (GOGC=25, 64MiB cap, 60s samples)
  --port <n>            listen port (default: random in 20000-31999)
  --path <segment>      one-time entrance path (default: random ten characters)
  --no-secret           disable the entrance gate: "/" is reachable directly
  --root <dir>          install root (default /opt/saopanel; SAOPANEL_ROOT works too)
  --data <dir>          alias of --root, kept for existing scripts
  --force-clean         install the new root even though an old layout exists
                        (nothing is migrated and the old tree is not deleted)
  --channel <c>         stable | beta (default stable)
  --version <v>         release version, default latest
  --proxy <url>         proxy for downloads, e.g. http://127.0.0.1:7890
  --offline <tar.gz>    install from a local package (no network)
  --no-agent            control plane only; the node agent is installed elsewhere
  --agent-only          node agent only (for container mode B / extra nodes)
  --server <ws-url>     agent-only: panel endpoint (default ws://127.0.0.1:8080/agent)
  --upgrade             same as a plain run: idempotent upgrade
  --dry-run             print every action, write nothing
  --print-unit <panel|agent>
                        print the profile's reference unit content and exit
  --uninstall           remove binaries and units; data and config are kept
  --purge               with --uninstall: also delete data, logs and config
  -h, --help            this text

exit codes: 0 ok, 1 failure (nothing is left half-installed), 2 usage error.
EOF
}

# ---- argument parsing -----------------------------------------------------
need_value() { [ $# -ge 2 ] || die "$1 needs a value (see --help)"; }

while [ $# -gt 0 ]; do
	case "$1" in
	--tiny) TINY=true ;;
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
	--channel) need_value "$@"; CHANNEL=$2; shift ;;
	--channel=*) CHANNEL=${1#*=} ;;
	--version) need_value "$@"; WANT_VERSION=$2; shift ;;
	--version=*) WANT_VERSION=${1#*=} ;;
	--proxy) need_value "$@"; PROXY=$2; shift ;;
	--proxy=*) PROXY=${1#*=} ;;
	--offline) need_value "$@"; OFFLINE_PKG=$2; shift ;;
	--offline=*) OFFLINE_PKG=${1#*=} ;;
	--server) need_value "$@"; AGENT_SERVER=$2; shift ;;
	--server=*) AGENT_SERVER=${1#*=} ;;
	--print-unit) need_value "$@"; PRINT_UNIT=$2; shift ;;
	--print-unit=*) PRINT_UNIT=${1#*=} ;;
	--no-agent) NO_AGENT=true ;;
	--agent-only) AGENT_ONLY=true ;;
	--upgrade) : ;; # accepted for compatibility: a plain run already upgrades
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
	note "profile : $($TINY && echo tiny || echo standard)"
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

# ---- 3/12 package ---------------------------------------------------------
fetch_package() {
	if $DRY_RUN; then
		WORK="/tmp/saopanel-install.XXXXXX"
		note "[dry-run] would fetch saopanel_${WANT_VERSION}_linux_${ARCH}.tar.gz + SHA256SUMS"
		note "[dry-run] would verify the checksum and unpack into a temp dir, then copy only our own files"
		return 0
	fi

	WORK=$(mktemp -d)
	mkdir -p "$WORK/pkg"

	local name="saopanel_${WANT_VERSION}_linux_${ARCH}.tar.gz" sums

	if [ -n "$OFFLINE_PKG" ]; then
		TGZ=$(readlink -f "$OFFLINE_PKG")
		[ -f "$TGZ" ] || die "offline package not found: $OFFLINE_PKG"
		note "offline : $TGZ"
	else
		command -v curl >/dev/null 2>&1 || die "curl is required for a network install (or use --offline)"
		local curl_args=(-fsSL --proto '=https' --proto-redir '=https' --tlsv1.2
			--connect-timeout 10 --retry 2 --retry-delay 2 -o)
		if [ -n "$PROXY" ]; then
			curl_args+=(--proxy "$PROXY")
		fi

		if [ "$WANT_VERSION" = "latest" ]; then
			note "resolving $CHANNEL/latest.txt"
			WANT_VERSION=$(curl "${curl_args[@]}" - "$BASE_URL/$CHANNEL/latest.txt" | tr -d '[:space:]') ||
				die "cannot resolve the $CHANNEL channel at $BASE_URL"
			[ -n "$WANT_VERSION" ] || die "empty version from $BASE_URL/$CHANNEL/latest.txt"
			name="saopanel_${WANT_VERSION}_linux_${ARCH}.tar.gz"
		fi

		TGZ="$WORK/$name"
		sums="$WORK/SHA256SUMS"
		note "download: $BASE_URL/$CHANNEL/$name"
		curl "${curl_args[@]}" "$TGZ" "$BASE_URL/$CHANNEL/$name" ||
			die "download failed: $BASE_URL/$CHANNEL/$name (use --proxy or --offline)"
		curl "${curl_args[@]}" "$sums" "$BASE_URL/$CHANNEL/SHA256SUMS" ||
			die "download failed: $BASE_URL/$CHANNEL/SHA256SUMS"
	fi

	verify_sha256 "$TGZ"
	note "sha256  : ok"

	unpack "$TGZ"
}

# verify_sha256 is deliberately strict: no sidecar and no SHA256SUMS means the
# install stops. "Skip the check" is not an option (06 §3.5).
verify_sha256() {
	local tgz=$1 dir base line want got
	dir=$(dirname "$tgz")
	base=$(basename "$tgz")

	if [ -f "$tgz.sha256" ]; then
		(cd "$dir" && sha256sum -c --status "$base.sha256") ||
			die "checksum mismatch for $base (refusing to install)"
		return 0
	fi
	if [ -f "$dir/SHA256SUMS" ]; then
		# Accept the three common spellings: "hash  name", "hash *name" and
		# "hash  ./name" (sha256sum's output differs by how it was invoked).
		line=$(awk -v f="$base" '{
			n = $2; sub(/^\*/, "", n); sub(/^\.\//, "", n);
			if (n == f) { print; exit }
		}' "$dir/SHA256SUMS")
		[ -n "$line" ] || die "no entry for $base in $dir/SHA256SUMS"
		want=${line%% *}
		got=$(sha256sum "$tgz" | awk '{print $1}')
		[ "$want" = "$got" ] || die "checksum mismatch for $base: want $want, got $got (refusing to install)"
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

# ensure_app_accounts creates the accounts database packages name in
# runtime.user. MySQL and PostgreSQL refuse to run as root, and running them as
# the panel's account would hand the panel's database and keys to the database
# server; each gets its own account, created here and only here.
ensure_app_accounts() {
	local name
	for name in mysql postgres; do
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
		note "user    : $name created (database runtime only: no home, no login)"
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
		"$LOG_DIR/sites" "$LOG_DIR/apps" "$WEB_ROOT"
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

	# Agent credentials and config. 0700 root:root: the panel user must not be
	# able to read the node token, so the panel cannot rewrite the node identity.
	chown root:root "$AGENT_ETC_DIR"
	chmod 0700 "$AGENT_ETC_DIR"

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
	chown "$SVC_USER:$SVC_USER" "$LOG_DIR" "$LOG_DIR/sites" "$LOG_DIR/apps"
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
		"$UNIT_SRC_DIR"
	if $DRY_RUN; then
		note "[dry-run] chown root:root $ROOT and its slots; etc/agent stays 0700"
		note "[dry-run] write $ROOT/.layout (0644, content 1)"
		return 0
	fi
	chown root:root "$ROOT" "$BIN_DIR" "$ETC_DIR" "$ETC_DIR/nginx" \
		"$STATE_DIR" "$LOG_DIR" "$WEB_ROOT" "$APPS_DIR" "$APP_DATA_DIR" "$UNIT_SRC_DIR"
	chmod 0755 "$ROOT" "$BIN_DIR" "$ETC_DIR" "$ETC_DIR/nginx" "$WEB_ROOT" \
		"$APPS_DIR" "$APP_DATA_DIR" "$UNIT_SRC_DIR"
	chmod 0755 "$STATE_DIR" "$LOG_DIR"
	# 0700 root:root: the node token is in here.
	chown root:root "$AGENT_ETC_DIR"
	chmod 0700 "$AGENT_ETC_DIR"
	if ! file_equals "$ROOT/.layout" "1"; then
		write_file "$ROOT/.layout" 0644 root:root "1"
		note "layout  : $ROOT/.layout = 1"
	fi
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

write_config() {
	local path="$PANEL_CONFIG" content enabled before="" after=""
	if [ -f "$path" ]; then
		before=$(sha256sum "$path" | awk '{print $1}')
		note "config  : $path exists, keeping it (upgrades never rewrite it)"
		entrance_ensure "$path"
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
    directory: \"\""
	write_file "$path" 0600 "$SVC_USER:$SVC_USER" "$content"
	CONFIG_CHANGED=true
	note "config  : $path created (0600, port $PORT, entrance /$ENTRANCE_PATH)"
}

# write_agent_config: the agent gets its own file, next to its token, because it
# has a different job than the panel: it runs as root and writes the sites, the
# unit bodies and the host nginx include. Both files sit in etc/agent (0700
# root:root), which the panel user cannot enter, so a compromised panel cannot
# rewrite the node identity or the token.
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
# The ceilings are the tiny/standard pair from 01 §1.2 and 06 §3.6. They live
# in the unit, not in the code: only the kernel can enforce a cap.
panel_unit() {
	local tiny_flag="" gogc=50 mem=64MiB high=96M max=160M
	if $TINY; then
		tiny_flag=" -tiny"
		gogc=25
		mem=48MiB
		# 64M, not 48M: M2-C measured peak 45.3M, and M3's AI needs headroom.
		high=64M
		max=96M
	fi
	cat <<EOF
[Unit]
Description=saopanel control plane$($TINY && echo " (tiny)")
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
SupplementaryGroups=systemd-journal
UMask=0077
ExecStart=$BIN_DIR/saopanel serve -config $PANEL_CONFIG$tiny_flag
# 01 §1.2 / 06 §3.6: GOGC and the heap ceiling are read by the panel itself
# (profile.Apply). Keeping them here means a hand-started process behaves the
# same as the service.
Environment=SAOPANEL_GOGC=$gogc
Environment=SAOPANEL_GOMEMLIMIT=$mem
Restart=always
RestartSec=2

# Resource ceiling (06 §3.6). $($TINY && echo "tiny: 64M / 96M" || echo "standard: 96M / 160M")
MemoryHigh=$high
MemoryMax=$max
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
# The panel gets exactly the three slots the path model grants it (§4):
#   state/  the database, the node token it issues, certs, site configs
#   log/    the logs it reads back to the operator
#   www/    the site sources, through the www-php group
# Everything else in the root is read-only to it. etc/ is not a writable tree:
# a process that could write etc/nginx or etc/agent would be able to change what
# nginx serves or what the root agent trusts. The one file it must rewrite in
# place is its own config (the entrance reset), so that file — not its directory
# — is granted below.
# The panel does not install anything, does not write units and does not write
# site config: all of that belongs to the agent (M2-A2/A3). A process that can
# write a unit can ask systemd to run anything as root, and a process that can
# write a site include can serve anything — so this unit gets neither the unit
# directory nor the nginx include directory, and never deploy/ or its own unit.
ReadWritePaths=-$STATE_DIR -$LOG_DIR -$WEB_ROOT -$ETC_DIR/panel.yaml
NoNewPrivileges=true

[Install]
WantedBy=multi-user.target
EOF
}

agent_unit() {
	local tiny_flag="" gogc=40 mem=32MiB high=48M max=96M
	if $TINY; then
		tiny_flag=" -tiny"
		gogc=25
		mem=20MiB
		high=32M
		max=64M
	fi
	cat <<EOF
[Unit]
Description=saopanel node agent$($TINY && echo " (tiny)")
Documentation=https://saopanel.com/docs
After=network-online.target
Wants=network-online.target
StartLimitIntervalSec=60
StartLimitBurst=5

[Service]
Type=simple
# Root on purpose: the agent is the only component that edits host files (sites,
# units, packages) on request from the panel.
ExecStart=$BIN_DIR/saopanel-agent -config $AGENT_CONFIG -token-file $AGENT_TOKEN$tiny_flag
Environment=SAOPANEL_GOGC=$gogc
Environment=SAOPANEL_GOMEMLIMIT=$mem
Restart=always
RestartSec=2

# Resource ceiling (06 §3.6). $($TINY && echo "tiny: 32M / 64M" || echo "standard: 48M / 96M")
MemoryHigh=$high
MemoryMax=$max
CPUQuota=100%
IOWeight=100
TasksMax=256
LimitNOFILE=8192

# The agent is the privileged half: it installs app packages, writes the units
# it manages and edits site config. strict makes /etc read-only even for root,
# so each directory it needs is granted explicitly instead of widening /etc:
#   state/          site configs, the trash, certs, ACME tokens
#   log/            site and application logs (nginx opens them, conf names them)
#   www/            site roots; the agent creates them and chowns them to www-php
#   apps/ data/     the store's version tree and an application's mutable data
#   units/          the unit bodies it writes; /etc/systemd/system holds only
#                   the symlinks to them (both are granted for that reason)
#   etc/agent/      its config, the node token and the node id it persists
#                   (agent.id). 0700 root:root: the panel user cannot enter it,
#                   and the agent is root already, so this grants no new power.
#   /etc/nginx/conf.d  the include pointer a distro nginx reads
#   /run            nginx -t creates and removes its pid file there
#   /var/log/nginx  nginx -t also opens the logs its own nginx.conf declares.
#                   Under strict they are read-only and -t fails with open()
#                   EROFS before it ever reads a site file. These are nginx's
#                   own paths, not ours: the agent is root and already writes
#                   systemd units, which is a far larger grant.
# It still cannot touch /etc/shadow, /etc/ssh, the panel's own unit or its config.
ProtectSystem=strict
ProtectHome=read-only
PrivateTmp=true
ReadWritePaths=-$STATE_DIR -$LOG_DIR -$WEB_ROOT -$APPS_DIR -$APP_DATA_DIR -$UNIT_SRC_DIR -$ETC_DIR/agent -$ETC_DIR/nginx -/etc/nginx/conf.d -/etc/systemd/system -/run -/var/log/nginx
NoNewPrivileges=true

[Install]
WantedBy=multi-user.target
EOF
}

# install_unit NAME CONTENT — writes the body under units/ and points
# /etc/systemd/system at it. Returns 0 when the unit or its symlink changed, 1
# when both were already right; the caller uses that to decide whether the
# running service has to be restarted.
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

print_next() {
	step "12/12 next steps"

	local ip="" access
	ip=$(ip route get 1.1.1.1 2>/dev/null | awk '{for (i = 1; i < NF; i++) if ($i == "src") {print $(i + 1); exit}}') || true
	[ -n "$ip" ] || ip=$(hostname -I 2>/dev/null | awk '{print $1}') || true
	[ -n "$ip" ] || ip="<this-box-ip>"

	access=$(url_lines "$ip")
	write_url_file "$access"

	local first_hint
	if $NO_SECRET; then
		first_hint="open the panel above and set the administrator account.
              The gate is OFF: anyone who can reach this port can create the
              first account, so do it now, before exposing the port."
	else
		first_hint="open the entrance above and set the administrator account.
              The path is used once: after login every page and API lives at /,
              and the path disappears from the address bar.
              It is anti-scanning, not authentication — set a real password.
              There is no bootstrap password and no token to copy."
	fi

	cat <<EOF

$access

  first run : $first_hint

  manage    : systemctl status $PANEL_SVC
              journalctl -u $PANEL_SVC -f
  health    : $BIN_DIR/saopanel healthcheck -addr 127.0.0.1:$PORT
  urls      : $BIN_DIR/saopanel url -config $PANEL_CONFIG
  root      : $ROOT   (kept by --uninstall; only --purge deletes it)
              state: $STATE_DIR   logs: $LOG_DIR   sites: $WEB_ROOT

  other nodes:
      sudo bash $PROG --agent-only --server ws://$ip:$PORT/agent
      then copy $AGENT_TOKEN from this host (0600) — it is the node credential.

  firewall  : allow TCP $PORT yourself if you run one; this script never touches
              iptables/firewalld/ufw.
  https     : plain HTTP for now. Put a reverse proxy with TLS in front before
              exposing this box to the internet (06 §4.4). The gate cookie is
              marked Secure automatically once the request arrives over HTTPS.
EOF
}

# ---- main install path ----------------------------------------------------
install_panel() {
	preflight

	step "3/12 package"
	fetch_package

	local new_panel new_agent old_ver=""
	new_panel="$WORK/pkg/saopanel"
	new_agent="$WORK/pkg/saopanel-agent"

	step "4/12 backup"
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

	step "5b/12 app manifests"
	# The package ships its manifests under share/apps; an operator can point at
	# a different directory when installing from a checkout.
	install_manifests "${PKG_APPS_DIR:-$WORK/pkg/share/apps}"

	step "6/12 user and directories"
	ensure_user
	ensure_web_user
	ensure_app_accounts
	ensure_dirs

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

	step "8b/12 host nginx include"
	install_nginx_include

	step "9/12 start and health check"
	if $DRY_RUN; then
		run systemctl daemon-reload
		run systemctl enable --quiet "$PANEL_SVC"
		run systemctl restart "$PANEL_SVC"
		note "[dry-run] would then poll /healthz for up to 10s and roll back if it stays down"
	else
		systemctl daemon-reload
		systemctl enable --quiet "$PANEL_SVC"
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

	step "4/6 directories"
	ensure_agent_dirs
	# Site code runs as its own account on a node too: the roots this agent
	# creates are chowned to it, and a node without it falls back to root-owned
	# roots that PHP cannot write.
	ensure_web_user
	ensure_app_accounts
	note "token   : expected at $AGENT_TOKEN (0600, copied from the panel host)"

	step "5/6 unit"
	write_agent_config
	install_nginx_include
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
		warn "--purge deletes the whole install root $ROOT (state/, www/, data/ included)"
	else
		note "binaries and units are removed; state/, www/, data/, etc/ and log/ are kept"
	fi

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

	run rm -f "$BIN_DIR/saopanel" "$BIN_DIR/saopanel.prev"
	run rm -f "$BIN_DIR/saopanel-agent" "$BIN_DIR/saopanel-agent.prev"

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

# ---- entry ---------------------------------------------------------------
# The reference units under deploy/systemd are rendered from these same
# functions; --print-unit is the seam scripts/gen-units.sh uses because the
# installer writes one filename whose content depends on the profile.
if [ -n "$PRINT_UNIT" ]; then
	case "$PRINT_UNIT" in
	panel) panel_unit ;;
	agent) agent_unit ;;
	*) usage >&2; die "unknown --print-unit: $PRINT_UNIT" ;;
	esac
	exit 0
fi

say "saopanel installer $INSTALLER_VERSION"
$DRY_RUN && say "mode: dry run (no writes, no restarts)"

if $DO_UNINSTALL; then
	do_uninstall
	exit 0
fi
if $AGENT_ONLY; then
	install_agent_only
else
	install_panel
fi
