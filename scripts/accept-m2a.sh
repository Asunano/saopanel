#!/bin/bash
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

# Acceptance run for a real systemd host (Ubuntu 26 / Debian 12).
# The nine sections, in an order that only restarts the panel where the restart
# is the test itself.
set -uo pipefail

# One run at a time. Two overlapping runs interleave installs and uninstalls:
# run B's section 5 uninstall stops the unit run A's section 6 just installed,
# and the log then says "install succeeded, nothing is listening". That is how
# this script wasted an afternoon, so it now refuses to start twice.
exec 9>/run/saopanel-accept.lock
if ! flock -n 9; then
	echo "another accept run holds /run/saopanel-accept.lock; refusing to interleave" >&2
	exit 3
fi

EV=/root/evidence
mkdir -p "$EV"
exec >"$EV/accept.log" 2>&1

PORT=21300
BASE=http://127.0.0.1:$PORT
JAR=/tmp/panel.jar
UPW='Accept-26!panel'

jget() { python3 -c 'import json,sys; d=json.load(sys.stdin); print(eval(sys.argv[1]))' "$1"; }
state() { curl -sS -b "$JAR" "$BASE/api/appstore/apps" | jget 'd["apps"][0]["state"]' 2>/dev/null; }
field() { curl -sS -b "$JAR" "$BASE/api/appstore/apps" | jget 'd["apps"][0].get(sys.argv[1],"-")' 2>/dev/null || true; }
jobfield() { curl -sS -b "$JAR" "$BASE/api/jobs/$1" | jget "d.get('$2','')" 2>/dev/null; }
waitup() { local i=0; while [ $i -lt 60 ]; do curl -sS -b "$JAR" "$BASE/api/nodes" 2>/dev/null | grep -q '"status":"online"' && return 0; i=$((i+1)); sleep 1; done; return 1; }
wait_state() { local want=$1 i=0; while [ $i -lt 180 ]; do [ "$(state)" = "$want" ] && return 0; i=$((i+1)); sleep 1; done; return 1; }
wait_job() { local id=$1 i=0 st; while [ $i -lt 240 ]; do st=$(jobfield "$id" status); case "$st" in succeeded|failed|canceled|timeout) echo "job=$st"; return 0;; esac; i=$((i+1)); sleep 1; done; echo "job=still-running"; return 1; }

echo "### 0. prerequisites"
systemctl is-active saopanel saopanel-agent
waitup && echo "node online" || echo "node NOT online"
curl -sS -o /dev/null -w 'panel /healthz %{http_code}\n' "$BASE/healthz"

# Session: first run goes through the real entrance form, later runs just log in.
P=$(awk '/^[[:space:]]*path:/ {gsub(/["[:space:]]/,"",$2); print $2; exit}' /etc/saopanel/config.yaml)
if ! curl -sS -b "$JAR" "$BASE/api/auth/session" 2>/dev/null | grep -q '"authenticated":true'; then
  PAGE=$(curl -sS -c "$JAR" "$BASE/$P")
  CSRF=$(printf '%s' "$PAGE" | sed -n 's/.*name="csrf" value="\([^"]*\)".*/\1/p')
  if printf '%s' "$PAGE" | grep -q '首次使用'; then
    curl -sS -b "$JAR" -c "$JAR" -o /dev/null -X POST "$BASE/$P" \
      --data-urlencode "csrf=$CSRF" --data-urlencode 'next=/' \
      --data-urlencode 'username=admin' --data-urlencode "password=$UPW" --data-urlencode "confirm=$UPW"
  else
    curl -sS -b "$JAR" -c "$JAR" -o /dev/null -X POST "$BASE/$P" \
      --data-urlencode "csrf=$CSRF" --data-urlencode 'next=/' \
      --data-urlencode 'username=admin' --data-urlencode "password=$UPW"
  fi
  curl -sS -b "$JAR" "$BASE/api/auth/session"; echo
fi

