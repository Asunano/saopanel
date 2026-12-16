#!/usr/bin/env bash
# P6 PostgreSQL DDL/introspection E2E.
set -uo pipefail
ROOT=$(cd "$(dirname "$0")/.." && pwd); cd "$ROOT" || exit 1
IMAGE=${IMAGE:-saopanel:formal-latest}; PGIMAGE=${PGIMAGE:-postgres:16-alpine}
NET=${NET:-p6-pg-net}; DB=${DB:-p6-pg}; PANEL=${PANEL:-p6-pg-panel}
VOLUME=${VOLUME:-p6-pg-root}; DBVOL=${DBVOL:-p6-pg-data}; PORT=${PORT:-18112}
BASE_URL=http://127.0.0.1:$PORT; ADMIN_PASS=${ADMIN_PASS:-P6-pg-123}; PG_PASS=${PG_PASS:-Pg-pass-123}
SCHEMA=${SCHEMA:-p6_schema}; TMP=$(mktemp -d); JAR=$TMP/jar; BODY=$TMP/body; HDR=$TMP/hdr
cleanup(){ [ "${KEEP:-0}" = 1 ] || { docker rm -f "$PANEL" "$DB" >/dev/null 2>&1 || true; docker volume rm "$VOLUME" "$DBVOL" >/dev/null 2>&1 || true; docker network rm "$NET" >/dev/null 2>&1 || true; }; rm -rf "$TMP"; }
trap cleanup EXIT
FAILS=0; CHECKS=0
pass(){ CHECKS=$((CHECKS+1)); echo "PASS $1"; }
fail(){ CHECKS=$((CHECKS+1)); FAILS=$((FAILS+1)); echo "FAIL $1: $2"; }
docker rm -f "$PANEL" "$DB" >/dev/null 2>&1 || true; docker volume rm "$VOLUME" "$DBVOL" >/dev/null 2>&1 || true; docker network rm "$NET" >/dev/null 2>&1 || true
docker network create "$NET" >/dev/null; docker volume create "$DBVOL" >/dev/null; docker volume create "$VOLUME" >/dev/null
docker run -d --name "$DB" --network "$NET" -e POSTGRES_PASSWORD="$PG_PASS" -e POSTGRES_DB=appdb -v "$DBVOL:/var/lib/postgresql/data" "$PGIMAGE" >/dev/null
for _ in $(seq 1 90); do docker exec "$DB" pg_isready -U postgres -d appdb >/dev/null 2>&1 && break; sleep 1; done
docker run -d --name "$PANEL" --network "$NET" -p "$PORT:8080" -e SAOPANEL_ENTRANCE=off -v "$VOLUME:/opt/saopanel" "$IMAGE" >/dev/null
for _ in $(seq 1 90); do code=$(curl -s -o /dev/null -w '%{http_code}' "$BASE_URL/healthz" || true); [ "$code" = 200 ] && break; sleep 1; done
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
python3 - "$PG_PASS" >"$TMP/server.json" <<'EOF'
import json,sys
print(json.dumps({"id":"p6pg","engine":"postgresql","name":"p6pg","listen":"p6-pg:5432","management_mode":"adopted","version":"16","dsn":f"postgres://postgres:{sys.argv[1]}@p6-pg:5432/appdb?sslmode=disable"},separators=(',',':')))
EOF
code=$(req POST /api/v1/database/servers "$TMP/server.json")
[ "$code" = 201 ] && pass "PG server adopt" || fail "PG server adopt" "$code $(cat "$BODY")"
printf '{"name":"%s"}' "$SCHEMA" >"$TMP/schema.json"
code=$(req POST /api/v1/database/servers/p6pg/databases "$TMP/schema.json")
id=$(jget data.id)
[ "$code" = 201 ] && [ -n "$id" ] && pass "PG schema create 201 id=$id" || fail "PG schema create" "$code $(cat "$BODY")"
[ -n "$id" ] || { echo "P6 PG DDL FAIL"; exit 1; }
docker exec -e PGPASSWORD="$PG_PASS" "$DB" psql -U postgres -d postgres -tAc "SELECT datname FROM pg_database WHERE datname='$SCHEMA'" >"$TMP/db.out" 2>/dev/null
grep -qx "$SCHEMA" "$TMP/db.out" && pass "PG CREATE DATABASE" || fail "PG CREATE DATABASE" "missing"
docker exec -e PGPASSWORD="$PG_PASS" "$DB" psql -U postgres -d "$SCHEMA" -c "CREATE TABLE t (id INT PRIMARY KEY, name TEXT)" >/dev/null 2>&1
code=$(req GET "/api/v1/database/databases/$id/schema")
tables=$(jget data.tables)
[ "$code" = 200 ] && echo "$tables" | grep -q '"t"' && pass "PG introspection table t" || fail "PG introspection" "$code $tables"
code=$(req GET /api/v1/database/servers/p6pg)
etag=$(awk 'tolower($1)=="etag:"{print $2}' "$HDR" | tr -d '\r')
enc=$(python3 -c 'import urllib.parse,sys;print(urllib.parse.quote(sys.argv[1],safe=""))' "$id")
code=$(curl -sS --max-time 60 -X DELETE -b "$JAR" -c "$JAR" -o "$BODY" -w '%{http_code}' -H "If-Match: $etag" -H "X-CSRF-Token: $(csrf)" "$BASE_URL/api/v1/database/databases/$enc?confirm=$enc")
[ "$code" = 204 ] || [ "$code" = 200 ] && pass "PG schema delete" || fail "PG schema delete" "$code $(cat "$BODY")"
docker exec -e PGPASSWORD="$PG_PASS" "$DB" psql -U postgres -d postgres -tAc "SELECT datname FROM pg_database WHERE datname='$SCHEMA'" >"$TMP/db.out" 2>/dev/null
[ ! -s "$TMP/db.out" ] && pass "PG DROP DATABASE" || fail "PG DROP DATABASE" "$(cat "$TMP/db.out")"
echo "-------------------------------------------"
if [ "$FAILS" -eq 0 ]; then echo "P6 PG DDL PASS ($CHECKS checks)"; exit 0; fi
echo "P6 PG DDL FAIL ($FAILS/$CHECKS)"; exit 1
