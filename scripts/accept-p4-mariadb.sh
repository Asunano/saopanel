#!/usr/bin/env bash
#
# P4e MariaDB database users/grants/password E2E.
#
# This acceptance runs the formal panel image against a real mariadb:11 server
# and exercises the account surface through the panel's authenticated BFF:
#
#   GET    /api/v1/database/servers/maria1/users?database=appdb
#   POST   /api/v1/database/servers/maria1/users
#   GET    /api/v1/database/servers/maria1/users/p4e_user/grants?database=appdb&host=%25
#   POST   /api/v1/database/servers/maria1/users/p4e_user/grants
#   PUT    /api/v1/database/servers/maria1/users/p4e_user/password
#   DELETE /api/v1/database/servers/maria1/users/p4e_user?host=%25&confirm=p4e_user
#
# The registered server is "adopted": its admin DSN is sent once in the create
# body, stored by the agent at <root>/state/secrets/databases/maria1.dsn (0600)
# and never read back through the API. Every mutation is cross-checked with a
# direct `mariadb` query inside the fixture container, so an API 2xx that did
# not reach the engine is still a failure.
#
# Usage:
#   ./scripts/accept-p4-mariadb.sh
#   IMAGE=saopanel:formal-latest ./scripts/accept-p4-mariadb.sh
#   KEEP=1 ADMIN_PASS=... ./scripts/accept-p4-mariadb.sh
#
# Environment:
#   IMAGE             panel image (default saopanel:formal-latest).
#   MARIADB_IMAGE     database image (default mariadb:11; must exist locally,
#                     this acceptance never pulls).
#   NET               docker network (default p4e-db-net).
#   MARIADB_CONTAINER fixture database container (default p4e-mariadb).
#   PANEL_CONTAINER   panel container (default p4e-db-panel).
#   PANEL_VOLUME      panel data volume (default p4e-db-root).
#   MARIADB_VOLUME    database data volume (default p4e-db-mariadb).
#   HOST_PORT         host port mapped to the panel's 8080 (default 18093).
#   ENTRANCE          SAOPANEL_ENTRANCE for the panel (default off).
#   ADMIN_USER        panel administrator (default admin).
#   ADMIN_PASS        panel administrator password. Default random for a fresh
#                     volume; KEEP=1 requires it because the kept volume's
#                     password cannot be recovered.
#   MARIADB_ROOT_PASS fixture root password (default Root-pass-123).
#   DB_USER/DB_HOST/DB_PASS/DB_NEW_PASS/DB_NAME
#                     fixture account, schema and passwords.
#   SERVER_ID         registered server id (default maria1).
#   KEEP=1            keep the panel/database containers, network and volumes
#                     after the run (also on failure, for inspection).
#   KEEP_TMP=1        keep the script's temp directory.
#   WAIT_SECS         readiness budget in seconds (default 180).
#
# Requires: docker CLI, curl, python3.
#
# Protocol notes (read from the code before writing this):
#   * GET /api/auth/session issues the saopanel_csrf cookie; every unsafe
#     request repeats it in X-CSRF-Token (double submit, csrf.go).
#   * POST /api/auth/setup creates the first admin but does not log in; the
#     script then POSTs /api/auth/login like the other P4e scripts.
#   * /api/v1/database/* is the BFF proxy to the agent. Reads are session-only;
#     the five account mutations are admin-gated, need the CSRF cookie and are
#     forwarded with a BFF-minted approval token. The create of the registry row
#     is database.write; user create and grant are write; user delete, grant
#     revoke and password are destructive.
#   * The agent reads the admin DSN only from
#     <root>/state/secrets/databases/<id>.dsn. This script never asks the API
#     for it and never prints it; request bodies are written to 0600 files and
#     passed to curl with --data-binary @file, so the DSN is not in argv either.
#   * Fixture passwords are passed to the database container through a 0600
#     --env-file, not through `docker run -e` argv; the root queries use the
#     container's own MARIADB_ROOT_PASSWORD variable. Login probes write a 0600
#     defaults file inside the container over stdin.
#   * MariaDB's entrypoint answers ping during the temporary init server; a
#     successful ping is not readiness. Readiness is a root SELECT that also
#     proves appdb and root@% exist.
#   * GET users is server-wide, so the optional ?database= is validated but the
#     list still contains root. The grants read needs host=%25 in the URL to
#     reach the engine as "%".
#
set -uo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
cd "$ROOT" || exit 1

IMAGE=${IMAGE:-saopanel:formal-latest}
MARIADB_IMAGE=${MARIADB_IMAGE:-mariadb:11}
NET=${NET:-p4e-db-net}
MARIADB_CONTAINER=${MARIADB_CONTAINER:-p4e-mariadb}
PANEL_CONTAINER=${PANEL_CONTAINER:-p4e-db-panel}
PANEL_VOLUME=${PANEL_VOLUME:-p4e-db-root}
MARIADB_VOLUME=${MARIADB_VOLUME:-p4e-db-mariadb}
HOST_PORT=${HOST_PORT:-18093}
BASE_URL=http://127.0.0.1:$HOST_PORT
ENTRANCE=${ENTRANCE:-off}
ADMIN_USER=${ADMIN_USER:-admin}
ADMIN_PASS=${ADMIN_PASS:-}
WAIT_SECS=${WAIT_SECS:-180}
KEEP=${KEEP:-0}
KEEP_TMP=${KEEP_TMP:-0}

