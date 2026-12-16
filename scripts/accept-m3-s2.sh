#!/usr/bin/env bash
# HISTORICAL (P7-6, 2026-12): the panel-side /api/jobs queue and the domain
# modules (site, appstore, cron, file, database, redis, system, logs) were
# deleted; their old routes now answer 404 and there is no panel job to poll.
# This file records what was actually run at the time. It must not be re-run
# against a current panel; live acceptance lives in scripts/accept-p6-*.sh.
# NOTE (path-model, 2026-11): this script was written and run against the
# pre-single-root layout (/var/lib/saopanel + /www + /etc/saopanel). Before
# re-running it on a current panel, read docs/design/path-model.md and map:
#   /var/lib/saopanel           -> /opt/saopanel            (the root)
#   /var/lib/saopanel/saopanel.db -> /opt/saopanel/state/saopanel.db
#   /var/lib/saopanel/{site-conf,certs,acme,backups,snapshots,trash}
#                               -> /opt/saopanel/state/...
#   /www                        -> /opt/saopanel/www
#   /var/log/saopanel           -> /opt/saopanel/log
#   /etc/saopanel/config.yaml   -> /opt/saopanel/etc/panel.yaml
#   /usr/share/saopanel/apps    -> /opt/saopanel/share/manifests

#
# M3 S2 / T6 acceptance. Run this on the machine under test, after the panel
# has been installed, and against a disposable data dir and nginx prefix.
#
#   BASE_URL=http://127.0.0.1:8080 \
#   DATA_DIR=/var/lib/saopanel \
#   WEB_ROOT=/www \
#   NGINX_PREFIX=/var/lib/saopanel/apps/nginx/current \
#   PANEL_BIN=/usr/local/bin/saopanel \
#   AGENT_BIN=/usr/local/bin/saopanel-agent \
#   PANEL_PASSWORD='...' \
#   bash scripts/accept-m3-s2.sh
#
# The script deliberately uses HTTP, the real agent and the real nginx. It does
# not import a fake store or write a site config by hand (except the one broken
# neighbour used to prove rollback).
#
# Outputs go to t6-accept/ by default. The final evidence is copied into
# docs/evidence/M3-S2.md after a human reviews it.

set -u

BASE_URL=${BASE_URL:-http://127.0.0.1:8080}
BASE_URL=${BASE_URL%/}
DATA_DIR=${DATA_DIR:-/var/lib/saopanel}
WEB_ROOT=${WEB_ROOT:-/www}
NGINX_PREFIX=${NGINX_PREFIX:-/var/lib/saopanel/apps/nginx/current}
PANEL_BIN=${PANEL_BIN:-/usr/local/bin/saopanel}
AGENT_BIN=${AGENT_BIN:-/usr/local/bin/saopanel-agent}
PANEL_CONFIG=${PANEL_CONFIG:-/etc/saopanel/config.yaml}
PANEL_SERVICE=${PANEL_SERVICE:-saopanel}
AGENT_SERVICE=${AGENT_SERVICE:-saopanel-agent}
PANEL_USER=${PANEL_USER:-admin}
PANEL_PASSWORD=${PANEL_PASSWORD:-}
ENTRANCE_PATH=${ENTRANCE_PATH:-}
SITE_CONF_DIR=${SITE_CONF_DIR:-$DATA_DIR/site-conf}
NGINX_APP_ID=${NGINX_APP_ID:-nginx}
NGINX_APP_VERSION=${NGINX_APP_VERSION:-1.31.9-sao-r2}
UPSTREAM=${UPSTREAM:-}
OUTPUT_DIR=${OUTPUT_DIR:-t6-accept}
HTTP_TIMEOUT=${HTTP_TIMEOUT:-30}
JOB_TIMEOUT=${JOB_TIMEOUT:-900}
APP_TIMEOUT=${APP_TIMEOUT:-900}
LIST_MAX_MS=${LIST_MAX_MS:-5000}
RSS_DELTA_MAX_KB=${RSS_DELTA_MAX_KB:-5120}
RSS_SETTLE_SEC=${RSS_SETTLE_SEC:-5}
BULK_SITES=${BULK_SITES:-20}
BULK_VERSIONS=${BULK_VERSIONS:-20}
SKIP_BULK=${SKIP_BULK:-0}
SKIP_RESTART=${SKIP_RESTART:-0}
PANEL_PID=${PANEL_PID:-}

DRY_RUN=0
while [ "$#" -gt 0 ]; do
	case "$1" in
	--help | -h)
		cat <<'EOF'
accept-m3-s2.sh — run the M3 S2/T6 acceptance against a live panel.

Required:
  BASE_URL=http://127.0.0.1:<port>  panel origin (no trailing slash)
  PANEL_PASSWORD=<password>        admin password, used for setup/login

