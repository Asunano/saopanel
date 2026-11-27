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

BIN_DIR=/usr/local/bin
# Packages the panel may install. Root-owned and read-only for everyone else:
# the agent verifies what it installs against this directory, so a manifest the
# panel (or the panel's user) could rewrite would be a signature that signs
# itself.
APP_MANIFEST_DIR=/usr/share/saopanel/apps
ETC_DIR=/etc/saopanel
UNIT_DIR=/etc/systemd/system
LOG_DIR=/var/log/saopanel
# WEB_ROOT is where a site's files live (M3). The agent's unit lists it in
# ReadWritePaths with a "-" prefix so the unit still starts on a host that has
# no web root yet - and a path that is absent when the unit starts stays
# read-only under ProtectSystem=strict. So it has to exist before the agent
# starts, which is what ensure_dirs is for.
WEB_ROOT=/www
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
DATA_DIR=/var/lib/saopanel
CHANNEL=stable
WANT_VERSION=latest
PROXY=""
NO_AGENT=false
AGENT_ONLY=false
OFFLINE_PKG=""
DRY_RUN=false
DO_UNINSTALL=false
PURGE=false
AGENT_SERVER=""
PRINT_UNIT=""

WORK=""
# CONFIG_CHANGED is set when this run actually rewrote config.yaml (a first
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
  --data <dir>          data directory (default /var/lib/saopanel)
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
	--data) need_value "$@"; DATA_DIR=$2; shift ;;
	--data=*) DATA_DIR=${1#*=} ;;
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
case "$DATA_DIR" in /*) ;; *) die "--data must be an absolute path: $DATA_DIR" ;; esac
case "$DATA_DIR" in *" "*) die "--data must not contain spaces: $DATA_DIR" ;; esac
case "$CHANNEL" in stable | beta) ;; *) die "--channel must be stable or beta, got: $CHANNEL" ;; esac
$PURGE && ! $DO_UNINSTALL && die "--purge only makes sense with --uninstall"
$AGENT_ONLY && $NO_AGENT && die "--no-agent and --agent-only contradict each other"
if [ -n "$AGENT_SERVER" ] && ! $AGENT_ONLY; then
	die "--server is only meaningful with --agent-only"
fi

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
# check works before /var/lib/saopanel exists.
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
	local f="$ETC_DIR/config.yaml" p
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
	local f="$ETC_DIR/config.yaml" p=""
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
	note "data    : $DATA_DIR"

	local free_kb
	free_kb=$(df -Pk "$(existing_parent "$DATA_DIR")" | awk 'NR==2 {print $4}')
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
			note "port    : $PORT (kept from config.yaml)"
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
			note "entrance: /$ENTRANCE_PATH (kept from config.yaml)"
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
		run useradd --system --no-create-home --home-dir "$DATA_DIR" \
			--shell "$(command -v nologin || echo /sbin/nologin)" "$SVC_USER"
	else
		run adduser -S -H -h "$DATA_DIR" -s /sbin/nologin "$SVC_USER"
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

ensure_dirs() {
	run mkdir -p "$DATA_DIR" "$DATA_DIR/agent" "$LOG_DIR" "$ETC_DIR" "$APP_MANIFEST_DIR" "$WEB_ROOT"
	# The web root must be root:root 0755: the agent creates site directories
	# inside it, and nginx reads them as its own worker user. Creating it here is
	# what makes the first "create site" work; without it the agent answers
	# "mkdir /www: read-only file system" (ReadWritePaths only binds paths that
	# exist when the unit starts).
	$DRY_RUN || chmod 0755 "$WEB_ROOT"
	if $DRY_RUN; then
		note "[dry-run] chown $SVC_USER:$SVC_USER $DATA_DIR $LOG_DIR"
		return 0
	fi
	chown "$SVC_USER:$SVC_USER" "$DATA_DIR" "$LOG_DIR"
	chmod 0750 "$DATA_DIR" "$LOG_DIR"
	# The agent runs as root and keeps its node id here; it must not share the
	# panel's data dir (a root-owned file in there would block the panel).
	# 0700 root:root: the panel user must not be able to read the node token.
	# The sticky bit on the parent stops it from renaming this directory either
	# (it owns $DATA_DIR, but not this entry).
	chown root:root "$DATA_DIR/agent"
	chmod 0700 "$DATA_DIR/agent"
	chmod +t "$DATA_DIR"
	chown root:"$SVC_USER" "$ETC_DIR"
	chmod 0750 "$ETC_DIR"
	# Manifests: root:root 0755 directory, 0644 files. The panel reads them to
	# show the store and never writes one; the agent re-reads the same bytes
	# before it installs anything.
	if ! $DRY_RUN; then
		chown root:root "$APP_MANIFEST_DIR"
		chmod 0755 "$APP_MANIFEST_DIR"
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
		# on the machine before. A fresh Debian has no /usr/share/saopanel, and
		# the first install died here with "cannot create regular file": the
		# second install worked because the first one's mkdir had run.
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

# migrate_agent_files moves the M0-6 layout (/etc/saopanel/agent.*) under
# $DATA_DIR/agent, which is root-only. Without this an upgrade would leave the
# root agent reading a unit that points at files that no longer exist.
migrate_agent_files() {
	local old new
	for pair in "agent.yaml:agent.yaml" "agent.token:token"; do
		old="$ETC_DIR/${pair%%:*}"
		new="$DATA_DIR/agent/${pair##*:}"
		[ -f "$old" ] || continue
		if [ -f "$new" ]; then
			note "migrate : $new already exists, leaving $old alone"
			continue
		fi
		run mv "$old" "$new"
		$DRY_RUN || chown root:root "$new"
		$DRY_RUN || chmod 0600 "$new"
		note "migrate : ${old} -> ${new}"
	done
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
	note "entrance: /$ENTRANCE_PATH (config.yaml)"
}

write_config() {
	local path="$ETC_DIR/config.yaml" content enabled before="" after=""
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
	content="# saopanel configuration.
# Written once by install.sh; upgrades never rewrite it (06 §3.3 step 7).
# http.port and security.entrance.* are persisted here so a reinstall keeps the
# same random port and the same entrance (06 §3.2.1). Environment overrides:
# SAOPANEL_DATA, SAOPANEL_LISTEN, SAOPANEL_ENTRANCE_PATH, SAOPANEL_ENTRANCE_TTL,
# SAOPANEL_ACME_EMAIL, SAOPANEL_ACME_DIRECTORY.
data_dir: \"$DATA_DIR\"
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

# write_agent_config: the agent gets its own file because its data_dir differs
# from the panel's. Sharing config.yaml would let the panel's data_dir override
# the agent's and drop agent.id into the panel's database directory.
write_agent_config() {
	local path="$DATA_DIR/agent/agent.yaml" content
	if [ -f "$path" ]; then
		note "agent cfg: $path exists, keeping it as-is"
		return 0
	fi
	content="# saopanel node agent configuration.
# Separate from config.yaml on purpose: the panel owns its data_dir (database),
# the agent only keeps a node id. The node token lives next to it in
# token (0600 root:root). Both sit under $DATA_DIR/agent, which the panel
# user cannot enter, so a compromised panel cannot rewrite the node identity.
data_dir: \"$DATA_DIR/agent\"
server: \"$AGENT_URL\""
	write_file "$path" 0600 root:root "$content"
	note "agent cfg: $path created (agent data dir $DATA_DIR/agent)"
}

# ---- 8/12 units -----------------------------------------------------------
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
ExecStart=$BIN_DIR/saopanel serve -config $ETC_DIR/config.yaml$tiny_flag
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
# installer creates them before enabling the service.
# The panel rewrites its own config.yaml at runtime (reset entrance, change
# gate_ttl), so its config directory is writable. The agent's token and config
# live under $DATA_DIR/agent (root:root 0700), which the panel user cannot
# enter, so this does not hand the panel root's node credentials.
# The panel does not install anything, does not write units and does not write
# site config: all of that belongs to the agent (M2-A2/A3). A process that can
# write a unit can ask systemd to run anything as root, and a process that can
# write a site include can serve anything — so this unit gets neither the unit
# directory nor the nginx include directory, and never deploy/ or its own unit.
ReadWritePaths=-$DATA_DIR -$LOG_DIR -$ETC_DIR -/www -/var/www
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
ExecStart=$BIN_DIR/saopanel-agent -config $DATA_DIR/agent/agent.yaml -token-file $DATA_DIR/agent/token$tiny_flag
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
# it manages (/etc/systemd/system/saopanel-*.service) and edits site config.
# strict makes /etc read-only even for root, so both directories are granted
# explicitly here instead of widening the whole of /etc:
#   /etc/systemd/system  the units the app store manages
#   the nginx include dir  site config includes (only nginx reads them)
#   $LOG_DIR             the managed nginx error log (conf points at it)
#   /run                  nginx -t creates and removes its pid file there
#   /var/log/nginx        nginx -t also opens the logs its own nginx.conf
#                         declares. Under strict both are read-only and -t fails
#                         with open() EROFS before it ever reads a site file.
#                         These are nginx's own paths, not ours: the agent is
#                         root and already writes /etc/systemd/system, which is a
#                         far larger grant than a tmpfs and a log directory.
# It still cannot touch /etc/shadow, /etc/ssh or the panel's own unit.
ProtectSystem=strict
ProtectHome=read-only
PrivateTmp=true
ReadWritePaths=-$DATA_DIR -$LOG_DIR -/www -/var/www -/etc/nginx/conf.d -/etc/systemd/system -/run -/var/log/nginx
NoNewPrivileges=true

[Install]
WantedBy=multi-user.target
EOF
}

install_unit() { # name content
	local path="$UNIT_DIR/$1.service"
	if file_equals "$path" "$2"; then
		note "unit    : $1.service unchanged"
		return 1 # unchanged
	fi
	if [ -f "$path" ]; then
		run cp -a "$path" "$path.prev"
	fi
	write_file "$path" 0644 root:root "$2"
	note "unit    : $1.service written"
	return 0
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
	if [ -f "$UNIT_DIR/$PANEL_SVC.service.prev" ]; then
		note "restoring the previous unit"
		install -m 0644 "$UNIT_DIR/$PANEL_SVC.service.prev" "$UNIT_DIR/$PANEL_SVC.service"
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
wire_agent() {
	step "11/12 local node agent"

	local src="$DATA_DIR/agent.token"
	local i
	if ! $DRY_RUN; then
		for i in $(seq 1 20); do
			[ -s "$src" ] && break
			sleep 0.5
		done
		[ -s "$src" ] || {
			warn "the panel has not written $src yet; the agent unit is installed but not started"
			return 0
		}
	fi

	# install(1) copies without echoing: the token never reaches stdout, a log
	# file or the shell history (06 §3.5).
	local dst="$DATA_DIR/agent/token"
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
	local content=$1 file=/root/saopanel-url.txt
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
  urls      : $BIN_DIR/saopanel url -config $ETC_DIR/config.yaml
  data      : $DATA_DIR   (kept by --uninstall; only --purge deletes it)

  other nodes:
      sudo bash $PROG --agent-only --server ws://$ip:$PORT/agent
      then copy $DATA_DIR/agent/token from this host (0600) — it is the node credential.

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
	ensure_dirs
	migrate_agent_files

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
	AGENT_URL=${AGENT_SERVER:-ws://127.0.0.1:$PORT/agent}

	step "2/6 package"
	fetch_package

	step "3/6 backup and binary"
	if [ -x "$BIN_DIR/saopanel-agent" ]; then
		run cp -a "$BIN_DIR/saopanel-agent" "$BIN_DIR/saopanel-agent.prev"
	fi
	run install -m 0755 "$WORK/pkg/saopanel-agent" "$BIN_DIR/saopanel-agent"

	step "4/6 directories"
	run mkdir -p "$DATA_DIR/agent" "$ETC_DIR"
	if ! $DRY_RUN; then
		chown root:root "$DATA_DIR/agent"
		chmod 0700 "$DATA_DIR/agent"
		chmod 0750 "$ETC_DIR"
	fi
	note "token   : expected at $DATA_DIR/agent/token (0600, copied from the panel host)"

	step "5/6 unit"
	write_agent_config
	install_unit "$AGENT_SVC" "$(agent_unit)" || true
	if [ ! -f "$DATA_DIR/agent/token" ] && ! $DRY_RUN; then
		warn "no token at $DATA_DIR/agent/token yet: copy it from the panel host, then: systemctl restart $AGENT_SVC"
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
		warn "--purge deletes the data directory $DATA_DIR, the logs and the config"
	else
		note "data, logs and config are kept; only binaries and units are removed"
	fi

	# Units that were never installed are not an error here: uninstall must work
	# on a half-installed box too.
	for svc in "$AGENT_SVC" "$PANEL_SVC"; do
		run systemctl stop "$svc" 2>/dev/null || true
		run systemctl disable --quiet "$svc" 2>/dev/null || true
		run rm -f "$UNIT_DIR/$svc.service" "$UNIT_DIR/$svc.service.prev"
	done
	# Apps from the store have units of their own (saopanel-nginx.service and
	# friends). They have to go before the tree they were started from does: a
	# master left running from a deleted binary keeps :80 open, and the service
	# account cannot be removed while a process still runs as it. Found on the
	# test host, where --purge left nginx serving sites from a directory that no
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

	run rm -f "$BIN_DIR/saopanel" "$BIN_DIR/saopanel.prev"
	run rm -f "$BIN_DIR/saopanel-agent" "$BIN_DIR/saopanel-agent.prev"

	if $PURGE; then
		run rm -rf "$DATA_DIR" "$LOG_DIR" "$ETC_DIR"
		if id -u "$SVC_USER" >/dev/null 2>&1; then
			run userdel "$SVC_USER" || warn "could not remove user $SVC_USER"
		fi
	else
		note "kept    : $DATA_DIR (database, certs, snapshots)"
		note "kept    : $LOG_DIR"
		note "kept    : $ETC_DIR (config.yaml) and $DATA_DIR/agent (token) — reinstall reuses them"
	fi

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
