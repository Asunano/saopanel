#!/usr/bin/env bash
#
# P4 Engine E2E: run the panel image with the *host* Docker socket mounted and
# exercise the real Engine through the panel's v1 Docker surface. Unlike
# accept-p4.sh (which proves the HTTP routes answer), this script proves the
# agent's Docker client can list, create, start, log, remove and tag against a
# live daemon, so every row is a real Engine effect cross-checked with the
# host's docker CLI.
#
#   ./scripts/accept-p4-docker-engine.sh
#   IMAGE=saopanel:formal-latest ./scripts/accept-p4-docker-engine.sh
#   BASE_URL=http://127.0.0.1:18087 ADMIN_PASS=... ./scripts/accept-p4-docker-engine.sh
#   KEEP=1 ADMIN_PASS=... ./scripts/accept-p4-docker-engine.sh
#
# Environment:
#   BASE_URL    smoke an already-running panel; the script then starts no
#               container and never removes one (default: start $IMAGE itself).
#   IMAGE       image to run (default saopanel:formal-latest).
#   CONTAINER   panel container name (default p4e-engine).
#   VOLUME      panel data volume (default p4e-engine-root).
#   HOST_PORT   host port mapped to the panel's 8080 (default 18087).
#   ENTRANCE    SAOPANEL_ENTRANCE for the managed container (default off: a
#               gate with no path is fail-closed and 404s every /api route).
#   ADMIN_USER  administrator name (default admin).
#   ADMIN_PASS  administrator password. Default random for a fresh volume. A
#               rerun against a kept container/volume must set it, otherwise
#               setup is skipped and login cannot proceed.
#   KEEP=1      keep the panel container and volume after the run (the test
#               container and the p4e image tag are still removed).
#   WAIT_SECS   readiness budget in seconds (default 120).
#   TEST_IMAGE  image the API is asked to create (default busybox:1.36). It must
#               already exist locally: this acceptance never pulls.
#   TAG_TARGET  tag added and then removed (default p4e/busybox:test).
#   DOCKER_SOCK host socket mounted into the panel (default /var/run/docker.sock).
#
# Requires: docker CLI reaching the same daemon, curl, python3.
#
# Protocol notes (read from the code before writing this):
#   * GET /api/auth/session issues the saopanel_csrf cookie; every unsafe
#     request repeats it in X-CSRF-Token (double submit, csrf.go).
#   * POST /api/auth/setup creates the first admin but does not authenticate the
#     session, so the script always POSTs /api/auth/login afterwards.
#   * /api/v1/* is the agent read proxy plus the BFF write routes
#     (internal/api/nodes_docker.go, nodes_docker_images.go). The BFF mints the
#     approval token itself; the browser only needs session + CSRF.
#   * Agent writes answer the v1 envelope with 200, including the container
#     removal; there is no 204 on this surface.
#   * DELETE /api/v1/containers/{id} accepts ?confirm=<id> or <name>. The agent
#     resolves the id to the container name before dockerctl's name check, so a
#     client that only has the id can delete it.
#   * GET /api/v1/docker/status answers the agent runtime half only; it carries
#     no "enabled" field. The SPA maps ok:true to enabled:true
#     (web/src/api/docker.ts). The panel-policy view is /api/docker/status.
#
set -uo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
cd "$ROOT" || exit 1

BASE_URL=${BASE_URL:-}
EXTERNAL=0
if [ -n "$BASE_URL" ]; then
	EXTERNAL=1
