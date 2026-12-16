#!/usr/bin/env bash
# P8-6 Docker image E2E: the real image archive path through the real Engine.
#
# Shape: a host agent, not a container, because the point of this slice is the
# real Docker socket. The panel is a host process too, with its own root. The
# two are joined the same way a deployed pair is joined: the agent enrols with
# a one-shot enr_ token, receives nct_ in Welcome, dials the control link and
# the /agent/tunnel data plane, and the panel has no local agent credential at
# all (no <panel>/etc/agent/api.token). Every image upload therefore crosses the
# tunnel; every build/load is a docker.manage tool call on the control link.
#
#   [ saopanel ] host process, root <tmp>/panel, 127.0.0.1:<port>, docker.enabled
#        ^                                                        |
#        |  /agent (nct_) control link                            | BFF upload
#        |  /agent/tunnel (nct_) data plane                       v
#   [ saopanel-agent ] host process, root <tmp>/agent, uid 0, /var/run/docker.sock
#        |
#        v  real Docker Engine (host daemon)
#
# What is verified:
#   1. docker.enabled is on and the agent answers the real Engine through the
#      socket it owns; the panel process holds no docker.sock fd and no
#      credential for a direct loopback call (the node is api_transport=tunnel).
#   2. a small build context .tar.gz is uploaded through
#      POST /api/v1/images/uploads (init, 8 MiB chunks, complete); the archive
#      lands only under the AGENT root's state/images/inbox, never under the
#      panel root, and the panel never stages it.
#   3. POST /api/docker/images/build (the module route; there is no
#      /api/v1/images/build alias) consumes the returned inbox path and a tag;
#      the Engine builds the image and the image contains the context file.
#   4. a `docker save` archive of that image is uploaded through the same
#      protocol; the tag is removed first, POST /api/docker/images/load restores
#      it with the same image ID, and the agent consumes the inbox archive.
#   5. the inbox guard refuses a path outside the inbox, a regular file outside
#      it, and the hidden .<id>.part staging file of a half-received context.
#   6. a 65 MiB (> 64 MiB) build context moves through the tunnel in 9 chunks
#      and builds; one chunk of the same context is cancelled, its 8 MiB of
#      staging bytes are removed, and the session is not resurrected.
#   7. cleanup by default: the test images, any container this script made and
#      Docker's build cache are removed; the pre-existing image/container/volume
#      sets are byte-for-byte the sets found at startup, and the base image is
#      unchanged.
#
# Not this slice: the panel-in-a-container shape (the P8 tunnel/upload slices
# already cover container panels), mTLS across real hosts, build cancellation,
# a second read-only panel, cross-process upload resumption and the browser UI
# walkthrough.
#
# Usage:
#   bash scripts/accept-p8-docker-image.sh
#   KEEP=1 bash scripts/accept-p8-docker-image.sh       # keep roots + test images
#   PRUNE_BUILD_CACHE=0 bash scripts/...                # keep Docker's build cache
#   HOST_PORT=18120 bash scripts/...                    # pin the panel port
#   SIZE_MIB=65 bash scripts/...                        # >64 MiB context size
#
# Requirements: docker (CLI + daemon + socket), curl, jq, tar, sha256sum, dd and
# the .toolchain/go tree.
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)

HOST_PORT=${HOST_PORT:-}
AGENT_API_PORT=${AGENT_API_PORT:-}
NODE_ID=${NODE_ID:-p8i-image-node}
PANEL_ID=${PANEL_ID:-p8i-image-panel}
ADMIN_USER=${ADMIN_USER:-admin}
ADMIN_PASS=${ADMIN_PASS:-P8i-Docker-Image-pass-2026}
BASE_IMAGE=${BASE_IMAGE:-saopanel:dev-review}
DOCKER_SOCK=${DOCKER_SOCK:-/var/run/docker.sock}
KEEP=${KEEP:-0}
PRUNE_BUILD_CACHE=${PRUNE_BUILD_CACHE:-1}
SIZE_MIB=${SIZE_MIB:-65}

# The agent's advertised chunk size is 8 MiB; the assertion below fails if the
# checked-out source ever changes it, because this script slices by that value.
CHUNK_SIZE=$((8 * 1024 * 1024))
SIZE=$((SIZE_MIB * 1024 * 1024))
[ "$SIZE_MIB" -gt 64 ] || {
	printf 'FAIL SIZE_MIB must be > 64 to prove the >64 MiB path (got %s)\n' "$SIZE_MIB" >&2
	exit 1
}
CHUNKS=$(((SIZE + CHUNK_SIZE - 1) / CHUNK_SIZE))

NONCE=$(date -u +%y%m%d%H%M%S)-$$
IMAGE_PREFIX="p8i-e2e-$NONCE"
BUILD_TAG="$IMAGE_PREFIX:build"
LARGE_TAG="$IMAGE_PREFIX:large"

