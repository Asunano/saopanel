#!/usr/bin/env bash
# P6 cutover smoke: the panel's old domain HTTP modules are retired while the
# agent v1 reads still work. It runs against one panel+agent container.
set -uo pipefail
ROOT=$(cd "$(dirname "$0")/.." && pwd)
cd "$ROOT" || exit 1
IMAGE=${IMAGE:-saopanel:p6-cutover}
CONTAINER=${CONTAINER:-p6-cutover}
VOLUME=${VOLUME:-p6-cutover-root}
HOST_PORT=${HOST_PORT:-18107}
ADMIN_PASS=${ADMIN_PASS:-P6-cutover-123}
BASE_URL=http://127.0.0.1:$HOST_PORT
JAR=$(mktemp); BODY=$(mktemp)
trap 'rm -f "$JAR" "$BODY"' EXIT
FAILS=0; CHECKS=0
pass() { CHECKS=$((CHECKS+1)); echo "PASS $1"; }
fail() { CHECKS=$((CHECKS+1)); FAILS=$((FAILS+1)); echo "FAIL $1: $2"; }
cleanup() { docker rm -f "$CONTAINER" >/dev/null 2>&1 || true; docker volume rm "$VOLUME" >/dev/null 2>&1 || true; }
[ "${KEEP:-0}" = 1 ] || trap 'cleanup; rm -f "$JAR" "$BODY"' EXIT

docker rm -f "$CONTAINER" >/dev/null 2>&1 || true
docker volume rm "$VOLUME" >/dev/null 2>&1 || true
docker volume create "$VOLUME" >/dev/null
docker run -d --name "$CONTAINER" -p "$HOST_PORT:8080" -e SAOPANEL_ENTRANCE=off \
  -v "$VOLUME:/opt/saopanel" "$IMAGE" >/dev/null || { echo "FAIL docker run"; exit 1; }
for _ in $(seq 1 60); do
  code=$(curl -s -o /dev/null -w '%{http_code}' "$BASE_URL/healthz" || true)
  [ "$code" = 200 ] && break
  sleep 1
done
[ "$code" = 200 ] || { echo "FAIL healthz=$code"; docker logs "$CONTAINER" | tail -20; exit 1; }

csrf() { awk '$6=="saopanel_csrf"{print $7}' "$JAR"; }
curl -sS -c "$JAR" -b "$JAR" "$BASE_URL/api/auth/session" >/dev/null
curl -sS -c "$JAR" -b "$JAR" -H "X-CSRF-Token: $(csrf)" -H 'Content-Type: application/json' \
  -d "{\"username\":\"admin\",\"password\":\"$ADMIN_PASS\"}" "$BASE_URL/api/auth/setup" >/dev/null 2>&1 || true
curl -sS -c "$JAR" -b "$JAR" -H "X-CSRF-Token: $(csrf)" -H 'Content-Type: application/json' \
  -d "{\"username\":\"admin\",\"password\":\"$ADMIN_PASS\"}" "$BASE_URL/api/auth/login" >/dev/null

get() { curl -sS -b "$JAR" -o "$BODY" -w '%{http_code}' "$BASE_URL$1"; }
post() { curl -sS -b "$JAR" -o "$BODY" -w '%{http_code}' -H "X-CSRF-Token: $(csrf)" -H 'Content-Type: application/json' -d "${2:-{}}" "$BASE_URL$1"; }

check_retired() { # path
  code=$(get "$1")
  if [ "$code" = 404 ] && grep -q '"code":"not_found"' "$BODY"; then pass "old $1 -> 404"; else fail "old $1" "$code $(head -c 160 "$BODY")"; fi
}
check_ok() { code=$(get "$1"); if [ "$code" = 200 ]; then pass "v1 $1 -> 200"; else fail "v1 $1" "$code $(head -c 160 "$BODY")"; fi }

check_retired /api/file/roots
check_retired /api/database/servers
check_retired /api/cron/tasks
check_ok /api/v1/files?path=/opt/saopanel/www
check_ok /api/v1/database/servers
check_ok /api/v1/cron/tasks

check_retired /api/jobs
code=$(post /api/jobs '{"kind":"probe"}')
if [ "$code" = 404 ] && grep -q '"code":"not_found"' "$BODY"; then pass "panel job create retired"; else fail "panel job create" "$code $(head -c 160 "$BODY")"; fi
code=$(post /api/jobs/j1/cancel '{}')
if [ "$code" = 404 ] && grep -q '"code":"not_found"' "$BODY"; then pass "panel job cancel retired"; else fail "panel job cancel" "$code $(head -c 160 "$BODY")"; fi
code=$(post /api/database/databases '{"id":"x","engine":"sqlite","sqlite_path":"/tmp/x.db"}')
if [ "$code" = 404 ]; then pass "sqlite register retired (module gone)"; else fail "sqlite register" "$code $(head -c 160 "$BODY")"; fi

echo "-------------------------------------------"
if [ "$FAILS" -eq 0 ]; then echo "P6 CUTOVER PASS ($CHECKS checks)"; exit 0; fi
echo "P6 CUTOVER FAIL ($FAILS/$CHECKS)"; exit 1
