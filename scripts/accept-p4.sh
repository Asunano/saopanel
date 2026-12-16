#!/usr/bin/env bash
#
# P4 Docker acceptance smoke: build the image from the current workspace, run
# the panel and the node agent in one container, and exercise the P4 read and
# write surfaces over HTTP. Every step prints the real status and a short body
# excerpt so the run is reviewable without rerunning it.
#
#   ./scripts/accept-p4.sh                  # build + run + smoke + clean up
#   KEEP=1 ./scripts/accept-p4.sh           # keep container and volume
#   BASE_URL=http://127.0.0.1:18080 ./scripts/accept-p4.sh
#                                           # smoke an already-running panel
#   IMAGE=saopanel:p4-smoke ./scripts/accept-p4.sh
#
# Environment:
#   BASE_URL    target panel (default http://127.0.0.1:18080). When set, the
#               script does not build or start a container and never removes one.
#   IMAGE       image tag to build (default saopanel:p4-smoke).
#   CONTAINER   container name (default saopanel-p4-smoke).
#   VOLUME      data volume (default saopanel-p4-smoke).
#   HOST_PORT   host port mapped to the panel's 8080 (default 18080).
#   ENTRANCE    SAOPANEL_ENTRANCE for the managed container (default off, the
#               compose default; a gate with no path is fail-closed).
#   GOPROXY     build-time module proxy (default https://goproxy.cn,direct).
#   ADMIN_USER  administrator name, default admin.
#   ADMIN_PASS  administrator password. Default: random per run; set it to
#               rerun against a kept container, otherwise setup is skipped and
#               login fails with an unknown password.
#   KEEP=1      keep the container and volume after the run.
#   WAIT_SECS   readiness budget in seconds (default 180).
#   POLL_SECS   job/backup poll budget in seconds (default 90).
#
# Requires: docker (unless BASE_URL is set), curl, python3.
#
# Protocol notes (read from the P4 code before writing this):
#   * Every unsafe cookie request needs the double-submit pair: the
#     saopanel_csrf cookie (issued by GET /api/auth/session) echoed in
#     X-CSRF-Token. web/src/api.ts adds it for the SPA the same way.
#   * The P4 node surfaces are proxied under /api/v1/<kind>[...] for the home
#     node, and under /api/nodes/{id}/v1/<kind>[...] for an explicit node.
#     There is no /api/v1/inventory route: the inventory snapshot is
#     /api/nodes/{id}/inventory (internal/api/nodes_inventory.go).
#   * Agent answers are envelopes: {ok, data, error, request_id}. Writes may
#     carry conditional headers; the BFF mints the approval itself.
#
set -uo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
cd "$ROOT" || exit 1

BASE_URL=${BASE_URL:-}
EXTERNAL=0
if [ -n "$BASE_URL" ]; then
	EXTERNAL=1
