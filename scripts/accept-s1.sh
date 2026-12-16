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

# S1 acceptance on a machine the panel was just installed on: the app store
# installs nginx, the site model creates a vhost, a broken neighbour config is
# refused and rolled back, a delete keeps the web root, and an uninstall/reinstall
# leaves the sites serving.
#
# Run as root on the machine under test, after `install.sh --offline ...`:
#
#   bash accept-s1.sh                 # defaults: 127.0.0.1:21300, password below
#   BASE=http://127.0.0.1:21300 UPW='...' bash accept-s1.sh
#
# It prints OK/FAIL lines that the evidence quotes verbatim, and exits non-zero
# if anything failed. Nothing here is simulated: every "OK" is a curl, a
# readlink, or a grep over `nginx -T` output from the binary the store installed.
set -u

BASE=${BASE:-http://127.0.0.1:21300}
UPW=${UPW:-S1-clean-2026!}
JAR=${JAR:-/tmp/panel-s1.jar}
LOG=${LOG:-/root/evidence/accept-s1.log}
NGX_ROOT=${NGX_ROOT:-/var/lib/saopanel/apps/nginx}
SITE_CONF=${SITE_CONF:-/var/lib/saopanel/site-conf}
WEB_ROOT=${WEB_ROOT:-/www}

mkdir -p "$(dirname "$LOG")"
: >"$LOG"
FAILS=0
log() { printf '%s\n' "$*" | tee -a "$LOG"; }
ok() { log "OK   $*"; }
fail() { log "FAIL $*"; FAILS=$((FAILS + 1)); }

# job id from an {"apps":[...],"job":{...}} answer, without jq
jobid() { printf '%s' "$1" | grep -o '"job":{[^}]*}' | sed -n 's/.*"id":"\([^"]*\)".*/\1/p' | head -1; }
field() { printf '%s' "$1" | sed -n "s/.*\"$2\":\"\([^\"]*\)\".*/\1/p" | head -1; }
# state of one app in the store listing
appstate() { printf '%s' "$1" | tr '{' '\n' | grep "\"id\":\"$2\"" | sed -n 's/.*"state":"\([^"]*\)".*/\1/p' | head -1; }

api() { curl -sS -b "$JAR" -c "$JAR" -H 'Content-Type: application/json' "$@"; }

# waitjob <id> <seconds>: poll until the job is terminal, print the final state.
waitjob() {
	local id=$1 limit=${2:-600} waited=0 body state
	while [ "$waited" -lt "$limit" ]; do
		body=$(api "$BASE/api/jobs/$id")
		state=$(field "$body" status)
		case "$state" in
		succeeded | failed | canceled) printf '%s' "$state"; return 0 ;;
		esac
		sleep 2
		waited=$((waited + 2))
	done
	printf 'timeout'
	return 1
}

# waitapp <id> <seconds>: poll until the store stops calling the app removing or
# installing. Uninstall does not return a job handle (only install does), so the
# card is the only place to watch.
waitapp() {
	local id=$1 limit=${2:-600} waited=0 st
	while [ "$waited" -lt "$limit" ]; do
		st=$(appstate "$(api "$BASE/api/appstore/apps")" "$id")
		case "$st" in
		removing | installing | "") ;;
		*) printf '%s' "$st"; return 0 ;;
		esac
		sleep 2
		waited=$((waited + 2))
	done
	printf 'timeout'
	return 1
}

log "### 0. login"
P=$(awk '/^[[:space:]]*path:/ {gsub(/["[:space:]]/,"",$2); print $2; exit}' /etc/saopanel/config.yaml)
if ! api "$BASE/api/auth/session" | grep -q '"authenticated":true'; then
	PAGE=$(curl -sS -c "$JAR" "$BASE/$P")
	CSRF=$(printf '%s' "$PAGE" | sed -n 's/.*name="csrf" value="\([^"]*\)".*/\1/p')
	if printf '%s' "$PAGE" | grep -q '首次使用'; then
		curl -sS -b "$JAR" -c "$JAR" -o /dev/null -X POST "$BASE/$P" \
			--data-urlencode "csrf=$CSRF" --data-urlencode 'next=/' \
			--data-urlencode 'username=admin' --data-urlencode "password=$UPW" --data-urlencode "confirm=$UPW"
	fi
	PAGE=$(curl -sS -b "$JAR" -c "$JAR" "$BASE/$P")
	CSRF=$(printf '%s' "$PAGE" | sed -n 's/.*name="csrf" value="\([^"]*\)".*/\1/p')
	curl -sS -b "$JAR" -c "$JAR" -o /dev/null -X POST "$BASE/$P" \
		--data-urlencode "csrf=$CSRF" --data-urlencode 'next=/' \
		--data-urlencode 'username=admin' --data-urlencode "password=$UPW"
