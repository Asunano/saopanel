#!/usr/bin/env bash
# P6 cron E2E: v1 create -> run -> job succeeds -> root confirm.
set -uo pipefail
ROOT=$(cd "$(dirname "$0")/.." && pwd); cd "$ROOT" || exit 1
IMAGE=${IMAGE:-saopanel:formal-latest}; CONTAINER=${CONTAINER:-p6-cron}; VOLUME=${VOLUME:-p6-cron-root}
PORT=${PORT:-18111}; BASE_URL=http://127.0.0.1:$PORT; ADMIN_PASS=${ADMIN_PASS:-P6-cron-123}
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
jget(){ python3 - "$BODY" "$1" <<'PY'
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
PY
}
cat >"$T/create.json" <<'EOF'
{"id":"p6cron","name":"p6cron","expr":"0 0 1 1 *","command":"/bin/true","backend":"internal","overlap":"skip","timeout_sec":30,"enabled":true,"type":"shell","params":{},"catch_up":false,"run_as":"saopanel"}
EOF
for _ in $(seq 1 15); do
	code=$(req POST /api/v1/cron/tasks "$T/create.json")
	[ "$code" = 201 ] && break
	grep -q node_required "$BODY" || break
	sleep 1
done
[ "$code" = 201 ] && pass "cron create 201" || fail "cron create" "$code $(cat "$BODY")"
code=$(req POST /api/v1/cron/tasks/p6cron/run)
job=$(jget data.job_id)
[ "$code" = 202 ] && [ -n "$job" ] && pass "cron run 202 job=$job" || fail "cron run" "$code $(cat "$BODY")"
status=""
for _ in $(seq 1 60); do code=$(req GET "/api/v1/jobs/$job"); status=$(jget data.status); case "$status" in succeeded|failed|canceled|interrupted) break;; esac; sleep 1; done
[ "$status" = succeeded ] && pass "cron job succeeded" || fail "cron job" "status=$status $(cat "$BODY")"
code=$(req GET "/api/v1/cron/runs?task=p6cron&limit=5")
has=$(jget data.items)
[ "$code" = 200 ] && echo "$has" | grep -q "$job" && pass "cron run history" || fail "cron history" "$code $has"
cat >"$T/root.json" <<'EOF'
{"id":"p6root","name":"p6root","expr":"0 0 1 1 *","command":"/bin/true","backend":"internal","overlap":"skip","timeout_sec":30,"enabled":true,"type":"shell","params":{},"catch_up":false,"run_as":"root","confirm":"p6root"}
EOF
code=$(req POST /api/v1/cron/tasks "$T/root.json")
[ "$code" = 201 ] && pass "root create with confirm" || fail "root create" "$code $(cat "$BODY")"
code=$(req POST /api/v1/cron/tasks/p6root/run)
ecode=$(jget error.code)
[ "$code" = 422 ] && [ "$ecode" = args_invalid ] && pass "root run without confirm rejected" || fail "root run no confirm" "$code $ecode"
code=$(req POST "/api/v1/cron/tasks/p6root/run?confirm=p6root")
job2=$(jget data.job_id)
[ "$code" = 202 ] && [ -n "$job2" ] && pass "root run with confirm 202" || fail "root run confirm" "$code $(cat "$BODY")"
cat >"$T/sys.json" <<'EOF'
{"id":"p6sys","name":"p6sys","expr":"0 0 1 1 *","command":"/bin/true","backend":"system","overlap":"skip","timeout_sec":30,"enabled":true,"type":"shell","params":{},"catch_up":false,"run_as":"root","confirm":"p6sys"}
EOF
code=$(req POST /api/v1/cron/tasks "$T/sys.json")
[ "$code" = 201 ] && pass "system cron create 201" || fail "system cron create" "$code $(cat "$BODY")"
line=$(docker exec "$CONTAINER" cat /etc/cron.d/saopanel 2>/dev/null || true)
[ -n "$line" ] && echo "$line" | grep -q 'saopanel:p6sys' && pass "system cron drop-in" || fail "system cron drop-in" "$line"
echo "-------------------------------------------"
if [ "$FAILS" -eq 0 ]; then echo "P6 CRON PASS ($CHECKS checks)"; exit 0; fi
echo "P6 CRON FAIL ($FAILS/$CHECKS)"; exit 1