echo
echo "### 0b. panel user cannot write a unit"
runuser -u saopanel -- touch /etc/systemd/system/accept-probe.service
echo "TOUCH_RC=$? (1 = Permission denied, expected)"
grep -E '^(ProtectSystem|ReadWritePaths|User)=' /etc/systemd/system/saopanel.service
grep -E '^(ProtectSystem|ReadWritePaths)=' /etc/systemd/system/saopanel-agent.service
# The panel must not be able to write site includes, and the agent must be able
# to: that is the M2-A3 split, and it is a grep rather than a feeling.
P_RW=$(grep -c '/etc/nginx/conf.d' /etc/systemd/system/saopanel.service /etc/systemd/system/saopanel-tiny.service 2>/dev/null | awk -F: '{s+=$2} END {print s+0}')
A_RW=$(grep -c '/etc/nginx/conf.d' /etc/systemd/system/saopanel-agent.service 2>/dev/null || echo 0)
[ "$P_RW" = "0" ] && echo "OK panel unit has no site include access ($P_RW)" || echo "FAIL panel unit can write site includes ($P_RW)"
[ "$A_RW" = "1" ] && echo "OK agent unit has site include access ($A_RW)" || echo "FAIL agent include access count = $A_RW (=1 expected)"
ls -ld /usr/share/saopanel/apps; ls -l /usr/share/saopanel/apps

echo
echo "### 0c. manifest shipped in the package"
[ -f /usr/share/saopanel/apps/nginx.yaml ] && echo "manifest present" || echo "MANIFEST MISSING"
stat -c '%U:%G %a %n' /usr/share/saopanel/apps/nginx.yaml

echo
echo "### 1. install through the store API (agent executes)"
curl -sS -b "$JAR" "$BASE/api/appstore/apps"; echo
RESP=$(curl -sS -b "$JAR" -X POST "$BASE/api/appstore/install" -H 'Content-Type: application/json' -d '{"id":"nginx"}')
echo "install response: $(printf '%s' "$RESP" | head -c 200)"
JID=$(printf '%s' "$RESP" | jget 'd["job"]["id"]' 2>/dev/null)
if printf '%s' "$RESP" | grep -q '"code":"app_busy"'; then
  echo "FAIL install answered app_busy (the module must not hold per-app state)"; exit 1
fi
if [ -z "$JID" ]; then echo "FAIL install response carried no job id"; exit 1; fi
echo "job=$JID"
( touch /tmp/watch.scope; while [ -f /tmp/watch.scope ]; do
    systemctl show 'saopanel-job-*.scope' -p MemoryMax -p MemoryHigh --no-pager 2>/dev/null | grep -v '^$' >>/tmp/scope.txt
    sleep 0.2
  done ) &
( while :; do
    jstatus=$(jobfield "$JID" status)
    case "$jstatus" in succeeded|failed|canceled|timeout) break;; esac
    echo "t: job=$jstatus progress=$(jobfield "$JID" progress)" >>/tmp/jobpoll.txt
    sleep 2
  done ) &
wait_job "$JID"
echo "state=$(state)"
rm -f /tmp/watch.scope
echo "--- scope samples:"; sort -u /tmp/scope.txt 2>/dev/null | head -6
echo "--- job:"; curl -sS -b "$JAR" "$BASE/api/jobs/$JID"; echo
echo "--- store:"; curl -sS -b "$JAR" "$BASE/api/appstore/apps"; echo

echo
echo "### 2. unit"
systemctl is-active saopanel-nginx
systemctl show saopanel-nginx -p MainPID -p ActiveState -p Type -p User
systemctl cat saopanel-nginx
echo "current -> $(readlink -f /var/lib/saopanel/apps/nginx/current)"
ls -l /var/lib/saopanel/apps/nginx/