GO=${GO:-"$ROOT/.toolchain/go/bin/go"}
export GOROOT=${GOROOT:-"$ROOT/.toolchain/go"}
export GOPATH=${GOPATH:-"$ROOT/.toolchain/gopath"}
export GOCACHE=${GOCACHE:-"$ROOT/.toolchain/gocache"}
export GOMODCACHE=${GOMODCACHE:-"$GOPATH/pkg/mod"}
export GOPROXY=${GOPROXY:-https://goproxy.cn,direct}
export PATH="$GOROOT/bin:$PATH"

TMP=$(mktemp -d "${TMPDIR:-/tmp}/p8i-docker-image.XXXXXX")
# docker buildx writes an activity marker under $DOCKER_CONFIG (and falls back
# to $HOME); the host checkout may be read-only, so both point into the run.
export DOCKER_CONFIG=${DOCKER_CONFIG:-"$TMP/docker-config"}
export HOME=${HOME_OVERRIDE:-"$TMP/home"}
mkdir -p "$DOCKER_CONFIG" "$HOME"
chmod 0700 "$TMP"
PANEL_ROOT=$TMP/panel
AGENT_ROOT=$TMP/agent
BIN=$TMP/bin
CLIENT=$TMP/client
JAR=$TMP/cookies.jar
PASSES=0
FAILS=0
PANEL_PID=""
AGENT_PID=""
CP_CONTAINER=""
PRE_IMAGE_IDS=""
PRE_CONTAINER_IDS=""
PRE_VOLUME_IDS=""
PRE_NETWORK_IDS=""
BUILT_ID=""
LARGE_ID=""
CLEANED=0

ok() { PASSES=$((PASSES + 1)); printf 'PASS %s\n' "$*"; }
info() { printf 'INFO %s\n' "$*"; }
die() {
	FAILS=$((FAILS + 1))
	printf 'FAIL %s\n' "$*" >&2
	exit 1
}

port_in_use() {
	ss -ltn "sport = :$1" 2>/dev/null | grep -q LISTEN
}

pick_port() { # start, name -> sets PICKED_PORT
	local p=$1
	while port_in_use "$p"; do
		p=$((p + 1))
		[ "$p" -le $(($1 + 100)) ] || die "no free $2 port in $1..$(($1 + 100))"
	done
	PICKED_PORT=$p
}

stop_group() { # pid
	local pid=$1
	[ -n "$pid" ] || return 0
	if kill -0 "$pid" 2>/dev/null; then
		kill -TERM -- "-$pid" 2>/dev/null || kill -TERM "$pid" 2>/dev/null || true
	fi
	for _ in $(seq 1 100); do
		kill -0 "$pid" 2>/dev/null || return 0
		sleep 0.1
	done
	kill -KILL -- "-$pid" 2>/dev/null || kill -KILL "$pid" 2>/dev/null || true
}

stop_processes() {
	stop_group "${AGENT_PID:-}"
	stop_group "${PANEL_PID:-}"
	AGENT_PID=""
	PANEL_PID=""
}

csrf_token() { awk '$6 == "saopanel_csrf" { v = $7 } END { print v }' "$JAR"; }

api_json() { # path outfile
	curl -sS --max-time 30 -b "$JAR" -c "$JAR" "$BASE_URL$1" -o "$2"
}

auth_json() { # out method path body
	local out=$1 method=$2 path=$3 body=$4 csrf
	csrf=$(csrf_token)
	[ -n "$csrf" ] || die "no CSRF cookie in the jar"
	printf '%s' "$body" |
		curl -sS --max-time 300 -o "$out" -w '%{http_code}' -b "$JAR" -c "$JAR" \
			-H "X-CSRF-Token: $csrf" -H 'Content-Type: application/json' \
			-X "$method" --data-binary @- "$BASE_URL$path"
}

auth_write() { # out method path [curl args...]
	local out=$1 method=$2 path=$3 csrf
	shift 3
	csrf=$(csrf_token)
	[ -n "$csrf" ] || die "no CSRF cookie in the jar"
	curl -sS --max-time 300 -o "$out" -w '%{http_code}' -b "$JAR" -c "$JAR" \
		-H "X-CSRF-Token: $csrf" -X "$method" "$@" "$BASE_URL$path"
}

wait_health() {
	for _ in $(seq 1 200); do
		if curl -fsS --max-time 2 "$BASE_URL/healthz" >/dev/null 2>&1; then
			return 0
		fi
		kill -0 "$PANEL_PID" 2>/dev/null || die "panel exited before /healthz (see $TMP/panel.log)"
		sleep 0.2
	done
	die "panel did not become healthy at $BASE_URL/healthz"
}

login() {
	local code setup_required
	code=$(curl -sS --max-time 15 -o "$TMP/session.json" -w '%{http_code}' \
		-c "$JAR" -b "$JAR" "$BASE_URL/api/auth/session")
	[ "$code" = "200" ] || die "session bootstrap answered $code"
	setup_required=$(jq -r '.setup_required // empty' "$TMP/session.json")
	if [ "$setup_required" = "true" ]; then
		code=$(auth_json "$TMP/setup.json" POST /api/auth/setup \
			"$(jq -nc --arg u "$ADMIN_USER" --arg p "$ADMIN_PASS" '{username:$u,password:$p}')")
		case "$code" in
		200) ok "administrator created via /api/auth/setup" ;;
		409) info "administrator already exists" ;;
		*) cat "$TMP/setup.json" >&2; die "setup answered $code" ;;
		esac
	else
		die "this acceptance expects a fresh panel root (setup_required was false)"
	fi
	code=$(auth_json "$TMP/login.json" POST /api/auth/login \
		"$(jq -nc --arg u "$ADMIN_USER" --arg p "$ADMIN_PASS" '{username:$u,password:$p}')")
	case "$code" in
	200) ok "login as $ADMIN_USER succeeded" ;;
	202) die "login requires a second factor; this acceptance cannot continue" ;;
	*) cat "$TMP/login.json" >&2; die "login answered $code" ;;
	esac
}

node_field() { # jq expr
	jq -r --arg id "$NODE_ID" ".nodes[] | select(.id == \$id) | $1 // empty" "$TMP/nodes.json"
}

wait_node_tunnel() {
	local transport state
	for _ in $(seq 1 400); do
		api_json /api/nodes "$TMP/nodes.json" || true
		transport=$(node_field '.api_transport')
		state=$(node_field '.status + "/" + .lifecycle')
		[ "$transport" = "tunnel" ] && return 0
		sleep 0.2
	done
	die "node $NODE_ID never reached api_transport=tunnel (last $state)"
}

wait_approval_key() {
	for _ in $(seq 1 100); do
		[ -s "$PANEL_ROOT/etc/agent/panel_ed25519.pub" ] && return 0
		sleep 0.1
	done
	die "the panel never published $PANEL_ROOT/etc/agent/panel_ed25519.pub"
}

assert_no_panel_archive() { # label
	local found
	if [ -e "$PANEL_ROOT/state/images" ]; then
		die "$1: the panel root has state/images, so the panel staged an image archive"
	fi
	found=$(find "$PANEL_ROOT" -type f \( -name '*.tar' -o -name '*.tar.gz' -o -name '*.tgz' \) \
		-print -quit 2>/dev/null || true)
	[ -z "$found" ] || die "$1: the panel root contains archive $found"
}

init_upload() { # kind file -> INIT_CODE INIT_JSON
	local kind=$1 file=$2 size sha body
	size=$(stat -c %s "$file")
	sha=$(sha256sum "$file" | awk '{print $1}')
	body=$(jq -nc --arg k "$kind" --arg f "$(basename "$file")" \
		--argjson s "$size" --arg h "$sha" \
		'{kind:$k,filename:$f,size:$s,sha256:$h}')
	INIT_BODY_SIZE=$size
	INIT_BODY_SHA=$sha
	INIT_CODE=$(auth_json "$TMP/init.json" POST /api/v1/images/uploads "$body")
	INIT_JSON=$TMP/init.json
}

send_chunk() { # id index file
	local id=$1 index=$2 file=$3
	CHUNK_CODE=$(auth_write "$TMP/chunk.json" PUT \
		"/api/v1/images/uploads/$id/chunks/$index" \
		-H 'Content-Type: application/octet-stream' --data-binary "@$file")
	CHUNK_JSON=$TMP/chunk.json
}