fi
IMAGE=${IMAGE:-saopanel:formal-latest}
CONTAINER=${CONTAINER:-p4e-engine}
VOLUME=${VOLUME:-p4e-engine-root}
HOST_PORT=${HOST_PORT:-18087}
BASE_URL=${BASE_URL:-http://127.0.0.1:$HOST_PORT}
ENTRANCE=${ENTRANCE:-off}
ADMIN_USER=${ADMIN_USER:-admin}
ADMIN_PASS=${ADMIN_PASS:-}
WAIT_SECS=${WAIT_SECS:-120}
TEST_IMAGE=${TEST_IMAGE:-busybox:1.36}
TAG_TARGET=${TAG_TARGET:-p4e/busybox:test}
DOCKER_SOCK=${DOCKER_SOCK:-/var/run/docker.sock}
KEEP=${KEEP:-0}

TMP=$(mktemp -d "${TMPDIR:-/tmp}/accept-p4e.XXXXXX") || exit 1
JAR=$TMP/cookies.txt
HDR=$TMP/headers.txt
BODY=$TMP/body.json
RESULTS=$TMP/results.md
mkdir -p "$TMP"
: >"$JAR"
printf '| # | step | expected | actual | verdict | evidence |\n|---:|---|---|---|---|---|\n' >"$RESULTS"
STEP=0
FAILS=0
NOTES=0
KEEP_FAIL=0
API_NAME=""
API_ID=""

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
	elif [ "$verdict" = NOTE ]; then
		NOTES=$((NOTES + 1))
	fi
	say "$(printf '%-8s %-42s expect=%-22s got=%-22s %s' "[$verdict]" "$1" "$2" "$3" "$5")"
}

pass() { record "$1" "$2" "$3" PASS "$4"; }
fail() { record "$1" "$2" "$3" FAIL "$4"; }
note() { record "$1" "$2" "$3" NOTE "$4"; }

