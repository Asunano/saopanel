#!/usr/bin/env bash
# P6 database DDL/introspection E2E: real MariaDB, agent-owned schema create,
# catalogue introspection, schema drop.
set -uo pipefail
ROOT=$(cd "$(dirname "$0")/.." && pwd); cd "$ROOT" || exit 1
IMAGE=${IMAGE:-saopanel:formal-latest}
MARIADB_IMAGE=${MARIADB_IMAGE:-mariadb:11}
NET=${NET:-p6-ddl-net}
DB=${DB:-p6-mariadb}
PANEL=${PANEL:-p6-ddl-panel}
VOLUME=${VOLUME:-p6-ddl-root}
DBVOL=${DBVOL:-p6-ddl-db}
PORT=${PORT:-18110}
BASE_URL=http://127.0.0.1:$PORT
ADMIN_PASS=${ADMIN_PASS:-P6-ddl-123}
ROOT_PASS=${ROOT_PASS:-Root-pass-123}
SCHEMA=${SCHEMA:-p6_schema}
TMP=$(mktemp -d); JAR=$TMP/jar; BODY=$TMP/body; HDR=$TMP/hdr
cleanup() { [ "${KEEP:-0}" = 1 ] || { docker rm -f "$PANEL" "$DB" >/dev/null 2>&1 || true; docker volume rm "$VOLUME" "$DBVOL" >/dev/null 2>&1 || true; docker network rm "$NET" >/dev/null 2>&1 || true; }; rm -rf "$TMP"; }
trap cleanup EXIT
FAILS=0; CHECKS=0
pass(){ CHECKS=$((CHECKS+1)); echo "PASS $1"; }
fail(){ CHECKS=$((CHECKS+1)); FAILS=$((FAILS+1)); echo "FAIL $1: $2"; }
req(){ local method=$1 path=$2 data=${3-}; local args=(-sS --max-time 120 -X "$method" -b "$JAR" -c "$JAR" -D "$HDR" -o "$BODY" -w '%{http_code}'); [ -n "$data" ] && args+=(-H 'Content-Type: application/json' --data-binary "@$data"); local csrf; csrf=$(awk '$6=="saopanel_csrf"{print $7}' "$JAR"); [ -n "$csrf" ] && args+=(-H "X-CSRF-Token: $csrf"); curl "${args[@]}" "$BASE_URL$path"; }
jget(){ python3 - "$BODY" "$1" <<'PY'
import json,sys,re
try: d=json.load(open(sys.argv[1]))
except Exception: print(''); raise SystemExit
cur=d
for k in sys.argv[2].split('.'):
    if not k: continue
    m=re.match(r'^([^\[]+)(?:\[(\d+)\])?$',k)
    if not m: print(''); raise SystemExit
    cur=cur.get(m.group(1)) if isinstance(cur,dict) else None
    if m.group(2) is not None: cur=cur[int(m.group(2))] if isinstance(cur,list) and int(m.group(2))<len(cur) else None
    if cur is None: print(''); raise SystemExit
print(cur if not isinstance(cur,(dict,list)) else json.dumps(cur,separators=(',',':')))
PY
}
# cleanup stale fixtures
docker rm -f "$PANEL" "$DB" >/dev/null 2>&1 || true
docker volume rm "$VOLUME" "$DBVOL" >/dev/null 2>&1 || true
docker network rm "$NET" >/dev/null 2>&1 || true
docker network create "$NET" >/dev/null
docker volume create "$DBVOL" >/dev/null; docker volume create "$VOLUME" >/dev/null
docker run -d --name "$DB" --network "$NET" -e MARIADB_ROOT_PASSWORD="$ROOT_PASS" -e MARIADB_ROOT_HOST=% -e MARIADB_DATABASE=appdb -v "$DBVOL:/var/lib/mysql" "$MARIADB_IMAGE" >/dev/null
for _ in $(seq 1 90); do docker exec "$DB" mariadb-admin ping -uroot -p"$ROOT_PASS" --silent >/dev/null 2>&1 && break; sleep 1; done
docker run -d --name "$PANEL" --network "$NET" -p "$PORT:8080" -e SAOPANEL_ENTRANCE=off -v "$VOLUME:/opt/saopanel" "$IMAGE" >/dev/null
for _ in $(seq 1 90); do code=$(curl -s -o /dev/null -w '%{http_code}' "$BASE_URL/healthz" || true); [ "$code" = 200 ] && break; sleep 1; done
[ "$code" = 200 ] || { echo "FAIL healthz=$code"; docker logs "$PANEL" | tail -20; exit 1; }
curl -sS -c "$JAR" -b "$JAR" "$BASE_URL/api/auth/session" >/dev/null
csrf=$(awk '$6=="saopanel_csrf"{print $7}' "$JAR")
curl -sS -c "$JAR" -b "$JAR" -H "X-CSRF-Token: $csrf" -H 'Content-Type: application/json' -d "{\"username\":\"admin\",\"password\":\"$ADMIN_PASS\"}" "$BASE_URL/api/auth/setup" >/dev/null 2>&1 || true
csrf=$(awk '$6=="saopanel_csrf"{print $7}' "$JAR")
curl -sS -c "$JAR" -b "$JAR" -H "X-CSRF-Token: $csrf" -H 'Content-Type: application/json' -d "{\"username\":\"admin\",\"password\":\"$ADMIN_PASS\"}" "$BASE_URL/api/auth/login" >/dev/null
python3 - "$ROOT_PASS" >"$TMP/server.json" <<'PY'
import json,sys
print(json.dumps({"id":"p6db","engine":"mariadb","name":"p6db","listen":"p6-mariadb:3306","management_mode":"adopted","version":"11","dsn":f"root:{sys.argv[1]}@tcp(p6-mariadb:3306)/appdb"},separators=(',',':')))
PY
code=$(req POST /api/v1/database/servers "$TMP/server.json")
[ "$code" = 201 ] && pass "server adopt" || fail "server adopt" "$code $(cat "$BODY")"
printf '{"name":"%s"}' "$SCHEMA" >"$TMP/schema.json"
code=$(req POST "/api/v1/database/servers/p6db/databases" "$TMP/schema.json")
id=$(jget data.id)
[ "$code" = 201 ] && [ -n "$id" ] && pass "schema create 201 id=$id" || fail "schema create" "$code $(cat "$BODY")"
[ -n "$id" ] || { echo "SMOKE FAIL"; exit 1; }
docker exec "$DB" mariadb -uroot -p"$ROOT_PASS" -N -e "SELECT SCHEMA_NAME FROM information_schema.SCHEMATA WHERE SCHEMA_NAME='$SCHEMA'" >"$TMP/db.out" 2>/dev/null
grep -qx "$SCHEMA" "$TMP/db.out" && pass "engine CREATE DATABASE" || fail "engine CREATE DATABASE" "missing"
docker exec "$DB" mariadb -uroot -p"$ROOT_PASS" -e "CREATE TABLE \`$SCHEMA\`.t (id INT PRIMARY KEY, name VARCHAR(20))" >/dev/null 2>&1
code=$(req GET "/api/v1/database/databases/$id/schema")
tables=$(jget data.tables)
[ "$code" = 200 ] && echo "$tables" | grep -q '"t"' && pass "schema introspection table t" || fail "schema introspection" "$code $tables"
etag=$(awk 'tolower($1)=="etag:"{print $2}' "$HDR" | tr -d '\r')
code=$(req GET /api/v1/database/servers/p6db)
etag=$(awk 'tolower($1)=="etag:"{print $2}' "$HDR" | tr -d '\r')
[ -n "$etag" ] || { fail "server etag" "missing"; etag='""'; }
# req above cannot add If-Match; do a direct call with the validator.
code=$(curl -sS --max-time 60 -X DELETE -b "$JAR" -c "$JAR" -o "$BODY" -w '%{http_code}' -H "If-Match: $etag" -H "X-CSRF-Token: $(awk '$6=="saopanel_csrf"{print $7}' "$JAR")" "$BASE_URL/api/v1/database/databases/$(python3 -c 'import urllib.parse,sys;print(urllib.parse.quote(sys.argv[1],safe=""))' "$id")?confirm=$(python3 -c 'import urllib.parse,sys;print(urllib.parse.quote(sys.argv[1],safe=""))' "$id")")
[ "$code" = 204 ] || [ "$code" = 200 ] && pass "schema delete" || fail "schema delete" "$code $(cat "$BODY")"
docker exec "$DB" mariadb -uroot -p"$ROOT_PASS" -N -e "SELECT SCHEMA_NAME FROM information_schema.SCHEMATA WHERE SCHEMA_NAME='$SCHEMA'" >"$TMP/db.out" 2>/dev/null
[ ! -s "$TMP/db.out" ] && pass "engine DROP DATABASE" || fail "engine DROP DATABASE" "$(cat "$TMP/db.out")"
echo "-------------------------------------------"
if [ "$FAILS" -eq 0 ]; then echo "P6 DB DDL PASS ($CHECKS checks)"; exit 0; fi
echo "P6 DB DDL FAIL ($FAILS/$CHECKS)"; exit 1