complete_upload() { # id
	COMPLETE_CODE=$(auth_write "$TMP/complete.json" POST \
		"/api/v1/images/uploads/$1/complete")
	COMPLETE_JSON=$TMP/complete.json
}

cancel_upload() { # id
	CANCEL_CODE=$(auth_write "$TMP/cancel.json" DELETE "/api/v1/images/uploads/$1")
	CANCEL_JSON=$TMP/cancel.json
}

upload_whole() { # kind file label
	local kind=$1 file=$2 label=$3
	local size sha chunks chunk_size index expected received got
	rm -rf "$TMP/chunks"
	mkdir -p "$TMP/chunks"
	init_upload "$kind" "$file"
	[ "$INIT_CODE" = "201" ] || { cat "$INIT_JSON" >&2; die "$label: init answered $INIT_CODE"; }
	UPLOAD_ID=$(jq -r '.data.upload_id // empty' "$INIT_JSON")
	chunk_size=$(jq -r '.data.chunk_size // empty' "$INIT_JSON")
	chunks=$(jq -r '.data.chunks // empty' "$INIT_JSON")
	[ -n "$UPLOAD_ID" ] || die "$label: init returned no upload_id"
	[ "$chunk_size" = "$CHUNK_SIZE" ] ||
		die "$label: agent advertised chunk_size=$chunk_size, want $CHUNK_SIZE"
	size=$(stat -c %s "$file")
	sha=$(sha256sum "$file" | awk '{print $1}')
	[ "$chunks" = "$(((size + chunk_size - 1) / chunk_size))" ] ||
		die "$label: init chunks=$chunks does not match size=$size"
	ok "$label init 201 upload_id=$UPLOAD_ID chunk_size=$chunk_size chunks=$chunks size=$size"
	for index in $(seq 0 $((chunks - 1))); do
		dd if="$file" of="$TMP/chunks/$index" bs="$chunk_size" skip="$index" \
			count=1 status=none
		send_chunk "$UPLOAD_ID" "$index" "$TMP/chunks/$index"
		[ "$CHUNK_CODE" = "200" ] ||
			{ cat "$CHUNK_JSON" >&2; die "$label: chunk $index answered $CHUNK_CODE"; }
		received=$(jq -r '.data.received_bytes // empty' "$CHUNK_JSON")
		expected=$(((index + 1) * chunk_size))
		[ "$expected" -le "$size" ] || expected=$size
		[ "$received" = "$expected" ] ||
			die "$label: chunk $index left received_bytes=$received, want $expected"
	done
	got=$(jq -r '.data.complete // false' "$CHUNK_JSON")
	[ "$got" = "true" ] || die "$label: the last chunk did not report complete=true"
	ok "$label all $chunks chunks accepted; staged bytes == $size"
	complete_upload "$UPLOAD_ID"
	[ "$COMPLETE_CODE" = "200" ] ||
		{ cat "$COMPLETE_JSON" >&2; die "$label: complete answered $COMPLETE_CODE"; }
	UPLOAD_PATH=$(jq -r '.data.path // empty' "$COMPLETE_JSON")
	UPLOAD_KIND=$(jq -r '.data.kind // empty' "$COMPLETE_JSON")
	UPLOAD_SIZE=$(jq -r '.data.size // empty' "$COMPLETE_JSON")
	UPLOAD_SHA=$(jq -r '.data.sha256 // empty' "$COMPLETE_JSON")
	[ "$UPLOAD_KIND" = "$kind" ] || die "$label: complete kind=$UPLOAD_KIND, want $kind"
	[ "$UPLOAD_SIZE" = "$size" ] || die "$label: complete size=$UPLOAD_SIZE, want $size"
	[ "$UPLOAD_SHA" = "$sha" ] || die "$label: complete sha256=$UPLOAD_SHA, want $sha"
	case "$UPLOAD_PATH" in
	"$AGENT_ROOT/state/images/inbox/"*) ;;
	*) die "$label: complete path '$UPLOAD_PATH' is not the agent inbox" ;;
	esac
	[ -f "$UPLOAD_PATH" ] || die "$label: the inbox file disappeared before build/load"
	[ "$(stat -c %s "$UPLOAD_PATH")" = "$size" ] || die "$label: inbox size differs"
	[ "$(stat -c %a "$UPLOAD_PATH")" = "600" ] || die "$label: inbox mode is not 0600"
	ok "$label complete 200 path=$UPLOAD_PATH sha256=${sha:0:12}…"
}

start_build() { # path tag
	local body code
	body=$(jq -nc --arg p "$1" '{path:$p}')
	code=$(auth_json "$TMP/build.json" POST \
		"/api/docker/images/build?tag=$2&dockerfile=Dockerfile" "$body")
	BUILD_CODE=$code
	BUILD_JSON=$TMP/build.json
}

wait_build() { # label
	local done failed error
	for _ in $(seq 1 600); do
		api_json /api/docker/images/build/status "$TMP/build-status.json" || true
		done=$(jq -r '.done // false' "$TMP/build-status.json" 2>/dev/null || echo false)
		failed=$(jq -r '.failed // false' "$TMP/build-status.json" 2>/dev/null || echo false)
		if [ "$done" = "true" ] || [ "$failed" = "true" ]; then
			break
		fi
		sleep 0.2
	done
	failed=$(jq -r '.failed // false' "$TMP/build-status.json")
	done=$(jq -r '.done // false' "$TMP/build-status.json")
	error=$(jq -r '.error // empty' "$TMP/build-status.json")
	[ "$done" = "true" ] || die "$1: build did not finish (done=$done failed=$failed error=$error)"
	[ "$failed" = "false" ] || die "$1: build failed: $error"
	BUILD_STATUS_JSON=$TMP/build-status.json
}

image_field() { docker image inspect -f "$2" "$1" 2>/dev/null || true; }

call_load() { # path
	local body code
	body=$(jq -nc --arg p "$1" '{path:$p}')
	code=$(auth_json "$TMP/load.json" POST /api/docker/images/load "$body")
	LOAD_CODE=$code
	LOAD_JSON=$TMP/load.json
}

reject_request() { # label method path body expected-code
	local label=$1 method=$2 path=$3 body=$4 want=$5 code file
	file=$TMP/reject.json
	code=$(auth_json "$file" "$method" "$path" "$body")
	[ "$code" = "422" ] || { cat "$file" >&2; die "$label: answered $code, want 422"; }
	got=$(jq -r '.error.code // empty' "$file")
	[ "$got" = "$want" ] ||
		{ cat "$file" >&2; die "$label: error.code=$got, want $want"; }
	REJECT_JSON=$file
}