fi
log "session: $(api "$BASE/api/auth/session" | head -c 90)"
log "units  : panel=$(systemctl is-active saopanel) agent=$(systemctl is-active saopanel-agent)"

log
log "### 1. the store installs nginx"
log "before : $(api "$BASE/api/appstore/apps" | head -c 200)"
R=$(api -X POST "$BASE/api/appstore/install" -d '{"id":"nginx"}')
J=$(jobid "$R")
log "job    : $J"
STATE=$(waitjob "$J" 900)
log "job    : $STATE"
[ "$STATE" = succeeded ] && ok "install job succeeded" || fail "install job ended as $STATE"
APPS=$(api "$BASE/api/appstore/apps")
log "after  : $(printf '%s' "$APPS" | head -c 240)"
[ "$(appstate "$APPS" nginx)" = running ] && ok "store reports nginx running" || fail "store reports $(appstate "$APPS" nginx)"

log
log "### 2. the installed binary is the one the manifest promised"
CUR=$(readlink "$NGX_ROOT/current")
log "current: $NGX_ROOT/current -> $CUR"
case "$CUR" in
*1.31.9-sao-r1) ok "current points at 1.31.9-sao-r1" ;;
*) fail "current points at $CUR" ;;
esac
BIN="$NGX_ROOT/current/sbin/nginx"
V=$("$BIN" -V 2>&1)
log "nginx  : $(printf '%s' "$V" | head -1)"
case "$V" in
*http_v2_module*) ok "nginx -V has http_v2" ;;
*) fail "nginx -V has no http_v2" ;;
esac
case "$V" in
*with-stream\ *) ok "nginx -V has stream" ;;
*) fail "nginx -V has no stream" ;;
esac
case "$V" in
*http_realip_module*) ok "nginx -V has realip" ;;
*) fail "nginx -V has no realip" ;;
esac
# `file` is not in a minimal Debian; the ELF header says the same thing.
log "elf    : $(head -c 18 "$BIN" | tail -c 3 | od -c | head -1 | cut -c9-40)"
LDD=$(ldd "$BIN" 2>&1 || true)
case "$LDD" in
*"=>"*) fail "ldd resolved a dynamic dependency: $LDD" ;;
*) ok "ldd resolves nothing (static)" ;;
esac
H=$(curl -sS -H 'Host: saopanel.invalid' -o /dev/null -w '%{http_code}' http://127.0.0.1/healthz)
[ "$H" = 200 ] && ok "default vhost answers /healthz 200" || fail "default vhost answered $H"

log
log "### 3. create a site, read it back from nginx -T, probe it"
log "create : $(api -X POST "$BASE/api/site/sites" -d '{"id":"blog","name":"博客","domains":["blog.example.com"]}' | head -c 200)"
# The site model creates the web root; the content is the operator's job. An
# empty root makes try_files answer 404, which is correct and would make this
# probe measure nothing.
mkdir -p "$WEB_ROOT/blog" && printf 'blog\n' >"$WEB_ROOT/blog/index.html"
PR=$(api -X POST "$BASE/api/site/sites/blog/probe")
log "probe  : $PR"
case "$PR" in
*'"status":200'*) ok "blog probe 200" ;;
*) fail "blog probe: $PR" ;;
esac
if "$BIN" -T -c "$NGX_ROOT/current/conf/nginx.conf" -p "$NGX_ROOT/current" 2>/dev/null | grep -q 'server_name blog.example.com'; then
	ok "nginx -T shows the generated server block"
else
	fail "nginx -T does not mention blog.example.com"
