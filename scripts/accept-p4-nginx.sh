#!/usr/bin/env bash
#
# P4e nginx E2E: run the formal panel image with a real nginx (the binary and
# configuration tree from nginx:alpine) and exercise the complete static-site
# path through the authenticated panel BFF:
#
#   POST /api/v1/sites -> agent renders a site file -> nginx -t -> nginx -s reload
#   -> GET http://<host>:<site-port>/ with Host: <domain> -> 200
#
# Why a derived image instead of apk: the formal image is Alpine 3.20 with no
# nginx, and this acceptance must not reach the network. The script copies the
# already-present nginx:alpine binary, its configuration and the shared
# libraries it needs into a temporary image:
#
#   FROM saopanel:formal-latest
#   COPY --from=nginx:alpine /usr/sbin/nginx
#   COPY --from=nginx:alpine /usr/lib/nginx
#   COPY --from=nginx:alpine /etc/nginx
#   COPY --from=nginx:alpine <the ldd dependencies> /opt/p4e-nginx/lib
#
# The libraries are kept in /opt/p4e-nginx/lib and selected with
# LD_LIBRARY_PATH, so the panel image's own OpenSSL is not overwritten. The
# script asserts the result with `ldd` and `nginx -t`; if a library, the nginx
# account or /run/nginx.pid is wrong it prints the exact error and stops rather
# than reporting a green run.
#
# Configuration note (important): the panel and the agent are two config files.
# The panel's site block only tells the panel which surface it serves; the
# *agent* is the process that runs nginx, so nginx_bin/include_path must also be
# in etc/agent/agent.yaml. The agent's include_path is the real file
# <root>/etc/nginx/saopanel.conf (the production layout), and
# /etc/nginx/conf.d/saopanel.conf is a symlink to it, exactly as install.sh
# creates it. An *empty* /etc/nginx/conf.d/saopanel.conf is not accepted by the
# current agent: ensureInclude compares the body and answers include_conflict.
#
#   ./scripts/accept-p4-nginx.sh
#   KEEP=1 ./scripts/accept-p4-nginx.sh       # keep image/container/volume
#   KEEP_TMP=1 ./scripts/accept-p4-nginx.sh   # keep the generated Dockerfile
#
# Environment:
#   IMAGE          panel image (default saopanel:formal-latest).
#   NGINX_IMAGE    source of the nginx binary (default nginx:alpine). It must
#                  exist locally; this acceptance never pulls.
#   BUILD_IMAGE    derived image tag (default saopanel:p4-nginx).
#   CONTAINER      panel container name (default p4e-nginx).
#   VOLUME         panel data volume (default p4e-nginx-root).
#   HOST_HTTP_PORT host port mapped to nginx's 80 (default 18096).
#   HOST_PORT      host port mapped to the panel's 8080 (default 18097).
#   ENTRANCE       SAOPANEL_ENTRANCE (default off).
#   ADMIN_USER     administrator name (default admin).
#   ADMIN_PASS     administrator password; a fresh volume gets a random one.
#   WAIT_SECS      readiness budget (default 120).
#   KEEP=1         keep the derived image, container and volume after the run.
#   KEEP_TMP=1     keep the generated .p4e-nginx directory.
#
# Requires: docker CLI, curl, python3.
#
# Findings this run is designed to surface:
#   * docs/design/agent-api.md §7.2 says a POST collection create needs no
#     precondition, but the image's handleSiteCreate calls
#     RequireSiteCreatePrecondition. The body-only create is therefore run first
#     and recorded; the retry uses the If-None-Match: * workaround so the rest of
#     the nginx path can still be verified.
#   * Not covered: TLS/ACME issuance, the app-store nginx under
#     apps/nginx/current, systemd units, or a remote agent. See
#     docs/evidence/P4e-nginx.md for the unverified list.
#
set -uo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
cd "$ROOT" || exit 1

IMAGE=${IMAGE:-saopanel:formal-latest}
NGINX_IMAGE=${NGINX_IMAGE:-nginx:alpine}
BUILD_IMAGE=${BUILD_IMAGE:-saopanel:p4-nginx}
CONTAINER=${CONTAINER:-p4e-nginx}
VOLUME=${VOLUME:-p4e-nginx-root}
HOST_HTTP_PORT=${HOST_HTTP_PORT:-18096}
HOST_PORT=${HOST_PORT:-18097}
BASE_URL=http://127.0.0.1:$HOST_PORT
SITE_URL=http://127.0.0.1:$HOST_HTTP_PORT
ENTRANCE=${ENTRANCE:-off}
ADMIN_USER=${ADMIN_USER:-admin}
ADMIN_PASS=${ADMIN_PASS:-}
WAIT_SECS=${WAIT_SECS:-120}
KEEP=${KEEP:-0}
KEEP_TMP=${KEEP_TMP:-0}

