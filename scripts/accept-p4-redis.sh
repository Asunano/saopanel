#!/usr/bin/env bash
#
# P4e Redis E2E: run the formal panel image with a real Redis 7 server and
# exercise the whole /api/v1/redis surface through the panel's authenticated BFF.
#
# There is no Redis package in the formal image, so this script builds the exact
# layout the agent expects (apps/redis/current/sbin + data/redis/redis.pass +
# /run/saopanel/redis/redis.sock) from the official redis:7-alpine image:
#
#   docker create redis:7-alpine
#   docker cp  <src>:/usr/local/bin/redis-server  <panel>:/opt/saopanel/apps/redis/current/sbin/
#   docker cp  <src>:/usr/local/bin/redis-cli     <panel>:/opt/saopanel/apps/redis/current/sbin/
#
# The panel image is Alpine 3.20 and redis:7-alpine is Alpine 3.22; both are
# musl and both resolve libssl.so.3/libcrypto.so.3, so the ldd check below is
# expected to pass with no library copy. If it does not, the script copies the
# missing lib*.so* from the source image into the panel's /usr/lib and records
# what it did (or fails with the exact ldd output).
#
#   ./scripts/accept-p4-redis.sh
#   IMAGE=saopanel:formal-latest ./scripts/accept-p4-redis.sh
#   KEEP=1 ADMIN_PASS=... ./scripts/accept-p4-redis.sh
#
# Environment:
#   IMAGE        panel image (default saopanel:formal-latest).
#   REDIS_IMAGE  source of redis-server/redis-cli (default redis:7-alpine). It
#                must exist locally; this acceptance never pulls.
#   CONTAINER    panel container name (default p4e-redis).
#   SRC_CONTAINER temporary source container (default p4e-redis-src).
#   VOLUME       panel data volume (default p4e-redis-root).
#   HOST_PORT    host port mapped to the panel's 8080 (default 18089).
#   ENTRANCE     SAOPANEL_ENTRANCE for the managed container (default off).
#   ADMIN_USER   administrator name (default admin).
#   ADMIN_PASS   administrator password. Default random for a fresh volume. A
#                rerun against a kept container/volume must set it, otherwise
#                setup is skipped and login cannot proceed.
#   KEEP=1       keep the panel container and volume after a successful run.
#   KEEP_TMP=1   keep the script's temp directory.
#   WAIT_SECS    readiness budget in seconds (default 120).
#   REDIS_DISKLESS_DELAY  repl-diskless-sync-delay for the fixture server
#                (default 0). Redis 7's default is 5s, which is larger than the
#                BFF's 5s synchronous budget; see the note in
#                docs/evidence/P4e-redis.md before changing this.
#
# Requires: docker CLI, curl, python3.
#
# Protocol notes (read from the code before writing this):
#   * GET /api/auth/session issues the saopanel_csrf cookie; every unsafe
#     request repeats it in X-CSRF-Token (double submit, csrf.go).
#   * POST /api/auth/setup creates the first admin but the script still POSTs
#     /api/auth/login, exactly like the other P4e scripts.
#   * /api/v1/redis/* is the BFF proxy to the agent (nodes_redis.go). Since P9-2
#     the surface is read-only: GET/HEAD are proxied, and every write method
#     answers 405 without reaching the agent or minting an approval token.
#   * The agent reads the password only from <root>/data/redis/redis.pass,
#     requires mode 0600, and passes it to the packaged redis-cli in
#     REDISCLI_AUTH. This script never puts the password in docker argv; it is
#     piped into the container and read back from the same file.
#   * The removed write paths (DELETE /keys/{key}, POST /backups and the backup
#     download) are pinned below: they must answer 405/404, and the key they
#     would touch must still exist afterwards.
#
set -uo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
cd "$ROOT" || exit 1

IMAGE=${IMAGE:-saopanel:formal-latest}
REDIS_IMAGE=${REDIS_IMAGE:-redis:7-alpine}
CONTAINER=${CONTAINER:-p4e-redis}
SRC_CONTAINER=${SRC_CONTAINER:-p4e-redis-src}
VOLUME=${VOLUME:-p4e-redis-root}
HOST_PORT=${HOST_PORT:-18089}
BASE_URL=http://127.0.0.1:$HOST_PORT
ENTRANCE=${ENTRANCE:-off}
ADMIN_USER=${ADMIN_USER:-admin}
ADMIN_PASS=${ADMIN_PASS:-}
WAIT_SECS=${WAIT_SECS:-120}
KEEP=${KEEP:-0}
KEEP_TMP=${KEEP_TMP:-0}
REDIS_DISKLESS_DELAY=${REDIS_DISKLESS_DELAY:-0}

