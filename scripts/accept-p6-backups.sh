#!/usr/bin/env bash
# P6 panel backup E2E: agent status/run/download; panel old route closed.
set -uo pipefail
ROOT=$(cd "$(dirname "$0")/.." && pwd); cd "$ROOT" || exit 1
IMAGE=${IMAGE:-saopanel:formal-latest}; CONTAINER=${CONTAINER:-p6-bak}; VOLUME=${VOLUME:-p6-bak-root}
PORT=${PORT:-18116}; BASE_URL=http://127.0.0.1:$PORT; ADMIN_PASS=${ADMIN_PASS:-P6-bak-123}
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
	code=$(req GET /api/v1/logs/panel-backups)
	[ "$code" = 200 ] && break
	grep -q node_required "$BODY" || break
	sleep 1
done
[ "$code" = 200 ] && pass "agent panel backup status 200" || fail "backup status" "$code $(cat "$BODY")"
code=$(req POST /api/v1/logs/panel-backups/run)
name=$(jget data.name)
[ "$code" = 200 ] && [ -n "$name" ] && pass "agent panel backup run name=$name" || fail "backup run" "$code $(cat "$BODY")"
code=$(curl -sS -b "$JAR" -o "$T/file.db" -w '%{http_code}' "$BASE_URL/api/v1/logs/panel-backups/download?name=$name")
size=$(wc -c <"$T/file.db")
[ "$code" = 200 ] && [ "$size" -gt 0 ] && pass "agent panel backup download bytes=$size" || fail "backup download" "$code size=$size"
code=$(req GET /api/logs/panel-backups)
[ "$code" = 404 ] && pass "panel old backup 404" || fail "panel old backup" "$code $(cat "$BODY")"
echo "-------------------------------------------"
if [ "$FAILS" -eq 0 ]; then echo "P6 BACKUPS PASS ($CHECKS checks)"; exit 0; fi
echo "P6 BACKUPS FAIL ($FAILS/$CHECKS)"; exit 1