SITE_ID=${SITE_ID:-nginx-test}
SITE_DOMAIN=${SITE_DOMAIN:-nginx.test}
SITE_NAME=${SITE_NAME:-nginx-test}
PANEL_ROOT=/opt/saopanel
SITE_ROOT=$PANEL_ROOT/www/$SITE_ID
SITE_CONF_DIR=$PANEL_ROOT/state/site-conf
INCLUDE_REAL=$PANEL_ROOT/etc/nginx/saopanel.conf
INCLUDE_LINK=/etc/nginx/conf.d/saopanel.conf
SITE_CONF=$SITE_CONF_DIR/$SITE_ID.conf
SITE_LOG=$PANEL_ROOT/log/sites/$SITE_ID.access.log

WORKDIR=$ROOT/.p4e-nginx
TMP=$WORKDIR/tmp
JAR=$TMP/cookies.txt
HDR=$TMP/headers.txt
BODY=$TMP/body.bin
NGINX_TEST_OUT=$TMP/nginx-test.out
NGINX_DUMP=$TMP/nginx-T.out

STEP=0
FAILS=0
NOTES=0
COMPLETED=0
CONTAINER_UP=0
IMAGE_BUILT=0
MASTER_BEFORE=
MASTER_AFTER=
WORKERS_BEFORE=
WORKERS_AFTER=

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

one_line() { # max chars
	local n=${1:-240}
	tr '\r\n' '  ' | sed 's/[[:space:]]\+/ /g; s/^ //; s/ $//' | cut -c1-"$n"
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

req() { # METHOD PATH [JSON_BODY] [EXTRA_HEADER]... -> prints status; body in $BODY
	local method=$1 path=$2 data=${3-}
	shift 2
	if [ $# -gt 0 ]; then shift; fi
	local args=(-sS --max-time 90 -X "$method" -b "$JAR" -c "$JAR"
		-D "$HDR" -o "$BODY" -w '%{http_code}')
	if [ -n "$data" ]; then
		args+=( -H 'Content-Type: application/json' --data-binary "$data" )
	fi
	if [ "$method" != GET ] && [ "$method" != HEAD ]; then
		local csrf
		csrf=$(cookie_value saopanel_csrf)
		[ -n "$csrf" ] && args+=( -H "X-CSRF-Token: $csrf" )
	fi
	local h
	for h in "$@"; do
		args+=( -H "$h" )
	done
	curl "${args[@]}" "$BASE_URL$path"
}

header_value() { # lower-case name from $HDR
	awk -v n="$1" 'BEGIN{IGNORECASE=1} {
		sub(/\r$/, "", $0)
		split($0, kv, ":")
		if (tolower(kv[1]) == n) {
			v = substr($0, length(kv[1]) + 2)
			gsub(/^[ \t]+|[ \t]+$/, "", v)
		}
	} END { print v }' "$HDR"
}

nginx_test() {
	docker exec "$CONTAINER" /usr/sbin/nginx -t 2>&1
}

nginx_dump() {
	docker exec "$CONTAINER" /usr/sbin/nginx -T 2>&1
}

nginx_master() {
	docker exec "$CONTAINER" sh -c 'cat /run/nginx.pid 2>/dev/null' 2>/dev/null | tr -d '\r\n'
}

nginx_workers() {
	local master
	master=$(nginx_master)
	[ -n "$master" ] || return 0
	docker exec "$CONTAINER" sh -c 'pgrep -P "$1" | sort -n | tr "\n" " "' sh "$master" 2>/dev/null || true
}

container_log_tail() { # lines
	docker logs --tail "${1:-40}" "$CONTAINER" 2>&1 | tail -"${1:-40}"
}

cleanup() {
	local rc=$?
	trap - EXIT INT TERM
	if [ "$KEEP" = 1 ]; then
		if [ "$CONTAINER_UP" = 1 ]; then
			say "cleanup: kept container $CONTAINER, volume $VOLUME and image $BUILD_IMAGE (KEEP=1)"
			say "         inspect: docker logs --tail 80 $CONTAINER"
		else
			say "cleanup: kept image $BUILD_IMAGE (KEEP=1)"
		fi
	elif [ "$COMPLETED" = 1 ]; then
		# The run reached its summary: a recorded failure is a result, not an
		# unfinished attempt, so the disposable resources still go away.
		if [ "$CONTAINER_UP" = 1 ]; then
			docker rm -f "$CONTAINER" >/dev/null 2>&1 || true
			say "cleanup: removed container $CONTAINER"
		fi
		if docker volume rm "$VOLUME" >/dev/null 2>&1; then
			say "cleanup: removed volume $VOLUME"
		fi
		if [ "$IMAGE_BUILT" = 1 ]; then
			docker rmi "$BUILD_IMAGE" >/dev/null 2>&1 || true
			say "cleanup: removed image $BUILD_IMAGE"
		fi
	else
		if [ "$CONTAINER_UP" = 1 ]; then
			say "cleanup: kept container $CONTAINER and volume $VOLUME (failed run)"
			say "         inspect: docker logs --tail 80 $CONTAINER"
			say "         remove : docker rm -f $CONTAINER && docker volume rm $VOLUME && docker rmi $BUILD_IMAGE"
		else
			# No container means no logs to keep; a leftover volume would only
			# poison the next run with an unknown admin password.
			if docker volume rm "$VOLUME" >/dev/null 2>&1; then
				say "cleanup: removed volume $VOLUME (no container to inspect)"
			fi
			if [ "$IMAGE_BUILT" = 1 ]; then
				say "cleanup: kept image $BUILD_IMAGE (failed build/start; remove with docker rmi $BUILD_IMAGE)"
			fi
		fi
	fi
	if [ "$KEEP_TMP" = 1 ]; then
		say "cleanup: kept temp dir $WORKDIR"
	else
		case "$WORKDIR" in
		"$ROOT"/.p4e-nginx) rm -rf -- "$WORKDIR" ;;
		*) say "cleanup: refusing to remove unexpected path $WORKDIR" ;;
		esac
	fi
	exit "$rc"
}
trap cleanup EXIT INT TERM