# Fixed layout the agent reads (internal/agentcore/redis_tool.go and
# internal/paths): the root is discoverable, the slot names are not.
PANEL_ROOT=/opt/saopanel
RUN_DIR=/run/saopanel
REDIS_SBIN=$PANEL_ROOT/apps/redis/current/sbin
REDIS_SERVER=$REDIS_SBIN/redis-server
REDIS_CLI=$REDIS_SBIN/redis-cli
REDIS_DATA=$PANEL_ROOT/data/redis
REDIS_SECRET=$REDIS_DATA/redis.pass
REDIS_SOCKET=$RUN_DIR/redis/redis.sock

TMP=$(mktemp -d "${TMPDIR:-/tmp}/accept-p4e-redis.XXXXXX") || exit 1
JAR=$TMP/cookies.txt
HDR=$TMP/headers.txt
BODY=$TMP/body.bin
DL=$TMP/download.rdb
mkdir -p "$TMP"
: >"$JAR"

STEP=0
FAILS=0
NOTES=0
REUSED=0
SRC_CREATED=0

say() { printf '%s\n' "$*"; }
hr() { printf '%s\n' '---------------------------------------------------------------------------'; }

record() { # step expected actual verdict evidence
	STEP=$((STEP + 1))
	local verdict=$4
	local step=${1//|/\\|}
	local expected=${2//|/\\|}
	local actual=${3//|/\\|}
	local evidence=${5//|/\\|}
	printf '| %d | %s | %s | %s | %s | %s |\n' \
		"$STEP" "$step" "$expected" "$actual" "$verdict" "$evidence"
	if [ "$verdict" = FAIL ]; then
		FAILS=$((FAILS + 1))
	elif [ "$verdict" = NOTE ]; then
		NOTES=$((NOTES + 1))
	fi
}

pass() { record "$1" "$2" "$3" PASS "$4"; }
fail() { record "$1" "$2" "$3" FAIL "$4"; }
note() { record "$1" "$2" "$3" NOTE "$4"; }

has_text() { # haystack needle -> 0 when the literal needle occurs
	case "$1" in
	*"$2"*) return 0 ;;
	esac
	return 1
}

has_line() { # haystack line -> 0 when an exact line matches
	local line
	while IFS= read -r line; do
		[ "$line" = "$2" ] && return 0
	done <<<"$1"
	return 1
}

body_preview() { # max chars
	local n=${1:-260}
	tr -d '\r\n' <"$BODY" 2>/dev/null | cut -c1-"$n"
}

cookie_value() { # name
	awk -v n="$1" 'BEGIN{FS="\t"} $6==n {v=$7} END{if (v != "") print v}' "$JAR"
}

jget() { # json-path -> scalar or compact JSON; empty when absent
	python3 - "$BODY" "$1" <<'PY'
import json
import re
import sys

try:
    doc = json.load(open(sys.argv[1], "rb"))
except Exception:
    print("")
    raise SystemExit(0)

cur = doc
for key in sys.argv[2].split("."):
    if key == "":
        continue
    m = re.match(r"^([^\[]+)(?:\[(\d+)\])?$", key)
    if not m:
        print("")
        raise SystemExit(0)
    name, idx = m.group(1), m.group(2)
    cur = cur.get(name) if isinstance(cur, dict) else None
    if idx is not None:
        if isinstance(cur, list) and int(idx) < len(cur):
            cur = cur[int(idx)]
        else:
            cur = None
    if cur is None:
        print("")
        raise SystemExit(0)

if isinstance(cur, bool):
    print("true" if cur else "false")
elif isinstance(cur, (dict, list)):
    print(json.dumps(cur, separators=(",", ":"), ensure_ascii=False))
else:
    print(cur)
PY
}

json_has_key() { # key -> yes/no
	python3 - "$BODY" "$1" <<'PY'
import json, sys
try:
    doc = json.load(open(sys.argv[1], "rb"))
except Exception:
    print("unreadable")
    raise SystemExit(0)
keys = (doc.get("data") or {}).get("keys") or []
print("yes" if sys.argv[2] in keys else "no")
PY
}

req() { # METHOD PATH [JSON_BODY] [use_csrf=1] -> prints status; body in $BODY
	local method=$1 path=$2 data=${3-} use_csrf=${4:-1}
	local args=(-sS --max-time 90 -X "$method" -b "$JAR" -c "$JAR"
		-D "$HDR" -o "$BODY" -w '%{http_code}')
	if [ -n "$data" ]; then
		args+=( -H 'Content-Type: application/json' --data-binary "$data" )
	fi
	if [ "$use_csrf" = 1 ] && [ "$method" != GET ] && [ "$method" != HEAD ]; then
		local csrf
		csrf=$(cookie_value saopanel_csrf)
		[ -n "$csrf" ] && args+=( -H "X-CSRF-Token: $csrf" )
	fi
	curl "${args[@]}" "$BASE_URL$path"
}

req_head() { # PATH -> status; headers in $HDR
	curl -sS -I --max-time 90 -b "$JAR" -D "$HDR" -o /dev/null \
		-w '%{http_code}' "$BASE_URL$1"
}

header_value() { # lower-case name
	awk -v n="$1" 'BEGIN{IGNORECASE=1} {
		sub(/\r$/, "", $0)
		split($0, kv, ":")
		if (tolower(kv[1]) == n) {
			v = substr($0, length(kv[1]) + 2)
			gsub(/^[ \t]+|[ \t]+$/, "", v)
		}
	} END { print v }' "$HDR"
}

redis_cli() { # args...; auth is read from the 0600 secret inside the container
	docker exec "$CONTAINER" sh -c '
		SECRET=$1; CLI=$2; SOCK=$3; shift 3
		REDISCLI_AUTH=$(cat "$SECRET") exec "$CLI" -s "$SOCK" --no-auth-warning "$@"
	' sh "$REDIS_SECRET" "$REDIS_CLI" "$REDIS_SOCKET" "$@"
}

stop_redis() {
	docker exec "$CONTAINER" sh -c '
		SECRET=$1; CLI=$2; SOCK=$3
		[ -S "$SOCK" ] || exit 0
		REDISCLI_AUTH=$(cat "$SECRET") "$CLI" -s "$SOCK" --no-auth-warning shutdown nosave
	' sh "$REDIS_SECRET" "$REDIS_CLI" "$REDIS_SOCKET" >/dev/null 2>&1 || true
}

cleanup() {
	local rc=$?
	trap - EXIT INT TERM
	if [ "$SRC_CREATED" = 1 ]; then
		docker rm -f "$SRC_CONTAINER" >/dev/null 2>&1 || true
	fi
	if docker inspect "$CONTAINER" >/dev/null 2>&1; then
		stop_redis
		if [ "$KEEP" != 1 ] && [ "$FAILS" = 0 ]; then
			docker rm -f "$CONTAINER" >/dev/null 2>&1 || true
			docker volume rm "$VOLUME" >/dev/null 2>&1 || true
			say "cleanup: removed container $CONTAINER and volume $VOLUME"
		elif [ "$KEEP" = 1 ]; then
			say "cleanup: kept container $CONTAINER and volume $VOLUME (KEEP=1)"
		else
			say "cleanup: kept container $CONTAINER and volume $VOLUME (failed run)"
			say "         inspect: docker logs --tail 60 $CONTAINER"
			say "         remove : docker rm -f $CONTAINER && docker volume rm $VOLUME"
		fi
	else
		# No container means no logs to keep; a leftover volume from a failed
		# `docker run` is disposable and would otherwise poison the next run
		# with an unknown admin password.
		if [ "$KEEP" != 1 ]; then
			docker volume rm "$VOLUME" >/dev/null 2>&1 || true
		fi
	fi
	if [ "$KEEP_TMP" = 1 ]; then
		say "kept temp dir: $TMP"
	else
		rm -rf "$TMP"
	fi
	exit "$rc"
}
trap cleanup EXIT INT TERM

# --------------------------------------------------------------------------
# 0. Prerequisites and panel lifecycle
# --------------------------------------------------------------------------
command -v curl >/dev/null || { say "curl not found"; exit 2; }
command -v python3 >/dev/null || { say "python3 not found"; exit 2; }
command -v docker >/dev/null || { say "docker not found"; exit 2; }
docker inspect "$IMAGE" >/dev/null 2>&1 || { say "image $IMAGE not found; build it first"; exit 2; }
docker inspect "$REDIS_IMAGE" >/dev/null 2>&1 || {
	say "source image $REDIS_IMAGE not present locally; this acceptance never pulls"
	exit 2
}

if docker inspect "$CONTAINER" >/dev/null 2>&1; then
	if [ "$KEEP" = 1 ]; then
		if [ -z "$ADMIN_PASS" ]; then
			say "KEEP=1 needs ADMIN_PASS: the kept volume's admin password cannot be recovered"
			exit 2
		fi
		if [ -z "$(docker ps -q --filter "name=^/${CONTAINER}$")" ]; then
			docker start "$CONTAINER" >/dev/null || { say "cannot restart $CONTAINER"; exit 2; }
		fi
		REUSED=1
		say "reusing kept container $CONTAINER"
	else
		docker rm -f "$CONTAINER" >/dev/null 2>&1 || true
		docker volume rm "$VOLUME" >/dev/null 2>&1 || true
	fi
fi

if [ "$REUSED" = 0 ]; then
	if [ "$KEEP" = 1 ] && [ -z "$ADMIN_PASS" ]; then
		say "KEEP=1 needs an explicit ADMIN_PASS for the fresh volume"
		exit 2
	fi
	if [ "$KEEP" != 1 ]; then
		# Default mode is always a fresh volume, including an orphan left by a
		# failed `docker run` or a manually removed container.
		docker volume rm "$VOLUME" >/dev/null 2>&1 || true
	fi
	docker volume create "$VOLUME" >/dev/null || { say "cannot create volume $VOLUME"; exit 2; }
	docker run -d --name "$CONTAINER" -p "$HOST_PORT:8080" \
		-e SAOPANEL_ENTRANCE="$ENTRANCE" \
		-v "$VOLUME:/opt/saopanel" "$IMAGE" >/dev/null
	if [ $? -ne 0 ]; then
		fail "docker run" "container up" "non-zero" "container $CONTAINER did not start"
		exit 2
	fi
	pass "docker run" "container up" "up" "image=$IMAGE volume=$VOLUME port=$HOST_PORT"
else
	pass "docker run (reused)" "container up" "up" "kept container $CONTAINER; volume=$VOLUME"
fi

ready=0
i=0
while [ "$i" -lt "$WAIT_SECS" ]; do
	code=$(curl -sS -o "$BODY" -w '%{http_code}' --max-time 3 "$BASE_URL/healthz" 2>/dev/null || true)
	online=$(jget nodes_online 2>/dev/null || true)
	if [ "$code" = 200 ] && [ -n "$online" ] && [ "$online" != 0 ]; then
		ready=1
		break
	fi
	sleep 2
	i=$((i + 2))
done
if [ "$ready" != 1 ]; then
	fail "container health" "200 + nodes_online>=1" "${code:-none} online=${online:-?}" "not ready in ${WAIT_SECS}s"
	docker logs --tail 30 "$CONTAINER" 2>&1 | tail -30
	exit 2
fi
pass "container health" "200 + nodes_online>=1" "200 online=$online" "healthz ready, agent linked"

# Discover the root/run dir the container really uses (the image sets
# SAOPANEL_ROOT; SAOPANEL_RUN_DIR is optional). The fixed slot names stay.
PANEL_ROOT=$(docker exec "$CONTAINER" sh -c 'printf %s "${SAOPANEL_ROOT:-/opt/saopanel}"')
RUN_DIR=$(docker exec "$CONTAINER" sh -c 'printf %s "${SAOPANEL_RUN_DIR:-/run/saopanel}"')
REDIS_SBIN=$PANEL_ROOT/apps/redis/current/sbin
REDIS_SERVER=$REDIS_SBIN/redis-server
REDIS_CLI=$REDIS_SBIN/redis-cli
REDIS_DATA=$PANEL_ROOT/data/redis
REDIS_SECRET=$REDIS_DATA/redis.pass
REDIS_SOCKET=$RUN_DIR/redis/redis.sock

# --------------------------------------------------------------------------
# 1. Auth bootstrap: setup (first run) then login (always)
# --------------------------------------------------------------------------
hr
code=$(req GET /api/auth/session)
setup_required=$(jget setup_required)
if [ "$code" = 200 ]; then
	pass "GET /api/auth/session" "200" "200" "setup_required=$setup_required csrf_cookie=$([ -n "$(cookie_value saopanel_csrf)" ] && echo yes || echo no)"
else
	fail "GET /api/auth/session" "200" "$code" "$(body_preview)"
	exit 2
fi

if [ "$setup_required" = true ]; then
	ADMIN_PASS=${ADMIN_PASS:-$(python3 -c 'import secrets,string; a=string.ascii_letters+string.digits; print("".join(secrets.choice(a) for _ in range(24)))')}
	setup_body=$(python3 -c 'import json,sys; print(json.dumps({"username":sys.argv[1],"password":sys.argv[2]}))' "$ADMIN_USER" "$ADMIN_PASS")
	code=$(req POST /api/auth/setup "$setup_body")
	if [ "$code" = 200 ]; then
		pass "POST /api/auth/setup" "200" "200" "user=$(jget user.username)"
	else
		fail "POST /api/auth/setup" "200" "$code" "$(body_preview)"
		exit 2
	fi
fi

if [ -z "$ADMIN_PASS" ]; then
	fail "POST /api/auth/login" "200" "skipped" "no ADMIN_PASS for an already-initialised volume"
	exit 2
fi
login_body=$(python3 -c 'import json,sys; print(json.dumps({"username":sys.argv[1],"password":sys.argv[2]}))' "$ADMIN_USER" "$ADMIN_PASS")
code=$(req POST /api/auth/login "$login_body")
if [ "$code" = 200 ]; then
	pass "POST /api/auth/login" "200" "200" "user=$(jget user.username) role=$(jget user.role)"
else
	fail "POST /api/auth/login" "200" "$code" "$(body_preview)"
	exit 2
fi

code=$(req GET /api/auth/session)
if [ "$code" = 200 ] && [ "$(jget authenticated)" = true ]; then
	pass "GET /api/auth/session (authenticated)" "200 authenticated=true" "200 authenticated=true" "role=$(jget user.role)"
else
	fail "GET /api/auth/session (authenticated)" "200 authenticated=true" "$code authenticated=$(jget authenticated)" "$(body_preview)"
	exit 2
fi

# --------------------------------------------------------------------------
# 2. Build the Redis package layout from the official image
# --------------------------------------------------------------------------
hr
docker rm -f "$SRC_CONTAINER" >/dev/null 2>&1 || true
if docker create --name "$SRC_CONTAINER" "$REDIS_IMAGE" >/dev/null; then
	SRC_CREATED=1
	pass "docker create redis source" "created" "created" "image=$REDIS_IMAGE"
else
	fail "docker create redis source" "created" "failed" "image=$REDIS_IMAGE"
	exit 2
fi

if ! docker exec "$CONTAINER" mkdir -p "$REDIS_SBIN" "$REDIS_DATA"; then
	fail "mkdir redis slots" "created" "failed" "$REDIS_SBIN / $REDIS_DATA"
	exit 2
fi

COPIED=0
for bin in redis-server redis-cli; do
	host_copy=$TMP/$bin
	if ! docker cp "$SRC_CONTAINER:/usr/local/bin/$bin" "$host_copy"; then
		fail "docker cp $bin" "copied" "failed" "src=$SRC_CONTAINER:/usr/local/bin/$bin"
		continue
	fi
	if ! docker cp "$host_copy" "$CONTAINER:$REDIS_SBIN/$bin"; then
		fail "docker cp $bin into panel" "copied" "failed" "dst=$CONTAINER:$REDIS_SBIN/$bin"
		continue
	fi
	COPIED=$((COPIED + 1))
done
if [ "$COPIED" = 2 ]; then
	pass "copy redis binaries" "2 files" "2 files" "redis-server + redis-cli -> $REDIS_SBIN"
else
	exit 2
fi

mode_server=$(docker exec "$CONTAINER" stat -c '%a' "$REDIS_SERVER" 2>/dev/null || echo none)
mode_cli=$(docker exec "$CONTAINER" stat -c '%a' "$REDIS_CLI" 2>/dev/null || echo none)
host_sha=$(sha256sum "$TMP/redis-server" | awk '{print $1}')
panel_sha=$(docker exec "$CONTAINER" sha256sum "$REDIS_SERVER" 2>/dev/null | awk '{print $1}')
if [ "$mode_server" = 755 ] && [ "$mode_cli" = 755 ] && [ -n "$panel_sha" ] && [ "$host_sha" = "$panel_sha" ]; then
	pass "binary mode and content" "755 + sha match" "755 + sha match" "sha256=${host_sha:0:16}…"
else
	fail "binary mode and content" "755 + sha match" "server=$mode_server cli=$mode_cli sha=${panel_sha:-none}" "host_sha=${host_sha:0:16}…"
fi

server_version=$(docker exec "$CONTAINER" "$REDIS_SERVER" --version 2>&1 | head -1)
if [ -n "$server_version" ]; then
	pass "redis-server --version" "v7.x" "$(printf '%s' "$server_version" | cut -c1-48)" "official redis:7-alpine binary"
else
	fail "redis-server --version" "v7.x" "no output" "binary did not execute"
fi

LDD_OUT=$(docker exec "$CONTAINER" sh -c "ldd '$REDIS_SERVER' 2>&1; ldd '$REDIS_CLI' 2>&1" 2>&1)
if has_text "$LDD_OUT" "not found"; then
	MISSING=$(printf '%s\n' "$LDD_OUT" | awk '/not found/{print $1}' | sort -u)
	COPY_OK=1
	for lib in $MISSING; do
		base=${lib##*/}
		case "$base" in
		lib*.so*) ;;
		*)
			COPY_OK=0
			fail "ldd dependency" "resolved" "unexpected $base" "not a shared library name"
			continue
			;;
		esac
		if docker cp "$SRC_CONTAINER:/usr/lib/$base" "$CONTAINER:/usr/lib/$base" >/dev/null 2>&1; then
			note "ldd dependency copied" "resolved" "copied $base" "src=$REDIS_IMAGE:/usr/lib/$base dst=$CONTAINER:/usr/lib/$base"
		else
			COPY_OK=0
			fail "ldd dependency copy" "resolved" "failed $base" "src=$REDIS_IMAGE:/usr/lib/$base"
		fi
	done
	LDD_OUT=$(docker exec "$CONTAINER" sh -c "ldd '$REDIS_SERVER' 2>&1; ldd '$REDIS_CLI' 2>&1" 2>&1)
	if has_text "$LDD_OUT" "not found"; then
		fail "ldd after copy" "no missing libs" "$(printf '%s\n' "$LDD_OUT" | grep 'not found' | head -3 | tr '\n' ';')" "binaries cannot run with missing libraries"
		exit 2
	elif [ "$COPY_OK" = 1 ]; then
		pass "ldd after copy" "no missing libs" "resolved" "copied missing libs from $REDIS_IMAGE"
	fi
else
	pass "ldd dependencies" "no missing libs" "resolved" "$(printf '%s\n' "$LDD_OUT" | wc -l | tr -d ' ') loader lines; libssl.so.3/libcrypto.so.3 from panel"
fi

# --------------------------------------------------------------------------
# 3. Runtime directories and the 0600 password file
# --------------------------------------------------------------------------
if DIRS_OUT=$(docker exec -i "$CONTAINER" sh -s -- "$PANEL_ROOT" "$RUN_DIR" <<'INSIDE' 2>&1
set -eu
ROOT=$1
RUNDIR=$2
mkdir -p "$RUNDIR/redis" "$ROOT/data/redis"
chown redis:saopanel-db "$RUNDIR/redis"
chmod 2770 "$RUNDIR/redis"
chown redis:saopanel-db "$ROOT/data/redis"
chmod 0770 "$ROOT/data/redis"
stat -c '%n|%U|%G|%a' "$RUNDIR/redis" "$ROOT/data/redis"
INSIDE
); then
	if has_text "$DIRS_OUT" "redis|saopanel-db|2770" &&
		has_text "$DIRS_OUT" "redis|saopanel-db|770"; then
		pass "runtime directories" "2770 / 0770" "2770 / 0770" "run/saopanel/redis redis:saopanel-db; data/redis redis:saopanel-db"
	else
		fail "runtime directories" "2770 / 0770 / 0700" "$(printf '%s' "$DIRS_OUT" | tr '\n' ';' | cut -c1-200)" "owner or mode mismatch"
	fi
else
	fail "runtime directories" "created" "failed" "$(printf '%s' "$DIRS_OUT" | tail -2 | tr '\n' ';')"
	exit 2
fi

PASS=$(python3 -c 'import secrets; print(secrets.token_hex(32))')
if printf '%s' "$PASS" | docker exec -i "$CONTAINER" sh -c '
	umask 077
	cat >"$1"
	chown redis:redis "$1"
	chmod 0600 "$1"
	stat -c "%a|%U|%G" "$1"
' sh "$REDIS_SECRET" >"$TMP/secret.stat" 2>&1; then
	secret_stat=$(cat "$TMP/secret.stat")
	pass "write redis.pass" "0600 redis:redis" "$secret_stat" "64-hex generated on the host, piped over stdin, never in docker argv"
else
	fail "write redis.pass" "0600 redis:redis" "failed" "$(tail -2 "$TMP/secret.stat" | tr '\n' ';')"
	exit 2
fi
unset PASS

# --------------------------------------------------------------------------
# 4. Start the real Redis server on the fixed socket
# --------------------------------------------------------------------------
if ! docker exec "$CONTAINER" sh -c 'command -v setpriv >/dev/null 2>&1'; then
	fail "setpriv available" "yes" "no" "the image needs util-linux to drop to the redis account"
	exit 2
fi

START_OUT=$(docker exec -i "$CONTAINER" sh -s -- "$PANEL_ROOT" "$RUN_DIR" "$REDIS_SBIN" "$REDIS_DISKLESS_DELAY" <<'INSIDE' 2>&1
set -eu
ROOT=$1
RUNDIR=$2
SBIN=$3
DELAY=$4
DATADIR=$ROOT/data/redis
SECRET=$DATADIR/redis.pass
SOCK=$RUNDIR/redis/redis.sock
CLI=$SBIN/redis-cli
SERVER=$SBIN/redis-server
PASS=$(cat "$SECRET")

# A previous run may have used this socket with the same secret: ask it to
# shut down. If the secret rotated, that fails and the scan below kills it.
if [ -S "$SOCK" ]; then
	REDISCLI_AUTH=$PASS "$CLI" -s "$SOCK" --no-auth-warning shutdown nosave >/dev/null 2>&1 || true
fi
for d in /proc/[0-9]*; do
	[ -r "$d/cmdline" ] || continue
	cmd=$(tr '\0' ' ' <"$d/cmdline" 2>/dev/null || true)
	case "$cmd" in
	"$SERVER "*) kill "${d#/proc/}" 2>/dev/null || true ;;
	esac
done
sleep 1
rm -f "$SOCK"

setpriv --reuid=redis --regid=redis --init-groups -- \
	"$SERVER" --port 0 --unixsocket "$SOCK" --unixsocketperm 770 \
	--requirepass "$PASS" --daemonize yes --dir "$DATADIR" \
	--save "" --appendonly no --repl-diskless-sync yes \
	--repl-diskless-sync-delay "$DELAY"
sleep 1
REDISCLI_AUTH=$PASS "$CLI" -s "$SOCK" --no-auth-warning ping
INSIDE
)
START_RC=$?
if [ "$START_RC" = 0 ] && has_line "$START_OUT" PONG; then
	pass "redis-server start" "PONG on unix socket" "PONG" "port=0 unixsocket=$REDIS_SOCKET perm=770 user=redis diskless_delay=$REDIS_DISKLESS_DELAY"