source_has() { # file regex
	grep -Eq -- "$2" "$ROOT/$1" || die "source assertion: $1 no longer matches /$2/"
}

source_lacks() { # file regex
	if grep -Eq -- "$2" "$ROOT/$1"; then
		die "source assertion: $1 unexpectedly matches /$2/"
	fi
}

cleanup_images() {
	local id tag leftover
	[ -n "${CP_CONTAINER:-}" ] && docker rm -f "$CP_CONTAINER" >/dev/null 2>&1 || true
	CP_CONTAINER=""
	for tag in "$BUILD_TAG" "$LARGE_TAG"; do
		if docker image inspect "$tag" >/dev/null 2>&1; then
			docker image rm -f "$tag" >/dev/null 2>&1 || true
		fi
	done
	# Anything not in the startup set was created by this run (build output,
	# loaded image, a dangling intermediate). Remove exactly those, never a
	# pre-existing image and never a broad `docker image prune`.
	if [ -n "$PRE_IMAGE_IDS" ]; then
		while IFS= read -r id; do
			[ -n "$id" ] || continue
			if printf '%s\n' "$PRE_IMAGE_IDS" | grep -qxF "$id"; then
				continue
			fi
			docker image rm -f "$id" >/dev/null 2>&1 || true
		done <<EOF
$(docker image ls --no-trunc --format '{{.ID}}' | sort -u)
EOF
	fi
	if [ "$PRUNE_BUILD_CACHE" = "1" ]; then
		docker builder prune -f >/dev/null 2>&1 || true
	fi
	leftover=$(docker image ls --format '{{.Repository}}:{{.Tag}}' | grep -F "$IMAGE_PREFIX" || true)
	if [ -n "$leftover" ]; then
		docker image rm -f $(printf '%s\n' "$leftover" | cut -d: -f1- | sort -u) >/dev/null 2>&1 || true
	fi
}

cleanup_all() {
	local rc=$?
	trap - EXIT INT TERM
	set +e
	stop_processes
	if [ "$KEEP" != "1" ] && [ "$CLEANED" != "1" ]; then
		cleanup_images
		rm -rf "$TMP"
	fi
	if [ "$rc" -ne 0 ]; then
		printf 'FAIL run exited %s\n' "$rc" >&2
	fi
	exit "$rc"
}
trap cleanup_all EXIT INT TERM

# ---------------------------------------------------------------------------
printf '\n== 0. toolchain, Docker and the starting state ==\n'
for tool in docker curl jq tar sha256sum dd ss; do
	command -v "$tool" >/dev/null 2>&1 || die "missing required tool: $tool"
done
[ -x "$GO" ] || die "Go toolchain not found at $GO (see the header env)"
[ "$(id -u)" = "0" ] || die "this acceptance must run as root to start the host agent"

DOCKER_VERSION=$(docker version --format '{{.Server.Version}}' 2>/dev/null || true)
[ -n "$DOCKER_VERSION" ] || die "the Docker daemon is not reachable"
[ -S "$DOCKER_SOCK" ] || die "Docker socket $DOCKER_SOCK is not a socket"
[ -n "$(docker image inspect -f '{{.Id}}' "$BASE_IMAGE" 2>/dev/null || true)" ] ||
	die "base image $BASE_IMAGE is missing"
BASE_ID_BEFORE=$(docker image inspect -f '{{.Id}}' "$BASE_IMAGE")
PRE_IMAGE_IDS=$(docker image ls --no-trunc --format '{{.ID}}' | sort -u)
PRE_IMAGE_COUNT=$(printf '%s\n' "$PRE_IMAGE_IDS" | grep -c . || true)
PRE_CONTAINER_IDS=$(docker ps -aq | sort)
PRE_VOLUME_IDS=$(docker volume ls -q | sort)
PRE_NETWORK_IDS=$(docker network ls -q | sort)
ok "docker $DOCKER_VERSION, socket $DOCKER_SOCK, base $BASE_IMAGE ID ${BASE_ID_BEFORE#sha256:}"
ok "starting state: $PRE_IMAGE_COUNT image(s), $(printf '%s\n' "$PRE_CONTAINER_IDS" | grep -c . || true) container(s), $(printf '%s\n' "$PRE_VOLUME_IDS" | grep -c . || true) volume(s)"

if [ -n "$HOST_PORT" ]; then
	port_in_use "$HOST_PORT" && die "HOST_PORT=$HOST_PORT is already in use"
else
	pick_port 18117 panel
	HOST_PORT=$PICKED_PORT
fi
if [ -n "$AGENT_API_PORT" ]; then
	port_in_use "$AGENT_API_PORT" && die "AGENT_API_PORT=$AGENT_API_PORT is already in use"
else
	pick_port 17443 agent
	AGENT_API_PORT=$PICKED_PORT
fi
BASE_URL=http://127.0.0.1:$HOST_PORT
ok "ports: panel $HOST_PORT, agent API $AGENT_API_PORT"

printf '\n== 1. source guard: the panel has no archive path and the agent has the only inbox ===\n'
source_has internal/api/nodes_upload_chunked.go 'Body:[[:space:]]+r\.Body,'
source_has internal/api/nodes_upload_chunked.go 'agentUploadJSONMax[[:space:]]*=[[:space:]]*64[[:space:]]*<<[[:space:]]*10'
source_lacks internal/api/nodes_upload_chunked.go 'io\.ReadAll\(r\.Body\)'
source_has internal/modules/docker/http_images_extra.go 'type imageArchiveRequest struct'
source_has internal/modules/docker/http_images_extra.go 'Path string `json:"path"`'
source_lacks internal/modules/docker/http_images_extra.go 'ParseMultipartForm|MultipartReader'
source_lacks internal/modules/docker/http_images_extra.go 'os\.(Create|WriteFile|MkdirAll)\('
source_has internal/modules/docker/images.go 'Action: protocol\.DockerActionImageBuild, Path: path'
source_has internal/modules/docker/images.go 'Action: protocol\.DockerActionImageLoad, Path: path'
source_has internal/agentcore/docker_images.go 'func \(m \*imageManager\) inboxFile'
source_has internal/agentcore/docker_images.go 'filepath\.Dir\(clean\) != filepath\.Clean\(dir\)'
source_has internal/agentcore/docker_images.go 'strings\.HasPrefix\(filepath\.Base\(clean\), "\."\)'
source_has internal/agentcore/docker_images.go 'info\.Size\(\) > 4<<30'
source_has internal/agentcore/docker_images.go 'defer os\.Remove\(file\)'
source_has internal/agentcore/docker_build.go 'm\.images\.inboxFile\(uploadPath\)'
source_has internal/agentcore/docker_build.go 'defer os\.Remove\(source\)'
ok "source guard holds: upload chunks hand r.Body to the BFF; build/load take a path only; the agent inboxFile is the sole entry"

