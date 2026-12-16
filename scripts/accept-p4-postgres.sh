#!/usr/bin/env bash
#
# P4e PostgreSQL database users/grants/password E2E.
#
# This acceptance runs the formal panel image against a real postgres:16-alpine
# server and exercises the account surface through the panel's authenticated BFF:
#
#   GET    /api/v1/database/servers/pg1/users?database=appdb
#   POST   /api/v1/database/servers/pg1/users
#   GET    /api/v1/database/servers/pg1/users/p4e_user/grants?database=appdb&host=
#   POST   /api/v1/database/servers/pg1/users/p4e_user/grants
#   PUT    /api/v1/database/servers/pg1/users/p4e_user/password
#   DELETE /api/v1/database/servers/pg1/users/p4e_user?host=&confirm=p4e_user
#
# The registered server is "adopted": its admin DSN is sent once in the create
# body, stored by the agent at <root>/state/secrets/databases/pg1.dsn (0600)
# and never read back through the API. Every mutation is cross-checked with a
# direct `psql` query inside the fixture container, so an API 2xx that did not
# reach the engine is still a failure. Gate assertions are made through the
# container's own `pg_roles`, `has_table_privilege` and a real TCP password login.
#
# PostgreSQL notes this script encodes:
#   * A PostgreSQL role has no host part, so host is empty in every request.
#   * The creation grant is DML on ALL TABLES IN SCHEMA public plus an
#     ALTER DEFAULT PRIVILEGES companion. Because appdb.public starts empty, the
#     script creates one fixture table and revokes the create-time grant so the
#     POST /grants below has a visible, attributable effect.
#   * GET grants is the simplified role view (§9.4): attributes and
#     memberships, not table ACLs. The table ACL is read with
#     has_table_privilege instead.
#
# Usage:
#   ./scripts/accept-p4-postgres.sh
#   IMAGE=saopanel:formal-latest ./scripts/accept-p4-postgres.sh
#   KEEP=1 ADMIN_PASS=... ./scripts/accept-p4-postgres.sh
#
# Environment:
#   IMAGE             panel image (default saopanel:formal-latest).
#   PG_IMAGE          database image (default postgres:16-alpine; must exist
#                     locally, this acceptance never pulls).
#   NET               docker network (default p4e-pg-net).
#   PG_CONTAINER      fixture database container (default p4e-postgres).
#   PANEL_CONTAINER   panel container (default p4e-pg-panel).
#   PANEL_VOLUME      panel data volume (default p4e-pg-root).
#   PG_VOLUME         database data volume (default p4e-pg-data).
#   HOST_PORT         host port mapped to the panel's 8080 (default 18094).
#   ENTRANCE          SAOPANEL_ENTRANCE for the panel (default off).
#   ADMIN_USER        panel administrator (default admin).
#   ADMIN_PASS        panel administrator password. Default random for a fresh
#                     volume; KEEP=1 requires it because the kept volume's
#                     password cannot be recovered.
#   PG_ROOT_PASS      fixture superuser password (default Root-pass-123).
#   DB_USER/DB_PASS/DB_NEW_PASS/DB_NAME
#                     fixture role, schema and passwords (host is always empty).
#   SERVER_ID         registered server id (default pg1).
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
#     --env-file, not through `docker run -e` argv (equivalent to the briefing's
#     two -e variables). The admin queries run as the container's postgres role
#     over the unix socket, so they carry no password. Login probes write a 0600
#     pgpass file inside the container over stdin.
#   * pg_hba.conf trusts 127.0.0.1/::1, so login probes dial the container's
#     own network address; a loopback probe would accept any password.
#   * postgres:16-alpine's entrypoint answers on the unix socket before the
#     database is open to clients, so readiness is pg_isready plus a successful
#     root SELECT that also proves appdb exists.
#   * GET users is server-wide, so the optional ?database= is validated but the
#     list contains postgres. A PostgreSQL grant read needs host empty.
#
set -uo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
cd "$ROOT" || exit 1