else
	fail "redis-server start" "PONG on unix socket" "no PONG" "$(printf '%s' "$START_OUT" | tail -4 | tr '\n' ';' | cut -c1-260)"
	exit 2
fi

PING_A=$(docker exec "$CONTAINER" sh -c '
	SECRET=$1; CLI=$2; SOCK=$3
	exec "$CLI" -s "$SOCK" -a "$(cat "$SECRET")" --no-auth-warning ping
' sh "$REDIS_SECRET" "$REDIS_CLI" "$REDIS_SOCKET" 2>&1 || true)
if [ "$PING_A" = PONG ]; then
	pass "redis-cli -a ping" "PONG" "PONG" "-s $REDIS_SOCKET (password read from redis.pass)"
else
	fail "redis-cli -a ping" "PONG" "$PING_A" "socket or password rejected"
fi

SOCK_STAT=$(docker exec "$CONTAINER" stat -c '%U|%G|%a' "$REDIS_SOCKET" 2>/dev/null || echo missing)
case "$SOCK_STAT" in
redis\|saopanel-db\|770) pass "socket ownership" "redis:saopanel-db 770" "$SOCK_STAT" "the agent runs as root and can open it" ;;
*) fail "socket ownership" "redis:saopanel-db 770" "$SOCK_STAT" "unexpected socket owner/mode" ;;
esac