echo
echo "### 3. binary and features"
BIN=/var/lib/saopanel/apps/nginx/current/sbin/nginx
# `file` is not installed on the test box and installing it would break the
# boundary ("only saopanel, the agent, our nginx, cron, docker"), so the static
# check reads the ELF header directly: a static binary has no PT_INTERP segment.
python3 - "$BIN" <<'ELFCHECK'
import struct, sys
path = sys.argv[1]
with open(path, "rb") as f:
    ident = f.read(64)
    is64 = ident[4] == 2
    end = "<" if ident[5] == 1 else ">"
    if is64:
        e_phoff, = struct.unpack(end + "Q", ident[32:40])
        e_phentsize, e_phnum = struct.unpack(end + "HH", ident[54:58])
    else:
        e_phoff, = struct.unpack(end + "I", ident[28:32])
        e_phentsize, e_phnum = struct.unpack(end + "HH", ident[42:46])
    f.seek(e_phoff)
    interp = False
    for _ in range(e_phnum):
        ph = f.read(e_phentsize)
        p_type, = struct.unpack(end + "I", ph[0:4])
        if p_type == 3:
            interp = True
    print("elf: ELF%s, PT_INTERP=%s -> %s" % ("64" if is64 else "32", interp,
          "dynamically linked" if interp else "statically linked"))
ELFCHECK
ldd "$BIN" 2>&1 | sed 's/^/ldd: /'
NGX=/var/lib/saopanel/apps/nginx/current/sbin/nginx
"$NGX" -V 2>&1 | tr ' ' '\n' | grep -E 'http_v2|with-stream|realip|stub_status|gzip_static|with-http_ssl'
ldd "$NGX" 2>&1 | head -2
ls -l "$NGX"

echo
echo "### 4. probe and managed config"
curl -sS -o /dev/null -w '127.0.0.1:80/healthz -> %{http_code}\n' http://127.0.0.1:80/healthz
head -5 /var/lib/saopanel/apps/nginx/current/conf/nginx.conf
grep -c '^user ' /var/lib/saopanel/apps/nginx/current/conf/nginx.conf || true
ls /etc/nginx 2>/dev/null || echo "/etc/nginx absent (never created by the panel)"

echo
echo "### 5. uninstall removes only what the manifest lists"
mkdir -p /var/lib/saopanel/site-conf /var/www
echo "# accept $(date +%s)" >/var/lib/saopanel/site-conf/accept-probe.conf
echo keep-me > /var/www/accept-keep.txt
BEFORE=$(sha256sum /var/lib/saopanel/site-conf/accept-probe.conf | cut -d' ' -f1)
curl -sS -b "$JAR" -X POST "$BASE/api/appstore/uninstall" -H 'Content-Type: application/json' -d '{"id":"nginx"}'; echo
wait_state not_installed && echo "state=not_installed"
test -f /etc/systemd/system/saopanel-nginx.service && echo "FAIL unit present" || echo "OK unit removed"
test -d /var/lib/saopanel/apps/nginx/1.31.9-sao-r1 && echo "FAIL version dir present" || echo "OK version dir removed"
test -f /var/lib/saopanel/site-conf/accept-probe.conf && echo "OK site-conf kept" || echo "FAIL site-conf deleted"
test -f /var/www/accept-keep.txt && echo "OK /var/www kept" || echo "FAIL /var/www deleted"

echo
echo "### 6. reinstall keeps the site config"
RESP2=$(curl -sS -b "$JAR" -X POST "$BASE/api/appstore/install" -H 'Content-Type: application/json' -d '{"id":"nginx"}')
JID2=$(printf '%s' "$RESP2" | jget 'd["job"]["id"]' 2>/dev/null)
if printf '%s' "$RESP2" | grep -q '"code":"app_busy"'; then
  echo "FAIL reinstall answered app_busy after an uninstall"; exit 1
fi
if [ -z "$JID2" ]; then echo "FAIL reinstall carried no job id"; exit 1; fi
[ "$JID2" != "$JID" ] && echo "OK reinstall got a new job ($JID -> $JID2)" || echo "FAIL reinstall reused the old job id"
wait_state running && echo "state=running"
AFTER=$(sha256sum /var/lib/saopanel/site-conf/accept-probe.conf | cut -d' ' -f1)
echo "before=$BEFORE"; echo "after =$AFTER"
[ "$BEFORE" = "$AFTER" ] && echo "OK site config unchanged" || echo "FAIL site config changed"
curl -sS -o /dev/null -w 'healthz after reinstall -> %{http_code}\n' http://127.0.0.1:80/healthz