Parameters:
  DATA_DIR=/var/lib/saopanel       panel/agent data root
  WEB_ROOT=/www                    site roots
  NGINX_PREFIX=/var/lib/saopanel/apps/nginx/current
  PANEL_BIN=/usr/local/bin/saopanel
  AGENT_BIN=/usr/local/bin/saopanel-agent
  SITE_CONF_DIR=$DATA_DIR/site-conf
  PANEL_CONFIG=/etc/saopanel/config.yaml
  PANEL_SERVICE=saopanel
  AGENT_SERVICE=saopanel-agent
  OUTPUT_DIR=t6-accept
  UPSTREAM=127.0.0.1:<panel-port>  proxy test upstream
  BULK_SITES=20 BULK_VERSIONS=20
  LIST_MAX_MS=5000 RSS_DELTA_MAX_KB=5120
  SKIP_BULK=0 SKIP_RESTART=0

Options:
  --dry-run       print the plan and readiness checks, change nothing
  --skip-bulk     skip the 20x20/RSS step (record it as unverified)
  --skip-restart  skip the panel restart/reconcile step
  --help          this text
EOF
		exit 0
		;;
	--dry-run) DRY_RUN=1 ;;
	--skip-bulk) SKIP_BULK=1 ;;
	--skip-restart) SKIP_RESTART=1 ;;
	*)
		echo "accept-m3-s2.sh: unknown option $1 (try --help)" >&2
		exit 2
		;;
	esac
	shift
done

RUN_ID=${RUN_ID:-$(date -u +%Y%m%d%H%M%S)}
STATIC_ID="t6-static-$RUN_ID"
PHP_ID="t6-php-$RUN_ID"
PROXY_ID="t6-proxy-$RUN_ID"
TRASH_ID="t6-trash-$RUN_ID"
BULK_PREFIX="t6b$RUN_ID"
JAR="$OUTPUT_DIR/admin.cookies"
HTTP_DIR="$OUTPUT_DIR/http"
RUN_LOG="$OUTPUT_DIR/accept.log"
FAILS=0
CHECKS=0
LAST_CODE=000
LAST_TIME=0
LAST_BODY=
BROKEN_CONF=

if [ -z "$UPSTREAM" ]; then
	PORT=$(printf '%s' "$BASE_URL" | sed -n 's#.*:\([0-9][0-9]*\)$#\1#p')
	UPSTREAM="127.0.0.1:${PORT:-8080}"
fi

log() {
	printf '%s\n' "$*"
	if [ -n "${RUN_LOG:-}" ] && [ -d "${OUTPUT_DIR:-}" ]; then
		printf '%s\n' "$*" >>"$RUN_LOG"
	fi
}

ok() {
	CHECKS=$((CHECKS + 1))
	log "OK   $*"
}

fail() {
	CHECKS=$((CHECKS + 1))
	FAILS=$((FAILS + 1))
	log "FAIL $*"
}

die() {
	fail "$*"
	log "accept-m3-s2: aborted"
	exit 1
}

need_cmd() {
	if command -v "$1" >/dev/null 2>&1; then
		return 0
	fi
	fail "required command missing: $1"
	return 1
}

ms_of() {
	awk -v t="$1" 'BEGIN { printf "%d", t * 1000 }'
}

sha_file() {
	sha256sum "$1" | awk '{print $1}'
}

tree_sha() {
	find "$1" -type f -exec sha256sum {} + 2>/dev/null | LC_ALL=C sort | sha256sum | awk '{print $1}'
}

json_str() {
	printf '%s' "$LAST_BODY" |
		grep -o "\"$1\":\"[^\"]*\"" |
		head -1 |
		cut -d'"' -f4
}

json_num() {
	printf '%s' "$LAST_BODY" |
		grep -o "\"$1\":[0-9][0-9]*" |
		head -1 |
		cut -d: -f2
}

job_id() {
	printf '%s' "$LAST_BODY" |
		grep -o '"job":{[^}]*}' |
		sed -n 's/.*"id":"\([^"]*\)".*/\1/p' |
		head -1
}

app_field() {
	local app=$1 key=$2
	printf '%s' "$LAST_BODY" |
		tr '{' '\n' |
		grep "\"id\":\"$app\"" |
		sed -n "s/.*\"$key\":\"\([^\"]*\)\".*/\1/p" |
		head -1
}

trash_id_for() {
	local site=$1
	printf '%s' "$LAST_BODY" |
		tr '{' '\n' |
		grep "\"site_id\":\"$site\"" |
		sed -n 's/.*"id":"\([^"]*\)".*/\1/p' |
		head -1
}

save_body() {
	local name=$1
	printf '%s\n' "$LAST_BODY" >"$HTTP_DIR/$name.json"
}