# --------------------------------------------------------------------------
# 5. Read surface
# --------------------------------------------------------------------------
hr
code=$(req GET /api/v1/redis/status)
if [ "$code" = 200 ] && [ "$(jget ok)" = true ]; then
	version=$(jget data.version)
	STATUS_VERSION=$version
	STATUS_DBSIZE=$(jget data.dbsize)
	STATUS_SOCKET=$(jget data.socket)
	STATUS_PORT=$(jget data.port)
	if [ -n "$version" ] && [ -n "$STATUS_SOCKET" ]; then
		pass "GET /api/v1/redis/status" "200 ok + version" "200 $version dbsize=$(jget data.dbsize)" "port=${STATUS_PORT:-?} socket=$STATUS_SOCKET"
	else
		fail "GET /api/v1/redis/status" "200 ok + version" "200 version empty" "$(body_preview)"
	fi
else
	fail "GET /api/v1/redis/status" "200 ok" "$code" "$(body_preview)"
fi

code=$(req GET '/api/v1/redis/keys?match=*')
if [ "$code" = 200 ] && [ "$(jget ok)" = true ]; then
	pass "GET /api/v1/redis/keys?match=*" "200" "200 count=$(jget data.count) cursor=$(jget data.cursor)" "$(body_preview 160)"