IMAGE=${IMAGE:-saopanel:formal-latest}
PG_IMAGE=${PG_IMAGE:-postgres:16-alpine}
NET=${NET:-p4e-pg-net}
PG_CONTAINER=${PG_CONTAINER:-p4e-postgres}
PANEL_CONTAINER=${PANEL_CONTAINER:-p4e-pg-panel}
PANEL_VOLUME=${PANEL_VOLUME:-p4e-pg-root}
PG_VOLUME=${PG_VOLUME:-p4e-pg-data}
HOST_PORT=${HOST_PORT:-18094}
BASE_URL=http://127.0.0.1:$HOST_PORT
ENTRANCE=${ENTRANCE:-off}
ADMIN_USER=${ADMIN_USER:-admin}
ADMIN_PASS=${ADMIN_PASS:-}
WAIT_SECS=${WAIT_SECS:-180}
KEEP=${KEEP:-0}
KEEP_TMP=${KEEP_TMP:-0}

PG_ROOT_PASS=${PG_ROOT_PASS:-Root-pass-123}
DB_NAME=${DB_NAME:-appdb}
SERVER_ID=${SERVER_ID:-pg1}
DB_USER=${DB_USER:-p4e_user}
DB_HOST="" # a PostgreSQL role has no host part
DB_PASS=${DB_PASS:-User-pass-123}
DB_NEW_PASS=${DB_NEW_PASS:-New-pass-123}

# Keep the fixture DSN and passwords out of child argv and out of any preview.
export PG_ROOT_PASS ADMIN_PASS DB_PASS DB_NEW_PASS
DSN_VALUE="postgres://postgres:${PG_ROOT_PASS}@${PG_CONTAINER}:5432/${DB_NAME}?sslmode=disable"
export DSN_VALUE

TMP=$(mktemp -d "${TMPDIR:-/tmp}/accept-p4e-postgres.XXXXXX") || exit 1
chmod 700 "$TMP"
JAR=$TMP/cookies.txt
HDR=$TMP/headers.txt
BODY=$TMP/body.bin
ENVFILE=$TMP/postgres.env
SERVER_JSON=$TMP/server.json
USER_JSON=$TMP/user.json
BAD_HOST_JSON=$TMP/user-bad-host.json
GRANT_JSON=$TMP/grant.json
PASSWORD_JSON=$TMP/password.json
SETUP_JSON=$TMP/setup.json
LOGIN_JSON=$TMP/login.json
: >"$JAR"

STEP=0
FAILS=0
NOTES=0
REUSED_PANEL=0
REUSED_PG=0
PANEL_CREATED=0
PG_CREATED=0
NET_CREATED=0

say() { printf '%s\n' "$*"; }
hr() { printf '%s\n' '---------------------------------------------------------------------------'; }