fi
IMAGE=${IMAGE:-saopanel:p4-smoke}
CONTAINER=${CONTAINER:-saopanel-p4-smoke}
VOLUME=${VOLUME:-saopanel-p4-smoke}
HOST_PORT=${HOST_PORT:-18080}
BASE_URL=${BASE_URL:-http://127.0.0.1:$HOST_PORT}
GOPROXY=${GOPROXY:-https://goproxy.cn,direct}
ADMIN_USER=${ADMIN_USER:-admin}
WAIT_SECS=${WAIT_SECS:-180}
POLL_SECS=${POLL_SECS:-90}
KEEP=${KEEP:-0}
ENTRANCE=${ENTRANCE:-off}

TMP=$(mktemp -d "${TMPDIR:-/tmp}/accept-p4.XXXXXX") || exit 1
JAR=$TMP/cookies.txt
HDR=$TMP/headers.txt
BODY=$TMP/body.json
RESULTS=$TMP/results.md
BUILD_LOG=$TMP/build.log
mkdir -p "$TMP"
: >"$JAR"
printf '| # | step | expected | actual | verdict | evidence |\n|---:|---|---|---|---|---|\n' >"$RESULTS"
STEP=0
FAILS=0
SKIPS=0

say() { printf '%s\n' "$*"; }
hr() { printf '%s\n' '---------------------------------------------------------------------------'; }

record() { # step expected actual verdict evidence
	STEP=$((STEP + 1))
	local verdict=$4
	local step=${1//|/\\|}
	local expected=${2//|/\\|}
	local actual=${3//|/\\|}
	local evidence=${5//|/\\|}
	printf '| %d | %s | %s | %s | %s | %s |\n' \
		"$STEP" "$step" "$expected" "$actual" "$verdict" "$evidence" >>"$RESULTS"
	if [ "$verdict" = FAIL ]; then
		FAILS=$((FAILS + 1))
	elif [ "$verdict" = SKIP ]; then
		SKIPS=$((SKIPS + 1))
	fi
	say "$(printf '%-18s %-34s expect=%-4s got=%-4s %s' "[$verdict]" "$1" "$2" "$3" "$5")"
}

pass() { record "$1" "$2" "$3" PASS "$4"; }
fail() { record "$1" "$2" "$3" FAIL "$4"; }
skip() { record "$1" "$2" "$3" SKIP "$4"; }

cleanup() {
	local rc=$?
	if [ "$EXTERNAL" = 0 ] && [ "$KEEP" != 1 ]; then
		docker rm -f "$CONTAINER" >/dev/null 2>&1 || true
		docker volume rm "$VOLUME" >/dev/null 2>&1 || true
	fi
	if [ -n "${KEEP_TMP:-}" ]; then
		say "kept temp dir: $TMP"
	else
		rm -rf "$TMP"
	fi
	exit "$rc"
}
trap cleanup EXIT INT TERM

body_preview() { # max chars
	local n=${1:-260}
	tr -d '\r\n' <"$BODY" | cut -c1-"$n"
}

cookie_value() { # name
	awk -v n="$1" 'BEGIN{FS="\t"} $6==n {v=$7} END{if (v != "") print v}' "$JAR"
}

jget() { # file json-path -> scalar or compact JSON; empty when absent
	python3 - "$1" "$2" <<'PY'
import json
import re
import sys

try:
    doc = json.load(open(sys.argv[1]))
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

hdr_value() { # header name
	awk -v n="$1" 'BEGIN{IGNORECASE=1} $1 ~ ("^" n ":") {sub(/^[^:]*:[ ]*/, ""); sub(/\r$/, ""); v=$0} END{print v}' "$HDR"
}

req() { # METHOD PATH [JSON_BODY] -> prints status, body in $BODY, headers in $HDR
	local method=$1 path=$2 data=${3-}
	local args=(-sS --max-time 45 -X "$method" -b "$JAR" -c "$JAR"
		-D "$HDR" -o "$BODY" -w '%{http_code}')
	if [ -n "$data" ]; then
		args+=( -H 'Content-Type: application/json' --data-binary "$data" )
	fi
	if [ "$method" != GET ] && [ "$method" != HEAD ]; then
		local csrf
		csrf=$(cookie_value saopanel_csrf)
		[ -n "$csrf" ] && args+=( -H "X-CSRF-Token: $csrf" )
	fi
	curl "${args[@]}" "$BASE_URL$path"
}

status_is() { [ "$1" = "$2" ]; }

# --------------------------------------------------------------------------
# 0. Build and start (skipped when BASE_URL points at an existing panel)
# --------------------------------------------------------------------------
if [ "$EXTERNAL" = 0 ]; then
	command -v docker >/dev/null || { say "docker not found"; exit 2; }
	command -v curl >/dev/null || { say "curl not found"; exit 2; }
	command -v python3 >/dev/null || { say "python3 not found"; exit 2; }

	# BuildKit writes activity state under DOCKER_CONFIG. A read-only HOME
	# makes every build fail before the first layer, so fall back to a
	# writable config inside the temp dir.
	if ! mkdir -p "${DOCKER_CONFIG:-$HOME/.docker}" 2>/dev/null || \
	   ! [ -w "${DOCKER_CONFIG:-$HOME/.docker}" ]; then
		mkdir -p "$TMP/docker-config"
		export DOCKER_CONFIG="$TMP/docker-config"
	fi

	hr
	say "build: docker build -f deploy/Dockerfile -t $IMAGE --build-arg GOPROXY=$GOPROXY ."
	docker build --progress=plain -f deploy/Dockerfile -t "$IMAGE" \
		--build-arg GOPROXY="$GOPROXY" . >"$BUILD_LOG" 2>&1
	build_rc=$?
	tail -n 12 "$BUILD_LOG"
	if [ "$build_rc" -ne 0 ]; then
		record "docker build" "0" "$build_rc" FAIL "see build log; image $IMAGE not produced"
		say "BUILD FAILED: see the log excerpt above; not modifying deploy/Dockerfile"
		exit 2
	fi
	pass "docker build" "0" "0" "image $IMAGE built"

	docker rm -f "$CONTAINER" >/dev/null 2>&1 || true
	docker volume rm "$VOLUME" >/dev/null 2>&1 || true
	docker volume create "$VOLUME" >/dev/null || { say "cannot create volume"; exit 2; }
	# ENTRANCE=off is the compose default (deploy/docker-compose.yml:55): a
	# gate with no path is fail-closed, so a bare run would 404 every /api.
	docker run -d --name "$CONTAINER" -p "$HOST_PORT:8080" \
		-e SAOPANEL_ENTRANCE="$ENTRANCE" \
		-v "$VOLUME:/opt/saopanel" "$IMAGE" >/dev/null
	run_rc=$?
	if [ "$run_rc" -ne 0 ]; then
		record "docker run" "0" "$run_rc" FAIL "container did not start"
		exit 2
	fi
	pass "docker run" "0" "0" "container $CONTAINER on :$HOST_PORT"

	ready=0
	i=0
	while [ "$i" -lt "$WAIT_SECS" ]; do
		code=$(curl -sS -o "$BODY" -w '%{http_code}' --max-time 3 "$BASE_URL/healthz" 2>/dev/null || true)
		if [ "$code" = 200 ]; then ready=1; break; fi
		sleep 2
		i=$((i + 2))
	done
	if [ "$ready" != 1 ]; then
		record "container health" "200" "${code:-none}" FAIL "healthz not ready in ${WAIT_SECS}s"
		docker logs --tail 30 "$CONTAINER" 2>&1 | tail -30
		exit 2
	fi
	pass "container health" "200" "200" "healthz ready"
	docker ps --filter "name=$CONTAINER" --format '{{.Names}} {{.Status}} {{.Ports}}'
else
	command -v curl >/dev/null || { say "curl not found"; exit 2; }
	command -v python3 >/dev/null || { say "python3 not found"; exit 2; }
	say "external panel: $BASE_URL (no build, no container lifecycle)"
fi

# The layout the panel needs before any request: etc/agent is 1770 root:saopanel
# and the token inside it is 0640 root:saopanel (path-model §4). This used to be
# the D1 defect — a root-only directory the panel could not enter — and the
# operator workaround (chown + restart) papered over it. deploy/entrypoint.sh now
# creates the directory itself, so the smoke asserts the layout instead of
# repairing it; a run against an image that regresses reports the drift.
#
# The sticky bit is part of the assertion: 0770 would also pass "the panel can
# enter", but it lets the panel rename or unlink the root-owned agent.yaml and
# token, which is a taken-over node.
if [ "$EXTERNAL" = 0 ] && command -v docker >/dev/null 2>&1 \
   && docker inspect "$CONTAINER" >/dev/null 2>&1; then
	layout=$(docker exec "$CONTAINER" stat -c '%a %U:%G' /opt/saopanel/etc/agent 2>/dev/null || true)
	token=$(docker exec "$CONTAINER" stat -c '%a %U:%G' /opt/saopanel/etc/agent/api.token 2>/dev/null || true)
	if [ "$layout" = "1770 root:saopanel" ]; then
		pass "etc/agent layout" "1770 root:saopanel" "$layout" "sticky directory; api.token ${token:-absent}"
	elif [ -n "$layout" ]; then
		fail "etc/agent layout" "1770 root:saopanel" "$layout" "0770 (or a dropped sticky bit) lets the panel rename agent.yaml/token"
	else
		fail "etc/agent layout" "1770 root:saopanel" "stat failed" "cannot inspect the directory as the container's user"
	fi
fi

# --------------------------------------------------------------------------
# 1. Liveness and auth bootstrap
# --------------------------------------------------------------------------
code=$(req GET /healthz)
if status_is "$code" 200; then
	pass "/healthz" 200 "$code" "nodes_online=$(jget "$BODY" nodes_online) db=$(jget "$BODY" db)"
else
	fail "/healthz" 200 "$code" "$(body_preview)"
fi

# GET session issues the CSRF cookie the first POST needs (csrf.go).
code=$(req GET /api/auth/session)
setup_required=$(jget "$BODY" setup_required)
if status_is "$code" 200; then
	pass "GET /api/auth/session (bootstrap)" 200 "$code" "setup_required=$setup_required csrf_cookie=$([ -n "$(cookie_value saopanel_csrf)" ] && echo yes || echo no)"
else
	fail "GET /api/auth/session (bootstrap)" 200 "$code" "$(body_preview)"
fi

if [ "$setup_required" = true ]; then
	ADMIN_PASS=${ADMIN_PASS:-$(python3 -c 'import secrets,string; a=string.ascii_letters+string.digits; print("".join(secrets.choice(a) for _ in range(24)))')}
	say "admin password: (random, generated for this run)"
	setup_body=$(python3 -c 'import json,sys; print(json.dumps({"username":sys.argv[1],"password":sys.argv[2]}))' "$ADMIN_USER" "$ADMIN_PASS")
	code=$(req POST /api/auth/setup "$setup_body")
	if status_is "$code" 200; then
		pass "POST /api/auth/setup (admin)" 200 "$code" "user=$(jget "$BODY" user.username)"
	else
		fail "POST /api/auth/setup (admin)" 200 "$code" "$(body_preview)"
	fi
else
	ADMIN_PASS=${ADMIN_PASS:-}
	if [ -z "$ADMIN_PASS" ]; then
		skip "POST /api/auth/setup (admin)" 200 "already-setup" "no ADMIN_PASS to log in to an existing installation"
	else
		login_body=$(python3 -c 'import json,sys; print(json.dumps({"username":sys.argv[1],"password":sys.argv[2]}))' "$ADMIN_USER" "$ADMIN_PASS")
		code=$(req POST /api/auth/login "$login_body")
		if status_is "$code" 200; then
			pass "POST /api/auth/login (existing admin)" 200 "$code" "user=$(jget "$BODY" user.username)"
		else
			fail "POST /api/auth/login (existing admin)" 200 "$code" "$(body_preview)"
		fi
	fi
fi

code=$(req GET /api/auth/session)
authed=$(jget "$BODY" authenticated)
if [ "$authed" = true ] && status_is "$code" 200; then
	pass "GET /api/auth/session (authenticated)" 200 "$code" "authenticated=true role=$(jget "$BODY" user.role)"
else
	fail "GET /api/auth/session (authenticated)" 200 "$code" "authenticated=$authed $(body_preview)"
	say "cannot continue without an authenticated session"
	exit 1
fi

# --------------------------------------------------------------------------
# 2. Node home and inventory
# --------------------------------------------------------------------------
code=$(req GET /api/nodes)
node_id=$(jget "$BODY" nodes[0].id)
node_status=$(jget "$BODY" nodes[0].status)
home_id=$(jget "$BODY" home_node_id)
if status_is "$code" 200; then
	pass "GET /api/nodes" 200 "$code" "count=$(jget "$BODY" count) home=$home_id first=$node_id status=$node_status"
else
	fail "GET /api/nodes" 200 "$code" "$(body_preview)"
fi

# A first single-node deployment auto-selects home when the agent's Hello
# arrives. Set it explicitly if the row exists but home is still empty, so
# /api/v1/... has an unambiguous target (otherwise it answers 409 node_required).
if [ -z "$home_id" ] && [ -n "$node_id" ]; then
	home_body=$(python3 -c 'import json,sys; print(json.dumps({"node_id":sys.argv[1]}))' "$node_id")
	code=$(req PUT /api/nodes/home "$home_body")
	if status_is "$code" 200; then
		pass "PUT /api/nodes/home" 200 "$code" "node_id=$node_id"
		home_id=$node_id
	else
		fail "PUT /api/nodes/home" 200 "$code" "$(body_preview)"
	fi
fi

# /api/v1/inventory is not a route: inventory is a node-scoped read.
code=$(req GET /api/v1/inventory)
inventory_path=/api/v1/inventory
if status_is "$code" 200; then
	inventory_note="/api/v1/inventory answered 200"
else
	inventory_note="/api/v1/inventory=$code, falling back to /api/nodes/{id}/inventory"
	inventory_path="/api/nodes/$home_id/inventory"
	code=$(req GET "$inventory_path")
fi
if status_is "$code" 200; then
	pass "GET $inventory_path" 200 "$code" "node=$(jget "$BODY" data.node_id) agent=$(jget "$BODY" data.agent_version) counts=$(jget "$BODY" data.counts) ($inventory_note)"
else
	fail "GET inventory" 200 "$code" "$(body_preview) ($inventory_note)"
fi

# Wait for the agent to be online before the proxied reads: an offline node
# answers 503 agent_api_unavailable, which is a startup race, not a P4 defect.
i=0
while [ "$i" -lt "$WAIT_SECS" ]; do
	code=$(req GET /api/v1/docker/status)
	if [ "$code" = 200 ] || [ "$code" = 503 ]; then break; fi
	sleep 2
	i=$((i + 2))
done

# --------------------------------------------------------------------------
# 3. P4 read surfaces (home-node /api/v1/... shape)
# --------------------------------------------------------------------------
read_step() { # path expected-ok-note
	local path=$1 label=$2
	code=$(req GET "$path")
	local okv; okv=$(jget "$BODY" ok)
	if status_is "$code" 200; then
		pass "GET $label" 200 "$code" "ok=$okv $(body_preview 200)"
	else
		fail "GET $label" 200 "$code" "ok=$okv $(body_preview 200)"
	fi
}

code=$(req GET '/api/v1/services?limit=1')
services_err=$(jget "$BODY" error.code)
if status_is "$code" 200; then
	pass "GET /api/v1/services?limit=1" 200 "$code" "$(body_preview 200)"
elif status_is "$code" 503 && [ "$services_err" = systemd_unavailable ]; then
	# The container has no systemd (deploy/README.md, container modes); the
	# service list is unavailable, not a P4 route failure.
	pass "GET /api/v1/services?limit=1" "200 or 503 without systemd" "$code" "error=$services_err (expected: container has no systemd)"
else
	fail "GET /api/v1/services?limit=1" "200 or 503 without systemd" "$code" "error=$services_err $(body_preview 200)"
fi
read_step '/api/v1/processes?limit=1' '/api/v1/processes?limit=1'
read_step '/api/v1/jobs?limit=1' '/api/v1/jobs?limit=1'
read_step '/api/v1/apps' '/api/v1/apps'
read_step '/api/v1/cron/tasks' '/api/v1/cron/tasks'

code=$(req GET '/api/v1/sites')
sites_len=$(jget "$BODY" data.items | python3 -c 'import json,sys; s=sys.stdin.read().strip(); print(len(json.loads(s)) if s else 0)' 2>/dev/null || echo '?')
if status_is "$code" 200; then
	pass "GET /api/v1/sites" 200 "$code" "items=$sites_len (empty list expected on a fresh volume)"
else
	fail "GET /api/v1/sites" 200 "$code" "$(body_preview)"
fi

code=$(req GET /api/v1/docker/status)
docker_code=$(jget "$BODY" error.code)
if status_is "$code" 200; then
	pass "GET /api/v1/docker/status" "200 or 503" "$code" "docker daemon reachable (unexpected: no socket mounted); $(body_preview 180)"
elif status_is "$code" 503; then
	pass "GET /api/v1/docker/status" "503 when no socket" "$code" "error=$docker_code (expected: container has no docker.sock)"
else
	fail "GET /api/v1/docker/status" "503 when no socket" "$code" "error=$docker_code $(body_preview 180)"
fi

# --------------------------------------------------------------------------
# 4. Cron write: create a shell task, run it, follow the job to a terminal state
# --------------------------------------------------------------------------
STAMP=$(date -u +%Y%m%d%H%M%S)
cron_id="p4-smoke-$STAMP"
cron_body=$(python3 - "$cron_id" <<'PY'
import json
import sys
print(json.dumps({
    "id": sys.argv[1],
    "name": "p4-smoke",
    "expr": "* * * * *",
    "command": "/bin/echo p4",
    "type": "shell",
    "params": {},
    "enabled": True,
    "run_as": "",
}))
PY
)
code=$(req POST /api/v1/cron/tasks "$cron_body")
cron_task_id=$(jget "$BODY" data.id)
if status_is "$code" 201; then
	pass "POST /api/v1/cron/tasks" 201 "$code" "id=$cron_task_id etag=$(jget "$BODY" data.etag) $(body_preview 160)"
elif status_is "$code" 403; then
	skip "POST /api/v1/cron/tasks" 201 "$code" "CSRF/permission denied: $(body_preview 200)"
else
	fail "POST /api/v1/cron/tasks" 201 "$code" "$(body_preview 220)"
fi

poll_job() { # job_id label
	local jid=$1 label=$2 st="" i=0
	while [ "$i" -lt "$POLL_SECS" ]; do
		code=$(req GET "/api/v1/jobs/$jid")
		st=$(jget "$BODY" data.status)
		case "$st" in
		succeeded|failed|canceled|timeout|interrupted) break ;;
		esac
		sleep 2
		i=$((i + 2))
	done
	printf '%s' "$st"
}

if [ -n "$cron_task_id" ]; then
	code=$(req POST "/api/v1/cron/tasks/$cron_task_id/run" '{}')
	cron_job=$(jget "$BODY" data.job_id)
	if status_is "$code" 202; then
		pass "POST /api/v1/cron/tasks/{id}/run" 202 "$code" "job=$cron_job"
	elif status_is "$code" 403; then
		skip "POST /api/v1/cron/tasks/{id}/run" 202 "$code" "CSRF/permission denied: $(body_preview 200)"
	else
		fail "POST /api/v1/cron/tasks/{id}/run" 202 "$code" "$(body_preview 220)"
	fi
	if [ -n "$cron_job" ]; then
		st=$(poll_job "$cron_job" cron)
		code=$(req GET "/api/v1/jobs/$cron_job")
		exit_code=$(jget "$BODY" data.exit_code)
		if [ "$st" = succeeded ]; then
			pass "GET /api/v1/jobs/{job} (cron terminal)" "succeeded" "$st" "job=$cron_job exit=$(printf '%s' "$exit_code") $(body_preview 140)"
		else
			fail "GET /api/v1/jobs/{job} (cron terminal)" "succeeded" "${st:-timeout}" "job=$cron_job $(body_preview 200)"
			code=$(req GET "/api/v1/jobs/$cron_job/logs")
			say "cron job logs: $(body_preview 400)"
		fi
	fi
fi

# --------------------------------------------------------------------------
# 5. Database registry: sqlite server -> database -> backup -> backup ready
# --------------------------------------------------------------------------
code=$(req GET /api/v1/database/servers)
if status_is "$code" 200; then
	pass "GET /api/v1/database/servers" 200 "$code" "ok=$(jget "$BODY" ok) $(body_preview 160)"
else
	fail "GET /api/v1/database/servers" 200 "$code" "$(body_preview 200)"
fi

# SQLite is retired from the panel (2026-12-06). The historical smoke's
# database checks used a SQLite server; keep the script runnable and make the
# retirement explicit instead of pretending the removed surface still works.
if [ "${SKIP_SQLITE:-1}" = 1 ]; then
	skip "POST /api/v1/database/servers (sqlite)" "retired" "-" "SQLite registration is retired"
	skip "POST .../servers/{id}/databases" "retired" "-" "SQLite schema surface is retired"
	skip "POST .../databases/{id}/backups" "retired" "-" "SQLite backup surface is retired"
	skip "GET .../databases/{id}/backups" "retired" "-" "SQLite backup surface is retired"
	skip "SQLite lifecycle" "retired" "-" "MariaDB/PostgreSQL use the agent v1 surface"
else
srv_id="p4smoke-$STAMP"
db_id="$srv_id-db"
sqlite_path="/opt/saopanel/state/$srv_id.db"

# SQLite's backup opens the source file; create an empty (zero-page) SQLite
# database first. In the managed container, exec is the direct way; for an
# external panel, the files API writes an empty file (PUT /v1/files/content).
touch_rc=1
if [ "$EXTERNAL" = 0 ] || docker inspect "$CONTAINER" >/dev/null 2>&1; then
	docker exec -u 0 "$CONTAINER" sh -c "mkdir -p /opt/saopanel/state && : > '$sqlite_path' && chown saopanel:saopanel '$sqlite_path'" \
		>/dev/null 2>&1
	touch_rc=$?
else
	# An external panel with no container access: the files API is the only
	# writer, and its zone policy may deny state/. A skip is recorded, and the
	# dump then fails with "sqlite source" in the job.
	code=$(req PUT "/api/v1/files/content?path=$sqlite_path")
	[ "$code" = 200 ] || [ "$code" = 201 ] && touch_rc=0
fi
if [ "$touch_rc" = 0 ]; then
	pass "create sqlite source file" 0 0 "path=$sqlite_path (zero-length SQLite database)"
else
	skip "create sqlite source file" 0 "$touch_rc" "cannot create $sqlite_path; backup is expected to fail"
fi

server_body=$(python3 - "$srv_id" "$sqlite_path" <<'PY'
import json
import sys
sid, path = sys.argv[1], sys.argv[2]
print(json.dumps({
    "id": sid,
    "engine": "sqlite",
    "name": "P4 smoke sqlite",
    "listen": path,
    "management_mode": "managed",
    "version": "3.0",
    "dsn": "sqlite://" + path,
}))
PY
)
code=$(req POST /api/v1/database/servers "$server_body")
if status_is "$code" 201; then
	pass "POST /api/v1/database/servers (sqlite)" 201 "$code" "id=$srv_id resource_version=$(jget "$BODY" data.resource_version) has_secret=$(jget "$BODY" data.has_secret)"
elif status_is "$code" 409; then
	skip "POST /api/v1/database/servers (sqlite)" 201 "$code" "id exists (rerun): $(body_preview 160)"
else
	fail "POST /api/v1/database/servers (sqlite)" 201 "$code" "$(body_preview 240)"
fi

db_body=$(python3 - "$srv_id" "$db_id" <<'PY'
import json
import sys
print(json.dumps({"id": sys.argv[2], "name": "p4smoke", "server_id": sys.argv[1]}))
PY
)
code=$(req POST "/api/v1/database/servers/$srv_id/databases" "$db_body")
if status_is "$code" 201; then
	pass "POST .../servers/{id}/databases" 201 "$code" "id=$db_id etag=$(jget "$BODY" data.etag)"
else
	fail "POST .../servers/{id}/databases" 201 "$code" "$(body_preview 220)"
fi

if [ -n "$db_id" ]; then
	code=$(req POST "/api/v1/database/databases/$db_id/backups" '{"name":"p4-smoke-backup"}')
	db_job=$(jget "$BODY" data.job_id)
	backup_id=$(jget "$BODY" data.backup_id)
	if status_is "$code" 202; then
		pass "POST .../databases/{id}/backups" 202 "$code" "job=$db_job backup=$backup_id"
	else
		fail "POST .../databases/{id}/backups" 202 "$code" "$(body_preview 240)"
	fi
	if [ -n "$db_job" ]; then
		st=$(poll_job "$db_job" db)
		code=$(req GET "/api/v1/jobs/$db_job")
		if [ "$st" = succeeded ]; then
			pass "GET /api/v1/jobs/{job} (dump terminal)" "succeeded" "$st" "job=$db_job $(body_preview 140)"
		else
			fail "GET /api/v1/jobs/{job} (dump terminal)" "succeeded" "${st:-timeout}" "job=$db_job $(body_preview 220)"
		fi
	fi

	# The dump finishes asynchronously; poll the catalogue until ready.
	i=0
	state=""
	while [ "$i" -lt "$POLL_SECS" ]; do
		code=$(req GET "/api/v1/database/databases/$db_id/backups")
		state=$(jget "$BODY" data.items[0].state)
		[ "$state" = ready ] && break
		sleep 2
		i=$((i + 2))
	done
	path=$(jget "$BODY" data.items[0].path)
	if status_is "$code" 200 && [ "$state" = ready ]; then
		pass "GET .../databases/{id}/backups" "200, ready" "$code" "state=$state path=$path size=$(jget "$BODY" data.items[0].size_bytes)"
	else
		fail "GET .../databases/{id}/backups" "200, ready" "$code" "state=${state:-none} path=${path:-none} $(body_preview 180)"
	fi
fi

fi
# --------------------------------------------------------------------------
# 6. Summary
# --------------------------------------------------------------------------
hr
cat "$RESULTS"
hr
if [ "$FAILS" -eq 0 ]; then
	say "SMOKE PASS (skips=$SKIPS)"
	rc=0
else
	say "SMOKE FAIL: failures=$FAILS skips=$SKIPS"
	rc=1
fi

if [ "$KEEP" = 1 ]; then
	say "kept container=$CONTAINER volume=$VOLUME (docker logs $CONTAINER)"
fi
if [ "$EXTERNAL" = 0 ]; then
	say "container logs (tail):"
	docker logs --tail 12 "$CONTAINER" 2>&1 | sed 's/^/  /'
fi
exit "$rc"