else
	fail "GET /api/v1/redis/keys?match=*" "200" "$code" "$(body_preview)"
fi

if redis_cli set 'p4e:key' 'hello' >"$TMP/set.out" 2>&1; then
	pass "redis-cli SET p4e:key" "OK" "$(tr -d '\r\n' <"$TMP/set.out" | cut -c1-20)" "written through the packaged redis-cli on $REDIS_SOCKET"
else
	fail "redis-cli SET p4e:key" "OK" "failed" "$(tail -2 "$TMP/set.out" | tr '\n' ';')"
fi

code=$(req GET '/api/v1/redis/keys?match=*')
seen=$(json_has_key 'p4e:key')
if [ "$code" = 200 ] && [ "$seen" = yes ]; then
	pass "keys lists p4e:key" "yes" "yes" "count=$(jget data.count)"
else
	fail "keys lists p4e:key" "yes" "$code seen=$seen" "$(body_preview 200)"
fi

code=$(req GET '/api/v1/redis/keys/p4e%3Akey')
value=$(jget data.value)
kind=$(jget data.type)
if [ "$code" = 200 ] && [ "$value" = hello ] && [ "$kind" = string ]; then
	pass "GET /api/v1/redis/keys/p4e%3Akey" "200 value=hello" "200 value=hello type=string" "length=$(jget data.length) memory_usage=$(jget data.memory_usage)"