MARIADB_ROOT_PASS=${MARIADB_ROOT_PASS:-Root-pass-123}
DB_NAME=${DB_NAME:-appdb}
SERVER_ID=${SERVER_ID:-maria1}
DB_USER=${DB_USER:-p4e_user}
DB_HOST=${DB_HOST:-%}
DB_PASS=${DB_PASS:-User-pass-123}
DB_NEW_PASS=${DB_NEW_PASS:-New-pass-123}

# Keep the fixture DSN and passwords out of child argv and out of any preview.
export MARIADB_ROOT_PASS ADMIN_PASS DB_PASS DB_NEW_PASS
DSN_VALUE="root:${MARIADB_ROOT_PASS}@tcp(${MARIADB_CONTAINER}:3306)/${DB_NAME}"
export DSN_VALUE

TMP=$(mktemp -d "${TMPDIR:-/tmp}/accept-p4e-mariadb.XXXXXX") || exit 1
chmod 700 "$TMP"
JAR=$TMP/cookies.txt
HDR=$TMP/headers.txt
BODY=$TMP/body.bin
ENVFILE=$TMP/mariadb.env
SERVER_JSON=$TMP/server.json
USER_JSON=$TMP/user.json
GRANT_JSON=$TMP/grant.json
PASSWORD_JSON=$TMP/password.json
SETUP_JSON=$TMP/setup.json
LOGIN_JSON=$TMP/login.json
: >"$JAR"

STEP=0
FAILS=0
NOTES=0
REUSED_PANEL=0
REUSED_MARIADB=0
PANEL_CREATED=0
MARIADB_CREATED=0
NET_CREATED=0

say() { printf '%s\n' "$*"; }
hr() { printf '%s\n' '---------------------------------------------------------------------------'; }

redact() {
	python3 -c '
import os, re, sys
text = sys.stdin.read()
for key in ("MARIADB_ROOT_PASS", "ADMIN_PASS", "DB_PASS", "DB_NEW_PASS", "DSN_VALUE"):
    value = os.environ.get(key, "")
    if value:
        text = text.replace(value, "<redacted>")
text = re.sub(r"IDENTIFIED BY PASSWORD\s+\x27[^\x27]*\x27",
              "IDENTIFIED BY PASSWORD \x27<redacted>\x27", text, flags=re.IGNORECASE)
sys.stdout.write(text)
'
}

body_preview() { # max chars -> redacted one-line body
	local n=${1:-260}
	tr -d '\r\n' <"$BODY" 2>/dev/null | cut -c1-"$n" | redact
}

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

has_text() { # haystack needle -> 0 when the literal needle occurs
	case "$1" in
	*"$2"*) return 0 ;;
	esac
	return 1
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

error_code() {
	python3 - "$BODY" <<'PY'
import json
import sys

try:
    doc = json.load(open(sys.argv[1], "rb"))
except Exception:
    print("")
    raise SystemExit(0)
err = doc.get("error")
if isinstance(err, dict):
    print(err.get("code", ""))
else:
    print("")
PY
}

user_list_has() { # user -> yes/no
	python3 - "$BODY" "$1" <<'PY'
import json
import sys

try:
    doc = json.load(open(sys.argv[1], "rb"))
except Exception:
    print("unreadable")
    raise SystemExit(0)
items = ((doc.get("data") or {}).get("items") or [])
print("yes" if any((i or {}).get("user") == sys.argv[2] for i in items) else "no")
PY
}

user_list_count() {
	python3 - "$BODY" <<'PY'
import json
import sys

try:
    doc = json.load(open(sys.argv[1], "rb"))
except Exception:
    print("?")
    raise SystemExit(0)
items = ((doc.get("data") or {}).get("items") or [])
print(len(items))
PY
}

grant_list_has() { # needle, case-insensitive -> yes/no
	python3 - "$BODY" "$1" <<'PY'
import json
import sys

try:
    doc = json.load(open(sys.argv[1], "rb"))
except Exception:
    print("unreadable")
    raise SystemExit(0)
items = ((doc.get("data") or {}).get("items") or [])
needle = sys.argv[2].lower()
print("yes" if any(needle in str(i).lower() for i in items) else "no")
PY
}

grant_list_count() {
	python3 - "$BODY" <<'PY'
import json
import sys

try:
    doc = json.load(open(sys.argv[1], "rb"))
except Exception:
    print("?")
    raise SystemExit(0)
items = ((doc.get("data") or {}).get("items") or [])
print(len(items))
PY
}

