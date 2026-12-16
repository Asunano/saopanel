#!/usr/bin/env bash
# P5c/P7-2 acceptance: the old appstore surface is gone, not gated.
#
# The image under test is built from the current checkout (panel + agent), not
# from a release artifact: both binaries are compiled with .toolchain/go and
# copied onto saopanel:formal-latest, which itself is never modified. Unlike the
# P5b script, the production entrypoint runs both processes in one container
# (panel + loopback agent). That is the deployment shape the v1 proxy needs: the
# panel can answer /api/v1/apps only while a home node has a live agent session.
#
# What is verified:
#   1. the retired /api/appstore module has no mount and no owner switch: GET
#      and POST answer a plain 404 not_found, never 410/503.
#   2. GET /api/v1/apps is 200 from the agent's ledger (an empty ledger is a
#      legitimate items:[]).
#   3. web/dist contains no /api/appstore/apps string (the shipped UI uses the
#      v1 client), recorded with grep.
#
# Usage:
#   bash scripts/accept-p5c-appstore.sh              # clean up on exit
#   KEEP=1 bash scripts/accept-p5c-appstore.sh       # keep container/volume/image
#
# Requirements: docker, curl, jq, the .toolchain/go tree in this checkout.
set -euo pipefail

BASE_URL=${BASE_URL:-http://127.0.0.1:18101}
HOST_PORT=${HOST_PORT:-18101}
CONTAINER=${CONTAINER:-p5c-appstore}
VOLUME=${VOLUME:-p5c-appstore-root}
IMAGE=${IMAGE:-saopanel:p5c-appstore}
BASE_IMAGE=${BASE_IMAGE:-saopanel:formal-latest}
ADMIN_USER=${ADMIN_USER:-admin}
ADMIN_PASS=${ADMIN_PASS:-P5c-appstore-pass-2026}
KEEP=${KEEP:-0}

ROOT=$(cd "$(dirname "$0")/.." && pwd)
GO=${GO:-"$ROOT/.toolchain/go/bin/go"}
GOPATH=${GOPATH:-"$ROOT/.toolchain/gopath"}
GOCACHE=${GOCACHE:-"$ROOT/.toolchain/gocache"}

TMP=$(mktemp -d "${TMPDIR:-/tmp}/p5c-appstore.XXXXXX")
# BuildKit writes its activity marker under DOCKER_CONFIG; keep that writable
# even when the caller runs with a read-only HOME.
export DOCKER_CONFIG=${DOCKER_CONFIG:-"$TMP/docker-config"}
mkdir -p "$DOCKER_CONFIG"
umask 077
JAR=$TMP/cookies.jar
PANEL_CONF=/opt/saopanel/etc/panel.yaml

ok() { printf 'PASS %s\n' "$*"; }
info() { printf 'INFO %s\n' "$*"; }
die() {
	printf 'FAIL %s\n' "$*" >&2
	exit 1
}

cleanup() {
	local status=$?
	if [ "$status" -ne 0 ]; then
		printf '\n== failure diagnostics ==\n' >&2
		docker logs --tail 100 "$CONTAINER" 2>&1 | tail -100 >&2 || true
		docker exec "$CONTAINER" sh -c \
			"cat $PANEL_CONF 2>/dev/null; echo; ps -ef | grep saopanel | grep -v grep" \
			>&2 2>/dev/null || true
	fi
	if [ "$KEEP" = "1" ]; then
		printf 'KEEP container=%s volume=%s image=%s\n' "$CONTAINER" "$VOLUME" "$IMAGE" >&2
	else
		docker rm -f "$CONTAINER" >/dev/null 2>&1 || true
		docker volume rm "$VOLUME" >/dev/null 2>&1 || true
		docker rmi "$IMAGE" >/dev/null 2>&1 || true
	fi
	rm -rf "$TMP"
	return "$status"
}
trap cleanup EXIT

csrf_token() {
	awk '$6 == "saopanel_csrf" { v = $7 } END { print v }' "$JAR"
}

auth_json() {
	# auth_json OUT METHOD PATH BODY
	local out=$1 method=$2 path=$3 body=$4
	local csrf
	csrf=$(csrf_token)
	[ -n "$csrf" ] || die "no CSRF cookie in the jar"
	printf '%s' "$body" |
		curl -sS --max-time 10 -o "$out" -w '%{http_code}' -b "$JAR" -c "$JAR" \
			-H "X-CSRF-Token: $csrf" -H 'Content-Type: application/json' \
			-X "$method" -d @- "$BASE_URL$path"
}

api_get() {
	# api_get PATH OUT prints the HTTP status.
	curl -sS --max-time 10 -o "$2" -w '%{http_code}' \
		-b "$JAR" -c "$JAR" "$BASE_URL$1"
}

json_field() {
	jq -r "$2 // empty" "$1" 2>/dev/null || true
}

show_body() {
	jq -c . "$1" 2>/dev/null || head -c 400 "$1"
}

expect_status() {
	# expect_status ACTUAL WANT LABEL BODY_FILE
	if [ "$1" != "$2" ]; then
		printf 'body: %s\n' "$(show_body "$4")" >&2
		die "$3 answered $1, want $2"
	fi
}

assert_jq() {
	# assert_jq FILE FILTER LABEL
	if ! jq -e "$2" "$1" >/dev/null 2>&1; then
		printf 'body: %s\n' "$(show_body "$1")" >&2
		die "$3: jq assertion failed: $2"
	fi
}

wait_health() {
	local label=$1
	for _ in $(seq 1 80); do
		if curl -fsS --max-time 2 "$BASE_URL/healthz" >/dev/null 2>&1; then
			ok "$label: panel healthy at $BASE_URL/healthz"
			return 0
		fi
		if ! docker inspect -f '{{.State.Running}}' "$CONTAINER" 2>/dev/null | grep -q true; then
			docker logs "$CONTAINER" 2>&1 | tail -60 >&2 || true
			die "$label: container exited before /healthz"
		fi
		sleep 0.5
	done
	die "$label: panel did not become healthy"
}

wait_login() {
	local out=$TMP/session.json code
	code=$(api_get /api/auth/session "$out")
	expect_status "$code" 200 "GET /api/auth/session" "$out"
	if [ "$(json_field "$out" '.authenticated')" = "true" ]; then
		ok "session authenticated; no login needed"
		return 0
	fi
	code=$(auth_json "$TMP/login.json" POST /api/auth/login \
		"$(jq -nc --arg u "$ADMIN_USER" --arg p "$ADMIN_PASS" '{username:$u,password:$p}')")
	case "$code" in
	200) ok "login as $ADMIN_USER succeeded" ;;
	202) die "login requires a second factor; this acceptance cannot continue" ;;
	*) show_body "$TMP/login.json" >&2; die "login answered $code" ;;
	esac
}