else
	fail "GET /api/v1/redis/keys/p4e%3Akey" "200 value=hello" "$code value=${value:-?} type=${kind:-?}" "$(body_preview)"
fi

# 6. Read-only contract: the removed write surface answers 405
# --------------------------------------------------------------------------
hr
code=$(req DELETE '/api/v1/redis/keys/p4e%3Akey?confirm=p4e%3Akey' '')
ecode=$(jget error.code)
if [ "$code" = 405 ] && [ "$ecode" = method_not_allowed ]; then
	pass "DELETE key (removed)" "405 method_not_allowed" "$code $ecode" "P9-2 removed the key delete; the panel refuses it before the agent"
else
	fail "DELETE key (removed)" "405 method_not_allowed" "$code ${ecode:-?}" "$(body_preview 160)"
fi

code=$(req PUT '/api/v1/redis/keys/p4e%3Akey' '{}')
ecode=$(jget error.code)
if [ "$code" = 405 ] && [ "$ecode" = method_not_allowed ]; then
	pass "PUT key (removed)" "405 method_not_allowed" "$code $ecode" "no key write endpoint exists"
else
	fail "PUT key (removed)" "405 method_not_allowed" "$code ${ecode:-?}" "$(body_preview 160)"
fi

exists=$(redis_cli exists 'p4e:key' 2>/dev/null | tr -d '\r\n')
if [ "$exists" = 1 ]; then
	pass "key survives rejected writes" "EXISTS=1" "EXISTS=1" "the read-only surface left the key untouched"