fi
log "http   : $(curl -sS -H 'Host: blog.example.com' -o /dev/null -w '%{http_code}' http://127.0.0.1/)"
[ -d "$SITE_CONF" ] && log "conf   : $(ls "$SITE_CONF")"

log
log "### 4. a broken neighbour file is refused, and the old site keeps serving"
printf 'this_is_not_a_directive on;\n' >"$SITE_CONF/zz-broken.conf"
BEFORE=$(sha256sum "$SITE_CONF/blog.conf" | cut -d' ' -f1)
R=$(api -X POST "$BASE/api/site/sites" -d '{"id":"wiki","name":"Wiki","domains":["wiki.example.com"]}')
log "apply  : HTTP body $(printf '%s' "$R" | head -c 200)"
case "$R" in
*rollback_invalid*) ok "apply refused with rollback_invalid" ;;
*) fail "apply did not report rollback_invalid: $R" ;;
esac
AFTER=$(sha256sum "$SITE_CONF/blog.conf" | cut -d' ' -f1)
[ "$BEFORE" = "$AFTER" ] && ok "blog.conf is byte-identical after the rollback" || fail "blog.conf changed"
[ -f "$SITE_CONF/wiki.conf" ] && fail "wiki.conf survived a failed apply" || ok "no half-written wiki.conf"
rm -f "$SITE_CONF/zz-broken.conf"
PR=$(api -X POST "$BASE/api/site/sites/blog/probe")
case "$PR" in
*'"status":200'*) ok "blog still probes 200 after the rollback" ;;
*) fail "blog probe after rollback: $PR" ;;
esac

log
log "### 5. create a second site, delete it: the config goes, the files stay"
api -X POST "$BASE/api/site/sites" -d '{"id":"docs","name":"文档","domains":["docs.example.com"]}' >/dev/null
printf 'kept\n' >"$WEB_ROOT/docs/index.html"
D=$(api -X DELETE "$BASE/api/site/sites/docs")
log "delete : $(printf '%s' "$D" | head -c 160)"
[ -f "$SITE_CONF/docs.conf" ] && fail "docs.conf is still there" || ok "docs.conf removed"
[ -f "$WEB_ROOT/docs/index.html" ] && ok "the web root survived the delete" || fail "the delete took /www/docs with it"
case "$(api "$BASE/api/site/sites")" in
*'"id":"docs"'*) fail "docs is still in the list" ;;
*) ok "docs is gone from the model" ;;
esac
PR=$(api -X POST "$BASE/api/site/sites/blog/probe")
case "$PR" in
*'"status":200'*) ok "blog still serves after the delete" ;;
*) fail "blog probe after delete: $PR" ;;
esac

log
log "### 6. uninstall and reinstall: the sites come back"
api -X POST "$BASE/api/appstore/uninstall" -d '{"id":"nginx"}' >/dev/null
log "state  : $(waitapp nginx 600) after the uninstall"
[ -d "$NGX_ROOT/1.31.9-sao-r1" ] && fail "the version directory survived the uninstall" || ok "the version directory is gone"
[ -f /etc/systemd/system/saopanel-nginx.service ] && fail "the unit survived the uninstall" || ok "the unit is gone"
[ -f "$SITE_CONF/blog.conf" ] && ok "site-conf survived the uninstall" || fail "site-conf was removed"
[ -f "$WEB_ROOT/blog/index.html" ] && ok "the web root survived the uninstall" || fail "/www/blog was removed"
R=$(api -X POST "$BASE/api/appstore/install" -d '{"id":"nginx"}')
J=$(jobid "$R")
log "job    : $(waitjob "$J" 900)"
PR=$(api -X POST "$BASE/api/site/sites/blog/probe")
case "$PR" in
*'"status":200'*) ok "blog serves again after the reinstall" ;;
*) fail "blog probe after reinstall: $PR" ;;
esac
case "$(api "$BASE/api/site/sites")" in
*'"id":"blog"'*) ok "the site list survived the reinstall" ;;
*) fail "the site list lost blog" ;;
esac

log
log "### summary"
log "fails  : $FAILS"
[ "$FAILS" -eq 0 ] || exit 1