redact() {
	python3 -c '
import os, re, sys
text = sys.stdin.read()
for key in ("PG_ROOT_PASS", "ADMIN_PASS", "DB_PASS", "DB_NEW_PASS", "DSN_VALUE"):
    value = os.environ.get(key, "")
    if value:
        text = text.replace(value, "<redacted>")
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

# --------------------------------------------------------------------------
# PostgreSQL fixture helpers: all queries run inside the fixture container as
# its postgres role over the unix socket, so no password is in any argv.
# --------------------------------------------------------------------------
pg_sql() { # database sql -> tab-separated rows
	docker exec "$PG_CONTAINER" psql -X -q -tA -U postgres -d "$1" -c "$2" 2>/dev/null
}

pg_exec() { # database sql -> the command's combined output (diagnostics keep it)
	docker exec "$PG_CONTAINER" psql -X -q -v ON_ERROR_STOP=1 -U postgres -d "$1" -c "$2" 2>&1
}

pg_user_count() {
	pg_sql "$DB_NAME" "SELECT count(*) FROM pg_roles WHERE rolname = '$DB_USER'" | tr -d '[:space:]'
}

pg_user_attrs() { # rolecanlogin|rolesuper, psql's own t/f rendering
	pg_sql "$DB_NAME" "SELECT rolcanlogin, rolsuper FROM pg_roles WHERE rolname = '$DB_USER'" |
		tr -d '[:space:]'
}

pg_table_priv() { # table privilege -> t/f
	pg_sql "$DB_NAME" "SELECT has_table_privilege('$DB_USER', 'public.$1', '$2')" | tr -d '[:space:]'
}

pg_login_ok() { # password -> yes/no; the password travels over stdin into a 0600 file
	# postgres:16-alpine's pg_hba.conf trusts 127.0.0.1/::1, so a loopback probe
	# would accept every password. Connecting to the container's own network
	# address instead matches "host all all all scram-sha-256" and really
	# authenticates. The pgpass first field is "*" so it matches that address.
	local password=$1 out
	out=$(printf '%s:%s:%s:%s:%s\n' "*" "5432" "$DB_NAME" "$DB_USER" "$password" |
		docker exec -i "$PG_CONTAINER" sh -c '
			umask 077
			f=$(mktemp /tmp/p4e-pgpass.XXXXXX) || exit 1
			cat >"$f"
			chmod 600 "$f"
			if PGPASSFILE=$f PGCONNECT_TIMEOUT=5 PGSSLMODE=disable \
				psql -X -q -w -h "$(hostname)" -p 5432 -U "$1" -d "$2" \
				-tAc "SELECT 1" >/dev/null 2>&1; then
				printf yes
			else
				printf no
			fi
			rm -f "$f"
		' sh "$DB_USER" "$DB_NAME" 2>/dev/null)
	[ "$out" = yes ] && printf yes || printf no
}

reset_fixture() { # drop anything a prior failed run (KEEP=1) left behind
	local count drop_owned drop_role drops
	count=$(pg_user_count)
	if [ "$count" = 1 ]; then
		drop_owned=$(pg_exec "$DB_NAME" "DROP OWNED BY \"$DB_USER\"" 2>&1)
		if has_text "$drop_owned" "ERROR"; then
			return 1
		fi
		drop_role=$(pg_exec "$DB_NAME" "DROP ROLE \"$DB_USER\"" 2>&1)
		if has_text "$drop_role" "ERROR"; then
			return 1
		fi
	fi
	drops=$(pg_exec "$DB_NAME" "DROP TABLE IF EXISTS public.p4e_probe, public.p4e_probe_new" 2>&1)
	if has_text "$drops" "ERROR"; then
		return 1
	fi
	return 0
}

cleanup() {
	local rc=$?
	trap - EXIT INT TERM
	if [ "$KEEP" = 1 ]; then
		say "cleanup: kept containers $PANEL_CONTAINER/$PG_CONTAINER, network $NET and volumes $PANEL_VOLUME/$PG_VOLUME (KEEP=1)"
	else
		docker rm -f "$PANEL_CONTAINER" >/dev/null 2>&1 || true
		docker rm -f "$PG_CONTAINER" >/dev/null 2>&1 || true
		docker network rm "$NET" >/dev/null 2>&1 || true
		docker volume rm "$PANEL_VOLUME" >/dev/null 2>&1 || true
		docker volume rm "$PG_VOLUME" >/dev/null 2>&1 || true
		say "cleanup: removed containers $PANEL_CONTAINER/$PG_CONTAINER, network $NET and volumes $PANEL_VOLUME/$PG_VOLUME"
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
docker inspect "$PG_IMAGE" >/dev/null 2>&1 || {
	say "database image $PG_IMAGE not present locally; this acceptance never pulls"
	exit 2
}

say "P4e PostgreSQL users/grants/password E2E"
say "panel image:  $IMAGE ($(docker image inspect "$IMAGE" --format '{{.Id}}' | cut -c8-19))"
say "postgres image: $PG_IMAGE ($(docker image inspect "$PG_IMAGE" --format '{{.Id}}' | cut -c8-19))"
say "fixture: server=$SERVER_ID database=$DB_NAME role=$DB_USER (no host; passwords redacted)"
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
	docker rm -f "$PG_CONTAINER" >/dev/null 2>&1 || true
	docker network rm "$NET" >/dev/null 2>&1 || true
	docker volume rm "$PANEL_VOLUME" >/dev/null 2>&1 || true
	docker volume rm "$PG_VOLUME" >/dev/null 2>&1 || true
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

if docker inspect "$PG_CONTAINER" >/dev/null 2>&1; then
	if [ "$KEEP" != 1 ]; then
		say "a container named $PG_CONTAINER still exists and KEEP=0; remove it first"
		exit 2
	fi
	if [ -z "$(docker ps -q --filter "name=^/${PG_CONTAINER}$")" ]; then
		docker start "$PG_CONTAINER" >/dev/null || { say "cannot restart $PG_CONTAINER"; exit 2; }
	fi
	REUSED_PG=1
	pass "postgres lifecycle" "up" "reused container" "KEEP=1; image=$PG_IMAGE"
else
	if [ "$KEEP" = 1 ] && docker volume inspect "$PG_VOLUME" >/dev/null 2>&1; then
		# A missing container with a kept volume has an unknown superuser
		# password; remove it so the explicit fixture password is the one used.
		say "KEEP=1: container $PG_CONTAINER is missing, removing orphan volume $PG_VOLUME"
		docker volume rm "$PG_VOLUME" >/dev/null 2>&1 || true
	fi
	docker volume create "$PG_VOLUME" >/dev/null || { say "cannot create volume $PG_VOLUME"; exit 2; }
	(
		umask 077
		{
			printf 'POSTGRES_PASSWORD=%s\n' "$PG_ROOT_PASS"
			printf 'POSTGRES_DB=%s\n' "$DB_NAME"
		} >"$ENVFILE"
	)
	docker run -d --name "$PG_CONTAINER" \
		--network "$NET" --network-alias "$PG_CONTAINER" --hostname "$PG_CONTAINER" \
		-v "$PG_VOLUME:/var/lib/postgresql/data" --env-file "$ENVFILE" \
		"$PG_IMAGE" >/dev/null
	if [ $? -ne 0 ]; then
		fail "postgres lifecycle" "container up" "docker run failed" "image=$PG_IMAGE"
		exit 2
	fi
	PG_CREATED=1
	pass "postgres lifecycle" "container up" "created" "image=$PG_IMAGE volume=$PG_VOLUME network=$NET"
fi

# A kept container may predate a recreated network; attach it when needed.
docker network connect "$NET" "$PG_CONTAINER" >/dev/null 2>&1 || true

# The entrypoint's init server answers on the unix socket first, so readiness
# also has to prove the configured database exists.
ready=0
isready_out=""
appdb_present=""
i=0
while [ "$i" -lt "$WAIT_SECS" ]; do
	isready_out=$(docker exec "$PG_CONTAINER" pg_isready -U postgres -d "$DB_NAME" 2>&1 | tr -d '\r')
	if pg_sql "$DB_NAME" "SELECT 1" >/dev/null 2>&1; then
		appdb_present=$(pg_sql "$DB_NAME" "SELECT count(*) FROM pg_database WHERE datname = '$DB_NAME'" | tr -d '[:space:]')
		if [ "$appdb_present" = 1 ]; then
			ready=1
			break
		fi
	fi
	sleep 2
	i=$((i + 2))
done
if [ "$ready" != 1 ]; then
	fail "postgres ready" "pg_isready + appdb" "timeout ${WAIT_SECS}s" "check docker logs $PG_CONTAINER"
	docker logs --tail 30 "$PG_CONTAINER" 2>&1 | tail -30 | redact
	exit 2
fi
isready_short=$(printf '%s' "$isready_out" | tr '\n' ';' | cut -c1-90)
pass "postgres ready" "pg_isready + appdb" "ready" "$isready_short; SELECT 1 in $DB_NAME"
pass "fixture database" "$DB_NAME exists" "$DB_NAME exists" "POSTGRES_DB=$DB_NAME applied by the entrypoint"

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
else
	note "POST /api/auth/setup" "200 on a fresh run" "skipped (setup_required=false)" "KEEP=1 reuses the volume's existing admin"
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
# 2. Register the adopted PostgreSQL server (DSN only in the request body)
# --------------------------------------------------------------------------
code=$(req GET "/api/v1/database/servers/$SERVER_ID")
if [ "$code" = 200 ] && [ "$(jget data.has_secret)" = true ]; then
	note "POST /api/v1/database/servers" "201 on a fresh run" "reused registered $SERVER_ID" "KEEP=1 keeps the row; the stored DSN is not read back"
else
	python3 - "$SERVER_ID" "$DB_NAME" "$PG_CONTAINER" <<'PY' >"$SERVER_JSON"
import json, os, sys
server_id, db_name, host = sys.argv[1:4]
dsn = "postgres://postgres:%s@%s:5432/%s?sslmode=disable" % (
    os.environ["PG_ROOT_PASS"], host, db_name)
print(json.dumps({
    "id": server_id,
    "engine": "postgresql",
    "name": server_id,
    "listen": "%s:5432" % host,
    "management_mode": "adopted",
    "version": "16",
    "dsn": dsn,
}, separators=(",", ":")))
PY
	code=$(req POST /api/v1/database/servers "$SERVER_JSON")
	if [ "$code" = 201 ]; then
		has_secret=$(jget data.has_secret)
		if [ "$has_secret" = true ]; then
			pass "POST /api/v1/database/servers" "201 has_secret=true" "201 has_secret=true" "engine=postgresql mode=adopted id=$(jget data.id)"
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
secret = os.environ.get("PG_ROOT_PASS", "")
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
# 3. Accounts: list, fixture reset, CSRF negative, create
# --------------------------------------------------------------------------
code=$(req GET "/api/v1/database/servers/$SERVER_ID/users?database=$DB_NAME")
count=$(user_list_count)
if [ "$code" = 200 ] && [ "$(user_list_has postgres)" = yes ]; then
	pass "GET users" "200, contains postgres" "200, $count items, postgres=yes" "server-wide list, database=$DB_NAME validated"
else
	fail "GET users" "200, contains postgres" "$code postgres=$(user_list_has postgres) count=$count" "$(body_preview)"
fi

if reset_fixture; then
	note "fixture reset before create" "no stale account/tables" "clean" "a kept volume or failed prior run may leave $DB_USER behind"
else
	fail "fixture reset before create" "no stale account/tables" "reset failed" "cannot isolate the create assertion"
fi

python3 - "$DB_USER" "$DB_HOST" "$DB_PASS" "$DB_NAME" <<'PY' >"$USER_JSON"
import json, sys
user, host, password, database = sys.argv[1:5]
print(json.dumps({"user": user, "host": host, "password": password, "database": database}, separators=(",", ":")))
PY
code=$(req POST "/api/v1/database/servers/$SERVER_ID/users" "$USER_JSON" 0)
ecode=$(error_code)
if [ "$code" = 403 ] && [ "$ecode" = csrf_invalid ]; then
	pass "POST users without CSRF (negative)" "403 csrf_invalid" "403 csrf_invalid" "the double-submit gate rejects the write before the agent"
else
	fail "POST users without CSRF (negative)" "403 csrf_invalid" "$code ${ecode:-?}" "$(body_preview 180)"
fi

python3 - "$DB_USER" "%" "$DB_PASS" "$DB_NAME" <<'PY' >"$BAD_HOST_JSON"
import json, sys
user, host, password, database = sys.argv[1:5]
print(json.dumps({"user": user, "host": host, "password": password, "database": database}, separators=(",", ":")))
PY
code=$(req POST "/api/v1/database/servers/$SERVER_ID/users" "$BAD_HOST_JSON")
ecode=$(error_code)
if [ "$code" = 422 ] && [ "$ecode" = args_invalid ]; then
	pass "POST users with a host (negative)" "422 args_invalid" "422 args_invalid" "a PostgreSQL role has no host part"
else
	fail "POST users with a host (negative)" "422 args_invalid" "$code ${ecode:-?}" "$(body_preview 180)"
fi

code=$(req POST "/api/v1/database/servers/$SERVER_ID/users" "$USER_JSON")
if [ "$code" = 201 ]; then
	created_user=$(jget data.user)
	created_host=$(jget data.host)
	created_role=$(jget data.role)
	if [ "$created_user" = "$DB_USER" ] && [ -z "$created_host" ] && [ "$created_role" = login ]; then
		pass "POST users" "201 p4e_user (host empty, login)" "201 $created_user role=$created_role" "database=$DB_NAME adds the default DML grant"
	else
		fail "POST users" "201 p4e_user (host empty, login)" "201 ${created_user:-?} host=${created_host:-?} role=${created_role:-?}" "$(body_preview)"
	fi
else
	fail "POST users" "201" "$code" "$(body_preview)"
fi

db_count=$(pg_user_count)
attrs=$(pg_user_attrs)
if [ "$db_count" = 1 ] && [ "$attrs" = "t|f" ]; then
	pass "cross-check role exists" "1 row, LOGIN not superuser" "1 row, login|super=$attrs" "SELECT ... FROM pg_roles inside $PG_CONTAINER"
else
	fail "cross-check role exists" "1 row, LOGIN not superuser" "rows=${db_count:-?} attrs=${attrs:-?}" "the API 201 did not reach pg_roles"
fi

login=$(pg_login_ok "$DB_PASS")
if [ "$login" = yes ]; then
	pass "cross-check created role can log in" "login ok" "login ok" "scram TCP login as $DB_USER at the container network address"
else
	fail "cross-check created role can log in" "login ok" "login failed" "the created role cannot authenticate"
fi

code=$(req GET "/api/v1/database/servers/$SERVER_ID/users?database=$DB_NAME")
if [ "$code" = 200 ] && [ "$(user_list_has "$DB_USER")" = yes ]; then
	pass "GET users after create" "200, contains $DB_USER" "200, contains $DB_USER" "the engine catalogue is the source of truth"
else
	fail "GET users after create" "200, contains $DB_USER" "$code user=$(user_list_has "$DB_USER")" "$(body_preview)"
fi

# appdb.public starts empty, so create's "ON ALL TABLES" grants reach nothing.
# Add one fixture table, then revoke both the table grant and the default-
# privilege companion so POST /grants is observable instead of a no-op.
probe_prep=$(pg_exec "$DB_NAME" "CREATE TABLE public.p4e_probe (id integer)")
revoke_tables=$(pg_exec "$DB_NAME" "REVOKE SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public FROM \"$DB_USER\"")
revoke_defaults=$(pg_exec "$DB_NAME" "ALTER DEFAULT PRIVILEGES IN SCHEMA public REVOKE SELECT, INSERT, UPDATE, DELETE ON TABLES FROM \"$DB_USER\"")
priv_before=$(pg_table_priv p4e_probe SELECT)
if ! has_text "$probe_prep" "ERROR" && ! has_text "$revoke_tables" "ERROR" &&
	! has_text "$revoke_defaults" "ERROR" && [ "$priv_before" = f ]; then
	note "fixture reset before grant" "no DML on p4e_probe" "revoked create's default DML" "so POST /grants is observable instead of a no-op"
else
	fail "fixture reset before grant" "no DML on p4e_probe" "priv_before=${priv_before:-?}" "cannot isolate the grant endpoint"
fi

# --------------------------------------------------------------------------
# 4. Grants: read, apply (with a real before/after), verify
# --------------------------------------------------------------------------
code=$(req GET "/api/v1/database/servers/$SERVER_ID/users/$DB_USER/grants?database=$DB_NAME&host=")
gcount=$(grant_list_count)
if [ "$code" = 200 ] && [ "$(grant_list_has LOGIN)" = yes ]; then
	pass "GET grants" "200, role view contains LOGIN" "200, $gcount items, LOGIN=yes" "host empty; PostgreSQL lists attributes/memberships, not table ACLs"
else
	fail "GET grants" "200, role view contains LOGIN" "$code login=$(grant_list_has LOGIN) count=$gcount" "$(body_preview)"
fi

python3 - "$DB_USER" "$DB_NAME" <<'PY' >"$GRANT_JSON"
import json, sys
user, database = sys.argv[1:3]
print(json.dumps({
    "user": user, "host": "", "database": database,
    "privileges": ["select", "insert"],
}, separators=(",", ":")))
PY
code=$(req POST "/api/v1/database/servers/$SERVER_ID/users/$DB_USER/grants" "$GRANT_JSON")
if [ "$code" = 204 ]; then
	pass "POST grants" "204" "204" "select, insert on $DB_NAME"
else
	fail "POST grants" "204" "$code" "$(body_preview)"
fi

priv_sel=$(pg_table_priv p4e_probe SELECT)
priv_ins=$(pg_table_priv p4e_probe INSERT)
priv_upd=$(pg_table_priv p4e_probe UPDATE)
priv_del=$(pg_table_priv p4e_probe DELETE)
if [ "$priv_sel" = t ] && [ "$priv_ins" = t ] && [ "$priv_upd" = f ] && [ "$priv_del" = f ]; then
	pass "cross-check grant applied" "SELECT+INSERT yes, UPDATE+DELETE no" "select=$priv_sel insert=$priv_ins update=$priv_upd delete=$priv_del" "has_table_privilege on public.p4e_probe inside $PG_CONTAINER"
else
	fail "cross-check grant applied" "SELECT+INSERT yes, UPDATE+DELETE no" "select=${priv_sel:-?} insert=${priv_ins:-?} update=${priv_upd:-?} delete=${priv_del:-?}" "the API 204 did not change the table ACL"
fi

# The endpoint also writes the ALTER DEFAULT PRIVILEGES companion; a table
# created afterwards by the same admin proves it reached pg_default_acl.
new_table=$(pg_exec "$DB_NAME" "CREATE TABLE public.p4e_probe_new (id integer)")
default_sel=$(pg_table_priv p4e_probe_new SELECT)
default_ins=$(pg_table_priv p4e_probe_new INSERT)
default_upd=$(pg_table_priv p4e_probe_new UPDATE)
if ! has_text "$new_table" "ERROR" && [ "$default_sel" = t ] && [ "$default_ins" = t ] && [ "$default_upd" = f ]; then
	pass "cross-check default privileges" "future table SELECT+INSERT only" "select=$default_sel insert=$default_ins update=$default_upd" "ALTER DEFAULT PRIVILEGES reached pg_default_acl"
else
	fail "cross-check default privileges" "future table SELECT+INSERT only" "select=${default_sel:-?} insert=${default_ins:-?} update=${default_upd:-?}" "the grant companion did not apply to a later table"
fi

code=$(req GET "/api/v1/database/servers/$SERVER_ID/users/$DB_USER/grants?database=$DB_NAME&host=")
if [ "$code" = 200 ]; then
	note "GET grants after apply" "200 role view" "200, $gcount items" "table ACLs stay engine-side; the panel view is unchanged by design (§9.4)"
else
	fail "GET grants after apply" "200 role view" "$code" "$(body_preview)"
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

new_login=$(pg_login_ok "$DB_NEW_PASS")
old_login=$(pg_login_ok "$DB_PASS")
if [ "$new_login" = yes ] && [ "$old_login" = no ]; then
	pass "cross-check password changed" "new ok, old fails" "new ok, old fails" "two scram TCP login probes inside $PG_CONTAINER (not loopback trust)"
else
	fail "cross-check password changed" "new ok, old fails" "new=$new_login old=$old_login" "the engine still accepts the old credential or rejects the new one"
fi

# --------------------------------------------------------------------------
# 6. Delete, protected negative, residual check
# --------------------------------------------------------------------------
code=$(req DELETE "/api/v1/database/servers/$SERVER_ID/users/$DB_USER?host=&confirm=$DB_USER")
if [ "$code" = 204 ]; then
	pass "DELETE user" "204" "204" "host= confirm=$DB_USER"
else
	fail "DELETE user" "204" "$code" "$(body_preview)"
fi

db_count=$(pg_user_count)
if [ "$db_count" = 0 ]; then
	pass "cross-check role deleted" "0 rows" "0 rows" "pg_roles has no $DB_USER"
else
	fail "cross-check role deleted" "0 rows" "${db_count:-?} row(s)" "the DELETE request did not remove the role"
fi

login=$(pg_login_ok "$DB_NEW_PASS")
if [ "$login" = no ]; then
	pass "cross-check deleted role cannot log in" "login fails" "login fails" "the dropped role no longer authenticates"
else
	fail "cross-check deleted role cannot log in" "login fails" "login ok" "the role survived the DELETE"
fi

code=$(req DELETE "/api/v1/database/servers/$SERVER_ID/users/postgres?host=&confirm=postgres")
ecode=$(error_code)
if [ "$code" = 403 ] && [ "$ecode" = database_user_protected ]; then
	pass "DELETE postgres (negative)" "403 database_user_protected" "403 database_user_protected" "the server's own account is protected"
else
	fail "DELETE postgres (negative)" "403 database_user_protected" "$code ${ecode:-?}" "$(body_preview 180)"
fi

# If the delete did not happen, capture the engine's own reason once, then show
# that the documented remedy works; these are diagnostics, not acceptance.
if [ "$db_count" != 0 ]; then
	direct_drop=$(pg_exec "$DB_NAME" "DROP ROLE \"$DB_USER\"")
	reason=$(printf '%s' "$direct_drop" | tr '\n' ' ' | sed 's/[[:space:]]\+/ /g' | cut -c1-200 | redact)
	note "engine reason for delete failure" "DROP ROLE succeeds" "rejected: $reason" "direct psql DROP ROLE inside $PG_CONTAINER"

	# Isolate the dependency from this script's probe tables: CreateUser's
	# database branch also runs ALTER DEFAULT PRIVILEGES, which alone blocks
	# DROP ROLE. A scratch role with only that companion proves it.
	diag_role=p4e_diag_probe
	pg_exec "$DB_NAME" "DROP ROLE IF EXISTS \"$diag_role\"" >/dev/null 2>&1
	diag_create=$(pg_exec "$DB_NAME" "CREATE ROLE \"$diag_role\"")
	diag_default=$(pg_exec "$DB_NAME" "ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO \"$diag_role\"")
	diag_drop=$(pg_exec "$DB_NAME" "DROP ROLE \"$diag_role\"")
	if ! has_text "$diag_create" "ERROR" && ! has_text "$diag_default" "ERROR" &&
		has_text "$diag_drop" "cannot be dropped because some objects depend on it"; then
		note "minimal create dependency" "DROP ROLE succeeds" "rejected by default-privilege dependency" "a scratch role with only CreateUser's ALTER DEFAULT PRIVILEGES companion is already undroppable"
	else
		note "minimal create dependency" "DROP ROLE succeeds" "not reproduced" "scratch role check inconclusive"
	fi
	pg_exec "$DB_NAME" "DROP OWNED BY \"$diag_role\"" >/dev/null 2>&1
	pg_exec "$DB_NAME" "DROP ROLE \"$diag_role\"" >/dev/null 2>&1

	drop_owned=$(pg_exec "$DB_NAME" "DROP OWNED BY \"$DB_USER\"")
	remedy_drop=$(pg_exec "$DB_NAME" "DROP ROLE \"$DB_USER\"")
	after_remedy=$(pg_user_count)
	if has_text "$drop_owned" "ERROR" || has_text "$remedy_drop" "ERROR"; then
		note "remedy proof" "DROP OWNED BY then DROP ROLE" "remedy failed" "diagnostic only"
	elif [ "$after_remedy" = 0 ]; then
		note "remedy proof" "DROP OWNED BY then DROP ROLE" "works, role gone" "diagnostic only: DROP OWNED BY clears the privileges/default ACLs DROP ROLE depends on"
	fi
fi

# --------------------------------------------------------------------------
# 7. Secret hygiene: no fixture credential in panel or engine logs
# --------------------------------------------------------------------------
leaks=$(docker logs "$PANEL_CONTAINER" 2>&1 | python3 -c '
import os, sys
text = sys.stdin.read()
found = []
for key in ("PG_ROOT_PASS", "ADMIN_PASS", "DB_PASS", "DB_NEW_PASS", "DSN_VALUE"):
    value = os.environ.get(key, "")
    if value and value in text:
        found.append("panel:" + key)
print(",".join(found) if found else "none")
')
pg_leaks=$(docker logs "$PG_CONTAINER" 2>&1 | python3 -c '
import os, sys
text = sys.stdin.read()
found = []
for key in ("PG_ROOT_PASS", "ADMIN_PASS", "DB_PASS", "DB_NEW_PASS", "DSN_VALUE"):
    value = os.environ.get(key, "")
    if value and value in text:
        found.append("postgres:" + key)
print(",".join(found) if found else "none")
')
if [ "$leaks" = none ] && [ "$pg_leaks" = none ]; then
	pass "log hygiene" "no fixture secret" "none" "scanned panel and postgres logs for the superuser/admin/role passwords and the DSN"
else
	fail "log hygiene" "no fixture secret" "panel=${leaks} postgres=${pg_leaks}" "a credential reached a log"
fi

# --------------------------------------------------------------------------
# 8. Summary
# --------------------------------------------------------------------------
hr
if [ "$FAILS" = 0 ]; then
	say "RESULT: POSTGRES USERS E2E PASS (${STEP} checks, 0 failed, ${NOTES} notes)"
	rc=0
else
	say "RESULT: POSTGRES USERS E2E FAIL (${STEP} checks, ${FAILS} failed, ${NOTES} notes)"
	rc=1
fi
say "reused: panel=$REUSED_PANEL postgres=$REUSED_PG; KEEP=$KEEP"
if [ "$rc" != 0 ]; then
	say "failure diagnostics:"
	docker logs --tail 40 "$PANEL_CONTAINER" 2>&1 | tail -40 | redact
	say "--- postgres (tail 20) ---"
	docker logs --tail 20 "$PG_CONTAINER" 2>&1 | tail -20 | redact
fi
exit "$rc"