printf '\n== 2. build both binaries from the current checkout ===\n'
mkdir -p "$BIN"
(cd "$ROOT" && "$GO" build -o "$BIN/saopanel" ./cmd/saopanel)
(cd "$ROOT" && "$GO" build -o "$BIN/saopanel-agent" ./cmd/agent)
ok "built saopanel and saopanel-agent from the current checkout"

printf '\n== 3. start the host panel (separate root, docker enabled) ===\n'
mkdir -p "$PANEL_ROOT/etc/agent" "$PANEL_ROOT/state" "$PANEL_ROOT/log"
chmod 0700 "$PANEL_ROOT/etc/agent"
cat >"$PANEL_ROOT/etc/panel.yaml" <<EOF
data_dir: "$PANEL_ROOT"
listen: "127.0.0.1:$HOST_PORT"
panel:
  id: "$PANEL_ID"
security:
  entrance:
    enabled: false
docker:
  enabled: true
  socket: "$DOCKER_SOCK"
EOF
setsid "$BIN/saopanel" -root "$PANEL_ROOT" -config "$PANEL_ROOT/etc/panel.yaml" \
	>"$TMP/panel.log" 2>&1 < /dev/null &
PANEL_PID=$!
wait_health
wait_approval_key
ok "panel healthy at $BASE_URL/healthz (host pid $PANEL_PID, root $PANEL_ROOT)"
ok "panel approval key published at etc/agent/panel_ed25519.pub"

login
api_json /api/nodes "$TMP/nodes.json"
[ "$(jq -r '.count // 0' "$TMP/nodes.json")" = "0" ] ||
	die "the fresh panel already has nodes; this acceptance expects an empty hub"

printf '\n== 4. enroll the node and start the host agent ===\n'
ENROLL_BODY=$(jq -nc --arg id "$NODE_ID" \
	'{node_id:$id,name:$id,ttl_seconds:600}')
ENROLL_CODE=$(auth_json "$TMP/enroll.json" POST /api/nodes/enroll "$ENROLL_BODY")
[ "$ENROLL_CODE" = "201" ] || { cat "$TMP/enroll.json" >&2; die "enroll answered $ENROLL_CODE"; }
ENR_TOKEN=$(jq -r '.token // empty' "$TMP/enroll.json")
ENROLLMENT_ID=$(jq -r '.enrollment_id // empty' "$TMP/enroll.json")
[ -n "$ENR_TOKEN" ] && [ -n "$ENROLLMENT_ID" ] || die "enroll response is missing token/enrollment_id"
[ "$(jq -r '.node_id' "$TMP/enroll.json")" = "$NODE_ID" ] || die "enroll bound a different node id"
case "$ENR_TOKEN" in
enr_????????*) ;;
*) die "enrollment token is not enr_ + 8 characters" ;;
esac
ok "POST /api/nodes/enroll -> 201 enrollment_id=$ENROLLMENT_ID node=$NODE_ID token=${ENR_TOKEN:0:4}…"

mkdir -p "$AGENT_ROOT/etc/agent" "$AGENT_ROOT/state" "$AGENT_ROOT/log" \
	"$AGENT_ROOT/state/site-conf" "$AGENT_ROOT/www" "$AGENT_ROOT/log/sites" \
	"$AGENT_ROOT/state/site-trash" "$AGENT_ROOT/state/certs" "$AGENT_ROOT/state/acme"
chmod 0700 "$AGENT_ROOT" "$AGENT_ROOT/etc/agent"
printf '%s\n' "$NODE_ID" >"$AGENT_ROOT/etc/agent/agent.id"
printf '%s' "$ENR_TOKEN" >"$AGENT_ROOT/etc/agent/token"
cp "$PANEL_ROOT/etc/agent/panel_ed25519.pub" "$AGENT_ROOT/etc/agent/panel_ed25519.pub"
chmod 0600 "$AGENT_ROOT/etc/agent/agent.id" "$AGENT_ROOT/etc/agent/token"
chmod 0644 "$AGENT_ROOT/etc/agent/panel_ed25519.pub"
PUB_SHA=$(sha256sum "$AGENT_ROOT/etc/agent/panel_ed25519.pub" | awk '{print $1}')
ok "agent root provisioned: node id, enr_ token 0600, panel pubkey 0644 (sha256=$PUB_SHA)"

cat >"$AGENT_ROOT/etc/agent/agent.yaml" <<EOF
data_dir: "$AGENT_ROOT"
server: "ws://127.0.0.1:$HOST_PORT/agent"
agent:
  api:
    listen: "127.0.0.1:$AGENT_API_PORT"
docker:
  socket: "$DOCKER_SOCK"
site:
  site_conf_dir: "$AGENT_ROOT/state/site-conf"
  web_root: "$AGENT_ROOT/www"
  log_dir: "$AGENT_ROOT/log/sites"
  site_trash_dir: "$AGENT_ROOT/state/site-trash"
  cert_dir: "$AGENT_ROOT/state/certs"
  acme_root: "$AGENT_ROOT/state/acme"
EOF
chmod 0600 "$AGENT_ROOT/etc/agent/agent.yaml"
setsid "$BIN/saopanel-agent" -config "$AGENT_ROOT/etc/agent/agent.yaml" \
	-token-file "$AGENT_ROOT/etc/agent/token" \
	>"$TMP/agent.log" 2>&1 < /dev/null &
AGENT_PID=$!

wait_node_tunnel
NODE_STATUS=$(node_field '.status')
NODE_LIFECYCLE=$(node_field '.lifecycle')
NODE_TRANSPORT=$(node_field '.api_transport')
NODE_PREFIX=$(node_field '.credential_prefix')
NODE_EPOCH=$(node_field '.credential_epoch')
HOME_NODE=$(jq -r '.home_node_id // empty' "$TMP/nodes.json")
TOKEN_PREFIX=$(head -c 12 "$AGENT_ROOT/etc/agent/token" 2>/dev/null || true)
[ "$NODE_STATUS" = "online" ] && [ "$NODE_LIFECYCLE" = "active" ] ||
	die "node is $NODE_STATUS/$NODE_LIFECYCLE, want online/active"