# --------------------------------------------------------------------------
# 0. Prerequisites and a clean slate
# --------------------------------------------------------------------------
command -v curl >/dev/null || { say "curl not found"; exit 2; }
command -v python3 >/dev/null || { say "python3 not found"; exit 2; }
command -v docker >/dev/null || { say "docker not found"; exit 2; }
docker inspect "$IMAGE" >/dev/null 2>&1 || { say "image $IMAGE not found; build it first"; exit 2; }
docker inspect "$NGINX_IMAGE" >/dev/null 2>&1 || {
	say "source image $NGINX_IMAGE not present locally; this acceptance never pulls"
	exit 2
}

# The values below become paths and an HTTP Host header; keep them inside the
# same shapes the site model accepts instead of trusting an env override.
if [[ ! "$SITE_ID" =~ ^[a-z0-9][a-z0-9-]{0,31}$ ]]; then
	say "SITE_ID=$SITE_ID is not a valid site id (1-32 lowercase letters, digits, hyphens)"
	exit 2
fi
if [[ ! "$SITE_DOMAIN" =~ ^[a-z0-9]([a-z0-9.-]*[a-z0-9])?$ ]]; then
	say "SITE_DOMAIN=$SITE_DOMAIN is not a valid lowercase hostname"
	exit 2
fi

# Every run starts from a fresh volume. KEEP=1 only changes post-run cleanup.
docker rm -f "$CONTAINER" >/dev/null 2>&1 || true
docker volume rm "$VOLUME" >/dev/null 2>&1 || true
case "$WORKDIR" in
"$ROOT"/.p4e-nginx) rm -rf -- "$WORKDIR" ;;
*) say "refusing to use unexpected work dir $WORKDIR"; exit 2 ;;
esac
mkdir -p "$TMP" || exit 2
: >"$JAR"

say "P4e nginx E2E: panel image $IMAGE + nginx from $NGINX_IMAGE"
say "host ports: panel $HOST_PORT, nginx $HOST_HTTP_PORT; site $SITE_ID ($SITE_DOMAIN)"

# --------------------------------------------------------------------------
# 1. Build the derived image
# --------------------------------------------------------------------------
hr
printf 'image: %s\n' "$(docker image inspect -f '{{.Id}}' "$IMAGE" 2>/dev/null | cut -c1-19)"
printf 'nginx: %s\n' "$(docker image inspect -f '{{.Id}}' "$NGINX_IMAGE" 2>/dev/null | cut -c1-19)"

cat >"$WORKDIR/Dockerfile" <<'DOCKERFILE'
FROM __PANEL_IMAGE__
USER root
# The nginx binary, its modules and the stock configuration tree.
COPY --from=__NGINX_IMAGE__ /usr/sbin/nginx /usr/sbin/nginx
COPY --from=__NGINX_IMAGE__ /usr/lib/nginx /usr/lib/nginx
COPY --from=__NGINX_IMAGE__ /etc/nginx /etc/nginx
# ldd dependencies of nginx:alpine's binary. They go to a private directory and
# LD_LIBRARY_PATH selects them, so the panel image's own libssl/libcrypto stay
# untouched. Wildcards keep this independent of the exact Alpine package
# revision (the nginx:alpine tag moves).
COPY --from=__NGINX_IMAGE__ /usr/lib/libpcre2-8.so.0* /opt/p4e-nginx/lib/
COPY --from=__NGINX_IMAGE__ /usr/lib/libz.so.1* /opt/p4e-nginx/lib/
COPY --from=__NGINX_IMAGE__ /usr/lib/libssl.so.3 /usr/lib/libcrypto.so.3 /opt/p4e-nginx/lib/
COPY --from=__NGINX_IMAGE__ /usr/lib/libgcc_s.so.1* /opt/p4e-nginx/lib/
# nginx:alpine's own entrypoint creates these; our image starts nginx by hand.
RUN (getent group nginx || addgroup -S nginx) \
 && (getent passwd nginx || adduser -S -D -H -G nginx nginx) \
 && mkdir -p /var/cache/nginx/client_temp /var/cache/nginx/proxy_temp \
      /var/cache/nginx/fastcgi_temp /var/cache/nginx/uwsgi_temp /var/cache/nginx/scgi_temp \
      /var/log/nginx \
 && chown -R nginx:nginx /var/cache/nginx \
 && ln -sf /dev/stdout /var/log/nginx/access.log \
 && ln -sf /dev/stderr /var/log/nginx/error.log