echo
echo "### 7. nginx survives a panel stop"
# Wait for the service to answer *before* stopping the panel: right after an
# install, Type=simple reports "started" at fork time and nginx binds a moment
# later, so a curl here would test the harness, not the behaviour.
i=0; while [ $i -lt 60 ]; do
  code=$(curl -s -o /dev/null -w '%{http_code}' http://127.0.0.1:80/healthz)
  [ "$code" = "200" ] && break
  i=$((i+1)); sleep 1
done
if [ "$code" = "200" ] && systemctl is-active --quiet saopanel-nginx; then
  echo "OK unit active and /healthz 200 after ${i}s"
else
  echo "FAIL unit not serving after 60s (is-active=$(systemctl is-active saopanel-nginx) code=$code)"
fi
systemctl stop saopanel; sleep 2
curl -sS -o /dev/null -w 'nginx while panel stopped -> %{http_code}\n' http://127.0.0.1:80/healthz
systemctl start saopanel
waitup && echo "node back online"

echo
echo "### 7b. restart the panel: the unit is independent of it"
systemctl restart saopanel; sleep 3
echo "panel=$(systemctl is-active saopanel) nginx=$(systemctl is-active saopanel-nginx)"
curl -sS -o /dev/null -w 'nginx after panel restart -> %{http_code}\n' http://127.0.0.1:80/healthz
waitup && echo "node back online"

echo
echo "### 7c. no stale attempt touched this unit"
journalctl -u saopanel-agent --since "-20min" --no-pager | grep -c stale_attempt_ignored | sed 's/^/stale_attempt_ignored count: /'

echo
echo "### 8. cancel mid-install"
# Both cases, because they have different correct answers: cancelling a first
# install must leave nothing, cancelling a reinstall must leave what was running.
curl -sS -b "$JAR" -X POST "$BASE/api/appstore/uninstall" -H 'Content-Type: application/json' -d '{"id":"nginx"}' >/dev/null
wait_state not_installed && echo "clean before cancel"

cur_target() { readlink -f /var/lib/saopanel/apps/nginx/current 2>/dev/null || echo none; }
STATE_BEFORE=$(state); CURRENT_BEFORE=$(cur_target)
echo "before: state=$STATE_BEFORE current=$CURRENT_BEFORE"

curl -sS -b "$JAR" -X POST "$BASE/api/appstore/install" -H 'Content-Type: application/json' -d '{"id":"nginx"}' >/dev/null
sleep 1
curl -sS -b "$JAR" -X POST "$BASE/api/appstore/cancel" -H 'Content-Type: application/json' -d '{"id":"nginx"}' >/dev/null
sleep 8
pgrep -af 'apps/nginx.*sbin/nginx' >/dev/null && echo "FAIL a process survived the cancel" || echo "OK no nginx process"
systemctl list-units 'saopanel-job-*' --all --no-pager 2>&1 | grep -c 'saopanel-job-' | xargs -I{} echo "job scopes left: {}"
AFTER_STATE=$(state); AFTER_CURRENT=$(cur_target)
echo "after: state=$AFTER_STATE current=$AFTER_CURRENT"
if [ "$AFTER_STATE" = "$STATE_BEFORE" ]; then
  echo "OK state returned to $STATE_BEFORE"
else
  echo "FAIL state=$AFTER_STATE, was $STATE_BEFORE"
fi
if [ "$AFTER_CURRENT" = "$CURRENT_BEFORE" ]; then
  echo "OK current returned to $CURRENT_BEFORE"
else
  echo "FAIL current=$AFTER_CURRENT, was $CURRENT_BEFORE"
fi
[ -e /var/lib/saopanel/apps/nginx/current ] && [ "$AFTER_CURRENT" = none ] && echo "FAIL current dangles after a cancelled first install"
[ "$STATE_BEFORE" = running ] && { code=$(curl -s -o /dev/null -w '%{http_code}' 127.0.0.1:80/healthz); [ "$code" = 200 ] && echo "OK healthz 200 after cancel" || echo "FAIL healthz $code after cancel"; }

echo
echo "### 8b. cancel a reinstall keeps the previous version running"
curl -sS -b "$JAR" -X POST "$BASE/api/appstore/install" -H 'Content-Type: application/json' -d '{"id":"nginx"}' >/dev/null
wait_state running && echo "installed again"
STATE_BEFORE=$(state); CURRENT_BEFORE=$(cur_target)
echo "before: state=$STATE_BEFORE current=$CURRENT_BEFORE"
curl -sS -b "$JAR" -X POST "$BASE/api/appstore/install" -H 'Content-Type: application/json' -d '{"id":"nginx"}' >/dev/null
sleep 1
curl -sS -b "$JAR" -X POST "$BASE/api/appstore/cancel" -H 'Content-Type: application/json' -d '{"id":"nginx"}' >/dev/null || true
sleep 8
AFTER_STATE=$(state); AFTER_CURRENT=$(cur_target)
echo "after: state=$AFTER_STATE current=$AFTER_CURRENT"
[ "$AFTER_CURRENT" = "$CURRENT_BEFORE" ] && echo "OK current still $CURRENT_BEFORE" || echo "FAIL current=$AFTER_CURRENT, was $CURRENT_BEFORE"
code=$(curl -s -o /dev/null -w '%{http_code}' 127.0.0.1:80/healthz)
[ "$code" = 200 ] && echo "OK healthz 200 after the cancelled reinstall" || echo "FAIL healthz $code after the cancelled reinstall"
[ "$AFTER_STATE" = running ] && echo "OK state running" || echo "FAIL state=$AFTER_STATE"

echo
echo "### 9a. user cancel is the only thing that says canceled"
curl -sS -b "$JAR" -X POST "$BASE/api/appstore/uninstall" -H 'Content-Type: application/json' -d '{"id":"nginx"}' >/dev/null
wait_state not_installed && echo "clean"
curl -sS -b "$JAR" -X POST "$BASE/api/appstore/install" -H 'Content-Type: application/json' -d '{"id":"nginx"}' >/dev/null
sleep 1
curl -sS -b "$JAR" -X POST "$BASE/api/appstore/cancel" -H 'Content-Type: application/json' -d '{"id":"nginx"}' >/dev/null
sleep 8
CJ=$(curl -sS -b "$JAR" "$BASE/api/jobs?limit=1" | jget 'd["jobs"][0]["id"]')
curl -sS -b "$JAR" "$BASE/api/jobs/$CJ" | jget '(d["status"], d.get("cancel_requested"), d.get("message",""))'
echo "^ expect ('canceled', True, ...)"

echo
echo "### 9b. agent drops mid-run: failed + executor_unavailable, not canceled"
curl -sS -b "$JAR" -X POST "$BASE/api/appstore/uninstall" -H 'Content-Type: application/json' -d '{"id":"nginx"}' >/dev/null
wait_state not_installed && echo "clean"
curl -sS -b "$JAR" -X POST "$BASE/api/appstore/install" -H 'Content-Type: application/json' -d '{"id":"nginx"}' >/dev/null
sleep 1
systemctl stop saopanel-agent
sleep 6
DJ=$(curl -sS -b "$JAR" "$BASE/api/jobs?limit=1" | jget 'd["jobs"][0]["id"]')
curl -sS -b "$JAR" "$BASE/api/jobs/$DJ" | jget '(d["status"], d.get("cancel_requested"), d.get("message",""))'
echo "^ expect ('failed', False, 'executor_unavailable')"
systemctl start saopanel-agent; waitup && echo "agent back"

echo
echo "### 9c. agent offline at submit: executor_unavailable, no residue"
systemctl stop saopanel-agent; sleep 2
curl -sS -b "$JAR" -X POST "$BASE/api/appstore/install" -H 'Content-Type: application/json' -d '{"id":"nginx"}'; echo
sleep 4
J=$(curl -sS -b "$JAR" "$BASE/api/jobs?limit=1" | jget 'd["jobs"][0]["id"]')
echo "job=$J"; curl -sS -b "$JAR" "$BASE/api/jobs/$J"; echo
curl -sS -b "$JAR" "$BASE/api/appstore/apps"; echo
systemctl start saopanel-agent; waitup && echo "agent back online"

echo
echo "### done $(date)"
