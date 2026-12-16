#!/usr/bin/env bash
# P6 logs lifecycle E2E: agent owns policy/rotation; panel old route is closed.
set -uo pipefail
ROOT=$(cd "$(dirname "$0")/.." && pwd); cd "$ROOT" || exit 1
IMAGE=${IMAGE:-saopanel:formal-latest}; CONTAINER=${CONTAINER:-p6-logs}; VOLUME=${VOLUME:-p6-logs-root}
PORT=${PORT:-18114}; BASE_URL=http://127.0.0.1:$PORT; ADMIN_PASS=${ADMIN_PASS:-P6-logs-123}
JAR=$(mktemp); BODY=$(mktemp); HDR=$(mktemp); T=$(mktemp -d)
trap 'rm -f "$JAR" "$BODY" "$HDR"; rm -rf "$T"; [ "${KEEP:-0}" = 1 ] || { docker rm -f "$CONTAINER" >/dev/null 2>&1 || true; docker volume rm "$VOLUME" >/dev/null 2>&1 || true; }' EXIT
FAILS=0; CHECKS=0
pass(){ CHECKS=$((CHECKS+1)); echo "PASS $1"; }
fail(){ CHECKS=$((CHECKS+1)); FAILS=$((FAILS+1)); echo "FAIL $1: $2"; }
docker rm -f "$CONTAINER" >/dev/null 2>&1 || true; docker volume rm "$VOLUME" >/dev/null 2>&1 || true
docker volume create "$VOLUME" >/dev/null
docker run -d --name "$CONTAINER" -p "$PORT:8080" -e SAOPANEL_ENTRANCE=off -v "$VOLUME:/opt/saopanel" "$IMAGE" >/dev/null
for _ in $(seq 1 60); do code=$(curl -s -o /dev/null -w '%{http_code}' "$BASE_URL/healthz" || true); [ "$code" = 200 ] && break; sleep 1; done
[ "$code" = 200 ] || { echo "FAIL healthz=$code"; exit 1; }
csrf(){ awk '$6=="saopanel_csrf"{print $7}' "$JAR"; }
curl -sS -c "$JAR" -b "$JAR" "$BASE_URL/api/auth/session" >/dev/null
curl -sS -c "$JAR" -b "$JAR" -H "X-CSRF-Token: $(csrf)" -H 'Content-Type: application/json' -d "{\"username\":\"admin\",\"password\":\"$ADMIN_PASS\"}" "$BASE_URL/api/auth/setup" >/dev/null 2>&1 || true
curl -sS -c "$JAR" -b "$JAR" -H "X-CSRF-Token: $(csrf)" -H 'Content-Type: application/json' -d "{\"username\":\"admin\",\"password\":\"$ADMIN_PASS\"}" "$BASE_URL/api/auth/login" >/dev/null
req(){ local method=$1 path=$2 data=${3-}; local args=(-sS --max-time 120 -X "$method" -b "$JAR" -c "$JAR" -D "$HDR" -o "$BODY" -w '%{http_code}'); [ -n "$data" ] && args+=(-H 'Content-Type: application/json' --data-binary "@$data"); local c; c=$(csrf); [ -n "$c" ] && args+=(-H "X-CSRF-Token: $c"); curl "${args[@]}" "$BASE_URL$path"; }
jget(){ python3 - "$BODY" "$1" <<'EOF'
import json,sys,re
try:d=json.load(open(sys.argv[1]))
except Exception:print('');raise SystemExit
cur=d
for k in sys.argv[2].split('.'):
    if not k:continue
    m=re.match(r'^([^\[]+)(?:\[(\d+)\])?$',k)
    if not m:print('');raise SystemExit
    cur=cur.get(m.group(1)) if isinstance(cur,dict) else None
    if m.group(2) is not None:cur=cur[int(m.group(2))] if isinstance(cur,list) and int(m.group(2))<len(cur) else None
    if cur is None:print('');raise SystemExit
print(json.dumps(cur,separators=(',',':')) if isinstance(cur,(dict,list)) else cur)
EOF
}
for _ in $(seq 1 15); do
	code=$(req GET /api/v1/logs/lifecycle)
	[ "$code" = 200 ] && break
	grep -q node_required "$BODY" || break
	sleep 1
done
[ "$code" = 200 ] && pass "agent lifecycle GET 200" || fail "agent lifecycle GET" "$code $(cat "$BODY")"
cat >"$T/policy.json" <<'EOF'
{"enabled":true,"dirs":["/opt/saopanel/log"],"max_size_mb":1,"max_age_days":7,"keep_files":3,"compress":true,"schedule":"daily"}
EOF
code=$(req PUT /api/v1/logs/lifecycle "$T/policy.json")
max=$(jget data.policy.max_size_mb)
[ "$code" = 200 ] && [ "$max" = 1 ] && pass "agent lifecycle PUT 200" || fail "agent lifecycle PUT" "$code $(cat "$BODY")"
docker exec "$CONTAINER" sh -c 'mkdir -p /opt/saopanel/log && dd if=/dev/zero of=/opt/saopanel/log/p6test.log bs=1M count=2 2>/dev/null'
code=$(req POST /api/v1/logs/lifecycle/run)
rot=$(jget data.rotated)
[ "$code" = 200 ] && [ "$rot" -ge 1 ] 2>/dev/null && pass "agent lifecycle run rotated=$rot" || fail "agent lifecycle run" "$code $(cat "$BODY")"
files=$(docker exec "$CONTAINER" sh -c 'ls /opt/saopanel/log/p6test.log* 2>/dev/null' || true)
set -- $files
[ "$#" -ge 2 ] && pass "agent rotation files" || fail "agent rotation files" "$files"
code=$(req GET /api/logs/lifecycle)
[ "$code" = 404 ] && pass "panel old lifecycle 404" || fail "panel old lifecycle" "$code $(cat "$BODY")"
echo "-------------------------------------------"
if [ "$FAILS" -eq 0 ]; then echo "P6 LOGS PASS ($CHECKS checks)"; exit 0; fi
echo "P6 LOGS FAIL ($FAILS/$CHECKS)"; exit 1