cleanup() {
	local rc=$?
	# The API-created container must never survive a failed run. Its name is
	# unique per run, so host-side removal cannot hit anything else.
	if [ -n "$API_NAME" ] && command -v docker >/dev/null 2>&1; then
		docker rm -f "$API_NAME" >/dev/null 2>&1 || true
	fi
	# A failed run keeps the panel container and volume so the operator can read
	# the logs; the next default run removes them at startup.
	if [ "$EXTERNAL" = 0 ] && [ "$KEEP" != 1 ] && [ "$KEEP_FAIL" != 1 ]; then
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

has_container_name() { # name -> yes/no
	python3 - "$BODY" "$1" <<'PY'
import json, sys
try:
    doc = json.load(open(sys.argv[1]))
except Exception:
    print("unreadable")
    raise SystemExit(0)
name = sys.argv[2]
rows = (doc.get("data") or {}).get("containers") or []
print("yes" if any(r.get("name") == name for r in rows) else "no")
PY
}

has_image_tag() { # tag -> yes/no
	python3 - "$BODY" "$1" <<'PY'
import json, sys
try:
    doc = json.load(open(sys.argv[1]))
except Exception:
    print("unreadable")
    raise SystemExit(0)
tag = sys.argv[2]
rows = (doc.get("data") or {}).get("images") or []
print("yes" if any(tag in (r.get("repo_tags") or []) for r in rows) else "no")
PY
}

req() { # METHOD PATH [JSON_BODY] -> prints status; body in $BODY; headers in $HDR
	local method=$1 path=$2 data=${3-}
	local args=(-sS --max-time 60 -X "$method" -b "$JAR" -c "$JAR"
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
status_in() { local needle=$1; shift; local s; for s in "$@"; do [ "$needle" = "$s" ] && return 0; done; return 1; }

# --------------------------------------------------------------------------
# 0. Prerequisites and container lifecycle
# --------------------------------------------------------------------------
command -v curl >/dev/null || { say "curl not found"; exit 2; }
command -v python3 >/dev/null || { say "python3 not found"; exit 2; }

if [ "$EXTERNAL" = 0 ]; then
	command -v docker >/dev/null || { say "docker not found"; exit 2; }
	[ -S "$DOCKER_SOCK" ] || { say "host socket $DOCKER_SOCK not found"; exit 2; }
	docker inspect "$IMAGE" >/dev/null 2>&1 || { say "image $IMAGE not found; build it first"; exit 2; }
	docker inspect "$TEST_IMAGE" >/dev/null 2>&1 || {
		say "test image $TEST_IMAGE not present locally; this acceptance never pulls"; exit 2;
	}

	REUSED=0
	if docker inspect "$CONTAINER" >/dev/null 2>&1; then
		if [ "$KEEP" = 1 ]; then
			if [ -z "$(docker ps -q --filter "name=^/${CONTAINER}$")" ]; then
				docker start "$CONTAINER" >/dev/null || { say "cannot restart $CONTAINER"; exit 2; }
			fi
			REUSED=1
			say "reusing kept container $CONTAINER"
		else
			docker rm -f "$CONTAINER" >/dev/null 2>&1 || true
			docker volume rm "$VOLUME" >/dev/null 2>&1 || true
		fi
	fi
	if [ "$REUSED" = 0 ]; then
		if [ "$KEEP" != 1 ] || ! docker volume inspect "$VOLUME" >/dev/null 2>&1; then
			docker volume create "$VOLUME" >/dev/null || { say "cannot create volume $VOLUME"; exit 2; }
		fi

		# The exact shape under test: host Engine socket mounted into the panel.
		docker run -d --name "$CONTAINER" -p "$HOST_PORT:8080" \
			-e SAOPANEL_ENTRANCE="$ENTRANCE" \
			-v "$DOCKER_SOCK:/var/run/docker.sock" \
			-v "$VOLUME:/opt/saopanel" "$IMAGE" >/dev/null
		if [ $? -ne 0 ]; then
			fail "docker run" "0" "non-zero" "container $CONTAINER did not start"
			exit 2
		fi
		pass "docker run" "container up" "up" "image=$IMAGE socket=$DOCKER_SOCK volume=$VOLUME port=$HOST_PORT"
	else
		pass "docker run (reused)" "container up" "up" "kept container $CONTAINER; volume=$VOLUME"
	fi
else
	say "external panel: $BASE_URL (no build, no container lifecycle)"
fi

# Readiness is the same contract in both modes: the panel answers /healthz and
# its node link is up, otherwise every /api/v1 call is a 503 that says nothing
# about the Engine.
ready=0
i=0
while [ "$i" -lt "$WAIT_SECS" ]; do
	code=$(curl -sS -o "$BODY" -w '%{http_code}' --max-time 3 "$BASE_URL/healthz" 2>/dev/null || true)
	online=$(jget "$BODY" nodes_online 2>/dev/null || true)
	if [ "$code" = 200 ] && [ "${online:-0}" != "0" ] && [ -n "${online:-}" ]; then
		ready=1
		break
	fi
	sleep 2
	i=$((i + 2))
done
if [ "$ready" != 1 ]; then
	fail "container health" "200 + nodes_online>=1" "${code:-none} online=${online:-?}" "not ready in ${WAIT_SECS}s"
	if [ "$EXTERNAL" = 0 ]; then
		docker logs --tail 30 "$CONTAINER" 2>&1 | tail -30
	fi
	exit 2
fi
pass "container health" "200 + nodes_online>=1" "200 online=$online" "healthz ready, agent linked"

# --------------------------------------------------------------------------
# 1. Auth bootstrap: setup (first run) then login (always)
# --------------------------------------------------------------------------
hr
code=$(req GET /api/auth/session)
setup_required=$(jget "$BODY" setup_required)
if status_is "$code" 200; then
	pass "GET /api/auth/session" "200" "200" "setup_required=$setup_required csrf_cookie=$([ -n "$(cookie_value saopanel_csrf)" ] && echo yes || echo no)"
else
	fail "GET /api/auth/session" "200" "$code" "$(body_preview)"
	exit 2
fi

if [ "$setup_required" = true ]; then
	ADMIN_PASS=${ADMIN_PASS:-$(python3 -c 'import secrets,string; a=string.ascii_letters+string.digits; print("".join(secrets.choice(a) for _ in range(24)))')}
	setup_body=$(python3 -c 'import json,sys; print(json.dumps({"username":sys.argv[1],"password":sys.argv[2]}))' "$ADMIN_USER" "$ADMIN_PASS")
	code=$(req POST /api/auth/setup "$setup_body")
	if status_is "$code" 200; then
		pass "POST /api/auth/setup" "200" "200" "user=$(jget "$BODY" user.username)"
	else
		fail "POST /api/auth/setup" "200" "$code" "$(body_preview)"
		exit 2
	fi
fi

if [ -z "$ADMIN_PASS" ]; then
	fail "POST /api/auth/login" "200" "skipped" "no ADMIN_PASS for an already-initialised volume"
	exit 2
fi
login_body=$(python3 -c 'import json,sys; print(json.dumps({"username":sys.argv[1],"password":sys.argv[2]}))' "$ADMIN_USER" "$ADMIN_PASS")
code=$(req POST /api/auth/login "$login_body")
if status_is "$code" 200; then
	pass "POST /api/auth/login" "200" "200" "user=$(jget "$BODY" user.username) role=$(jget "$BODY" user.role)"
else
	fail "POST /api/auth/login" "200" "$code" "$(body_preview)"
	exit 2
fi

code=$(req GET /api/auth/session)
authed=$(jget "$BODY" authenticated)
if [ "$authed" = true ] && status_is "$code" 200; then
	pass "GET /api/auth/session (authenticated)" "200 authenticated=true" "200 authenticated=true" "role=$(jget "$BODY" user.role)"
else
	fail "GET /api/auth/session (authenticated)" "200 authenticated=true" "$code authenticated=$authed" "$(body_preview)"
	exit 2
fi

# --------------------------------------------------------------------------
# 2. Engine read surface
# --------------------------------------------------------------------------
hr
code=$(req GET /api/v1/docker/status)
if status_is "$code" 200 && [ "$(jget "$BODY" ok)" = true ]; then
	version=$(jget "$BODY" data.version)
	api_version=$(jget "$BODY" data.api_version)
	socket=$(jget "$BODY" data.socket)
	if [ -n "$version" ] && [ "$socket" = "$DOCKER_SOCK" ]; then
		pass "GET /api/v1/docker/status" "200 ok + runtime" "200 $version api=$api_version" "socket=$socket containers=$(jget "$BODY" data.containers_total) images=$(jget "$BODY" data.images)"
	else
		fail "GET /api/v1/docker/status" "200 ok + runtime" "200 $version socket=$socket" "$(body_preview)"
	fi
else
	fail "GET /api/v1/docker/status" "200 ok" "$code" "$(body_preview)"
fi
# The agent's status is the runtime half only; the "enabled" bit the task asks
# for is the SPA's mapping of ok:true, not a field on this payload.
note "status enabled semantics" "enabled=true" "ok=$(jget "$BODY" ok)" "agent runtime payload has no enabled field; web/src/api/docker.ts maps ok:true to enabled:true"

code=$(req GET /api/docker/status)
if status_is "$code" 200; then
	note "GET /api/docker/status (panel policy)" "informational" "200 enabled=$(jget "$BODY" enabled)" "panel module policy defaults to disabled; the v1 agent surface above is what this acceptance exercises"
else
	note "GET /api/docker/status (panel policy)" "informational" "$code" "$(body_preview 120)"
fi

code=$(req GET /api/v1/containers)
self_seen="n/a"
if status_is "$code" 200 && [ "$(jget "$BODY" ok)" = true ]; then
	self_seen=$(has_container_name "$CONTAINER")
	total=$(jget "$BODY" data.total)
	if [ "$self_seen" = yes ]; then
		pass "GET /api/v1/containers" "200 contains $CONTAINER" "200 total=$total self=$self_seen" "count=$(jget "$BODY" data.count)"
	else
		fail "GET /api/v1/containers" "200 contains $CONTAINER" "200 total=$total self=$self_seen" "$(body_preview)"
	fi
else
	fail "GET /api/v1/containers" "200 ok" "$code" "$(body_preview)"
fi

code=$(req GET /api/v1/images)
if status_is "$code" 200 && [ "$(jget "$BODY" ok)" = true ]; then
	busybox=$(has_image_tag "$TEST_IMAGE")
	if [ "$busybox" = yes ]; then
		pass "GET /api/v1/images" "200 contains $TEST_IMAGE" "200 $busybox" "count=$(jget "$BODY" data.count) total=$(jget "$BODY" data.total)"
	else
		fail "GET /api/v1/images" "200 contains $TEST_IMAGE" "200 missing" "host image exists but the API list did not show it; $(body_preview 160)"
	fi
else
	fail "GET /api/v1/images" "200 ok" "$code" "$(body_preview)"
fi

# --------------------------------------------------------------------------
# 3. Create -> inspect -> start -> logs -> remove
# --------------------------------------------------------------------------
hr
RAND=$(python3 -c 'import secrets; print(secrets.token_hex(4))')
API_NAME="p4e-api-$RAND"
create_body=$(python3 -c 'import json,sys; print(json.dumps({"image":sys.argv[1],"name":sys.argv[2],"cmd":["sleep","30"],"restart":"no"}))' "$TEST_IMAGE" "$API_NAME")
code=$(req POST /api/v1/containers "$create_body")
if status_is "$code" 201 && [ "$(jget "$BODY" ok)" = true ]; then
	API_ID=$(jget "$BODY" data.id)
	name=$(jget "$BODY" data.name)
	started=$(jget "$BODY" data.started)
	if [ -n "$API_ID" ] && [ "$name" = "$API_NAME" ]; then
		pass "POST /api/v1/containers" "201 id" "201 ${API_ID:0:12}" "name=$name image=$TEST_IMAGE started=$started"
	else
		fail "POST /api/v1/containers" "201 id + name" "201 id=${API_ID:0:12} name=$name" "$(body_preview)"
	fi
else
	fail "POST /api/v1/containers" "201" "$code" "$(body_preview)"
fi

if [ -n "$API_ID" ]; then
	host_name=$(docker inspect -f '{{.Name}}' "$API_ID" 2>/dev/null | sed 's#^/##')
	host_image=$(docker inspect -f '{{.Config.Image}}' "$API_ID" 2>/dev/null)
	if [ "$host_name" = "$API_NAME" ] && [ "$host_image" = "$TEST_IMAGE" ]; then
		pass "host docker inspect (created container)" "$API_NAME $TEST_IMAGE" "$host_name $host_image" "the Engine really created it, not a mocked answer"
	else
		fail "host docker inspect (created container)" "$API_NAME $TEST_IMAGE" "${host_name:-absent} ${host_image:-absent}" "API reported a container the Engine does not have"
	fi
fi

if [ -n "$API_ID" ]; then
	code=$(req GET "/api/v1/containers/$API_ID")
	name=$(jget "$BODY" data.name)
	state=$(jget "$BODY" data.state)
	if status_is "$code" 200 && [ "$name" = "$API_NAME" ]; then
		pass "GET /api/v1/containers/{id}" "200 name=$API_NAME" "200 state=$state" "inspect answered the projection"
	else
		fail "GET /api/v1/containers/{id}" "200 name=$API_NAME" "$code name=$name" "$(body_preview)"
	fi

	code=$(req POST "/api/v1/containers/$API_ID/start")
	action=$(jget "$BODY" data.action)
	if status_in "$code" 200 202 && [ "$action" = "start" ]; then
		pass "POST /api/v1/containers/{id}/start" "200/202" "$code action=$action" "lifecycle accepted"
	else
		fail "POST /api/v1/containers/{id}/start" "200/202" "$code action=$action" "$(body_preview)"
	fi

	code=$(req GET "/api/v1/containers/$API_ID/logs?tail=10")
	log_ref=$(jget "$BODY" data.container)
	log_bytes=$(jget "$BODY" data.bytes)
	log_trunc=$(jget "$BODY" data.truncated)
	if status_is "$code" 200 && { [ "$log_ref" = "$API_ID" ] || [ "$log_ref" = "$API_NAME" ]; }; then
		pass "GET /api/v1/containers/{id}/logs?tail=10" "200" "200 bytes=$log_bytes truncated=$log_trunc" "the logs payload names the path ref; busybox 'sleep 30' writes no output, so a 0-byte log is correct"
	else
		fail "GET /api/v1/containers/{id}/logs?tail=10" "200" "$code container=$log_ref" "$(body_preview)"
	fi

	# The removal has two layers that disagree about what "confirm" names:
	#   * the agent's approval gate repeats the path's target (dockerConfirmTarget),
	#   * dockerctl.RemoveContainer resolves the container and compares the NAME.
	# So an id path + id confirm passes the gate and fails the backend, while an
	code=$(req DELETE "/api/v1/containers/$API_ID?confirm=$API_ID&force=1")
	removed=$(jget "$BODY" data.removed)
	if status_is "$code" 200 && [ "$removed" = true ]; then
		pass "DELETE path=<id> confirm=<id>&force=1" "removed" "200 removed=$removed" "the agent resolves the id to its name before dockerctl comparison"
	else
		fail "DELETE path=<id> confirm=<id>&force=1" "200 removed=true" "$code removed=$removed" "$(body_preview)"
	fi
	if docker inspect "$API_NAME" >/dev/null 2>&1; then
		fail "host docker inspect (removed container)" "absent" "still present" "the Engine still has $API_NAME"
	else
		pass "host docker inspect (removed container)" "absent" "absent" "the Engine really removed it"
	fi
fi

# --------------------------------------------------------------------------
# 4. Tag -> delete tag (host busybox image and its tag stay untouched)
# --------------------------------------------------------------------------
hr
tag_body=$(python3 -c 'import json,sys; print(json.dumps({"source":sys.argv[1],"target":sys.argv[2]}))' "$TEST_IMAGE" "$TAG_TARGET")
code=$(req POST /api/v1/images/tag "$tag_body")
target=$(jget "$BODY" data.target)
image_id=$(jget "$BODY" data.id)
if status_is "$code" 200 && [ "$target" = "$TAG_TARGET" ]; then
	pass "POST /api/v1/images/tag" "200 target=$TAG_TARGET" "200 ${image_id:0:19}" "source=$TEST_IMAGE"
else
	fail "POST /api/v1/images/tag" "200 target=$TAG_TARGET" "$code target=$target" "$(body_preview)"
fi
if docker image inspect "$TAG_TARGET" >/dev/null 2>&1; then
	pass "host docker image inspect (tag)" "$TAG_TARGET" "present" "the Engine really added the reference"
else
	fail "host docker image inspect (tag)" "$TAG_TARGET" "absent" "the API reported a tag the Engine does not have"
fi

encoded_target=$(python3 -c 'import sys,urllib.parse; print(urllib.parse.quote(sys.argv[1], safe=":"))' "$TAG_TARGET")
code=$(req DELETE "/api/v1/images/$encoded_target?confirm=$TAG_TARGET&force=1")
removed=$(jget "$BODY" data.deleted)
if status_is "$code" 200; then
	pass "DELETE /api/v1/images/{ref} (tag cleanup)" "200" "200 deleted=$removed" "encoded path segment p4e%2Fbusybox:test"
else
	note "DELETE /api/v1/images/{ref} (tag cleanup)" "200" "$code" "tag cleanup failed; $TAG_TARGET may remain: $(body_preview 160)"
fi
if docker image inspect "$TAG_TARGET" >/dev/null 2>&1; then
	fail "host tag removed" "absent" "present" "$TAG_TARGET still on the host"
else
	pass "host tag removed" "absent" "absent" "test tag cleaned up"
fi
if docker image inspect "$TEST_IMAGE" >/dev/null 2>&1; then
	pass "host source image intact" "$TEST_IMAGE" "present" "the acceptance never deleted the host's busybox image/tag"
else
	fail "host source image intact" "$TEST_IMAGE" "absent" "the source image disappeared"
fi

# --------------------------------------------------------------------------
# 5. Summary
# --------------------------------------------------------------------------
hr
say "results:"
cat "$RESULTS"
say ""
if [ "$FAILS" -eq 0 ]; then
	say "ENGINE E2E PASS ($STEP checks, $FAILS failed, $NOTES notes)"
	if [ "$KEEP" != 1 ] && [ "$EXTERNAL" = 0 ]; then
		say "cleaning up (set KEEP=1 to keep $CONTAINER and $VOLUME)"
	fi
	exit 0
fi
say "ENGINE E2E FAIL ($STEP checks, $FAILS failed, $NOTES notes)"
if [ "$EXTERNAL" = 0 ]; then
	KEEP_FAIL=1
	say "container and volume kept for inspection: $CONTAINER / $VOLUME"
	say "the next default run removes them; pass KEEP=1 to keep them on purpose"
	docker logs --tail 20 "$CONTAINER" 2>&1 | tail -20
fi
exit 1