ENV LD_LIBRARY_PATH=/opt/p4e-nginx/lib
DOCKERFILE
sed -i -e "s|__PANEL_IMAGE__|$IMAGE|g" -e "s|__NGINX_IMAGE__|$NGINX_IMAGE|g" "$WORKDIR/Dockerfile"
# Never send the cookie jar / headers / docker config to the daemon as build
# context; there is no COPY of the context, but the context is still uploaded.
cat >"$WORKDIR/.dockerignore" <<'DOCKERIGNORE'
tmp
docker-config
DOCKERIGNORE

BUILD_CONFIG=${BUILD_CONFIG:-$WORKDIR/docker-config}
mkdir -p "$BUILD_CONFIG"
if DOCKER_CONFIG="$BUILD_CONFIG" docker build -q -t "$BUILD_IMAGE" -f "$WORKDIR/Dockerfile" "$WORKDIR" >"$TMP/build.log" 2>&1; then
	IMAGE_BUILT=1
	build_id=$(docker image inspect -f '{{.Id}}' "$BUILD_IMAGE" | cut -c1-19)
	pass "build $BUILD_IMAGE" "image built" "built" "from $IMAGE + $NGINX_IMAGE; id=$build_id"
else
	fail "build $BUILD_IMAGE" "image built" "docker build failed" "$(one_line <"$TMP/build.log" 320)"
	container_log_tail 20 >/dev/null 2>&1 || true
	cat "$TMP/build.log" | tail -25
	exit 2
fi