wait_home_node() {
	local out=$TMP/nodes.json home online i
	for i in $(seq 1 60); do
		curl -sS --max-time 5 -b "$JAR" -c "$JAR" -o "$out" "$BASE_URL/api/nodes" || true
		home=$(json_field "$out" '.home_node_id')
		online=$(jq -r '[.nodes[]? | select(.status == "online" and .lifecycle == "active")] | length' "$out" 2>/dev/null || echo 0)
		if [ -n "$home" ] && [ "$online" -ge 1 ]; then
			ok "GET /api/nodes: home=$home online=$online (waited ${i}x500ms)"
			return 0
		fi
		sleep 0.5
	done
	show_body "$out" >&2
	die "no online active home node"
}

wait_agent_apps() {
	local out=$1 code i
	for i in $(seq 1 60); do
		code=$(api_get /api/v1/apps "$out" || true)
		if [ "$code" = "200" ]; then
			return 0
		fi
		sleep 0.5
	done
	printf 'last body: %s\n' "$(show_body "$out")" >&2
	die "GET /api/v1/apps in agent mode never reached 200 (last $code)"
}

# ---------------------------------------------------------------------------
printf '== 1. build the current tree and the temporary image ==\n'
for bin in docker curl jq; do
	command -v "$bin" >/dev/null 2>&1 || die "missing required command: $bin"
done
[ -x "$GO" ] || die "go toolchain not found at $GO"
BASE_ID_BEFORE=$(docker image inspect -f '{{.Id}}' "$BASE_IMAGE" 2>/dev/null || true)
[ -n "$BASE_ID_BEFORE" ] || die "base image $BASE_IMAGE is missing"

export GOPATH GOCACHE CGO_ENABLED=0
mkdir -p "$TMP/build"
(
	cd "$ROOT"
	"$GO" build -trimpath -buildvcs=false -ldflags '-s -w' -o "$TMP/build/saopanel" ./cmd/saopanel
	"$GO" build -trimpath -buildvcs=false -ldflags '-s -w' -o "$TMP/build/saopanel-agent" ./cmd/agent
) || die "go build failed"
ok "built saopanel and saopanel-agent from the current checkout"

cat >"$TMP/build/Dockerfile" <<EOF
FROM $BASE_IMAGE
COPY saopanel /usr/local/bin/saopanel
COPY saopanel-agent /usr/local/bin/saopanel-agent
RUN chmod 0755 /usr/local/bin/saopanel /usr/local/bin/saopanel-agent
EOF

if ! docker build -q -t "$IMAGE" "$TMP/build" >"$TMP/build-image.log" 2>&1; then
	cat "$TMP/build-image.log" >&2
	die "docker build of $IMAGE failed"