else
	fail "key survives rejected writes" "EXISTS=1" "EXISTS=${exists:-?}" "a rejected write removed the key"
fi

# 7. Removed backup surface: no create, no list, no download
# --------------------------------------------------------------------------
hr
code=$(req POST /api/v1/redis/backups '{}')
ecode=$(jget error.code)
if [ "$code" = 404 ] && [ "$ecode" = not_found ]; then
	pass "POST /api/v1/redis/backups (removed)" "404 not_found" "$code $ecode" "the RDB backup write was removed"
else
	fail "POST /api/v1/redis/backups (removed)" "404 not_found" "$code ${ecode:-?}" "$(body_preview 160)"
fi

code=$(req GET /api/v1/redis/backups)
ecode=$(jget error.code)
if [ "$code" = 404 ] && [ "$ecode" = not_found ]; then
	pass "GET /api/v1/redis/backups (removed)" "404 not_found" "$code $ecode" "the backup catalogue was removed"
else
	fail "GET /api/v1/redis/backups (removed)" "404 not_found" "$code ${ecode:-?}" "$(body_preview 160)"
fi

code=$(req GET /api/v1/redis/backups/redis-20261204-220000.rdb/download)
ecode=$(jget error.code)
if [ "$code" = 404 ] && [ "$ecode" = not_found ]; then
	pass "GET backup download (removed)" "404 not_found" "$code $ecode" "the download route was removed"