[ "$NODE_TRANSPORT" = "tunnel" ] || die "node api_transport=$NODE_TRANSPORT, want tunnel"
[ "$NODE_EPOCH" = "1" ] || die "node credential_epoch=$NODE_EPOCH, want 1"
[ "$HOME_NODE" = "$NODE_ID" ] || die "home node is '$HOME_NODE', want $NODE_ID"
[ "$TOKEN_PREFIX" = "$(printf '%s' "$NODE_PREFIX" | head -c 12)" ] ||
	die "token file prefix '$TOKEN_PREFIX' != node credential_prefix '$NODE_PREFIX'"
[ "${TOKEN_PREFIX:0:4}" = "nct_" ] || die "token file was not replaced with nct_"
ok "node $NODE_ID online/active api_transport=tunnel credential_epoch=1 home"
ok "enr_ was replaced by $TOKEN_PREFIX… in $AGENT_ROOT/etc/agent/token (no re-enrollment)"

for _ in $(seq 1 100); do
	grep -q "agent tunnel connected.*node=$NODE_ID" "$TMP/panel.log" && break
	sleep 0.1
done
grep -q "agent tunnel connected.*node=$NODE_ID" "$TMP/panel.log" ||
	die "the panel never logged 'agent tunnel connected node=$NODE_ID'"
ok "panel log: agent tunnel connected node=$NODE_ID"

[ ! -e "$PANEL_ROOT/etc/agent/api.token" ] ||
	die "the panel holds an agent api.token; it could answer a direct loopback call"
ok "the panel has no etc/agent/api.token: the BFF must use the tunnel (loopback would 401)"

# ---------------------------------------------------------------------------
printf '\n== 5. process shape: host agent, root, socket owner ===\n'
kill -0 "$PANEL_PID" 2>/dev/null || die "panel process died"
kill -0 "$AGENT_PID" 2>/dev/null || die "agent process died"
[ "$(readlink "/proc/$AGENT_PID/ns/pid")" = "$(readlink "/proc/$$/ns/pid")" ] ||
	die "the agent is not in this host PID namespace (is it a container?)"
[ "$(readlink "/proc/$PANEL_PID/ns/pid")" = "$(readlink "/proc/$$/ns/pid")" ] ||
	die "the panel is not in this host PID namespace"
AGENT_UID=$(awk '/^Uid:/{print $2}' "/proc/$AGENT_PID/status")
[ "$AGENT_UID" = "0" ] || die "agent uid=$AGENT_UID, want 0"
AGENT_CMD=$(tr '\0' ' ' <"/proc/$AGENT_PID/cmdline")
PANEL_CMD=$(tr '\0' ' ' <"/proc/$PANEL_PID/cmdline")
case "$AGENT_CMD" in *saopanel-agent*) ;; *) die "agent cmdline is $AGENT_CMD" ;; esac
case "$PANEL_CMD" in *saopanel*) ;; *) die "panel cmdline is $PANEL_CMD" ;; esac
ok "agent pid $AGENT_PID is a host process (same PID ns), uid 0, not a container"
ok "panel pid $PANEL_PID is a separate host process, root $PANEL_ROOT"

for _ in $(seq 1 100); do
	api_json /api/docker/status "$TMP/docker-status.json" || true
	[ "$(jq -r '.available // false' "$TMP/docker-status.json" 2>/dev/null || true)" = "true" ] && break
	sleep 0.2
done
DSTATUS=$(cat "$TMP/docker-status.json")
[ "$(jq -r '.enabled // false' <<<"$DSTATUS")" = "true" ] || die "docker.enabled is not true"
[ "$(jq -r '.available // false' <<<"$DSTATUS")" = "true" ] || die "the agent cannot reach the Engine"
DSTATUS_VERSION=$(jq -r '.version // empty' <<<"$DSTATUS")
[ "$DSTATUS_VERSION" = "$DOCKER_VERSION" ] ||
	die "agent reports Engine $DSTATUS_VERSION, host CLI reports $DOCKER_VERSION"
DSTATUS_NODE=$(jq -r '.node_id // empty' <<<"$DSTATUS")
[ "$DSTATUS_NODE" = "$NODE_ID" ] || die "status answered by node $DSTATUS_NODE, want $NODE_ID"
ok "GET /api/docker/status: enabled=true available=true version=$DSTATUS_VERSION node=$DSTATUS_NODE"

PANEL_SOCK_FDS=$(ls -l "/proc/$PANEL_PID/fd" 2>/dev/null | grep -c 'docker.sock' || true)
[ "$PANEL_SOCK_FDS" = "0" ] || die "the panel process holds $PANEL_SOCK_FDS docker.sock fd(s)"
AGENT_SOCK_FDS=$(ls -l "/proc/$AGENT_PID/fd" 2>/dev/null | grep -c 'docker.sock' || true)
ok "panel process holds no docker.sock fd; Engine calls are the agent's (agent fd sample: $AGENT_SOCK_FDS)"

assert_no_panel_archive "before upload"
ok "panel root $PANEL_ROOT has no state/images and no archive before the first upload"

# ---------------------------------------------------------------------------
printf '\n== 6. small build context: upload -> build -> verify ===\n'
mkdir -p "$CLIENT/small" "$CLIENT/chunks"
printf 'FROM scratch\nCOPY hello.txt /hello.txt\n' >"$CLIENT/small/Dockerfile"
printf 'saopanel p8 docker image e2e %s\n' "$NONCE" >"$CLIENT/small/hello.txt"
tar -C "$CLIENT/small" -czf "$CLIENT/context.tar.gz" .
SMALL_SIZE=$(stat -c %s "$CLIENT/context.tar.gz")
SMALL_SHA=$(sha256sum "$CLIENT/context.tar.gz" | awk '{print $1}')
upload_whole build "$CLIENT/context.tar.gz" "small context"
SMALL_INBOX=$UPLOAD_PATH
[ "$(find "$AGENT_ROOT/state/images/inbox" -maxdepth 1 -type f ! -name '.*' | wc -l)" = "1" ] ||
	die "the agent inbox does not hold exactly the committed archive"
[ "$(find "$AGENT_ROOT/state/images/inbox" -maxdepth 1 -type f -name '.*' | wc -l)" = "0" ] ||
	die "a hidden staging file survived complete"
assert_no_panel_archive "after small complete"
ok "the archive exists only at $SMALL_INBOX (panel root still has none)"