api() {
	local method=$1 path=$2 body=${3:-}
	local out meta
	out=$(mktemp)
	if [ -n "$body" ]; then
		meta=$(curl -sS --max-time "$HTTP_TIMEOUT" \
			-b "$JAR" -c "$JAR" \
			-H 'Content-Type: application/json' \
			-X "$method" --data-binary "$body" \
			-o "$out" -w '%{http_code} %{time_total}' "$BASE_URL$path" 2>/dev/null) || {
			LAST_CODE=000
			LAST_TIME=0
			LAST_BODY=
			rm -f "$out"
			return 1
		}
	else
		meta=$(curl -sS --max-time "$HTTP_TIMEOUT" \
			-b "$JAR" -c "$JAR" \
			-X "$method" -o "$out" -w '%{http_code} %{time_total}' \
			"$BASE_URL$path" 2>/dev/null) || {
			LAST_CODE=000
			LAST_TIME=0
			LAST_BODY=
			rm -f "$out"
			return 1
		}
	fi
	LAST_CODE=${meta%% *}
	LAST_TIME=${meta#* }
	LAST_BODY=$(cat "$out")
	rm -f "$out"
	return 0
}

expect_code() {
	local want=$1 label=$2
	if [ "$LAST_CODE" = "$want" ]; then
		ok "$label (HTTP $LAST_CODE)"
	else
		fail "$label (HTTP $LAST_CODE: $(printf '%s' "$LAST_BODY" | head -c 220))"
	fi
}

expect_contains() {
	local needle=$1 label=$2
	case "$LAST_BODY" in
	*"$needle"*) ok "$label" ;;
	*) fail "$label (response does not contain $needle: $(printf '%s' "$LAST_BODY" | head -c 220))" ;;
	esac
}

wait_health() {
	local limit=${1:-60} i=0 code
	while [ "$i" -lt "$limit" ]; do
		code=$(curl -sS --max-time 3 -o /dev/null -w '%{http_code}' "$BASE_URL/healthz" 2>/dev/null || true)
		if [ "$code" = 200 ]; then
			return 0
		fi
		sleep 1
		i=$((i + 1))
	done
	return 1
}

wait_job() {
	local id=$1 limit=${2:-$JOB_TIMEOUT} waited=0 status
	while [ "$waited" -lt "$limit" ]; do
		api GET "/api/jobs/$id"
		if [ "$LAST_CODE" != 200 ]; then
			printf 'http_%s' "$LAST_CODE"
			return 1
		fi
		status=$(json_str status)
		case "$status" in
		succeeded | failed | canceled)
			printf '%s' "$status"
			return 0
			;;
		esac
		sleep 2
		waited=$((waited + 2))
	done
	printf 'timeout'
	return 1
}

wait_app() {
	local app=$1 limit=${2:-$APP_TIMEOUT} waited=0 state
	while [ "$waited" -lt "$limit" ]; do
		api GET /api/appstore/apps
		state=$(app_field "$app" state)
		case "$state" in
		installing | removing | "") ;;
		*)
			printf '%s' "$state"
			return 0
			;;
		esac
		sleep 2
		waited=$((waited + 2))
	done
	printf 'timeout'
	return 1
}