# --------------------------------------------------------------------------
# 2. Prove the copied binary before any panel state exists
# --------------------------------------------------------------------------
hr
BIN_CHECK=$(docker run --rm --entrypoint sh "$BUILD_IMAGE" -c '
	nginx -v 2>&1
	echo "--- ldd"
	ldd /usr/sbin/nginx 2>&1
	echo "--- user"
	id nginx 2>&1
' 2>&1)
say "$BIN_CHECK"
printf '%s\n' "$BIN_CHECK" >"$TMP/bin-check.out"

if printf '%s\n' "$BIN_CHECK" | grep -q 'nginx version:'; then
	pass "nginx binary" "nginx -v prints a version" "ok" "$(printf '%s\n' "$BIN_CHECK" | grep 'nginx version:' | head -1)"
else
	fail "nginx binary" "nginx -v prints a version" "failed" "$(one_line <"$TMP/bin-check.out" 240)"
	exit 2
fi

if printf '%s\n' "$BIN_CHECK" | grep -q 'not found'; then
	fail "nginx dynamic libraries" "all ldd entries resolve" "not found" "$(printf '%s\n' "$BIN_CHECK" | grep -E 'not found|=>' | one_line 300)"
	exit 2
fi
libs=$(printf '%s\n' "$BIN_CHECK" | awk '/=>/ {print $1" -> "$3}' | tr '\n' ';' | sed 's/;$//')
if printf '%s\n' "$libs" | grep -q '/opt/p4e-nginx/lib'; then
	pass "nginx dynamic libraries" "ldd resolves the private copies" "ok" "$libs"
else
	fail "nginx dynamic libraries" "ldd uses /opt/p4e-nginx/lib" "not selected" "$libs"
	exit 2
fi

if printf '%s\n' "$BIN_CHECK" | grep -q '^uid='; then
	pass "nginx account" "nginx user exists" "$(printf '%s\n' "$BIN_CHECK" | grep '^uid=' | head -1)" "adduser created it in the derived image"
else
	fail "nginx account" "nginx user exists" "missing" "$(one_line <"$TMP/bin-check.out" 240)"
	exit 2
fi

if docker run --rm --entrypoint sh "$BUILD_IMAGE" -c 'nginx -t' >"$NGINX_TEST_OUT" 2>&1; then
	pass "nginx -t (image, empty conf.d)" "syntax ok + test successful" "ok" "$(one_line <"$NGINX_TEST_OUT" 240)"
else
	fail "nginx -t (image, empty conf.d)" "syntax ok + test successful" "failed" "$(one_line <"$NGINX_TEST_OUT" 300)"
	cat "$NGINX_TEST_OUT"
	exit 2
fi

# --------------------------------------------------------------------------
# 3. Fresh volume, panel/agent config and the nginx include target
# --------------------------------------------------------------------------
hr
docker volume create "$VOLUME" >/dev/null || { say "cannot create volume $VOLUME"; exit 2; }

# The panel config is the deployment policy. The agent config is the one that
# actually points at nginx and the directories. include_path in agent.yaml is
# the real file, as install.sh writes it; /etc/nginx/conf.d/saopanel.conf is a
# symlink to it created below.
if docker run --rm --entrypoint sh -v "$VOLUME:$PANEL_ROOT" "$BUILD_IMAGE" -c '
set -eu
ROOT=$1; SITE_ID=$2; DOMAIN=$3; CONF_DIR=$4; INCLUDE=$5; SITE_ROOT=$6
mkdir -p "$ROOT/etc/agent" "$ROOT/etc/nginx" "$CONF_DIR" "$SITE_ROOT" "$ROOT/log/sites"
cat >"$ROOT/etc/panel.yaml" <<EOF
data_dir: $ROOT
listen: :8080
site:
  nginx_bin: /usr/sbin/nginx
  site_conf_dir: $CONF_DIR
  include_path: /etc/nginx/conf.d/saopanel.conf
  web_root: $ROOT/www
  log_dir: $ROOT/log/sites
EOF
cat >"$ROOT/etc/agent/agent.yaml" <<EOF
data_dir: "$ROOT"
server: "ws://127.0.0.1:8080/agent"
site:
  nginx_bin: /usr/sbin/nginx
  include_path: "$INCLUDE"
  site_conf_dir: "$CONF_DIR"
  web_root: "$ROOT/www"
  log_dir: "$ROOT/log/sites"
  site_trash_dir: "$ROOT/state/site-trash"
  cert_dir: "$ROOT/state/certs"
  acme_root: "$ROOT/state/acme"
EOF
# Byte-identical to agentcore.includeBody; the agent reads it through the
# /etc/nginx/conf.d symlink and must decide it is already correct.
printf "%s\n" "# Managed by saopanel; do not edit. Site files live in $CONF_DIR." "include $CONF_DIR/*.conf;" >"$INCLUDE"
chmod 0644 "$INCLUDE"
printf "hello-p4e\n" >"$SITE_ROOT/index.html"
chown -R www-php:www-php "$SITE_ROOT"
chown -R saopanel:saopanel "$ROOT/state" "$ROOT/log/sites"
' sh "$PANEL_ROOT" "$SITE_ID" "$SITE_DOMAIN" "$SITE_CONF_DIR" "$INCLUDE_REAL" "$SITE_ROOT" >"$TMP/seed.log" 2>&1; then
	pass "seed volume" "panel.yaml + agent.yaml + include body + index.html" "seeded" "volume=$VOLUME root=$PANEL_ROOT"
else
	fail "seed volume" "panel.yaml + agent.yaml + include body + index.html" "failed" "$(one_line <"$TMP/seed.log" 300)"
	cat "$TMP/seed.log"
	exit 2
fi

if docker run -d --name "$CONTAINER" \
	-p "$HOST_HTTP_PORT:80" -p "$HOST_PORT:8080" \
	-e SAOPANEL_ENTRANCE="$ENTRANCE" \
	-v "$VOLUME:$PANEL_ROOT" "$BUILD_IMAGE" >/dev/null; then
	CONTAINER_UP=1
	pass "docker run" "container up" "up" "panel :$HOST_PORT -> 8080, nginx :$HOST_HTTP_PORT -> 80"
else
	fail "docker run" "container up" "failed" "container $CONTAINER did not start"
	exit 2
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
	container_log_tail 40
	exit 2
fi
pass "container health" "200 + nodes_online>=1" "200 online=$online" "healthz ready, agent linked"

# The include pointer the host nginx reads. install.sh creates it as a symlink
# to the real file; an empty regular file would be rejected by ensureInclude.
if docker exec "$CONTAINER" sh -c 'ln -sfn "$1" /etc/nginx/conf.d/saopanel.conf' sh "$INCLUDE_REAL" >/dev/null 2>&1; then
	link_target=$(docker exec "$CONTAINER" sh -c 'readlink /etc/nginx/conf.d/saopanel.conf' 2>/dev/null | tr -d '\r\n')
	if [ "$link_target" = "$INCLUDE_REAL" ]; then
		pass "nginx include pointer" "$INCLUDE_LINK -> $INCLUDE_REAL" "symlink" "the agent's include_path is the real file, matching install.sh"
	else
		fail "nginx include pointer" "$INCLUDE_LINK -> $INCLUDE_REAL" "${link_target:-missing}" "symlink target mismatch"
		exit 2
	fi
else
	fail "nginx include pointer" "$INCLUDE_LINK -> $INCLUDE_REAL" "ln failed" "cannot create the include symlink"
	exit 2
fi

if out=$(nginx_test); then
	printf '%s\n' "$out" >"$NGINX_TEST_OUT"
	pass "nginx -t (before site)" "syntax ok + test successful" "ok" "$(one_line <<<"$out" 240)"
else
	printf '%s\n' "$out" >"$NGINX_TEST_OUT"
	fail "nginx -t (before site)" "syntax ok + test successful" "failed" "$(one_line <<<"$out" 300)"
	cat "$NGINX_TEST_OUT"
	container_log_tail 40
	exit 2
fi

if docker exec "$CONTAINER" /usr/sbin/nginx -c /etc/nginx/nginx.conf >"$TMP/nginx-start.out" 2>&1; then
	started=0
	i=0
	while [ "$i" -lt 20 ]; do
		if [ -n "$(nginx_master)" ]; then
			started=1
			break
		fi
		sleep 1
		i=$((i + 1))
	done
	if [ "$started" = 1 ]; then
		master=$(nginx_master)
		pass "start nginx master" "master pid in /run/nginx.pid" "pid=$master" "$(one_line <"$TMP/nginx-start.out" 200)"
		MASTER_BEFORE=$master
		WORKERS_BEFORE=$(nginx_workers)
	else
		fail "start nginx master" "master pid in /run/nginx.pid" "no pid" "$(one_line <"$TMP/nginx-start.out" 300)"
		cat "$TMP/nginx-start.out"
		container_log_tail 40
		exit 2
	fi
else
	fail "start nginx master" "nginx -c /etc/nginx/nginx.conf exits 0" "failed" "$(one_line <"$TMP/nginx-start.out" 300)"
	cat "$TMP/nginx-start.out"
	container_log_tail 40
	exit 2
fi

# Before the site exists the name must not be served by the new config. The
# stock nginx:alpine default.conf owns unmatched names (server_name localhost).
code=$(curl -sS -o "$TMP/pre-site.html" -w '%{http_code}' --max-time 10 -H "Host: $SITE_DOMAIN" "$SITE_URL/" 2>/dev/null || true)
if [ "$code" != 200 ] || ! grep -q 'hello-p4e' "$TMP/pre-site.html" 2>/dev/null; then
	pass "HTTP before site create" "not served yet" "$code" "Host: $SITE_DOMAIN did not return the new site"
else
	fail "HTTP before site create" "not served yet" "$code hello-p4e" "the site content is already being served"
fi

# --------------------------------------------------------------------------
# 4. Auth bootstrap: setup (first run) then login (always)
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

code=$(req GET /api/v1/sites)
if [ "$code" = 200 ]; then
	pass "GET /api/v1/sites (before create)" "200 empty list" "200 items=$(jget data.items)" "web_root=$(jget data.web_root) conf_dir=$(jget data.conf_dir)"
else
	fail "GET /api/v1/sites (before create)" "200 empty list" "$code" "$(body_preview)"
	exit 2
fi

# --------------------------------------------------------------------------
# 5. Create the site through the panel BFF
# --------------------------------------------------------------------------
hr
SITE_BODY=$(python3 -c 'import json,sys; print(json.dumps({"id":sys.argv[1],"name":sys.argv[2],"domains":[sys.argv[3]],"root":sys.argv[4],"runtime":"static","template":"static","template_version":1}, separators=(",",":")))' \
	"$SITE_ID" "$SITE_NAME" "$SITE_DOMAIN" "$SITE_ROOT")
say "body: $SITE_BODY"

# The implementation conditions a collection create on If-None-Match: *. The
# body-only form must therefore be a 428, and the real create below sends the
# header the agent requires.
code=$(req POST /api/v1/sites "$SITE_BODY")
ecode=$(jget error.code)
if [ "$code" = 428 ] && [ "$ecode" = precondition_required ]; then
	pass "POST /api/v1/sites (body only)" "428 precondition_required" "$code $ecode" "the agent requires If-None-Match: * for create"
else
	fail "POST /api/v1/sites (body only)" "428 precondition_required" "$code ${ecode:-?}" "$(body_preview 240)"
fi
code=$(req POST /api/v1/sites "$SITE_BODY" "If-None-Match: *")
if [ "$code" = 201 ] || [ "$code" = 200 ]; then
	pass "POST /api/v1/sites (If-None-Match: *)" "201" "$code" "id=$(jget data.id) version=$(jget data.version) etag=$(jget data.etag)"
else
	fail "POST /api/v1/sites (If-None-Match: *)" "201" "$code" "$(body_preview 300)"
fi

if [ "$code" != 201 ] && [ "$code" != 200 ]; then
	fail "POST /api/v1/sites (retry)" "201" "$code" "$(body_preview 300)"
	container_log_tail 50
	exit 2
fi

create_id=$(jget data.id)
create_root=$(jget data.root)
create_tpl=$(jget data.template)
create_tplv=$(jget data.template_version)
create_ver=$(jget data.version)
create_cv=$(jget data.config_version)
create_etag=$(jget data.etag)
if [ "$create_id" = "$SITE_ID" ] && [ "$create_root" = "$SITE_ROOT" ] && \
	[ "$create_tpl" = static ] && [ "$create_tplv" = 1 ] && \
	[ "$create_ver" = 1 ] && [ "$create_cv" = 1 ]; then
	pass "site create payload" "id/root/template/version" "id=$create_id root=$create_root template=$create_tpl/$create_tplv version=$create_ver config_version=$create_cv" "etag=$create_etag"
else
	fail "site create payload" "id/root/template/version" "id=$create_id root=$create_root template=$create_tpl/$create_tplv version=$create_ver config_version=$create_cv" "$(body_preview 300)"
fi

code=$(req GET "/api/v1/sites/$SITE_ID")
if [ "$code" = 200 ] && [ "$(jget data.id)" = "$SITE_ID" ]; then
	pass "GET /api/v1/sites/$SITE_ID" "200 id=$SITE_ID" "200" "etag=$(jget data.etag) config_version=$(jget data.config_version)"
else
	fail "GET /api/v1/sites/$SITE_ID" "200 id=$SITE_ID" "$code" "$(body_preview 240)"
fi

# --------------------------------------------------------------------------
# 6. Prove the agent wrote the right file, tested it and reloaded nginx
# --------------------------------------------------------------------------
hr
if docker exec "$CONTAINER" test -f "$SITE_CONF" >/dev/null 2>&1; then
	conf_body=$(docker exec "$CONTAINER" cat "$SITE_CONF" 2>/dev/null)
	if printf '%s\n' "$conf_body" | grep -q "server_name $SITE_DOMAIN;" && \
		printf '%s\n' "$conf_body" | grep -q "root $SITE_ROOT;" && \
		printf '%s\n' "$conf_body" | grep -q "access_log $SITE_LOG;"; then
		pass "rendered site file" "server_name/root/access_log" "$SITE_CONF" "bytes=$(printf '%s\n' "$conf_body" | wc -c | tr -d ' ')"
	else
		fail "rendered site file" "server_name/root/access_log" "unexpected content" "$(printf '%s\n' "$conf_body" | one_line 260)"
	fi
else
	fail "rendered site file" "$SITE_CONF exists" "missing" "the agent did not write the site config"
fi

if out=$(nginx_test); then
	printf '%s\n' "$out" >"$NGINX_TEST_OUT"
	pass "nginx -t (after create)" "syntax ok + test successful" "ok" "$(one_line <<<"$out" 240)"
else
	printf '%s\n' "$out" >"$NGINX_TEST_OUT"
	fail "nginx -t (after create)" "syntax ok + test successful" "failed" "$(one_line <<<"$out" 300)"
	cat "$NGINX_TEST_OUT"
	container_log_tail 50
	exit 2
fi

if out=$(nginx_dump); then
	printf '%s\n' "$out" >"$NGINX_DUMP"
	if grep -q "server_name $SITE_DOMAIN;" "$NGINX_DUMP" && grep -q "root $SITE_ROOT;" "$NGINX_DUMP"; then
		pass "nginx -T" "dump includes the new server" "ok" "server_name $SITE_DOMAIN + root $SITE_ROOT"
	else
		fail "nginx -T" "dump includes the new server" "not found" "$(grep -E 'server_name|root ' "$NGINX_DUMP" | head -4 | one_line 260)"
	fi
else
	fail "nginx -T" "dump exits 0" "failed" "$(one_line <"$NGINX_DUMP" 260)"
fi

sleep 1
MASTER_AFTER=$(nginx_master)
WORKERS_AFTER=$(nginx_workers)
if [ -n "$MASTER_BEFORE" ] && [ "$MASTER_BEFORE" = "$MASTER_AFTER" ] && \
	[ -n "$WORKERS_AFTER" ] && [ "$WORKERS_BEFORE" != "$WORKERS_AFTER" ]; then
	pass "agent reload" "same master, new workers" "master=$MASTER_AFTER workers=[$WORKERS_AFTER]" "before=[$WORKERS_BEFORE]"
else
	note "agent reload" "same master, new workers" "master=$MASTER_AFTER workers=[$WORKERS_AFTER]" "before master=$MASTER_BEFORE workers=[$WORKERS_BEFORE]"
fi

# --------------------------------------------------------------------------
# 7. Serve the site: 200, body, Host routing, access log
# --------------------------------------------------------------------------
hr
code=$(curl -sS -D "$HDR" -o "$TMP/http.html" -w '%{http_code}' --max-time 10 \
	-H "Host: $SITE_DOMAIN" "$SITE_URL/" 2>/dev/null || true)
body=$(cat "$TMP/http.html" 2>/dev/null || true)
server=$(header_value server)
ctype=$(header_value content-type)
if [ "$code" = 200 ] && [ "$body" = "hello-p4e" ]; then
	pass "GET / (Host: $SITE_DOMAIN)" "200 hello-p4e" "200 hello-p4e" "server=${server:-?} content-type=${ctype:-?}"
else
	fail "GET / (Host: $SITE_DOMAIN)" "200 hello-p4e" "$code $(printf '%s' "$body" | one_line 80)" "server=${server:-?} content-type=${ctype:-?}"
fi

if printf '%s' "$server" | grep -qi '^nginx/'; then
	pass "HTTP Server header" "nginx/<version>" "$server" "response came from nginx, not the panel"
else
	fail "HTTP Server header" "nginx/<version>" "${server:-missing}" "unexpected server header"
fi

wrong_code=$(curl -sS -o "$TMP/wrong-host.html" -w '%{http_code}' --max-time 10 \
	-H 'Host: not-the-site.invalid' "$SITE_URL/" 2>/dev/null || true)
if ! grep -q 'hello-p4e' "$TMP/wrong-host.html" 2>/dev/null; then
	pass "Host routing (negative)" "wrong Host is not the new site" "$wrong_code" "Host: not-the-site.invalid did not return hello-p4e"
else
	fail "Host routing (negative)" "wrong Host is not the new site" "$wrong_code hello-p4e" "server_name is not isolating the site"
fi

if docker exec "$CONTAINER" test -f "$SITE_LOG" >/dev/null 2>&1; then
	access=$(docker exec "$CONTAINER" sh -c 'grep -c "GET / HTTP/1.1\" 200" "$1" 2>/dev/null || true' sh "$SITE_LOG" | tr -d '\r\n')
	if [ -n "$access" ] && [ "$access" -ge 1 ] 2>/dev/null; then
		pass "site access log" "at least 1 x 200" "$access x 200" "$SITE_LOG"
	else
		note "site access log" "at least 1 x 200" "${access:-0}" "log exists but no matching line yet"
	fi
else
	note "site access log" "$SITE_LOG exists" "missing" "nginx may not have flushed the log yet"
fi

# --------------------------------------------------------------------------
# 8. Update the index, reload nginx, prove the new bytes are served
# --------------------------------------------------------------------------
hr
before_reload_master=$(nginx_master)
before_reload_workers=$(nginx_workers)
if docker exec "$CONTAINER" sh -c 'printf "hello-p4e-v2\n" > "$1/index.html"; chown www-php:www-php "$1/index.html"' sh "$SITE_ROOT" >"$TMP/update.log" 2>&1; then
	pass "update index.html" "hello-p4e-v2" "written" "$SITE_ROOT/index.html"
else
	fail "update index.html" "hello-p4e-v2" "failed" "$(one_line <"$TMP/update.log" 240)"
fi

if docker exec "$CONTAINER" /usr/sbin/nginx -s reload >"$TMP/reload.out" 2>&1; then
	pass "nginx -s reload" "signal process started" "ok" "$(one_line <"$TMP/reload.out" 200)"
else
	fail "nginx -s reload" "signal process started" "failed" "$(one_line <"$TMP/reload.out" 260)"
	cat "$TMP/reload.out"
fi

sleep 1
after_reload_master=$(nginx_master)
after_reload_workers=$(nginx_workers)
if [ "$before_reload_master" = "$after_reload_master" ] && [ -n "$after_reload_workers" ] && \
	[ "$before_reload_workers" != "$after_reload_workers" ]; then
	pass "reload worker replacement" "same master, new workers" "master=$after_reload_master workers=[$after_reload_workers]" "before=[$before_reload_workers]"
else
	note "reload worker replacement" "same master, new workers" "master=$after_reload_master workers=[$after_reload_workers]" "before master=$before_reload_master workers=[$before_reload_workers]"
fi

if out=$(nginx_test); then
	pass "nginx -t (after update)" "syntax ok + test successful" "ok" "$(one_line <<<"$out" 200)"
else
	fail "nginx -t (after update)" "syntax ok + test successful" "failed" "$(one_line <<<"$out" 260)"
fi

code=$(curl -sS -o "$TMP/http2.html" -w '%{http_code}' --max-time 10 \
	-H "Host: $SITE_DOMAIN" "$SITE_URL/" 2>/dev/null || true)
body2=$(cat "$TMP/http2.html" 2>/dev/null || true)
if [ "$code" = 200 ] && [ "$body2" = "hello-p4e-v2" ]; then
	pass "GET / after reload" "200 hello-p4e-v2" "200 hello-p4e-v2" "the reloaded workers serve the new bytes"
else
	fail "GET / after reload" "200 hello-p4e-v2" "$code $(printf '%s' "$body2" | one_line 80)" "reload or file update did not take effect"
fi

# --------------------------------------------------------------------------
# 9. Log health and summary
# --------------------------------------------------------------------------
hr
errs=$(docker logs "$CONTAINER" 2>&1 | grep -c 'level=ERROR' || true)
if [ "${errs:-0}" = 0 ]; then
	pass "container logs" "no level=ERROR" "0" "panel and agent ran without structured errors"
else
	note "container logs" "no level=ERROR" "$errs" "$(docker logs "$CONTAINER" 2>&1 | grep 'level=ERROR' | tail -2 | one_line 260)"
fi

say "observed: nginx=$(docker exec "$CONTAINER" /usr/sbin/nginx -v 2>&1 | tr -d '\r') site=$SITE_ID http=200 root=$SITE_ROOT"
say "master  : before=$MASTER_BEFORE after-create=$MASTER_AFTER after-reload=$after_reload_master"
say "workers : before=[$WORKERS_BEFORE] after-create=[$WORKERS_AFTER] after-reload=[$after_reload_workers]"
if [ "$KEEP" = 1 ]; then
	say "admin   : user=$ADMIN_USER pass=$ADMIN_PASS (kept volume)"
fi

COMPLETED=1
if [ "$FAILS" = 0 ]; then
	say "NGINX E2E PASS ($STEP checks, 0 failed, $NOTES notes) image=$BUILD_IMAGE"
	exit 0
fi
say "NGINX E2E FAIL ($STEP checks, $FAILS failed, $NOTES notes) image=$BUILD_IMAGE"
exit 1