start_build "$SMALL_INBOX" "$BUILD_TAG"
[ "$BUILD_CODE" = "202" ] || { cat "$BUILD_JSON" >&2; die "build answered $BUILD_CODE"; }
ok "POST /api/docker/images/build?tag=$BUILD_TAG -> 202"
wait_build "small context"
BUILD_PROGRESS_ID=$(jq -r '.image_id // empty' "$BUILD_STATUS_JSON")
[ ! -e "$SMALL_INBOX" ] || die "the build did not consume its inbox archive"
BUILT_ID=$(image_field "$BUILD_TAG" '{{.Id}}')
[ -n "$BUILT_ID" ] || die "image $BUILD_TAG does not exist after the build"
if [ -n "$BUILD_PROGRESS_ID" ]; then
	[ "$BUILD_PROGRESS_ID" = "$BUILT_ID" ] ||
		die "build progress image_id=$BUILD_PROGRESS_ID, host inspect=$BUILT_ID"
	ok "build done image_id=$BUILT_ID (progress and host agree)"
else
	info "build progress carried no image_id; host inspect is authoritative: $BUILT_ID"
	ok "build done and image $BUILD_TAG exists on the host ($BUILT_ID)"
fi
ok "the agent consumed $SMALL_INBOX; the inbox is empty again"

CP_CONTAINER=$(docker create "$BUILD_TAG" /p8i-no-command)
docker cp "$CP_CONTAINER:/hello.txt" "$CLIENT/built-hello.txt" >/dev/null
docker rm -f "$CP_CONTAINER" >/dev/null
CP_CONTAINER=""
cmp -s "$CLIENT/built-hello.txt" "$CLIENT/small/hello.txt" ||
	die "the built image does not contain the context's hello.txt"
ok "docker cp $BUILD_TAG:/hello.txt matches the uploaded context byte for byte"

# ---------------------------------------------------------------------------
printf '\n== 7. save/load path: upload a docker save archive -> load -> verify ===\n'
docker save -o "$CLIENT/image.tar" "$BUILD_TAG" 2>"$TMP/save.log" ||
	{ cat "$TMP/save.log" >&2; die "docker save failed"; }
TAR_SIZE=$(stat -c %s "$CLIENT/image.tar")
TAR_SHA=$(sha256sum "$CLIENT/image.tar" | awk '{print $1}')
ok "docker save $BUILD_TAG -> image.tar ($TAR_SIZE bytes, sha256=${TAR_SHA:0:12}…)"
docker image rm -f "$BUILD_TAG" >/dev/null || die "cannot remove $BUILD_TAG before the load"
if docker image inspect "$BUILD_TAG" >/dev/null 2>&1; then
	die "$BUILD_TAG still exists before the load; the load would prove nothing"
fi
ok "removed $BUILD_TAG; the tag is absent before /images/load"

upload_whole load "$CLIENT/image.tar" "image tar"
LOAD_INBOX=$UPLOAD_PATH
assert_no_panel_archive "after load complete"
call_load "$LOAD_INBOX"
[ "$LOAD_CODE" = "200" ] || { cat "$LOAD_JSON" >&2; die "load answered $LOAD_CODE"; }
LOADED_REFS=$(jq -r '.loaded // [] | join(",")' "$LOAD_JSON")
LOADED_BYTES=$(jq -r '.bytes // empty' "$LOAD_JSON")
[ "$LOADED_BYTES" = "$TAR_SIZE" ] || die "load reported $LOADED_BYTES bytes, want $TAR_SIZE"
case ",$LOADED_REFS," in
*",$BUILD_TAG,"*) ;;
*) die "load did not report $BUILD_TAG (loaded: $LOADED_REFS)" ;;
esac
LOADED_ID=$(image_field "$BUILD_TAG" '{{.Id}}')
[ "$LOADED_ID" = "$BUILT_ID" ] ||
	die "load restored ID $LOADED_ID, want the built ID $BUILT_ID"
[ ! -e "$LOAD_INBOX" ] || die "the load did not consume its inbox archive"
ok "POST /api/docker/images/load -> 200 loaded=$LOADED_REFS bytes=$LOADED_BYTES"
ok "reloaded image ID $LOADED_ID matches the built ID; the agent consumed the inbox tar"

# ---------------------------------------------------------------------------
printf '\n== 8. inbox guard: outside paths and half-received staging are refused ===\n'
REJECT_BODY=$(jq -nc --arg p "/etc/passwd" '{path:$p}')
reject_request "build /etc/passwd" POST \
	"/api/docker/images/build?tag=$IMAGE_PREFIX:reject" "$REJECT_BODY" docker_request_invalid
ok "build path /etc/passwd -> 422 docker_request_invalid ($(jq -r '.error.message' "$REJECT_JSON"))"
REJECT_BODY=$(jq -nc --arg p "$AGENT_ROOT/etc/agent/agent.yaml" '{path:$p}')
reject_request "load outside inbox" POST /api/docker/images/load "$REJECT_BODY" docker_request_invalid
ok "load path $AGENT_ROOT/etc/agent/agent.yaml -> 422 docker_request_invalid"

# ---------------------------------------------------------------------------
printf '\n== 9. cancellation and the >64 MiB context ===\n'
mkdir -p "$CLIENT/large"
head -c "$SIZE" /dev/urandom >"$CLIENT/large/blob.bin"
printf 'FROM scratch\nCOPY blob.bin /blob.bin\n' >"$CLIENT/large/Dockerfile"
tar -C "$CLIENT/large" -czf "$CLIENT/context-large.tar.gz" .
LARGE_SIZE=$(stat -c %s "$CLIENT/context-large.tar.gz")
LARGE_SHA=$(sha256sum "$CLIENT/context-large.tar.gz" | awk '{print $1}')
[ "$LARGE_SIZE" -gt $((64 * 1024 * 1024)) ] ||
	die "large context is $LARGE_SIZE bytes, not > 64 MiB"
[ "$(((LARGE_SIZE + CHUNK_SIZE - 1) / CHUNK_SIZE))" = "$CHUNKS" ] ||
	die "large context chunk count drifted from the declared SIZE_MIB"
ok "generated $((LARGE_SIZE / 1024 / 1024)) MiB build context (sha256=${LARGE_SHA:0:12}…, $CHUNKS chunks of 8 MiB)"