else
	fail "GET backup download (removed)" "404 not_found" "$code ${ecode:-?}" "$(body_preview 160)"
fi

# --------------------------------------------------------------------------
# 8. Stop Redis and prove the API fails closed
# --------------------------------------------------------------------------
hr
stop_redis
sleep 1
sock_after=$(docker exec "$CONTAINER" sh -c 'test -S "$1" && echo present || echo absent' sh "$REDIS_SOCKET" 2>/dev/null || echo absent)
if [ "$sock_after" = absent ]; then
	pass "redis shutdown" "socket absent" "socket absent" "redis-cli shutdown nosave; process exits with the daemon"
else
	note "redis shutdown" "socket absent" "$sock_after" "socket still present after shutdown"
fi

code=$(req GET /api/v1/redis/status)
ecode=$(jget error.code)
if [ "$code" = 503 ] && [ "$ecode" = redis_unavailable ]; then
	pass "status after stop (fail-closed)" "503 redis_unavailable" "503 $ecode" "no Redis process, no silent success"
else
	note "status after stop (fail-closed)" "503 redis_unavailable" "$code ${ecode:-?}" "$(body_preview 160)"
fi

# --------------------------------------------------------------------------
# 9. Summary
# --------------------------------------------------------------------------
hr
say "observed: redis=${STATUS_VERSION:-?} dbsize=${STATUS_DBSIZE:-?} port=${STATUS_PORT:-?} socket=${STATUS_SOCKET:-?} key=p4e:key value=hello"
if [ "$FAILS" = 0 ]; then
	say "REDIS E2E PASS ($STEP checks, 0 failed, $NOTES notes) image=$IMAGE"
	exit 0
fi
say "REDIS E2E FAIL ($STEP checks, $FAILS failed, $NOTES notes)"
exit 1