fi
BASE_ID_AFTER=$(docker image inspect -f '{{.Id}}' "$BASE_IMAGE")
[ "$BASE_ID_AFTER" = "$BASE_ID_BEFORE" ] || die "base image changed during the acceptance"
IMAGE_ID=$(docker image inspect -f '{{.Id}}' "$IMAGE")
ok "built $IMAGE (${IMAGE_ID#sha256:}) from $BASE_IMAGE (base unchanged, ID ${BASE_ID_BEFORE#sha256:})"

docker rm -f "$CONTAINER" >/dev/null 2>&1 || true
docker volume rm "$VOLUME" >/dev/null 2>&1 || true

# ---------------------------------------------------------------------------
printf '\n== 2. start the panel+agent; setup/login ==\n'
docker run -d --name "$CONTAINER" \
	-p "$HOST_PORT:8080" \
	-v "$VOLUME:/opt/saopanel" \
	-e SAOPANEL_ENTRANCE=off \
	-e SAOPANEL_LOG_LEVEL=debug \
	"$IMAGE" >/dev/null || die "docker run failed"
wait_health "panel+agent"

session_code=$(api_get /api/auth/session "$TMP/session.json")
expect_status "$session_code" 200 "GET /api/auth/session" "$TMP/session.json"
setup_required=$(json_field "$TMP/session.json" '.setup_required')
if [ "$setup_required" = "true" ]; then
	code=$(auth_json "$TMP/setup.json" POST /api/auth/setup \
		"$(jq -nc --arg u "$ADMIN_USER" --arg p "$ADMIN_PASS" '{username:$u,password:$p}')")
	case "$code" in
	200) ok "administrator created via /api/auth/setup" ;;
	409) info "administrator already exists (reused volume)" ;;
	*) show_body "$TMP/setup.json" >&2; die "setup answered $code" ;;
	esac
else
	info "administrator already present"
fi
wait_login
wait_home_node

# ---------------------------------------------------------------------------
printf '\n== 3. the retired appstore mount is a plain 404; v1 app surface is live ==\n'
code=$(api_get /api/appstore/apps "$TMP/old-list.json")
expect_status "$code" 404 "GET /api/appstore/apps" "$TMP/old-list.json"
assert_jq "$TMP/old-list.json" '.ok == false and .error.code == "not_found"' "retired app list"
ok "GET /api/appstore/apps -> 404 not_found"
printf '    body: %s\n' "$(show_body "$TMP/old-list.json")"

wait_agent_apps "$TMP/v1-list.json"
assert_jq "$TMP/v1-list.json" '.ok == true and (.data.items | type == "array")' "v1 app list"
ok "GET /api/v1/apps -> 200 items=$(json_field "$TMP/v1-list.json" '.data.items | length')"
printf '    body: %s\n' "$(show_body "$TMP/v1-list.json")"

code=$(auth_json "$TMP/old-install.json" POST /api/appstore/install '{"id":"p5c-absent"}')
expect_status "$code" 404 "POST /api/appstore/install" "$TMP/old-install.json"
assert_jq "$TMP/old-install.json" '.ok == false and .error.code == "not_found"' "retired app install"
if grep -qiE '"job"|"kind"|"accepted"' "$TMP/old-install.json"; then
	die "POST /api/appstore/install reached a module handler"
fi
ok "POST /api/appstore/install -> 404 not_found (no module, no gate)"
printf '    body: %s\n' "$(show_body "$TMP/old-install.json")"

# ---------------------------------------------------------------------------
printf '\n== 4. shipped dist no longer names the old path ==\n'
DIST=${DIST:-"$ROOT/web/dist"}
if [ -d "$DIST" ]; then
	old_refs=$(grep -rIlF --exclude='*.map' '/api/appstore/apps' "$DIST" 2>/dev/null | wc -l || true)
	v1_refs=$(grep -rIlF --exclude='*.map' '/api/v1/apps' "$DIST" 2>/dev/null | wc -l || true)
	[ "$old_refs" -eq 0 ] || die "web/dist still references /api/appstore/apps in $old_refs file(s)"
	ok "web/dist: old_path_refs=0 v1_path_files=$v1_refs"
else
	info "web/dist absent; skipped the dist grep"
fi

# ---------------------------------------------------------------------------
printf '\n== 5. cleanup ==\n'
if [ "$KEEP" = "1" ]; then
	info "KEEP=1: leaving $CONTAINER / $VOLUME / $IMAGE in place"
else
	docker rm -f "$CONTAINER" >/dev/null 2>&1 || true
	docker volume rm "$VOLUME" >/dev/null 2>&1 || true
	docker rmi "$IMAGE" >/dev/null 2>&1 || true
	ok "removed container $CONTAINER, volume $VOLUME, image $IMAGE"
fi

ok "P5c/P7-2 appstore surface acceptance passed (old mount 404, v1 live)"