init_upload build "$CLIENT/context-large.tar.gz"
[ "$INIT_CODE" = "201" ] || { cat "$INIT_JSON" >&2; die "cancel init answered $INIT_CODE"; }
CANCEL_ID=$(jq -r '.data.upload_id // empty' "$INIT_JSON")
[ "$(jq -r '.data.chunks' "$INIT_JSON")" = "$CHUNKS" ] || die "cancel init chunk count differs"
dd if="$CLIENT/context-large.tar.gz" of="$CLIENT/chunks/0" bs="$CHUNK_SIZE" count=1 status=none
send_chunk "$CANCEL_ID" 0 "$CLIENT/chunks/0"
[ "$CHUNK_CODE" = "200" ] || { cat "$CHUNK_JSON" >&2; die "cancel chunk answered $CHUNK_CODE"; }
[ "$(jq -r '.data.received_bytes' "$CHUNK_JSON")" = "$CHUNK_SIZE" ] ||
	die "cancel session did not receive the first chunk"
STAGING="$AGENT_ROOT/state/images/inbox/.$CANCEL_ID.part"
[ -f "$STAGING" ] || die "the staging file $STAGING is missing"
[ "$(stat -c %s "$STAGING")" = "$CHUNK_SIZE" ] || die "the staging file is not 8 MiB"
REJECT_BODY=$(jq -nc --arg p "$STAGING" '{path:$p}')
reject_request "build half-received staging" POST \
	"/api/docker/images/build?tag=$IMAGE_PREFIX:staging" "$REJECT_BODY" docker_request_invalid
ok "a half-received staging file cannot be built: 422 docker_request_invalid"
cancel_upload "$CANCEL_ID"
[ "$CANCEL_CODE" = "200" ] || { cat "$CANCEL_JSON" >&2; die "cancel answered $CANCEL_CODE"; }
[ "$(jq -r '.data.cancelled' "$CANCEL_JSON")" = "true" ] || die "cancel did not report cancelled=true"
[ "$(jq -r '.data.bytes_removed' "$CANCEL_JSON")" = "$CHUNK_SIZE" ] ||
	die "cancel removed $(jq -r '.data.bytes_removed' "$CANCEL_JSON") bytes, want $CHUNK_SIZE"
[ ! -e "$STAGING" ] || die "cancel left $STAGING behind"
send_chunk "$CANCEL_ID" 0 "$CLIENT/chunks/0"
[ "$CHUNK_CODE" = "404" ] || die "a chunk after cancel answered $CHUNK_CODE, want 404"
[ "$(jq -r '.error.code' "$CHUNK_JSON")" = "upload_not_found" ] || die "post-cancel code differs"
ok "cancel 200: cancelled=true bytes_removed=$CHUNK_SIZE; a later chunk is 404 upload_not_found"

upload_whole build "$CLIENT/context-large.tar.gz" "large context"
LARGE_INBOX=$UPLOAD_PATH
assert_no_panel_archive "after large complete"
start_build "$LARGE_INBOX" "$LARGE_TAG"
[ "$BUILD_CODE" = "202" ] || { cat "$BUILD_JSON" >&2; die "large build answered $BUILD_CODE"; }
ok "POST /api/docker/images/build?tag=$LARGE_TAG -> 202"
wait_build "large context"
[ ! -e "$LARGE_INBOX" ] || die "the large build did not consume its inbox archive"
LARGE_ID=$(image_field "$LARGE_TAG" '{{.Id}}')
LARGE_IMAGE_SIZE=$(image_field "$LARGE_TAG" '{{.Size}}')
[ -n "$LARGE_ID" ] || die "image $LARGE_TAG does not exist after the large build"
[ "$LARGE_IMAGE_SIZE" -gt $((64 * 1024 * 1024)) ] ||
	die "large image size $LARGE_IMAGE_SIZE is not > 64 MiB"
ok "large build done image_id=$LARGE_ID size=$LARGE_IMAGE_SIZE bytes (> 64 MiB)"
ok "the agent consumed $LARGE_INBOX; the inbox is empty again"
assert_no_panel_archive "after large build"
ok "the panel root still has no state/images and no archive after every transfer"

# ---------------------------------------------------------------------------
printf '\n== 10. base image, build cache and the cleanup contract ===\n'
BASE_ID_AFTER=$(docker image inspect -f '{{.Id}}' "$BASE_IMAGE")
[ "$BASE_ID_AFTER" = "$BASE_ID_BEFORE" ] || die "base image $BASE_IMAGE changed during the run"
ok "base image $BASE_IMAGE unchanged (ID ${BASE_ID_AFTER#sha256:})"

if [ "$KEEP" = "1" ]; then
	info "KEEP=1: leaving roots $PANEL_ROOT and $AGENT_ROOT and test images in place"
	stop_processes
	CLEANED=1
	printf '\nPASS %d lines, FAIL %d\n' "$PASSES" "$FAILS"
	exit 0
fi

stop_processes
cleanup_images
POST_IMAGE_IDS=$(docker image ls --no-trunc --format '{{.ID}}' | sort -u)
POST_CONTAINER_IDS=$(docker ps -aq | sort)
POST_VOLUME_IDS=$(docker volume ls -q | sort)
POST_NETWORK_IDS=$(docker network ls -q | sort)
[ "$POST_IMAGE_IDS" = "$PRE_IMAGE_IDS" ] ||
	die "image set changed: pre=$(printf '%s' "$PRE_IMAGE_IDS" | tr '\n' ' ') post=$(printf '%s' "$POST_IMAGE_IDS" | tr '\n' ' ')"
[ "$POST_CONTAINER_IDS" = "$PRE_CONTAINER_IDS" ] || die "container set changed"
[ "$POST_VOLUME_IDS" = "$PRE_VOLUME_IDS" ] || die "volume set changed"
[ "$POST_NETWORK_IDS" = "$PRE_NETWORK_IDS" ] || die "network set changed"
LEFTOVER=$(docker image ls --format '{{.Repository}}:{{.Tag}}' | grep -F "$IMAGE_PREFIX" || true)
[ -z "$LEFTOVER" ] || die "test tags remain: $LEFTOVER"
POST_IMAGE_COUNT=$(printf '%s\n' "$POST_IMAGE_IDS" | grep -c . || true)
ok "cleanup restored the Docker sets: $POST_IMAGE_COUNT pre-existing image(s), containers/volumes/networks unchanged"
ok "no $IMAGE_PREFIX tag remains; the base image and all pre-existing images survived"
if [ "$PRUNE_BUILD_CACHE" = "1" ]; then
	ok "Docker build cache pruned (set PRUNE_BUILD_CACHE=0 to keep it)"
else
	info "PRUNE_BUILD_CACHE=0: build cache left in place"
fi

CLEANED=1
rm -rf "$TMP"
printf '\nPASS %d lines, FAIL %d\n' "$PASSES" "$FAILS"
exit 0