config_entrance_path() {
	[ -f "$PANEL_CONFIG" ] || return 0
	awk '
		/^security:[[:space:]]*$/ { sec=1; next }
		sec && /^[^[:space:]]/ { sec=0 }
		sec && /^[[:space:]]+entrance:[[:space:]]*$/ { ent=1; next }
		ent && /^[[:space:]]+path:/ {
			sub(/^[^:]*:[[:space:]]*/, "")
			gsub(/["[:space:]\r]/, "")
			print
			exit
		}
	' "$PANEL_CONFIG"
}

login() {
	local page csrf path
	api GET /api/auth/session
	if [ "$LAST_CODE" = 200 ] && printf '%s' "$LAST_BODY" | grep -q '"authenticated":true'; then
		ok "session already authenticated"
		return 0
	fi
	if [ -z "$PANEL_PASSWORD" ]; then
		fail "PANEL_PASSWORD is required to set up or log in"
		return 1
	fi

	api POST /api/auth/setup \
		"{\"username\":\"$PANEL_USER\",\"password\":\"$PANEL_PASSWORD\"}"
	if [ "$LAST_CODE" = 200 ]; then
		ok "first-run administrator created"
		return 0
	fi

	api POST /api/auth/login \
		"{\"username\":\"$PANEL_USER\",\"password\":\"$PANEL_PASSWORD\"}"
	if [ "$LAST_CODE" = 200 ]; then
		ok "logged in through /api/auth/login"
		return 0
	fi

	path=$ENTRANCE_PATH
	if [ -z "$path" ]; then
		path=$(config_entrance_path)
	fi
	if [ -z "$path" ]; then
		fail "cannot authenticate: gate is on and ENTRANCE_PATH is empty"
		return 1
	fi
	page=$(curl -sS -b "$JAR" -c "$JAR" "$BASE_URL/$path" 2>/dev/null || true)
	csrf=$(printf '%s' "$page" | sed -n 's/.*name="csrf" value="\([^"]*\)".*/\1/p')
	if [ -z "$csrf" ]; then
		fail "entrance page did not return a CSRF token"
		return 1
	fi
	if printf '%s' "$page" | grep -q '首次使用'; then
		curl -sS -b "$JAR" -c "$JAR" -o /dev/null -X POST "$BASE_URL/$path" \
			--data-urlencode "csrf=$csrf" --data-urlencode 'next=/' \
			--data-urlencode "username=$PANEL_USER" \
			--data-urlencode "password=$PANEL_PASSWORD" \
			--data-urlencode "confirm=$PANEL_PASSWORD" || true
	else
		curl -sS -b "$JAR" -c "$JAR" -o /dev/null -X POST "$BASE_URL/$path" \
			--data-urlencode "csrf=$csrf" --data-urlencode 'next=/' \
			--data-urlencode "username=$PANEL_USER" \
			--data-urlencode "password=$PANEL_PASSWORD" || true
	fi
	api GET /api/auth/session
	if printf '%s' "$LAST_BODY" | grep -q '"authenticated":true'; then
		ok "logged in through the entrance form"
		return 0
	fi
	fail "login through the entrance form did not produce a session"
	return 1
}

site_body() {
	local id=$1 domain=$2 root=$3 runtime=$4 extra=${5:-}
	printf '{"id":"%s","name":"%s","domains":["%s"],"root":"%s","runtime":"%s","template":"%s","template_version":1%s}' \
		"$id" "$id" "$domain" "$root" "$runtime" "$runtime" "$extra"
}

create_site() {
	local id=$1 domain=$2 root=$3 runtime=$4 extra=${5:-}
	local body
	body=$(site_body "$id" "$domain" "$root" "$runtime" "$extra")
	api POST /api/site/sites "$body"
	expect_code 200 "create $id"
	save_body "create-$id"
	expect_contains '"nginx_state":"managed"' "$id is loaded by nginx"
	mkdir -p "$root"
	printf '%s\n' "$id" >"$root/index.html"
}

probe_site() {
	local id=$1
	api POST "/api/site/sites/$id/probe"
	expect_code 200 "probe $id"
	save_body "probe-$id"
}

list_sites() {
	api GET /api/site/sites
	expect_code 200 "site list"
	save_body list-sites
}

panel_pid() {
	if [ -n "$PANEL_PID" ]; then
		printf '%s' "$PANEL_PID"
		return 0
	fi
	systemctl show -p MainPID --value "$PANEL_SERVICE" 2>/dev/null |
		awk '$1 != 0 { print; exit }'
}

rss_kb() {
	awk '/^VmRSS:/ { print $2 }' "/proc/$1/status" 2>/dev/null
}

run_checks() {
	local i id root body versions count status

	need_cmd curl || return 1
	need_cmd tar || return 1
	need_cmd sha256sum || return 1
	need_cmd systemctl || return 1
	need_cmd "$PANEL_BIN" || return 1
	need_cmd "$AGENT_BIN" || true

	[ -d "$DATA_DIR" ] || die "DATA_DIR does not exist: $DATA_DIR"
	[ -d "$WEB_ROOT" ] || die "WEB_ROOT does not exist: $WEB_ROOT"
	# A clean install has no site-conf yet: the agent creates it on the first
	# site.apply. Demanding it here would fail the acceptance before that
	# apply ever runs.
	[ -d "$SITE_CONF_DIR" ] || log "site-conf will be created by the first apply: $SITE_CONF_DIR"
	[ -x "$PANEL_BIN" ] || die "PANEL_BIN is not executable: $PANEL_BIN"
	[ -x "$AGENT_BIN" ] || fail "AGENT_BIN is not executable: $AGENT_BIN"

	log "### 0. identity and login"
	log "base   : $BASE_URL"
	log "data   : $DATA_DIR"
	log "web    : $WEB_ROOT"
	log "nginx  : $NGINX_PREFIX"
	log "panel  : $PANEL_BIN"
	log "agent  : $AGENT_BIN"
	log "session: $(login && echo authenticated || echo failed)"
	[ "$FAILS" -eq 0 ] || return 1

	log
	log "### 1. app store installs nginx $NGINX_APP_VERSION"
	api GET /api/appstore/apps
	expect_code 200 "read app store"
	save_body appstore-before
	api POST /api/appstore/install "{\"id\":\"$NGINX_APP_ID\"}"
	expect_code 200 "install $NGINX_APP_ID"
	save_body appstore-install
	id=$(job_id)
	[ -n "$id" ] || fail "app store install returned no job id"
	if [ -n "$id" ]; then
		status=$(wait_job "$id" "$JOB_TIMEOUT")
		[ "$status" = succeeded ] && ok "install job succeeded" || fail "install job ended as $status"
	fi
	status=$(wait_app "$NGINX_APP_ID" "$APP_TIMEOUT")
	[ "$status" = running ] && ok "store reports $NGINX_APP_ID running" || fail "store reports $NGINX_APP_ID as $status"
	api GET /api/appstore/apps
	expect_code 200 "read app store after install"
	save_body appstore-after
	case "$LAST_BODY" in
	*"\"installed_version\":\"$NGINX_APP_VERSION\""*) ok "installed version is $NGINX_APP_VERSION" ;;
	*) fail "installed_version is not $NGINX_APP_VERSION: $(printf '%s' "$LAST_BODY" | head -c 260)" ;;
	esac
	if [ -x "$NGINX_PREFIX/sbin/nginx" ]; then
		NGINX_BIN="$NGINX_PREFIX/sbin/nginx"
	elif [ -x "$NGINX_PREFIX" ]; then
		NGINX_BIN="$NGINX_PREFIX"
	else
		NGINX_BIN="$NGINX_PREFIX/sbin/nginx"
	fi
	if [ -x "$NGINX_BIN" ]; then
		ok "nginx binary exists: $NGINX_BIN"
		"$NGINX_BIN" -V >"$OUTPUT_DIR/nginx-V.txt" 2>&1 || fail "nginx -V failed"
		grep -q 'nginx/1.31.9' "$OUTPUT_DIR/nginx-V.txt" && ok "nginx is 1.31.9" || fail "nginx is not 1.31.9"
		grep -q -- '--with-http_v2_module' "$OUTPUT_DIR/nginx-V.txt" && ok "nginx has http_v2" || fail "nginx lacks http_v2"
		grep -q -- '--with-stream' "$OUTPUT_DIR/nginx-V.txt" && ok "nginx has stream" || fail "nginx lacks stream"
		grep -q -- '--with-http_realip_module' "$OUTPUT_DIR/nginx-V.txt" && ok "nginx has realip" || fail "nginx lacks realip"
	else
		fail "nginx binary is missing under $NGINX_PREFIX"
	fi
	[ -f "$NGINX_PREFIX/conf/fastcgi_params" ] && ok "package includes conf/fastcgi_params" || fail "package lacks conf/fastcgi_params"
	if [ -x "$NGINX_BIN" ] && [ -f "$NGINX_PREFIX/conf/nginx.conf" ]; then
		"$NGINX_BIN" -T -c "$NGINX_PREFIX/conf/nginx.conf" -p "$NGINX_PREFIX" >"$OUTPUT_DIR/nginx-T.txt" 2>&1 || fail "nginx -T failed"
		grep -q 'site-conf' "$OUTPUT_DIR/nginx-T.txt" && ok "nginx includes site-conf" || fail "nginx does not include site-conf"
	fi

	log
	log "### 2. create static / php / proxy"
	create_site "$STATIC_ID" "$STATIC_ID.example.test" "$WEB_ROOT/$STATIC_ID" static
	create_site "$PHP_ID" "$PHP_ID.example.test" "$WEB_ROOT/$PHP_ID" php ',"php_version":"8.3"'
	create_site "$PROXY_ID" "$PROXY_ID.example.test" "$WEB_ROOT/$PROXY_ID" proxy ",\"upstream\":\"$UPSTREAM\""
	[ -f "$SITE_CONF_DIR/00-common.conf" ] && ok "00-common.conf exists after proxy creation" || fail "00-common.conf is missing after proxy creation"
	probe_site "$STATIC_ID"
	case "$LAST_BODY" in
	*'"status":200'*) ok "static probe 200" ;;
	*) fail "static probe is not 200: $(printf '%s' "$LAST_BODY" | head -c 180)" ;;
	esac
	probe_site "$PHP_ID"
	case "$LAST_BODY" in
	*'"status":200'* | *'"status":502'*) ok "php probe is 200 or 502" ;;
	*) fail "php probe is unexpected: $(printf '%s' "$LAST_BODY" | head -c 180)" ;;
	esac
	probe_site "$PROXY_ID"
	case "$LAST_BODY" in
	*'"status":200'*) ok "proxy probe 200" ;;
	*) fail "proxy probe is not 200: $(printf '%s' "$LAST_BODY" | head -c 180)" ;;
	esac
	list_sites
	printf '%s' "$LAST_BODY" | grep -q "\"id\":\"$STATIC_ID\"" && ok "static is in the list" || fail "static is not in the list"
	printf '%s' "$LAST_BODY" | grep -q "\"id\":\"$PHP_ID\"" && ok "php is in the list" || fail "php is not in the list"
	printf '%s' "$LAST_BODY" | grep -q "\"id\":\"$PROXY_ID\"" && ok "proxy is in the list" || fail "proxy is not in the list"

	log
	log "### 3. change domain/root, then inject a broken neighbour"
	local static_conf="$SITE_CONF_DIR/$STATIC_ID.conf"
	local before_sha new_root tmpl_root
	before_sha=$(sha_file "$static_conf")
	body=$(site_body "$STATIC_ID" "$STATIC_ID-changed.example.test" "$WEB_ROOT/$STATIC_ID-r2" static)
	api PUT "/api/site/sites/$STATIC_ID" "$body"
	expect_code 200 "change static domain and root"
	save_body update-static
	expect_contains '"version":2' "static version is 2 after update"
	[ "$(sha_file "$static_conf")" != "$before_sha" ] && ok "the successful update changed the file" || fail "the successful update did not change the file"
	mkdir -p "$WEB_ROOT/$STATIC_ID-r2" && printf 'static\n' >"$WEB_ROOT/$STATIC_ID-r2/index.html"

	tmpl_root="$WEB_ROOT/$PHP_ID-r2"
	body=$(site_body "$PHP_ID" "$PHP_ID.example.test" "$tmpl_root" static)
	api PUT "/api/site/sites/$PHP_ID" "$body"
	expect_code 200 "change php template to static"
	body=$(site_body "$PHP_ID" "$PHP_ID.example.test" "$tmpl_root" php ',"php_version":"8.3"')
	api PUT "/api/site/sites/$PHP_ID" "$body"
	expect_code 200 "change php template back to php"
	mkdir -p "$tmpl_root" && printf 'php\n' >"$tmpl_root/index.html"

	before_sha=$(sha_file "$static_conf")
	BROKEN_CONF="$SITE_CONF_DIR/zz-t6-broken-$RUN_ID.conf"
	printf 'this_is_not_a_directive on;\n' >"$BROKEN_CONF"
	body=$(site_body "$STATIC_ID" "$STATIC_ID-bad.example.test" "$WEB_ROOT/$STATIC_ID-bad" static)
	api PUT "/api/site/sites/$STATIC_ID" "$body"
	expect_code 422 "broken nginx config is refused"
	save_body bad-neighbour
	case "$LAST_BODY" in
	*nginx_test_failed* | *rollback_invalid*) ok "bad config reports nginx_test_failed/rollback_invalid" ;;
	*) fail "bad config returned an unexpected body: $(printf '%s' "$LAST_BODY" | head -c 260)" ;;
	esac
	[ "$(sha_file "$static_conf")" = "$before_sha" ] && ok "static config is byte-identical after rollback" || fail "static config changed after failed update"
	rm -f "$BROKEN_CONF"
	BROKEN_CONF=
	probe_site "$STATIC_ID"
	case "$LAST_BODY" in
	*'"status":200'*) ok "old static site still probes 200" ;;
	*) fail "old static site did not probe 200 after rollback" ;;
	esac

	log
	log "### 4. version list, read and restore"
	api GET "/api/site/sites/$STATIC_ID/versions"
	expect_code 200 "list static versions"
	save_body versions-static
	expect_contains '"tool":"site.save"' "versions carry tool=site.save"
	expect_contains '"actor":"panel"' "versions carry actor=panel"
	api GET "/api/site/sites/$STATIC_ID/versions/1"
	expect_code 200 "read static version 1"
	save_body version-static-1
	local sha1
	sha1=$(json_str sha256)
	[ -n "$sha1" ] || fail "version 1 has no sha256"
	api POST "/api/site/sites/$STATIC_ID/restore" '{"version":1}'
	expect_code 200 "restore static version 1"
	save_body restore-static-1
	local current
	current=$(printf '%s' "$LAST_BODY" | grep -o '"site":{[^}]*}' | grep -o '"version":[0-9]*' | head -1 | cut -d: -f2)
	[ -n "$current" ] && [ "$current" -gt 1 ] && ok "restore allocated new version $current" || fail "restore did not advance the version: $LAST_BODY"
	api GET "/api/site/sites/$STATIC_ID/versions/$current"
	expect_code 200 "read restored static version $current"
	save_body "version-static-$current"
	[ "$(json_str sha256)" = "$sha1" ] && ok "restored version sha256 equals v1" || fail "restored version sha256 differs from v1"

	log
	log "### 5. delete -> trash -> restore; web root hash unchanged"
	create_site "$TRASH_ID" "$TRASH_ID.example.test" "$WEB_ROOT/$TRASH_ID" static
	printf 't6 kept\n' >"$WEB_ROOT/$TRASH_ID/index.html"
	local tree_before trash_id
	tree_before=$(tree_sha "$WEB_ROOT")
	api DELETE "/api/site/sites/$TRASH_ID"
	expect_code 422 "delete without confirm is refused"
	api DELETE "/api/site/sites/$TRASH_ID?confirm=$TRASH_ID"
	expect_code 200 "delete with typed id"
	save_body delete-trash
	[ -f "$SITE_CONF_DIR/$TRASH_ID.conf" ] && fail "trashed config still exists" || ok "trashed config left site-conf"
	[ -f "$WEB_ROOT/$TRASH_ID/index.html" ] && ok "web root survived delete" || fail "delete removed the web root"
	[ "$(tree_sha "$WEB_ROOT")" = "$tree_before" ] && ok "WEB_ROOT hash unchanged after delete" || fail "WEB_ROOT hash changed after delete"
	api GET /api/site/trash
	expect_code 200 "list trash"
	save_body trash-after-delete
	trash_id=$(trash_id_for "$TRASH_ID")
	[ -n "$trash_id" ] && ok "trash contains $TRASH_ID" || fail "trash does not contain $TRASH_ID"
	if [ -n "$trash_id" ]; then
		api POST "/api/site/trash/$trash_id/restore"
		expect_code 200 "restore $TRASH_ID from trash"
		save_body trash-restore
		[ -f "$SITE_CONF_DIR/$TRASH_ID.conf" ] && ok "restored config is back" || fail "restored config is missing"
		[ "$(tree_sha "$WEB_ROOT")" = "$tree_before" ] && ok "WEB_ROOT hash unchanged after restore" || fail "WEB_ROOT hash changed after restore"
	fi

	log
	log "### 6. restart panel and inspect reconcile"
	if [ "$SKIP_RESTART" = 1 ]; then
		log "SKIP restart/reconcile is unverified"
	else
		systemctl restart "$PANEL_SERVICE" || fail "systemctl restart $PANEL_SERVICE"
		if wait_health 90; then ok "panel health returned after restart"; else fail "panel did not become healthy"; fi
		login >/dev/null 2>&1 || true
		api GET /api/nodes
		expect_code 200 "read nodes after restart"
		save_body nodes-after-restart
		if printf '%s' "$LAST_BODY" | grep -q '"status":"online"'; then
			ok "agent is online after restart"
		else
			fail "agent is not online after restart: $(printf '%s' "$LAST_BODY" | head -c 200)"
		fi
		api GET /api/site/sites
		expect_code 200 "read sites after restart"
		local ids
		ids=$(printf '%s' "$LAST_BODY" | grep -o '"id":"[^"]*"' | cut -d'"' -f4 | sort -u)
		for id in $ids; do
			api GET "/api/site/sites/$id/versions"
			if [ "$LAST_CODE" != 200 ]; then
				fail "read versions for $id after restart (HTTP $LAST_CODE)"
				continue
			fi
			if printf '%s' "$LAST_BODY" | grep -Eq '"status":"(pending|failed)"'; then
				fail "$id still has pending/failed versions after restart"
			else
				ok "$id has no pending/failed versions after restart"
			fi
		done
	fi

	log
	log "### 7. 20x20 list and RSS"
	if [ "$SKIP_BULK" = 1 ]; then
		log "SKIP bulk 20x20 is unverified"
	else
		local pid rss_before rss_after list_ms i v bulk_id bulk_root bulk_body
		pid=$(panel_pid)
		[ -n "$pid" ] || fail "cannot find the panel process"
		list_sites
		list_ms=$(ms_of "$LAST_TIME")
		log "before : sites list ${list_ms}ms"
		i=1
		while [ "$i" -le "$BULK_SITES" ]; do
			bulk_id=$(printf '%s-%02d' "$BULK_PREFIX" "$i")
			bulk_root="$WEB_ROOT/$bulk_id"
			bulk_body=$(site_body "$bulk_id" "$bulk_id.example.test" "$bulk_root" static)
			api POST /api/site/sites "$bulk_body"
			if [ "$LAST_CODE" != 200 ]; then
				fail "bulk create $bulk_id (HTTP $LAST_CODE)"
				i=$((i + 1))
				continue
			fi
			v=2
			while [ "$v" -le "$BULK_VERSIONS" ]; do
				bulk_root="$WEB_ROOT/$bulk_id-v$v"
				bulk_body=$(site_body "$bulk_id" "$bulk_id.example.test" "$bulk_root" static)
				api PUT "/api/site/sites/$bulk_id" "$bulk_body"
				if [ "$LAST_CODE" != 200 ]; then
					fail "bulk update $bulk_id v$v (HTTP $LAST_CODE)"
					break
				fi
				v=$((v + 1))
			done
			log "bulk   : $bulk_id $(($v - 1)) versions"
			i=$((i + 1))
		done
		if [ -n "$pid" ]; then
			sleep "$RSS_SETTLE_SEC"
			rss_before=$(rss_kb "$pid")
		fi
		# The budget is for the list request itself, not for the writes that
		# filled the database. Go's heap keeps its high-water mark after a
		# burst of 400 applies; charging that to the next GET would measure GC
		# policy, not the list handler.
		list_sites
		list_ms=$(ms_of "$LAST_TIME")
		log "after  : sites list ${list_ms}ms"
		[ "$list_ms" -le "$LIST_MAX_MS" ] && ok "site list under ${LIST_MAX_MS}ms" || fail "site list took ${list_ms}ms"
		if [ -n "$pid" ]; then
			rss_after=$(rss_kb "$pid")
		fi
		if [ -n "${rss_before:-}" ] && [ -n "${rss_after:-}" ]; then
			delta=$((rss_after - rss_before))
			log "rss    : list delta ${rss_before}KB -> ${rss_after}KB (${delta}KB)"
			[ "$delta" -lt "$RSS_DELTA_MAX_KB" ] && ok "list RSS delta under ${RSS_DELTA_MAX_KB}KB" || fail "list RSS delta ${delta}KB"
		fi
		# Verify one bulk site has the promised number of versions.
		bulk_id=$(printf '%s-%02d' "$BULK_PREFIX" "$BULK_SITES")
		api GET "/api/site/sites/$bulk_id/versions"
		if [ "$LAST_CODE" = 200 ]; then
			count=$(printf '%s' "$LAST_BODY" | grep -o '"version":[0-9]*' | wc -l)
			[ "$count" -ge "$BULK_VERSIONS" ] && ok "bulk site has $count versions" || fail "bulk site has only $count versions"
		else
			fail "read bulk versions failed (HTTP $LAST_CODE)"
		fi
	fi

	log
	log "### 8. actor/tool/approval record"
	local approval_body approval_id nonce args invoke_body
	args=$(site_body "$STATIC_ID" "$STATIC_ID.example.test" "$WEB_ROOT/$STATIC_ID-approval" static)
	approval_body=$(printf '{"tool":"site.update","args":%s,"reason":"T6 approval record"}' "$args")
	api POST /api/approvals/ "$approval_body"
	expect_code 201 "create approval"
	save_body approval-create
	approval_id=$(json_str id)
	nonce=$(json_str nonce)
	[ -n "$approval_id" ] && [ -n "$nonce" ] && ok "approval has id and nonce" || fail "approval response lacks id or nonce"
	if [ -n "$approval_id" ]; then
		api POST "/api/approvals/$approval_id/approve" '{}'
		expect_code 200 "approve approval"
		invoke_body=$(printf '{"tool":"site.update","args":%s,"approval":"%s"}' "$args" "$nonce")
		api POST /api/invoke "$invoke_body"
		expect_code 200 "invoke site.update with approval"
		save_body approval-invoke
		expect_contains '"ok":true' "invoke returned ok"
		api GET "/api/site/sites/$STATIC_ID/versions"
		if [ "$LAST_CODE" = 200 ] &&
			printf '%s' "$LAST_BODY" | grep -q "\"approval_id\":\"$approval_id\"" &&
			printf '%s' "$LAST_BODY" | grep -q '"actor":"ai"' &&
			printf '%s' "$LAST_BODY" | grep -q '"tool":"site.update"'; then
			ok "version row carries actor/tool/approval_id"
		else
			fail "version row does not carry actor/tool/approval_id"
		fi
	fi

	log
	log "### summary"
	log "checks : $CHECKS"
	log "fails  : $FAILS"
	[ "$FAILS" -eq 0 ]
}