req() { # METHOD PATH [JSON_FILE] [use_csrf=1] -> prints status; body in $BODY
	local method=$1 path=$2 data=${3-} use_csrf=${4:-1}
	local args=(-sS --max-time 120 -X "$method" -b "$JAR" -c "$JAR"
		-D "$HDR" -o "$BODY" -w '%{http_code}')
	if [ -n "$data" ]; then
		args+=( -H 'Content-Type: application/json' --data-binary "@$data" )
	fi
	if [ "$use_csrf" = 1 ] && [ "$method" != GET ] && [ "$method" != HEAD ]; then
		local csrf
		csrf=$(cookie_value saopanel_csrf)
		[ -n "$csrf" ] && args+=( -H "X-CSRF-Token: $csrf" )
	fi
	curl "${args[@]}" "$BASE_URL$path"
}

header_value() { # lower-case name
	awk -v n="$1" 'BEGIN{IGNORECASE=1} {
		sub(/\r$/, "", $0)
		split($0, kv, ":")
		if (tolower(kv[1]) == n) {
			v = substr($0, length(kv[1]) + 2)
			gsub(/^[ \t]+|[ \t]+$/, "", v)
		}
	} END { print v }' "$HDR"
}

maria_sql() { # SQL -> tab-separated rows; root password stays in the container env
	docker exec "$MARIADB_CONTAINER" sh -c '
		MYSQL_PWD=$MARIADB_ROOT_PASSWORD exec mariadb -uroot \
			--batch --skip-column-names -e "$1"
	' sh "$1"
}

maria_user_count() {
	maria_sql "SELECT COUNT(*) FROM mysql.user WHERE User = '$DB_USER' AND Host = '$DB_HOST'" 2>/dev/null | tr -d '[:space:]'
}

maria_user_accounts() {
	maria_sql "SELECT CONCAT(User, '@', Host) FROM mysql.user WHERE User = '$DB_USER'" 2>/dev/null
}

maria_grants() {
	maria_sql "SHOW GRANTS FOR '$DB_USER'@'$DB_HOST'" 2>/dev/null
}

maria_login_ok() { # password -> yes/no; the password travels over stdin into a 0600 file
	local password=$1 out
	out=$(printf '[client]\nhost=127.0.0.1\nprotocol=tcp\nuser=%s\npassword=%s\n' \
		"$DB_USER" "$password" | docker exec -i "$MARIADB_CONTAINER" sh -c '
			umask 077
			cnf=$(mktemp /tmp/p4e-login.XXXXXX) || exit 1
			cat >"$cnf"
			if mariadb --defaults-extra-file="$cnf" --batch --skip-column-names \
				-e "SELECT 1" >/dev/null 2>&1; then
				printf yes
			else
				printf no
			fi
			rm -f "$cnf"
		' 2>/dev/null)
	[ "$out" = yes ] && printf yes || printf no
}

cleanup() {
	local rc=$?
	trap - EXIT INT TERM
	if [ "$KEEP" = 1 ]; then
		say "cleanup: kept containers $PANEL_CONTAINER/$MARIADB_CONTAINER, network $NET and volumes $PANEL_VOLUME/$MARIADB_VOLUME (KEEP=1)"
	else
		docker rm -f "$PANEL_CONTAINER" >/dev/null 2>&1 || true
		docker rm -f "$MARIADB_CONTAINER" >/dev/null 2>&1 || true
		docker network rm "$NET" >/dev/null 2>&1 || true
		docker volume rm "$PANEL_VOLUME" >/dev/null 2>&1 || true
		docker volume rm "$MARIADB_VOLUME" >/dev/null 2>&1 || true
		say "cleanup: removed containers $PANEL_CONTAINER/$MARIADB_CONTAINER, network $NET and volumes $PANEL_VOLUME/$MARIADB_VOLUME"
	fi
	if [ "$KEEP_TMP" = 1 ]; then
		say "kept temp dir: $TMP"
	else
		rm -rf "$TMP"
	fi
	exit "$rc"
}
trap cleanup EXIT INT TERM

# --------------------------------------------------------------------------
# 0. Prerequisites and lifecycle
# --------------------------------------------------------------------------
command -v curl >/dev/null || { say "curl not found"; exit 2; }
command -v python3 >/dev/null || { say "python3 not found"; exit 2; }
command -v docker >/dev/null || { say "docker not found"; exit 2; }
docker inspect "$IMAGE" >/dev/null 2>&1 || { say "panel image $IMAGE not found; build it first"; exit 2; }
docker inspect "$MARIADB_IMAGE" >/dev/null 2>&1 || {
	say "database image $MARIADB_IMAGE not present locally; this acceptance never pulls"
	exit 2
}

say "P4e MariaDB users/grants/password E2E"
say "panel image:  $IMAGE ($(docker image inspect "$IMAGE" --format '{{.Id}}' | cut -c8-19))"
say "mariadb image: $MARIADB_IMAGE ($(docker image inspect "$MARIADB_IMAGE" --format '{{.Id}}' | cut -c8-19))"
say "fixture: server=$SERVER_ID database=$DB_NAME user=$DB_USER host=$DB_HOST (passwords redacted)"
hr
printf '| # | step | expected | actual | verdict | evidence |\n'
printf '|---|------|----------|--------|---------|----------|\n'

if [ "$KEEP" = 1 ]; then
	if [ -z "$ADMIN_PASS" ]; then
		say "KEEP=1 needs ADMIN_PASS: the kept volume's admin password cannot be recovered"
		exit 2
	fi
else
	docker rm -f "$PANEL_CONTAINER" >/dev/null 2>&1 || true
	docker rm -f "$MARIADB_CONTAINER" >/dev/null 2>&1 || true
	docker network rm "$NET" >/dev/null 2>&1 || true
	docker volume rm "$PANEL_VOLUME" >/dev/null 2>&1 || true
	docker volume rm "$MARIADB_VOLUME" >/dev/null 2>&1 || true
fi

if [ -z "$ADMIN_PASS" ]; then
	ADMIN_PASS=$(python3 -c 'import secrets,string; a=string.ascii_letters+string.digits; print("".join(secrets.choice(a) for _ in range(24)))')
	export ADMIN_PASS
fi

if docker network inspect "$NET" >/dev/null 2>&1; then
	pass "docker network" "exists" "reused $NET" "both containers join this user-defined network"
else
	docker network create "$NET" >/dev/null || { say "cannot create network $NET"; exit 2; }
	NET_CREATED=1
	pass "docker network" "created" "created $NET" "both containers join this user-defined network"
fi

if docker inspect "$MARIADB_CONTAINER" >/dev/null 2>&1; then
	if [ "$KEEP" != 1 ]; then
		say "a container named $MARIADB_CONTAINER still exists and KEEP=0; remove it first"
		exit 2
	fi
	if [ -z "$(docker ps -q --filter "name=^/${MARIADB_CONTAINER}$")" ]; then
		docker start "$MARIADB_CONTAINER" >/dev/null || { say "cannot restart $MARIADB_CONTAINER"; exit 2; }
	fi
	REUSED_MARIADB=1
	pass "mariadb lifecycle" "up" "reused container" "KEEP=1; image=$MARIADB_IMAGE"
else
	if [ "$KEEP" = 1 ] && docker volume inspect "$MARIADB_VOLUME" >/dev/null 2>&1; then
		# A missing container with a kept volume may have an unknown root
		# password; remove it so the explicit fixture password is the one used.
		say "KEEP=1: container $MARIADB_CONTAINER is missing, removing orphan volume $MARIADB_VOLUME"
		docker volume rm "$MARIADB_VOLUME" >/dev/null 2>&1 || true
	fi
	docker volume create "$MARIADB_VOLUME" >/dev/null || { say "cannot create volume $MARIADB_VOLUME"; exit 2; }
	(
		umask 077
		{
			printf 'MARIADB_ROOT_PASSWORD=%s\n' "$MARIADB_ROOT_PASS"
			printf 'MARIADB_ROOT_HOST=%%\n'
			printf 'MARIADB_DATABASE=%s\n' "$DB_NAME"
		} >"$ENVFILE"
	)
	docker run -d --name "$MARIADB_CONTAINER" \
		--network "$NET" --network-alias "$MARIADB_CONTAINER" --hostname "$MARIADB_CONTAINER" \
		-v "$MARIADB_VOLUME:/var/lib/mysql" --env-file "$ENVFILE" \
		"$MARIADB_IMAGE" >/dev/null
	if [ $? -ne 0 ]; then
		fail "mariadb lifecycle" "container up" "docker run failed" "image=$MARIADB_IMAGE"
		exit 2
	fi
	MARIADB_CREATED=1
	pass "mariadb lifecycle" "container up" "created" "image=$MARIADB_IMAGE volume=$MARIADB_VOLUME network=$NET"
fi

# A kept container may predate a recreated network; attach it when needed.
docker network connect "$NET" "$MARIADB_CONTAINER" >/dev/null 2>&1 || true

# Ping succeeds during the entrypoint's temporary init server, so readiness is
# a root SELECT that also proves the configured schema exists.
ready=0
i=0
while [ "$i" -lt "$WAIT_SECS" ]; do
	if maria_sql "SELECT 1" >/dev/null 2>&1; then
		ready=1
		break
	fi
	sleep 2
	i=$((i + 2))
done
if [ "$ready" != 1 ]; then
	fail "mariadb ready" "root SELECT 1" "timeout ${WAIT_SECS}s" "check docker logs $MARIADB_CONTAINER"
	docker logs --tail 30 "$MARIADB_CONTAINER" 2>&1 | tail -30 | redact
	exit 2
fi
pass "mariadb ready" "root SELECT 1" "SELECT 1" "init server finished; root@localhost answers"

root_hosts=$(maria_sql "SELECT Host FROM mysql.user WHERE User = 'root' ORDER BY Host" 2>/dev/null | tr '\n' ',' | sed 's/,$//')
if has_text ",$root_hosts," ",%," || [ "$root_hosts" = "%" ]; then
	pass "root@% exists" "% in root hosts" "$root_hosts" "MARIADB_ROOT_HOST=% applied by the entrypoint"
else
	fail "root@% exists" "% in root hosts" "$root_hosts" "the panel DSN connects from another container, so root@% is required"
fi

appdb_present=$(maria_sql "SELECT COUNT(*) FROM information_schema.schemata WHERE schema_name = '$DB_NAME'" 2>/dev/null | tr -d '[:space:]')
if [ "$appdb_present" = 1 ]; then
	pass "fixture schema" "$DB_NAME exists" "$DB_NAME exists" "MARIADB_DATABASE=$DB_NAME applied by the entrypoint"
else
	fail "fixture schema" "$DB_NAME exists" "${appdb_present:-absent}" "create it or rerun with a fresh volume"
fi

if ! docker inspect "$PANEL_CONTAINER" >/dev/null 2>&1; then
	if [ "$KEEP" = 1 ] && docker volume inspect "$PANEL_VOLUME" >/dev/null 2>&1; then
		# Without the container there is no way to learn the admin password of
		# an orphaned volume; KEEP=1 still requires a known fresh start.
		say "KEEP=1: container $PANEL_CONTAINER is missing, removing orphan volume $PANEL_VOLUME"
		docker volume rm "$PANEL_VOLUME" >/dev/null 2>&1 || true
	fi
	docker volume create "$PANEL_VOLUME" >/dev/null || { say "cannot create volume $PANEL_VOLUME"; exit 2; }
	docker run -d --name "$PANEL_CONTAINER" \
		--network "$NET" -p "$HOST_PORT:8080" \
		-e SAOPANEL_ENTRANCE="$ENTRANCE" \
		-v "$PANEL_VOLUME:/opt/saopanel" "$IMAGE" >/dev/null
	if [ $? -ne 0 ]; then
		fail "panel lifecycle" "container up" "docker run failed" "image=$IMAGE"
		exit 2
	fi
	PANEL_CREATED=1
	pass "panel lifecycle" "container up" "created" "image=$IMAGE volume=$PANEL_VOLUME port=$HOST_PORT"
else
	if [ -z "$(docker ps -q --filter "name=^/${PANEL_CONTAINER}$")" ]; then
		docker start "$PANEL_CONTAINER" >/dev/null || { say "cannot restart $PANEL_CONTAINER"; exit 2; }
	fi
	REUSED_PANEL=1
	pass "panel lifecycle" "up" "reused container" "KEEP=1; image=$IMAGE"
fi

docker network connect "$NET" "$PANEL_CONTAINER" >/dev/null 2>&1 || true

# --------------------------------------------------------------------------
# 1. Health, setup, login
# --------------------------------------------------------------------------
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
	fail "panel health" "200 + nodes_online>=1" "${code:-none} online=${online:-?}" "not ready in ${WAIT_SECS}s"
	docker logs --tail 40 "$PANEL_CONTAINER" 2>&1 | tail -40 | redact
	exit 2
fi
pass "panel health" "200 + nodes_online>=1" "200 online=$online" "healthz ready, agent linked"

code=$(req GET /api/auth/session)
setup_required=$(jget setup_required)
if [ "$code" = 200 ]; then
	pass "GET /api/auth/session" "200" "200" "setup_required=$setup_required csrf_cookie=$([ -n "$(cookie_value saopanel_csrf)" ] && echo yes || echo no)"
else
	fail "GET /api/auth/session" "200" "$code" "$(body_preview)"
	exit 2
fi

if [ "$setup_required" = true ]; then
	python3 - "$ADMIN_USER" "$ADMIN_PASS" <<'PY' >"$SETUP_JSON"
import json, sys
print(json.dumps({"username": sys.argv[1], "password": sys.argv[2]}))
PY
	code=$(req POST /api/auth/setup "$SETUP_JSON")
	if [ "$code" = 200 ]; then
		pass "POST /api/auth/setup" "200" "200" "user=$(jget user.username)"
	else
		fail "POST /api/auth/setup" "200" "$code" "$(body_preview)"
		exit 2
	fi
fi

python3 - "$ADMIN_USER" "$ADMIN_PASS" <<'PY' >"$LOGIN_JSON"
import json, sys
print(json.dumps({"username": sys.argv[1], "password": sys.argv[2]}))
PY
code=$(req POST /api/auth/login "$LOGIN_JSON")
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

# --------------------------------------------------------------------------
# 2. Register the adopted MariaDB server (DSN only in the request body)
# --------------------------------------------------------------------------
code=$(req GET "/api/v1/database/servers/$SERVER_ID")
if [ "$code" = 200 ] && [ "$(jget data.has_secret)" = true ]; then
	note "POST /api/v1/database/servers" "201 on a fresh run" "reused registered $SERVER_ID" "KEEP=1 keeps the row; the stored DSN is not read back"
else
	python3 - "$SERVER_ID" "$DB_NAME" "$MARIADB_CONTAINER" <<'PY' >"$SERVER_JSON"
import json, os, sys
server_id, db_name, host = sys.argv[1:4]
dsn = "root:%s@tcp(%s:3306)/%s" % (os.environ["MARIADB_ROOT_PASS"], host, db_name)
print(json.dumps({
    "id": server_id,
    "engine": "mariadb",
    "name": server_id,
    "listen": "%s:3306" % host,
    "management_mode": "adopted",
    "version": "11",
    "dsn": dsn,
}, separators=(",", ":")))
PY
	code=$(req POST /api/v1/database/servers "$SERVER_JSON")
	if [ "$code" = 201 ]; then
		has_secret=$(jget data.has_secret)
		if [ "$has_secret" = true ]; then
			pass "POST /api/v1/database/servers" "201 has_secret=true" "201 has_secret=true" "engine=mariadb mode=adopted id=$(jget data.id)"
		else
			fail "POST /api/v1/database/servers" "201 has_secret=true" "201 has_secret=$has_secret" "$(body_preview)"
		fi
	else
		fail "POST /api/v1/database/servers" "201 has_secret=true" "$code" "$(body_preview)"
		docker logs --tail 30 "$PANEL_CONTAINER" 2>&1 | tail -30 | redact
	fi
fi

code=$(req GET "/api/v1/database/servers/$SERVER_ID")
dsn_echo=$(python3 - "$BODY" <<'PY'
import json, os, sys
try:
    doc = json.load(open(sys.argv[1], "rb"))
except Exception:
    print("unreadable")
    raise SystemExit(0)
data = doc.get("data") or {}
secret = os.environ.get("MARIADB_ROOT_PASS", "")
raw = json.dumps(data)
print("yes" if (secret and secret in raw) or data.get("dsn") else "no")
PY
)
if [ "$code" = 200 ] && [ "$(jget data.has_secret)" = true ] && [ "$dsn_echo" = no ]; then
	pass "GET /api/v1/database/servers/$SERVER_ID" "200 has_secret=true, no dsn" "200 has_secret=true, no dsn" "the credential is not readable through the API"
else
	fail "GET /api/v1/database/servers/$SERVER_ID" "200 has_secret=true, no dsn" "$code dsn_echo=$dsn_echo" "$(body_preview)"
fi

secret_stat=$(docker exec "$PANEL_CONTAINER" sh -c '
	f=/opt/saopanel/state/secrets/databases/$1.dsn
	if [ -f "$f" ]; then printf "%s|%s" "$(stat -c %a "$f")" "$(stat -c %s "$f")"; else printf "missing"; fi
' sh "$SERVER_ID" 2>/dev/null)
if has_text "$secret_stat" "600|" && ! has_text "$secret_stat" "|0"; then
	pass "stored admin DSN" "0600, non-empty" "$secret_stat" "state/secrets/databases/$SERVER_ID.dsn (contents not read)"
else
	fail "stored admin DSN" "0600, non-empty" "${secret_stat:-missing}" "the agent needs the stored DSN to open the engine session"
fi

# --------------------------------------------------------------------------
# 3. Accounts: list, CSRF negative, create
# --------------------------------------------------------------------------
code=$(req GET "/api/v1/database/servers/$SERVER_ID/users?database=$DB_NAME")
count=$(user_list_count)
if [ "$code" = 200 ] && [ "$(user_list_has root)" = yes ]; then
	pass "GET users" "200, contains root" "200, $count items, root=yes" "server-wide list, database=$DB_NAME validated"
else
	fail "GET users" "200, contains root" "$code user=$(user_list_has root) count=$count" "$(body_preview)"
fi

python3 - "$DB_USER" "$DB_HOST" "$DB_PASS" "$DB_NAME" <<'PY' >"$USER_JSON"
import json, sys
user, host, password, database = sys.argv[1:5]
print(json.dumps({"user": user, "host": host, "password": password, "database": database}, separators=(",", ":")))
PY
stale=$(maria_user_count)
if [ "$stale" = 1 ]; then
	maria_sql "DROP USER '$DB_USER'@'$DB_HOST'" >/dev/null 2>&1 || true
	note "fixture reset before create" "no stale account" "dropped stale $DB_USER@$DB_HOST" "a failed prior run may have left the fixture account behind"
fi
code=$(req POST "/api/v1/database/servers/$SERVER_ID/users" "$USER_JSON" 0)
ecode=$(error_code)
if [ "$code" = 403 ] && [ "$ecode" = csrf_invalid ]; then
	pass "POST users without CSRF (negative)" "403 csrf_invalid" "403 csrf_invalid" "the double-submit gate rejects the write before the agent"
else
	fail "POST users without CSRF (negative)" "403 csrf_invalid" "$code ${ecode:-?}" "$(body_preview 180)"
fi

code=$(req POST "/api/v1/database/servers/$SERVER_ID/users" "$USER_JSON")
if [ "$code" = 201 ]; then
	created_user=$(jget data.user)
	created_host=$(jget data.host)
	if [ "$created_user" = "$DB_USER" ] && [ "$created_host" = "$DB_HOST" ]; then
		pass "POST users" "201 user@host" "201 $created_user@$created_host" "database=$DB_NAME adds the default DML grant"
	else
		fail "POST users" "201 $DB_USER@$DB_HOST" "201 ${created_user:-?}@${created_host:-?}" "$(body_preview)"
	fi
else
	fail "POST users" "201" "$code" "$(body_preview)"
fi

db_count=$(maria_user_count)
db_accounts=$(maria_user_accounts | tr '\n' ',' | sed 's/,$//')
if [ "$db_count" = 1 ]; then
	pass "cross-check user exists in MariaDB" "1 row" "1 row: $db_accounts" "SELECT ... FROM mysql.user inside $MARIADB_CONTAINER"
else
	fail "cross-check user exists in MariaDB" "1 row" "${db_count:-?} row(s): ${db_accounts:-none}" "the API 201 did not reach mysql.user"
fi

login=$(maria_login_ok "$DB_PASS")
if [ "$login" = yes ]; then
	pass "cross-check created user can log in" "login ok" "login ok" "TCP 127.0.0.1 as $DB_USER@$DB_HOST with the create password"
else
	fail "cross-check created user can log in" "login ok" "login failed" "the created account cannot authenticate"
fi

# The create-with-database path already grants SELECT, INSERT, UPDATE, DELETE;
# revoke only that fixture grant so the POST /grants below has a visible effect.
revoke_out=$(maria_sql "REVOKE SELECT, INSERT, UPDATE, DELETE ON \`$DB_NAME\`.* FROM '$DB_USER'@'$DB_HOST'" 2>&1)
revoke_rc=$?
grants_after_revoke=$(maria_grants)
if [ "$revoke_rc" = 0 ] && ! has_text "$(printf '%s' "$grants_after_revoke" | tr '[:lower:]' '[:upper:]')" "SELECT"; then
	note "fixture reset before grant" "no DML grant" "revoked create's default DML" "so POST /grants is observable instead of a no-op"
else
	fail "fixture reset before grant" "revoked create's default DML" "rc=$revoke_rc out=$(printf '%s' "$revoke_out" | tr '\n' ';' | cut -c1-120 | redact)" "cannot isolate the grant endpoint"
fi

# --------------------------------------------------------------------------
# 4. Grants: read, apply (with a real before/after), verify
# --------------------------------------------------------------------------
code=$(req GET "/api/v1/database/servers/$SERVER_ID/users/$DB_USER/grants?database=$DB_NAME&host=%25")
gcount=$(grant_list_count)
if [ "$code" = 200 ]; then
	pass "GET grants" "200" "200, $gcount items" "host=%25 decoded to %; no USAGE-only row"
else
	fail "GET grants" "200" "$code" "$(body_preview)"
fi

python3 - "$DB_USER" "$DB_HOST" "$DB_NAME" <<'PY' >"$GRANT_JSON"
import json, sys
user, host, database = sys.argv[1:4]
print(json.dumps({
    "user": user, "host": host, "database": database,
    "privileges": ["select", "insert"],
}, separators=(",", ":")))
PY
code=$(req POST "/api/v1/database/servers/$SERVER_ID/users/$DB_USER/grants" "$GRANT_JSON")
if [ "$code" = 204 ]; then
	pass "POST grants" "204" "204" "select, insert on $DB_NAME"
else
	fail "POST grants" "204" "$code" "$(body_preview)"
fi

grants_after=$(maria_grants)
upper_grants=$(printf '%s' "$grants_after" | tr '[:lower:]' '[:upper:]')
db_upper=$(printf '%s' "$DB_NAME" | tr '[:lower:]' '[:upper:]')
# MariaDB prints the password hash in the IDENTIFIED BY clause of SHOW GRANTS;
# it is not a plaintext credential, but keep it out of the report as well.
grants_evidence=$(printf '%s' "$grants_after" | sed -E "s/IDENTIFIED BY PASSWORD '[^']*'/IDENTIFIED BY PASSWORD '<redacted>'/g" | tr '\n' ';' | cut -c1-240)
if has_text "$upper_grants" "GRANT " && has_text "$upper_grants" "SELECT" &&
	has_text "$upper_grants" "INSERT" && has_text "$upper_grants" "ON \`$db_upper\`.*"; then
	pass "cross-check grant applied" "SELECT, INSERT on $DB_NAME" "SELECT, INSERT on $DB_NAME" "SHOW GRANTS inside $MARIADB_CONTAINER"
else
	fail "cross-check grant applied" "SELECT, INSERT on $DB_NAME" "$grants_evidence" "the API 204 did not change SHOW GRANTS"
fi

code=$(req GET "/api/v1/database/servers/$SERVER_ID/users/$DB_USER/grants?database=$DB_NAME&host=%25")
if [ "$code" = 200 ] && [ "$(grant_list_has SELECT)" = yes ] && [ "$(grant_list_has INSERT)" = yes ]; then
	pass "GET grants after apply" "200 with SELECT, INSERT" "200 with SELECT, INSERT" "panel-visible grant list matches the engine"
else
	fail "GET grants after apply" "200 with SELECT, INSERT" "$code select=$(grant_list_has SELECT) insert=$(grant_list_has INSERT)" "$(body_preview)"
fi

# --------------------------------------------------------------------------
# 5. Password change and old/new login probes
# --------------------------------------------------------------------------
python3 - "$DB_HOST" "$DB_NEW_PASS" "$DB_USER" <<'PY' >"$PASSWORD_JSON"
import json, sys
host, password, confirm = sys.argv[1:4]
print(json.dumps({"host": host, "password": password, "confirm": confirm}, separators=(",", ":")))
PY
code=$(req PUT "/api/v1/database/servers/$SERVER_ID/users/$DB_USER/password" "$PASSWORD_JSON")
if [ "$code" = 204 ]; then
	pass "PUT password" "204" "204" "confirm=$DB_USER"
else
	fail "PUT password" "204" "$code" "$(body_preview)"
fi

new_login=$(maria_login_ok "$DB_NEW_PASS")
old_login=$(maria_login_ok "$DB_PASS")
if [ "$new_login" = yes ] && [ "$old_login" = no ]; then
	pass "cross-check password changed" "new ok, old fails" "new ok, old fails" "two TCP login probes inside $MARIADB_CONTAINER"
else
	fail "cross-check password changed" "new ok, old fails" "new=$new_login old=$old_login" "the engine still accepts the old credential or rejects the new one"
fi

# --------------------------------------------------------------------------
# 6. Delete and residual check
# --------------------------------------------------------------------------
code=$(req DELETE "/api/v1/database/servers/$SERVER_ID/users/$DB_USER?host=%25&confirm=$DB_USER")
if [ "$code" = 204 ]; then
	pass "DELETE user" "204" "204" "host=%25 confirm=$DB_USER"
else
	fail "DELETE user" "204" "$code" "$(body_preview)"
fi

db_count=$(maria_user_count)
accounts=$(maria_user_accounts | tr '\n' ',' | sed 's/,$//')
if [ "$db_count" = 0 ]; then
	pass "cross-check user deleted" "0 rows" "0 rows" "mysql.user has no $DB_USER"
else
	fail "cross-check user deleted" "0 rows" "${db_count:-?} row(s): ${accounts:-none}" "the API 204 did not remove the account"
fi

login=$(maria_login_ok "$DB_NEW_PASS")
if [ "$login" = no ]; then
	pass "cross-check deleted user cannot log in" "login fails" "login fails" "the dropped account no longer authenticates"
else
	fail "cross-check deleted user cannot log in" "login fails" "login ok" "the account survived the DELETE"
fi

# --------------------------------------------------------------------------
# 7. Secret hygiene: no fixture credential in panel logs
# --------------------------------------------------------------------------
leaks=$(docker logs "$PANEL_CONTAINER" 2>&1 | python3 -c '
import os, sys
text = sys.stdin.read()
found = []
for key in ("MARIADB_ROOT_PASS", "ADMIN_PASS", "DB_PASS", "DB_NEW_PASS", "DSN_VALUE"):
    value = os.environ.get(key, "")
    if value and value in text:
        found.append(key)
print(",".join(found) if found else "none")
')
if [ "$leaks" = none ]; then
	pass "panel log hygiene" "no fixture secret" "none" "scanned docker logs for the root/admin/user passwords and the DSN"
else
	fail "panel log hygiene" "no fixture secret" "$leaks" "a credential reached the panel log"
fi

# --------------------------------------------------------------------------
# 8. Summary
# --------------------------------------------------------------------------
hr
if [ "$FAILS" = 0 ]; then
	say "RESULT: MARIADB USERS E2E PASS (${STEP} checks, 0 failed, ${NOTES} notes)"
	rc=0
else
	say "RESULT: MARIADB USERS E2E FAIL (${STEP} checks, ${FAILS} failed, ${NOTES} notes)"
	rc=1
fi
say "reused: panel=$REUSED_PANEL mariadb=$REUSED_MARIADB; KEEP=$KEEP"
if [ "$rc" != 0 ]; then
	say "failure diagnostics:"
	docker logs --tail 40 "$PANEL_CONTAINER" 2>&1 | tail -40 | redact
	say "--- mariadb (tail 20) ---"
	docker logs --tail 20 "$MARIADB_CONTAINER" 2>&1 | tail -20 | redact
fi
exit "$rc"