if [ "$DRY_RUN" = 1 ]; then
	log "dry-run: no writes, no HTTP"
	log "BASE_URL=$BASE_URL"
	log "DATA_DIR=$DATA_DIR"
	log "WEB_ROOT=$WEB_ROOT"
	log "NGINX_PREFIX=$NGINX_PREFIX"
	log "PANEL_BIN=$PANEL_BIN"
	log "AGENT_BIN=$AGENT_BIN"
	log "SITE_CONF_DIR=$SITE_CONF_DIR"
	log "OUTPUT_DIR=$OUTPUT_DIR"
	log "UPSTREAM=$UPSTREAM"
	for c in curl tar sha256sum systemctl find sed awk grep sort; do
		if ! command -v "$c" >/dev/null 2>&1; then
			log "WARN   missing command: $c"
		fi
	done
	log "plan   : install -> create static/php/proxy -> update/bad-conf -> versions -> trash -> restart -> 20x20/RSS -> approval"
	exit 0
fi

mkdir -p "$OUTPUT_DIR" "$HTTP_DIR" || die "cannot create $OUTPUT_DIR"
: >"$RUN_LOG"
{
	printf 'date_utc=%s\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)"
	printf 'base_url=%s\n' "$BASE_URL"
	printf 'data_dir=%s\n' "$DATA_DIR"
	printf 'web_root=%s\n' "$WEB_ROOT"
	printf 'nginx_prefix=%s\n' "$NGINX_PREFIX"
	printf 'panel_bin=%s\n' "$PANEL_BIN"
	printf 'agent_bin=%s\n' "$AGENT_BIN"
	printf 'site_conf_dir=%s\n' "$SITE_CONF_DIR"
	printf 'upstream=%s\n' "$UPSTREAM"
	printf 'uname=%s\n' "$(uname -a 2>/dev/null || true)"
	printf 'virt=%s\n' "$(systemd-detect-virt 2>/dev/null || true)"
	printf 'panel_version=%s\n' "$("$PANEL_BIN" -version 2>/dev/null || true)"
	printf 'agent_version=%s\n' "$("$AGENT_BIN" -version 2>/dev/null || true)"
} >"$OUTPUT_DIR/meta.txt"
cp "$OUTPUT_DIR/meta.txt" "$RUN_LOG"

cleanup() {
	if [ -n "$BROKEN_CONF" ]; then
		rm -f "$BROKEN_CONF"
	fi
}
trap cleanup EXIT

run_checks
status=$?
log "finished: status=$status"
exit "$status"
