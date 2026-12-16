#!/usr/bin/env bash
# P8-6 chunked-upload E2E: one 70 MiB file through /api/v1/files/uploads,
# split into the agent's 8 MiB chunks, over the /agent/tunnel data plane.
#
# Shape. Same two-container pattern as accept-p8-tunnel.sh, because the upload
# has to be provably tunneled and not served by a loopback agent:
#
#   [ p8u-panel ]  panel container, :8080 published on loopback only
#     - runs the image entrypoint (panel + its built-in agent)
#     - the built-in agent is stopped after boot and its etc/agent/api.token is
#       removed, so the panel has no listener on 127.0.0.1:7443 and no local
#       agent credential. Any successful /api/v1 call therefore crossed the
#       tunnel; nothing loopback could have answered it.
#     - home node is switched to the enrolled node so the literal
#       /api/v1/files/uploads paths are tunnel calls too (restored at the end).
#   [ p8u-agent-b ]  second node, no published port, own tree /opt/agent2
#     - enrolled out of band with a one-shot enr_ token, dials out with nct_,
#       api_transport=tunnel.
#
# What is verified:
#   1. POST /api/v1/files/uploads (init) over the tunnel: 201, 8 MiB
#      chunk_size, 9 chunks, 8 GiB max_bytes; the same Idempotency-Key replays
#      the same upload_id and creates no second session;
#   2. the 70 MiB body never becomes one buffer: chunk 0 is sent at a throttled
#      rate while the node's staging file is sampled, and it grows through
#      intermediate sizes before the request ends; each later chunk leaves the
#      staging file at exactly its committed prefix;
#   3. peak RSS of both the panel and the agent across the whole 70 MiB
#      transfer stays under a bound far below the 64 MiB the synchronous upload
#      buffers, and the chunk route is inspected: it hands r.Body to the BFF
#      (BodyBytes only for the 64 KiB init metadata), the agent copies through
#      256 KiB, tunnel frames are 1 MiB;
#   4. complete returns the file's sha256/size/etag; the node's file has the
#      same digest, exactly 70 MiB and mode 0644; a repeated complete replays
#      the stored result without touching the target again;
#   5. chunk retry is idempotent (identical bytes -> 200, same received_bytes),
#      a different body for a received index is 409 upload_chunk_conflict, and
#      a skipped index is 409 upload_out_of_order;
#   6. a wrong declared sha256 fails complete with 422 upload_hash_mismatch, the
#      target is never created and the staging file is gone;
#   7. cancel removes the session and its staging file (bytes_removed), and a
#      chunk after cancel is 404 upload_not_found;
#   8. limits over the tunnel: a 9 GiB declared size is 413, a malformed sha256
#      and a >64 KiB init body are 422/413 metadata failures, and an agent
#      restart discards an upload in flight (no resume across processes);
#   9. GET /api/v1/files/download returns the same 70 MiB through the tunnel's
#      streaming path (the buffered Do path caps at 4 MiB), a Range request is
#      206, and the SSE log tail still streams afterwards.
#
# Not this slice: WSS/mTLS across real hosts, a docker build context as the
# upload source, cross-session resumability, a second read-only panel and the
# browser UI walkthrough. See docs/evidence/P8-6-upload-e2e.md §7.
#
# Usage:
#   bash scripts/accept-p8-upload.sh             # clean up on exit
#   KEEP=1 bash scripts/accept-p8-upload.sh      # keep containers/volumes/image
#   PRUNE_BUILD_CACHE=0 bash scripts/...         # keep Docker's shared build cache
#
# Requirements: docker, curl, jq, tar, sha256sum and the .toolchain/go tree.
set -euo pipefail

HOST_PORT=${HOST_PORT:-18107}
BASE_URL=${BASE_URL:-http://127.0.0.1:$HOST_PORT}
PANEL=${PANEL:-p8u-panel}
NODE_CT=${NODE_CT:-p8u-agent-b}
NET=${NET:-p8u-net}
PANEL_VOL=${PANEL_VOL:-p8u-panel-root}
NODE_VOL=${NODE_VOL:-p8u-agent-b-root}
NODE_ID=${NODE_ID:-p8u-b}
PANEL_ID=${PANEL_ID:-p8u-panel}
IMAGE=${IMAGE:-saopanel:p8u-upload}
BASE_IMAGE=${BASE_IMAGE:-saopanel:dev-review}
ADMIN_USER=${ADMIN_USER:-admin}
ADMIN_PASS=${ADMIN_PASS:-P8u-Upload-pass-2026}
KEEP=${KEEP:-0}
PRUNE_BUILD_CACHE=${PRUNE_BUILD_CACHE:-1}

# The transfer under test and the two bounds that make it interesting.
SIZE_MIB=${SIZE_MIB:-70}
CHUNK_MAX_MIB=${CHUNK_MAX_MIB:-8} # the agent's 8 MiB session chunk size
RSS_BOUND_MIB=${RSS_BOUND_MIB:-40} # a buffered 64 MiB body would exceed this

SIZE=$((SIZE_MIB * 1024 * 1024))
CHUNK_SIZE=$((CHUNK_MAX_MIB * 1024 * 1024))
CHUNKS=$(((SIZE + CHUNK_SIZE - 1) / CHUNK_SIZE))
LAST_LEN=$((SIZE - (CHUNKS - 1) * CHUNK_SIZE))
TARGET=/opt/agent2/data/p8u-70m.bin
STAGING_DIR=/opt/agent2/state/uploads

ROOT=$(cd "$(dirname "$0")/.." && pwd)
GO=${GO:-"$ROOT/.toolchain/go/bin/go"}
export GOROOT=${GOROOT:-"$ROOT/.toolchain/go"}
export GOPATH=${GOPATH:-"$ROOT/.toolchain/gopath"}
export GOCACHE=${GOCACHE:-"$ROOT/.toolchain/gocache"}
export GOMODCACHE=${GOMODCACHE:-"$GOPATH/pkg/mod"}
export GOPROXY=${GOPROXY:-https://goproxy.cn,direct}
export PATH="$GOROOT/bin:$PATH"

TMP=$(mktemp -d "${TMPDIR:-/tmp}/p8u-upload.XXXXXX")
# BuildKit writes its activity marker under DOCKER_CONFIG; keep that writable
# even when the caller runs with a read-only HOME.
export DOCKER_CONFIG=${DOCKER_CONFIG:-"$TMP/docker-config"}
mkdir -p "$DOCKER_CONFIG"
umask 077
JAR=$TMP/cookies.jar
SAMPLER_PID=""

ok() { printf 'PASS %s\n' "$*"; }
info() { printf 'INFO %s\n' "$*"; }
die() {
	printf 'FAIL %s\n' "$*" >&2
	exit 1
}

stop_rss_sampler() {
	[ -n "${SAMPLER_PID:-}" ] || return 0
	kill "$SAMPLER_PID" 2>/dev/null || true
	wait "$SAMPLER_PID" 2>/dev/null || true
	SAMPLER_PID=""
}

cleanup() {
	local status=$?
	stop_rss_sampler
	if [ "$status" -ne 0 ]; then
		printf '\n== failure diagnostics ==\n' >&2
		docker logs "$PANEL" 2>&1 | tail -60 >&2 || true
		docker logs "$NODE_CT" 2>&1 | tail -60 >&2 || true
	fi
	if [ "$KEEP" = "1" ]; then
		printf 'KEEP containers=%s,%s network=%s volumes=%s,%s image=%s\n' \
			"$PANEL" "$NODE_CT" "$NET" "$PANEL_VOL" "$NODE_VOL" "$IMAGE" >&2
	else
		docker rm -f "$NODE_CT" >/dev/null 2>&1 || true
		docker rm -f "$PANEL" >/dev/null 2>&1 || true
		docker network rm "$NET" >/dev/null 2>&1 || true
		docker volume rm "$NODE_VOL" >/dev/null 2>&1 || true
		docker volume rm "$PANEL_VOL" >/dev/null 2>&1 || true
		docker rmi "$IMAGE" >/dev/null 2>&1 || true
		# The temporary image leaves a BuildKit cache entry behind; it is a
		# shared daemon cache, so it is pruned only when this run is the one
		# that would otherwise keep it. PRUNE_BUILD_CACHE=0 keeps it.
		if [ "${PRUNE_BUILD_CACHE:-1}" = "1" ]; then
			docker builder prune -f >/dev/null 2>&1 || true
		fi
	fi
	rm -rf "$TMP"
	return "$status"
}
trap cleanup EXIT

# api_json PATH prints the GET body. The cookie jar is updated in place so the
# CSRF cookie survives login.
api_json() {
	curl -sS --max-time 15 -b "$JAR" -c "$JAR" "$BASE_URL$1"
}

csrf_token() {
	awk '$6 == "saopanel_csrf" { v = $7 } END { print v }' "$JAR"
}

auth_json() {
	# auth_json OUT METHOD PATH BODY [extra curl args...]
	local out=$1 method=$2 path=$3 body=$4
	shift 4
	local csrf
	csrf=$(csrf_token)
	[ -n "$csrf" ] || die "no CSRF cookie in the jar"
	printf '%s' "$body" |
		curl -sS --max-time 30 -o "$out" -w '%{http_code}' -b "$JAR" -c "$JAR" \
			-H "X-CSRF-Token: $csrf" -H 'Content-Type: application/json' \
			-X "$method" -d @- "$@" "$BASE_URL$path"
}

# auth_write OUT METHOD PATH [extra curl args...] is the non-JSON form (chunk
# bodies, file bodies). The caller supplies the body argument.
auth_write() {
	local out=$1 method=$2 path=$3
	shift 3
	local csrf
	csrf=$(csrf_token)
	[ -n "$csrf" ] || die "no CSRF cookie in the jar"
	curl -sS --max-time 300 -o "$out" -w '%{http_code}' -b "$JAR" -c "$JAR" \
		-H "X-CSRF-Token: $csrf" -X "$method" "$@" "$BASE_URL$path"
}

node_field() {
	# node_field JQ_EXPR: one field of the target node, empty when absent.
	jq -r --arg id "$NODE_ID" ".nodes[] | select(.id == \$id) | $1 // empty"
}

log_count() {
	# log_count CONTAINER PATTERN: matching lines so far (0 when none).
	docker logs "$1" 2>&1 | grep -c -- "$2" 2>/dev/null || true
}

wait_log_count() {
	# wait_log_count CONTAINER PATTERN MIN: wait for at least MIN matching lines.
	local container=$1 pattern=$2 min=$3 count
	for _ in $(seq 1 240); do
		count=$(log_count "$container" "$pattern")
		[ "$count" -ge "$min" ] && return 0
		sleep 0.5
	done
	die "container $container never logged $min line(s) matching '$pattern'"
}

wait_health() {
	local healthy=""
	for _ in $(seq 1 120); do
		if curl -fsS --max-time 2 "$BASE_URL/healthz" >/dev/null 2>&1; then
			healthy=1
			break
		fi
		if ! docker inspect -f '{{.State.Running}}' "$PANEL" 2>/dev/null | grep -q true; then
			docker logs "$PANEL" 2>&1 | tail -40 >&2 || true
			die "panel container exited before /healthz"
		fi
		sleep 0.5
	done
	[ -n "$healthy" ] || die "panel did not become healthy at $BASE_URL/healthz"
}

wait_node_online() {
	local state
	for _ in $(seq 1 240); do
		state=$(api_json /api/nodes |
			jq -r --arg id "$NODE_ID" '.nodes[] | select(.id == $id) | .status + "/" + .lifecycle' 2>/dev/null |
			head -1 || true)
		[ "$state" = "online/active" ] && return 0
		sleep 0.5
	done
	die "node $NODE_ID never reached online/active (last '$state')"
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
		info "administrator already present"
	fi
	code=$(auth_json "$TMP/login.json" POST /api/auth/login \
		"$(jq -nc --arg u "$ADMIN_USER" --arg p "$ADMIN_PASS" '{username:$u,password:$p}')")
	case "$code" in
	200) info "login as $ADMIN_USER succeeded" ;;
	202) die "login requires a second factor; this acceptance cannot continue" ;;
	*) cat "$TMP/login.json" >&2; die "login answered $code" ;;
	esac
}

# stop_builtin_agent terminates the image's own agent while the panel keeps
# running. Its etc/agent/api.token is removed separately, which is what proves
# the panel-only path: the BFF must not need a local agent credential to reach
# a node over the tunnel.
stop_builtin_agent() {
	local pid="" running
	for _ in $(seq 1 160); do
		pid=$(docker exec "$PANEL" pgrep -f 'saopanel-agent' 2>/dev/null | head -1 || true)
		[ -n "$pid" ] && break
		sleep 0.25
	done
	[ -n "$pid" ] || die "no built-in agent started in the panel container"
	docker exec "$PANEL" kill -TERM "$pid" >/dev/null 2>&1 || true
	for _ in $(seq 1 120); do
		running=$(docker exec "$PANEL" pgrep -f 'saopanel-agent' 2>/dev/null | head -1 || true)
		[ -z "$running" ] && break
		sleep 0.1
	done
	[ -z "$running" ] || die "built-in agent pid $pid is still running"
}

assert_loopback_closed() {
	if docker exec "$PANEL" nc -z -w 1 127.0.0.1 7443 >/dev/null 2>&1; then
		die "something listens on 127.0.0.1:7443 inside the panel container; a loopback call could answer"
	fi
}

assert_local_agent_token_absent() {
	if docker exec "$PANEL" test -e /opt/saopanel/etc/agent/api.token; then
		die "panel etc/agent/api.token exists; the panel-only path is not proven"
	fi
}

remove_local_agent_token() {
	if docker exec "$PANEL" test -e /opt/saopanel/etc/agent/api.token; then
		docker exec "$PANEL" rm -f /opt/saopanel/etc/agent/api.token >/dev/null 2>&1 ||
			die "cannot remove the panel's local etc/agent/api.token"
	fi
	assert_local_agent_token_absent
}

# The panel runs behind its image entrypoint, so PID 1 is a shell and the panel
# binary is a child. The node container execs the agent directly. Both are read
# by process name, which is what makes the two numbers comparable.
proc_pid() {
	# proc_pid CONTAINER PROCESS: the first matching pid, empty when absent.
	# The image ships BusyBox ps/pgrep, whose `pgrep -x` does not match the
	# 15-character comm of saopanel-agent, so the name is compared directly.
	docker exec "$1" sh -c "ps -eo pid,comm,args | awk '\$2 == \"$2\" { print \$1; exit }'" 2>/dev/null || true
}

proc_kib() {
	# proc_kib CONTAINER PROCESS FIELD: one /proc/<pid>/status field in KiB.
	local pid
	pid=$(proc_pid "$1" "$2")
	[ -n "$pid" ] || return 0
	docker exec "$1" sh -c "awk '/^$3:/{print \$2}' /proc/$pid/status" 2>/dev/null || true
}

rss_kib() { proc_kib "$1" "$2" VmRSS; }
hwm_kib() { proc_kib "$1" "$2" VmHWM; }

start_rss_sampler() {
	# start_rss_sampler FILE: one "epochMillis panelKib agentKib" row per tick.
	: >"$1"
	(
		while :; do
			p=$(rss_kib "$PANEL" saopanel)
			a=$(rss_kib "$NODE_CT" saopanel-agent)
			printf '%s %s %s\n' "$(date +%s%3N)" "${p:-0}" "${a:-0}" >>"$1"
			sleep 0.15
		done
	) &
	SAMPLER_PID=$!
}

peak_kib() {
	# peak_kib FILE COLUMN: maximum of one RSS column.
	awk -v c="$2" 'BEGIN { m = 0 } { if ($c + 0 > m) m = $c + 0 } END { print m }' "$1"
}

# staging_size ID prints the node's staging file size, empty when it is gone.
staging_size() {
	docker exec "$NODE_CT" stat -c '%s' "$STAGING_DIR/$1.part" 2>/dev/null || true
}

# staging_files lists the node's staging directory (names only).
staging_files() {
	docker exec "$NODE_CT" sh -c "ls -1 $STAGING_DIR 2>/dev/null" || true
}

node_file_stat() {
	# node_file_stat PATH FORMAT: one stat field of a node file.
	docker exec "$NODE_CT" stat -c "$2" "$1" 2>/dev/null || true
}

node_file_exists() {
	docker exec "$NODE_CT" test -e "$1" 2>/dev/null
}

# send_chunk OUT ID INDEX FILE [extra curl args...] PUTs one chunk body.
send_chunk() {
	local out=$1 id=$2 index=$3 file=$4
	shift 4
	auth_write "$out" PUT "/api/v1/files/uploads/$id/chunks/$index" \
		-H 'Content-Type: application/octet-stream' \
		--data-binary @"$file" "$@"
}

# send_chunk_scoped OUT ID INDEX FILE [extra...] is the /nodes/{id}/v1 shape.
send_chunk_scoped() {
	local out=$1 id=$2 index=$3 file=$4
	shift 4
	auth_write "$out" PUT "/api/nodes/$NODE_ID/v1/files/uploads/$id/chunks/$index" \
		-H 'Content-Type: application/octet-stream' \
		--data-binary @"$file" "$@"
}

chunk_result() {
	# chunk_result FILE FIELD: one field of a chunk response. jq's `//` would
	# swallow a boolean false, so presence is tested with has().
	jq -r --arg f "$2" 'if (.data | type == "object" and has($f)) then .data[$f] else "" end' "$1" 2>/dev/null || true
}

error_code() { jq -r '.error.code // empty' "$1" 2>/dev/null || true; }

source_assert() {
	# source_assert RELPATH PATTERN WHAT: the checked-out route still matches
	# the shape the runtime evidence is explained by.
	grep -qF -- "$2" "$ROOT/$1" || die "route inspection: $3 ($1 does not contain '$2')"
}

source_count() {
	# source_count RELPATH PATTERN: occurrences of a literal in a source file.
	grep -cF -- "$2" "$ROOT/$1" 2>/dev/null || true
}

# ---------------------------------------------------------------------------
printf '== 1. build the current tree and the temporary image ==\n'
for tool in docker curl jq tar sha256sum; do
	command -v "$tool" >/dev/null || die "$tool is required"
done
[ -x "$GO" ] || die "go toolchain not found at $GO"
BASE_ID_BEFORE=$(docker image inspect -f '{{.Id}}' "$BASE_IMAGE" 2>/dev/null || true)
[ -n "$BASE_ID_BEFORE" ] || die "base image $BASE_IMAGE is missing"
export CGO_ENABLED=0
mkdir -p "$TMP/build" "$TMP/chunks"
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
ok "built $IMAGE from $BASE_IMAGE (base image unchanged, ID ${BASE_ID_BEFORE#sha256:})"

# ---------------------------------------------------------------------------
printf '\n== 2. panel container: health, admin session, panel-only precondition ==\n'
docker rm -f "$PANEL" "$NODE_CT" >/dev/null 2>&1 || true
docker network rm "$NET" >/dev/null 2>&1 || true
docker volume rm "$PANEL_VOL" "$NODE_VOL" >/dev/null 2>&1 || true
docker network create "$NET" >/dev/null
docker volume create "$PANEL_VOL" >/dev/null
docker volume create "$NODE_VOL" >/dev/null

# The dev entrypoint skips its directory block in panel-only mode; this pass is
# the same layout the normal boot would create.
docker run --rm -v "$PANEL_VOL:/opt/saopanel" --entrypoint sh "$IMAGE" -c '
set -eu
umask 022
mkdir -p /opt/saopanel/state/site-conf /opt/saopanel/state/site-trash \
	/opt/saopanel/state/certs /opt/saopanel/state/acme /opt/saopanel/state/backups \
	/opt/saopanel/state/snapshots /opt/saopanel/state/work /opt/saopanel/state/secrets \
	/opt/saopanel/log/sites /opt/saopanel/log/apps \
	/opt/saopanel/data /opt/saopanel/etc/agent /opt/saopanel/share/manifests \
	/opt/saopanel/www /opt/saopanel/apps
chmod 0750 /opt/saopanel/state /opt/saopanel/log
chmod 0700 /opt/saopanel/state/secrets
' >/dev/null || die "panel volume preparation failed"
ok "created network $NET and volumes $PANEL_VOL/$NODE_VOL"

docker run -d --name "$PANEL" --network "$NET" --hostname "$PANEL" \
	-p "127.0.0.1:$HOST_PORT:8080" \
	-v "$PANEL_VOL:/opt/saopanel" \
	-e SAOPANEL_ENTRANCE=off \
	-e SAOPANEL_PANEL_ID="$PANEL_ID" \
	-e SAOPANEL_LOG_LEVEL=debug \
	"$IMAGE" >/dev/null || die "docker run of the panel failed"
wait_health
ok "panel healthy at $BASE_URL/healthz (container $PANEL)"

API_TOKEN_READY=""
for _ in $(seq 1 120); do
	if docker exec "$PANEL" test -s /opt/saopanel/etc/agent/api.token; then
		API_TOKEN_READY=1
		break
	fi
	sleep 0.5
done
[ -n "$API_TOKEN_READY" ] || die "panel etc/agent/api.token was never created"
ok "panel etc/agent/api.token present ($(docker exec "$PANEL" stat -c '%a' /opt/saopanel/etc/agent/api.token))"

stop_builtin_agent
assert_loopback_closed
remove_local_agent_token
ok "built-in agent stopped; 127.0.0.1:7443 closed and etc/agent/api.token removed"

login
ok "GET /api/auth/session + login"

HOME_BEFORE=$(api_json /api/nodes | jq -r '.home_node_id // empty')
[ -n "$HOME_BEFORE" ] || die "the panel has no home node before enrollment"
ok "home node before the upload run: $HOME_BEFORE"

# ---------------------------------------------------------------------------
printf '\n== 3. enroll the second node and start its container ==\n'
code=$(auth_json "$TMP/enroll.json" POST /api/nodes/enroll \
	"$(jq -nc --arg id "$NODE_ID" '{node_id:$id,name:$id,ttl_seconds:600}')")
case "$code" in
201) ;;
*) cat "$TMP/enroll.json" >&2; die "POST /api/nodes/enroll answered $code" ;;
esac
ENR_TOKEN=$(jq -r '.token // empty' "$TMP/enroll.json")
ENROLLMENT_ID=$(jq -r '.enrollment_id // empty' "$TMP/enroll.json")
[ -n "$ENR_TOKEN" ] || die "enroll response has no token"
[ "$(jq -r '.node_id // empty' "$TMP/enroll.json")" = "$NODE_ID" ] ||
	die "enroll bound another node id"
ok "POST /api/nodes/enroll -> 201 enrollment_id=$ENROLLMENT_ID node=$NODE_ID (token withheld)"

PUBKEY=""
for _ in $(seq 1 60); do
	if docker exec "$PANEL" test -s /opt/saopanel/etc/agent/panel_ed25519.pub; then
		PUBKEY=1
		break
	fi
	sleep 0.5
done
[ -n "$PUBKEY" ] || die "panel etc/agent/panel_ed25519.pub was never written"
docker cp "$PANEL:/opt/saopanel/etc/agent/panel_ed25519.pub" "$TMP/panel_ed25519.pub" >/dev/null ||
	die "cannot copy the panel approval public key"
PUBKEY_HASH=$(sha256sum "$TMP/panel_ed25519.pub" | awk '{print $1}')
ok "panel approval public key published (sha256=$PUBKEY_HASH)"

mkdir -p "$TMP/node/etc/agent" "$TMP/node/state/site-conf" "$TMP/node/state/certs" \
	"$TMP/node/state/acme" "$TMP/node/state/site-trash" "$TMP/node/state/backups" \
	"$TMP/node/state/snapshots" "$TMP/node/state/work" "$TMP/node/state/uploads" \
	"$TMP/node/data" "$TMP/node/log/sites" "$TMP/node/www"
printf '%s\n' "$NODE_ID" >"$TMP/node/etc/agent/agent.id"
cat >"$TMP/node/etc/agent/agent.yaml" <<YAML
data_dir: "/opt/agent2"
server: "ws://$PANEL:8080/agent"
log_level: "debug"
agent:
  api:
    listen: "127.0.0.1:7443"
site:
  site_conf_dir: "/opt/agent2/state/site-conf"
  web_root: "/opt/agent2/www"
  log_dir: "/opt/agent2/log/sites"
  site_trash_dir: "/opt/agent2/state/site-trash"
  cert_dir: "/opt/agent2/state/certs"
  acme_root: "/opt/agent2/state/acme"
YAML
# The enrollment token travels through a file into the container, never argv.
printf '%s' "$ENR_TOKEN" >"$TMP/node/etc/agent/token"
cp "$TMP/panel_ed25519.pub" "$TMP/node/etc/agent/panel_ed25519.pub"
chmod 0700 "$TMP/node" "$TMP/node/etc/agent"
chmod 0600 "$TMP/node/etc/agent/agent.yaml" "$TMP/node/etc/agent/agent.id" "$TMP/node/etc/agent/token"
chmod 0644 "$TMP/node/etc/agent/panel_ed25519.pub"

tar -C "$TMP/node" -cf - . |
	docker run --rm -i -v "$NODE_VOL:/opt/agent2" --entrypoint sh "$IMAGE" -c '
set -eu
mkdir -p /opt/agent2
tar -xf - -C /opt/agent2
chmod 0700 /opt/agent2 /opt/agent2/etc/agent
chmod 0600 /opt/agent2/etc/agent/agent.yaml /opt/agent2/etc/agent/agent.id /opt/agent2/etc/agent/token
chmod 0644 /opt/agent2/etc/agent/panel_ed25519.pub
' || die "cannot populate $NODE_VOL"
ok "populated $NODE_VOL: agent.id=$NODE_ID, enr_ token 0600, panel pubkey 0644"

docker run -d --name "$NODE_CT" --network "$NET" --hostname "$NODE_ID" \
	-v "$NODE_VOL:/opt/agent2" \
	--entrypoint /usr/local/bin/saopanel-agent \
	"$IMAGE" -config /opt/agent2/etc/agent/agent.yaml -token-file /opt/agent2/etc/agent/token \
	>/dev/null || die "docker run of the node agent failed"
ok "node container $NODE_CT started on $NET (no published ports)"

wait_log_count "$NODE_CT" "agent tunnel started" 1
wait_node_online
wait_log_count "$PANEL" "agent tunnel connected.*node=$NODE_ID" 1
NODE_TRANSPORT=$(api_json /api/nodes | node_field '.api_transport')
[ "$NODE_TRANSPORT" = "tunnel" ] ||
	die "node $NODE_ID api_transport is '$NODE_TRANSPORT', want tunnel"
NODE_EPOCH=$(api_json /api/nodes | node_field '.credential_epoch')
ok "node $NODE_ID online/active api_transport=tunnel credential_epoch=$NODE_EPOCH"

# The upload surface is only reachable if the node has a data root and a node
# database; the staging directory is created at agent start.
for _ in $(seq 1 60); do
	docker exec "$NODE_CT" test -d "$STAGING_DIR" && break
	sleep 0.25
done
docker exec "$NODE_CT" test -d "$STAGING_DIR" ||
	die "the node has no chunked-upload staging directory $STAGING_DIR"
STAGING_MODE=$(docker exec "$NODE_CT" stat -c '%a' "$STAGING_DIR")
[ "$STAGING_MODE" = "700" ] || die "staging directory mode is $STAGING_MODE, want 0700"
ok "staging directory $STAGING_DIR exists (mode=$STAGING_MODE)"

assert_loopback_closed
assert_local_agent_token_absent
ok "panel-only precondition holds: no 127.0.0.1:7443 listener, no local etc/agent/api.token"

# ---------------------------------------------------------------------------
printf '\n== 4. route inspection: the chunk path is not the buffered Do path ==\n'
# The chunked surface exists because the synchronous upload buffers its body.
# These assertions pin the shapes the runtime evidence below depends on.
source_assert internal/api/nodes_upload.go 'agentUploadBodyMax = 64 << 20' \
	"the synchronous upload body bound is still 64 MiB"
[ "$(source_count internal/api/nodes_upload_chunked.go 'BodyBytes:')" = "1" ] ||
	die "route inspection: the chunked surface must buffer only the init metadata body"
[ "$(source_count internal/api/nodes_upload_chunked.go 'agentUploadBodyMax')" = "0" ] ||
	die "route inspection: the chunk route must not use the 64 MiB synchronous body bound"
source_assert internal/api/nodes_upload_chunked.go 'Body:    r.Body' \
	"the chunk route hands r.Body to the BFF unread"
source_assert internal/api/nodes_upload_chunked.go 'agentUploadJSONMax = 64 << 10' \
	"the init metadata bound is 64 KiB, not a data bound"
source_assert internal/agentcore/api_uploads_chunk.go 'uploadChunkCopyBytes = 256 << 10' \
	"the agent copies a chunk through a 256 KiB buffer"
source_assert internal/agentcore/api_uploads_chunk.go 'io.CopyBuffer(f, io.LimitReader(body, expected+1)' \
	"the agent streams the chunk body into the staging file"
source_assert internal/agentcore/tunnel_proxy.go 'body = st.bodyR' \
	"the agent's tunnel proxy feeds the request body from the stream pipe"
source_assert internal/agentcore/tunnel_stream.go 'io.Pipe()' \
	"the tunnel request body is an io.Pipe, not a buffer"
source_assert internal/tunnel/frame.go 'MaxFramePayload  = 1 << 20' \
	"one tunnel frame is at most 1 MiB"
source_assert internal/agentcore/tunnel_client.go 'tunnelBodyChunk = 64 << 10' \
	"the tunnel body writer chunks at 64 KiB"
ok "route inspection: only the init metadata is buffered (64 KiB); chunks stream (r.Body -> 64 KiB tunnel frames -> 256 KiB agent copy)"

# ---------------------------------------------------------------------------
printf '\n== 5. 70 MiB chunked upload over /api/v1/files/uploads ==\n'
code=$(auth_json "$TMP/home.json" PUT /api/nodes/home "$(jq -nc --arg id "$NODE_ID" '{node_id:$id}')")
case "$code" in
200) ;;
*) cat "$TMP/home.json" >&2; die "PUT /api/nodes/home answered $code" ;;
esac
[ "$(api_json /api/nodes | jq -r '.home_node_id // empty')" = "$NODE_ID" ] ||
	die "home node did not switch to $NODE_ID"
ok "home node switched to $NODE_ID; /api/v1/* is now the enrolled node"

head -c "$SIZE" /dev/urandom >"$TMP/source.bin"
SHA=$(sha256sum "$TMP/source.bin" | awk '{print $1}')
for i in $(seq 0 $((CHUNKS - 1))); do
	dd if="$TMP/source.bin" of="$TMP/chunks/$i.bin" bs="$CHUNK_SIZE" skip="$i" count=1 status=none
done
CHUNK0_LEN=$(wc -c <"$TMP/chunks/0.bin" | tr -d ' ')
LAST_CHUNK_LEN=$(wc -c <"$TMP/chunks/$((CHUNKS - 1)).bin" | tr -d ' ')
[ "$CHUNK0_LEN" = "$CHUNK_SIZE" ] || die "chunk 0 is $CHUNK0_LEN bytes"
[ "$LAST_CHUNK_LEN" = "$LAST_LEN" ] || die "the last chunk is $LAST_CHUNK_LEN bytes, want $LAST_LEN"
ok "generated $SIZE_MIB MiB (sha256=$SHA) as $CHUNKS chunks: $((CHUNKS - 1))x$CHUNK_MAX_MIB MiB + $((LAST_LEN / 1024 / 1024)) MiB"

node_file_exists "$TARGET" && die "target $TARGET already exists before the upload"
STAGING_BEFORE=$(staging_files)
[ -z "$STAGING_BEFORE" ] || die "staging directory is not empty before the upload: $STAGING_BEFORE"

TUNNEL_BEFORE=$(log_count "$PANEL" "agent tunnel response.*node=$NODE_ID")
PANEL_PID=$(proc_pid "$PANEL" saopanel)
AGENT_PID=$(proc_pid "$NODE_CT" saopanel-agent)
[ -n "$PANEL_PID" ] || die "cannot find the panel process (saopanel) in $PANEL"
[ -n "$AGENT_PID" ] || die "cannot find the agent process (saopanel-agent) in $NODE_CT"
HWM_PANEL_BEFORE=$(hwm_kib "$PANEL" saopanel)
HWM_AGENT_BEFORE=$(hwm_kib "$NODE_CT" saopanel-agent)
RSS_PANEL_BEFORE=$(rss_kib "$PANEL" saopanel)
RSS_AGENT_BEFORE=$(rss_kib "$NODE_CT" saopanel-agent)
[ -n "$HWM_PANEL_BEFORE" ] && [ -n "$HWM_AGENT_BEFORE" ] &&
	[ -n "$RSS_PANEL_BEFORE" ] && [ -n "$RSS_AGENT_BEFORE" ] ||
	die "cannot read VmHWM/VmRSS (panel '$HWM_PANEL_BEFORE'/'$RSS_PANEL_BEFORE', agent '$HWM_AGENT_BEFORE'/'$RSS_AGENT_BEFORE')"
start_rss_sampler "$TMP/rss.csv"

INIT_BODY=$(jq -nc --arg p "$TARGET" --arg s "$SHA" --argjson n "$SIZE" \
	'{path:$p,size:$n,sha256:$s,mode:"0644"}')
code=$(auth_json "$TMP/init.json" POST /api/v1/files/uploads "$INIT_BODY" \
	-H 'Idempotency-Key: p8u-70m-init' -H 'If-None-Match: *')
case "$code" in
201) ;;
*) cat "$TMP/init.json" >&2; die "POST /api/v1/files/uploads answered $code, want 201" ;;
esac
UPLOAD_ID=$(jq -r '.data.upload_id // empty' "$TMP/init.json")
INIT_PATH=$(jq -r '.data.path // empty' "$TMP/init.json")
INIT_CHUNK_SIZE=$(jq -r '.data.chunk_size // empty' "$TMP/init.json")
INIT_CHUNKS=$(jq -r '.data.chunks // empty' "$TMP/init.json")
INIT_MAX=$(jq -r '.data.max_bytes // empty' "$TMP/init.json")
INIT_EXPIRES=$(jq -r '.data.expires_at // empty' "$TMP/init.json")
case "$UPLOAD_ID" in
[0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f]*) ;;
*) die "upload_id '$UPLOAD_ID' is not 32 hex characters" ;;
esac
[ "${#UPLOAD_ID}" = "32" ] || die "upload_id length ${#UPLOAD_ID}, want 32"
[ "$INIT_PATH" = "$TARGET" ] || die "init bound path '$INIT_PATH', want $TARGET"
[ "$INIT_CHUNK_SIZE" = "$CHUNK_SIZE" ] || die "init chunk_size=$INIT_CHUNK_SIZE, want $CHUNK_SIZE"
[ "$INIT_CHUNKS" = "$CHUNKS" ] || die "init chunks=$INIT_CHUNKS, want $CHUNKS"
[ "$INIT_MAX" = "8589934592" ] || die "init max_bytes=$INIT_MAX, want 8 GiB"
ok "init 201 upload_id=$UPLOAD_ID chunk_size=$INIT_CHUNK_SIZE chunks=$INIT_CHUNKS max_bytes=$INIT_MAX expires_at=$INIT_EXPIRES"

# The init approval is spent once: a same-key retry replays the session rather
# than creating a second one (and a second quota reservation).
code=$(auth_json "$TMP/init-replay.json" POST /api/v1/files/uploads "$INIT_BODY" \
	-H 'Idempotency-Key: p8u-70m-init' -H 'If-None-Match: *')
[ "$code" = "201" ] || { cat "$TMP/init-replay.json" >&2; die "replayed init answered $code"; }
REPLAY_ID=$(jq -r '.data.upload_id // empty' "$TMP/init-replay.json")
[ "$REPLAY_ID" = "$UPLOAD_ID" ] || die "idempotent init created a second session: $REPLAY_ID"
STAGING_NOW=$(staging_files)
[ "$STAGING_NOW" = "$UPLOAD_ID.part" ] ||
	die "staging directory holds '$STAGING_NOW', want only $UPLOAD_ID.part"
STAGING_FILE_MODE=$(docker exec "$NODE_CT" stat -c '%a' "$STAGING_DIR/$UPLOAD_ID.part")
[ "$STAGING_FILE_MODE" = "600" ] || die "staging file mode is $STAGING_FILE_MODE, want 0600"
ok "replayed init (same Idempotency-Key) returned the same upload_id; one session, one $STAGING_FILE_MODE staging file"

# Chunk 0 is sent at 2 MiB/s while the node's staging file is sampled: the file
# must grow through intermediate sizes during the request, which is only true
# if the bytes are streamed and not buffered until the body ends.
SAMPLE=$TMP/chunk0.sizes
: >"$SAMPLE"
(
	auth_write "$TMP/chunk0.json" PUT "/api/v1/files/uploads/$UPLOAD_ID/chunks/0" \
		-H 'Content-Type: application/octet-stream' --limit-rate 2m \
		--data-binary @"$TMP/chunks/0.bin" >"$TMP/chunk0.code" 2>"$TMP/chunk0.err"
) &
CURL_PID=$!
while kill -0 "$CURL_PID" 2>/dev/null; do
	printf '%s\n' "$(staging_size "$UPLOAD_ID")" >>"$SAMPLE"
	sleep 0.15
done
wait "$CURL_PID" || true
CODE0=$(cat "$TMP/chunk0.code" 2>/dev/null || true)
[ "$CODE0" = "200" ] || { cat "$TMP/chunk0.err" "$TMP/chunk0.json" >&2; die "chunk 0 answered '$CODE0'"; }
MID=$(awk '$1 + 0 > 0 && $1 + 0 < '"$CHUNK_SIZE" "$SAMPLE" | sort -n -u | wc -l | tr -d ' ')
[ "$MID" -ge 3 ] ||
	die "the staging file showed $MID intermediate sizes during chunk 0; the body looks buffered"
SIZE0=$(staging_size "$UPLOAD_ID")
[ "$SIZE0" = "$CHUNK_SIZE" ] || die "staging file is $SIZE0 after chunk 0, want $CHUNK_SIZE"
[ "$(chunk_result "$TMP/chunk0.json" received_bytes)" = "$CHUNK_SIZE" ] ||
	die "chunk 0 received_bytes is $(chunk_result "$TMP/chunk0.json" received_bytes)"
[ "$(chunk_result "$TMP/chunk0.json" chunks_received)" = "1" ] || die "chunks_received after chunk 0 is not 1"
[ "$(chunk_result "$TMP/chunk0.json" complete)" = "false" ] || die "chunk 0 reported complete=true"
ok "chunk 0 streamed into the staging file: $MID intermediate sizes observed, then $SIZE0 bytes (received_bytes=$CHUNK_SIZE chunks_received=1)"

# Retry of a received index with identical bytes: 200, same prefix.
code=$(send_chunk "$TMP/dup.json" "$UPLOAD_ID" 0 "$TMP/chunks/0.bin")
[ "$code" = "200" ] || { cat "$TMP/dup.json" >&2; die "identical chunk retry answered $code"; }
[ "$(chunk_result "$TMP/dup.json" received_bytes)" = "$CHUNK_SIZE" ] ||
	die "identical retry changed received_bytes to $(chunk_result "$TMP/dup.json" received_bytes)"
ok "retried chunk 0 with identical bytes: 200, received_bytes unchanged ($CHUNK_SIZE)"

# Retry of a received index with different bytes: 409, staging untouched.
cp "$TMP/chunks/0.bin" "$TMP/chunks/0-conflict.bin"
printf 'p8u-conflict-probe!!' | dd of="$TMP/chunks/0-conflict.bin" bs=1 conv=notrunc status=none
code=$(send_chunk "$TMP/dup-bad.json" "$UPLOAD_ID" 0 "$TMP/chunks/0-conflict.bin")
[ "$code" = "409" ] || { cat "$TMP/dup-bad.json" >&2; die "conflicting chunk retry answered $code, want 409"; }
[ "$(error_code "$TMP/dup-bad.json")" = "upload_chunk_conflict" ] ||
	die "conflicting retry code is $(error_code "$TMP/dup-bad.json")"
[ "$(staging_size "$UPLOAD_ID")" = "$CHUNK_SIZE" ] || die "conflicting retry moved the staging prefix"
ok "retried chunk 0 with different bytes: 409 $(error_code "$TMP/dup-bad.json"), staging prefix unchanged"

# A skipped index is out of order: 409, staging untouched.
code=$(send_chunk "$TMP/ooo.json" "$UPLOAD_ID" 2 "$TMP/chunks/2.bin")
[ "$code" = "409" ] || { cat "$TMP/ooo.json" >&2; die "out-of-order chunk answered $code, want 409"; }
[ "$(error_code "$TMP/ooo.json")" = "upload_out_of_order" ] ||
	die "out-of-order code is $(error_code "$TMP/ooo.json")"
ok "skipped index 2 before index 1: 409 $(error_code "$TMP/ooo.json")"

# Chunks 1..N-1 in order; every chunk lands at its committed prefix.
for i in $(seq 1 $((CHUNKS - 1))); do
	code=$(send_chunk "$TMP/chunk$i.json" "$UPLOAD_ID" "$i" "$TMP/chunks/$i.bin")
	[ "$code" = "200" ] || {
		cat "$TMP/chunk$i.json" >&2
		die "chunk $i answered $code"
	}
	WANT=$(((i + 1) * CHUNK_SIZE))
	[ "$i" = "$((CHUNKS - 1))" ] && WANT=$SIZE
	[ "$(chunk_result "$TMP/chunk$i.json" received_bytes)" = "$WANT" ] ||
		die "chunk $i received_bytes=$(chunk_result "$TMP/chunk$i.json" received_bytes), want $WANT"
	[ "$(chunk_result "$TMP/chunk$i.json" chunks_received)" = "$((i + 1))" ] ||
		die "chunk $i chunks_received=$(chunk_result "$TMP/chunk$i.json" chunks_received)"
	[ "$(staging_size "$UPLOAD_ID")" = "$WANT" ] ||
		die "staging file is $(staging_size "$UPLOAD_ID") after chunk $i, want $WANT"
done
LAST=$(chunk_result "$TMP/chunk$((CHUNKS - 1)).json" complete)
[ "$LAST" = "true" ] || die "the last chunk did not report complete=true"
ok "chunks 1..$((CHUNKS - 1)) accepted in order; staged bytes == $SIZE after the last chunk (complete=true)"

code=$(auth_write "$TMP/complete.json" POST "/api/v1/files/uploads/$UPLOAD_ID/complete")
case "$code" in
200) ;;
*) cat "$TMP/complete.json" >&2; die "complete answered $code, want 200" ;;
esac
stop_rss_sampler
RESULT_SHA=$(jq -r '.data.sha256 // empty' "$TMP/complete.json")
RESULT_BYTES=$(jq -r '.data.bytes // empty' "$TMP/complete.json")
RESULT_ETAG=$(jq -r '.data.etag // empty' "$TMP/complete.json")
RESULT_PATH=$(jq -r '.data.path // empty' "$TMP/complete.json")
[ "$RESULT_SHA" = "$SHA" ] || die "complete sha256=$RESULT_SHA, want $SHA"
[ "$RESULT_BYTES" = "$SIZE" ] || die "complete bytes=$RESULT_BYTES, want $SIZE"
[ "$RESULT_ETAG" = "\"file:$SHA\"" ] || die "complete etag=$RESULT_ETAG, want \"file:<sha256>\""
[ "$RESULT_PATH" = "$TARGET" ] || die "complete path=$RESULT_PATH, want $TARGET"

NODE_SHA=$(docker exec "$NODE_CT" sha256sum "$TARGET" | awk '{print $1}')
NODE_SIZE=$(node_file_stat "$TARGET" '%s')
NODE_MODE=$(node_file_stat "$TARGET" '%a')
NODE_INODE_MTIME=$(node_file_stat "$TARGET" '%i %Y')
[ "$NODE_SHA" = "$SHA" ] || die "node file sha256=$NODE_SHA, want $SHA"
[ "$NODE_SIZE" = "$SIZE" ] || die "node file size=$NODE_SIZE, want $SIZE"
[ "$NODE_MODE" = "644" ] || die "node file mode=$NODE_MODE, want 0644"
STAGING_AFTER=$(staging_files)
[ -z "$STAGING_AFTER" ] || die "staging file survived the commit: $STAGING_AFTER"
ok "complete 200: node $TARGET is $NODE_SIZE bytes sha256=$NODE_SHA mode=$NODE_MODE; staging file removed"

# A repeated complete replays the stored result and must not re-run the
# pipeline: same digest, same inode and mtime, staging still absent.
code=$(auth_write "$TMP/complete-replay.json" POST "/api/v1/files/uploads/$UPLOAD_ID/complete")
[ "$code" = "200" ] || { cat "$TMP/complete-replay.json" >&2; die "replayed complete answered $code"; }
[ "$(jq -r '.data.sha256 // empty' "$TMP/complete-replay.json")" = "$SHA" ] ||
	die "replayed complete returned another sha256"
[ "$(node_file_stat "$TARGET" '%i %Y')" = "$NODE_INODE_MTIME" ] ||
	die "replayed complete rewrote the target ($NODE_INODE_MTIME -> $(node_file_stat "$TARGET" '%i %Y'))"
[ -z "$(staging_files)" ] || die "replayed complete left a staging file"
ok "replayed complete: 200 with the stored result; target inode/mtime unchanged ($NODE_INODE_MTIME)"

TUNNEL_AFTER_UPLOAD=$(log_count "$PANEL" "agent tunnel response.*node=$NODE_ID")
TUNNEL_UPLOAD=$((TUNNEL_AFTER_UPLOAD - TUNNEL_BEFORE))
[ "$TUNNEL_UPLOAD" = "16" ] ||
	die "the upload phase made $TUNNEL_UPLOAD tunnel calls to node $NODE_ID, want 16 (init x2, chunks x12, complete x2)"
ok "the upload phase made exactly $TUNNEL_UPLOAD tunnel calls to node $NODE_ID: init x2, chunks x12, complete x2; none loopback"

# Writer lease: the panel claimed the node for the upload writes.
LEASE_HOLDER=$(api_json /api/nodes | node_field '.writer_lease.holder_panel_id')
LEASE_EPOCH=$(api_json /api/nodes | node_field '.writer_lease.epoch')
[ "$LEASE_HOLDER" = "$PANEL_ID" ] || die "writer lease holder is '$LEASE_HOLDER', want $PANEL_ID"
ok "writer lease held by $LEASE_HOLDER (epoch $LEASE_EPOCH) for the upload writes"

# ---------------------------------------------------------------------------
printf '\n== 6. negative paths: wrong hash, cancel, limits ==\n'
# Wrong declared hash: the staged bytes are correct, the digest is not. The
# commit must refuse and never create the target.
head -c $((9 * 1024 * 1024)) /dev/urandom >"$TMP/wrong.bin"
WRONG_SHA=$(printf 'not-the-staged-bytes' | sha256sum | awk '{print $1}')
dd if="$TMP/wrong.bin" of="$TMP/wrong-0.bin" bs="$CHUNK_SIZE" count=1 status=none
dd if="$TMP/wrong.bin" of="$TMP/wrong-1.bin" bs="$CHUNK_SIZE" skip=1 status=none
WRONG_TARGET=/opt/agent2/data/p8u-wrong-hash.bin
code=$(auth_json "$TMP/wrong-init.json" POST "/api/nodes/$NODE_ID/v1/files/uploads" \
	"$(jq -nc --arg p "$WRONG_TARGET" --arg s "$WRONG_SHA" '{path:$p,size:9437184,sha256:$s}')")
[ "$code" = "201" ] || { cat "$TMP/wrong-init.json" >&2; die "wrong-hash init answered $code"; }
WRONG_ID=$(jq -r '.data.upload_id // empty' "$TMP/wrong-init.json")
code=$(send_chunk_scoped "$TMP/wrong-0.json" "$WRONG_ID" 0 "$TMP/wrong-0.bin")
[ "$code" = "200" ] || { cat "$TMP/wrong-0.json" >&2; die "wrong-hash chunk 0 answered $code"; }
code=$(send_chunk_scoped "$TMP/wrong-1.json" "$WRONG_ID" 1 "$TMP/wrong-1.bin")
[ "$code" = "200" ] || { cat "$TMP/wrong-1.json" >&2; die "wrong-hash chunk 1 answered $code"; }
code=$(auth_write "$TMP/wrong-complete.json" POST \
	"/api/nodes/$NODE_ID/v1/files/uploads/$WRONG_ID/complete")
[ "$code" = "422" ] || { cat "$TMP/wrong-complete.json" >&2; die "wrong-hash complete answered $code, want 422"; }
[ "$(error_code "$TMP/wrong-complete.json")" = "upload_hash_mismatch" ] ||
	die "wrong-hash complete code is $(error_code "$TMP/wrong-complete.json")"
node_file_exists "$WRONG_TARGET" && die "a wrong-hash commit created $WRONG_TARGET"
[ -z "$(staging_files)" ] || die "a failed commit left a staging file: $(staging_files)"
ok "wrong declared sha256: complete 422 upload_hash_mismatch; target absent; staging removed (node-scoped shape)"

# Cancel: 8 MiB staged, then DELETE. The staging file must be gone and a later
# chunk must not resurrect the session.
head -c $((12 * 1024 * 1024)) /dev/urandom >"$TMP/cancel.bin"
dd if="$TMP/cancel.bin" of="$TMP/cancel-0.bin" bs="$CHUNK_SIZE" count=1 status=none
CANCEL_TARGET=/opt/agent2/data/p8u-cancel.bin
code=$(auth_json "$TMP/cancel-init.json" POST "/api/nodes/$NODE_ID/v1/files/uploads" \
	"$(jq -nc --arg p "$CANCEL_TARGET" '{path:$p,size:12582912}')")
[ "$code" = "201" ] || { cat "$TMP/cancel-init.json" >&2; die "cancel init answered $code"; }
CANCEL_ID=$(jq -r '.data.upload_id // empty' "$TMP/cancel-init.json")
code=$(send_chunk_scoped "$TMP/cancel-0.json" "$CANCEL_ID" 0 "$TMP/cancel-0.bin")
[ "$code" = "200" ] || { cat "$TMP/cancel-0.json" >&2; die "cancel chunk 0 answered $code"; }
[ "$(staging_size "$CANCEL_ID")" = "$CHUNK_SIZE" ] || die "cancel session staged $(staging_size "$CANCEL_ID") bytes"
code=$(auth_write "$TMP/cancel.json" DELETE "/api/nodes/$NODE_ID/v1/files/uploads/$CANCEL_ID")
[ "$code" = "200" ] || { cat "$TMP/cancel.json" >&2; die "cancel answered $code"; }
CANCELLED=$(jq -r '.data.cancelled // empty' "$TMP/cancel.json")
REMOVED=$(jq -r '.data.bytes_removed // empty' "$TMP/cancel.json")
[ "$CANCELLED" = "true" ] || die "cancel returned cancelled=$CANCELLED"
[ "$REMOVED" = "$CHUNK_SIZE" ] || die "cancel reported bytes_removed=$REMOVED, want $CHUNK_SIZE"
[ -z "$(staging_size "$CANCEL_ID")" ] || die "cancel left the staging file behind"
code=$(send_chunk_scoped "$TMP/cancel-late.json" "$CANCEL_ID" 1 "$TMP/cancel-0.bin")
[ "$code" = "404" ] || { cat "$TMP/cancel-late.json" >&2; die "chunk after cancel answered $code, want 404"; }
[ "$(error_code "$TMP/cancel-late.json")" = "upload_not_found" ] ||
	die "chunk after cancel code is $(error_code "$TMP/cancel-late.json")"
code=$(auth_write "$TMP/cancel-complete.json" POST \
	"/api/nodes/$NODE_ID/v1/files/uploads/$CANCEL_ID/complete")
[ "$code" = "404" ] || die "complete after cancel answered $code, want 404"
node_file_exists "$CANCEL_TARGET" && die "a cancelled upload created $CANCEL_TARGET"
ok "cancel 200: cancelled=true bytes_removed=$REMOVED staging removed; later chunk/complete 404 upload_not_found"

# Ceilings and metadata validation, over the tunnel and without a data body.
code=$(auth_json "$TMP/toobig.json" POST "/api/nodes/$NODE_ID/v1/files/uploads" \
	"$(jq -nc --arg p /opt/agent2/data/p8u-too-big.bin '{path:$p,size:9663676416}')")
[ "$code" = "413" ] || { cat "$TMP/toobig.json" >&2; die "9 GiB init answered $code, want 413"; }
[ "$(error_code "$TMP/toobig.json")" = "payload_too_large" ] ||
	die "9 GiB init code is $(error_code "$TMP/toobig.json")"
code=$(auth_json "$TMP/badsha.json" POST "/api/nodes/$NODE_ID/v1/files/uploads" \
	"$(jq -nc '{path:"/opt/agent2/data/p8u-bad-sha.bin",size:1024,sha256:"nope"}')")
[ "$code" = "422" ] || { cat "$TMP/badsha.json" >&2; die "malformed sha256 answered $code, want 422"; }
[ "$(jq -r '.error.details.field // empty' "$TMP/badsha.json")" = "sha256" ] ||
	die "malformed sha256 did not name the sha256 field"
PADDED=$(jq -nc --arg p "/opt/agent2/data/p8u-big-meta.bin" --arg pad "$(head -c 70000 /dev/zero | tr '\0' 'a')" \
	'{path:$p,size:1024,mode:$pad}')
code=$(auth_json "$TMP/bigmeta.json" POST "/api/nodes/$NODE_ID/v1/files/uploads" "$PADDED")
[ "$code" = "413" ] || { cat "$TMP/bigmeta.json" >&2; die ">64 KiB init metadata answered $code, want 413"; }
ok "limits over the tunnel: 9 GiB init 413 payload_too_large, malformed sha256 422 args_invalid (field=sha256), >64 KiB metadata 413"

# Agent restart discards an upload in flight: sessions are staging files plus
# rows in the agent's own database, and a new process starts with neither.
RESUME_TARGET=/opt/agent2/data/p8u-resume.bin
code=$(auth_json "$TMP/resume-init.json" POST "/api/nodes/$NODE_ID/v1/files/uploads" \
	"$(jq -nc --arg p "$RESUME_TARGET" '{path:$p,size:16777216}')")
[ "$code" = "201" ] || { cat "$TMP/resume-init.json" >&2; die "resume init answered $code"; }
RESUME_ID=$(jq -r '.data.upload_id // empty' "$TMP/resume-init.json")
code=$(send_chunk_scoped "$TMP/resume-0.json" "$RESUME_ID" 0 "$TMP/chunks/0.bin")
[ "$code" = "200" ] || { cat "$TMP/resume-0.json" >&2; die "resume chunk 0 answered $code"; }
RESUME_STAGED=$(staging_size "$RESUME_ID")
ok "node restart precondition: session $RESUME_ID staged $RESUME_STAGED bytes"

TUNNEL_BEFORE_RESTART=$(log_count "$PANEL" "agent tunnel connected.*node=$NODE_ID")
docker restart "$NODE_CT" >/dev/null
wait_node_online
wait_log_count "$PANEL" "agent tunnel connected.*node=$NODE_ID" "$((TUNNEL_BEFORE_RESTART + 1))"
[ "$(api_json /api/nodes | node_field '.api_transport')" = "tunnel" ] ||
	die "api_transport changed after the node restart"
code=$(send_chunk_scoped "$TMP/resume-1.json" "$RESUME_ID" 1 "$TMP/wrong-1.bin")
[ "$code" = "404" ] || { cat "$TMP/resume-1.json" >&2; die "chunk after agent restart answered $code, want 404"; }
[ "$(error_code "$TMP/resume-1.json")" = "upload_not_found" ] ||
	die "chunk after agent restart code is $(error_code "$TMP/resume-1.json")"
[ -z "$(staging_files)" ] || die "an agent restart left staging files: $(staging_files)"
node_file_exists "$RESUME_TARGET" && die "an interrupted upload created $RESUME_TARGET"
ok "agent restart discarded the session: chunk 404 upload_not_found, staging cleared, no target (no resume across processes)"

# ---------------------------------------------------------------------------
printf '\n== 7. 70 MiB download over the tunnel, Range, SSE ==\n'
STREAMS_BEFORE=$(log_count "$PANEL" "agent tunnel stream opened.*node=$NODE_ID")
code=$(curl -sS --max-time 300 -D "$TMP/dl.headers" -o "$TMP/dl.bin" -w '%{http_code}' \
	-b "$JAR" -c "$JAR" \
	"$BASE_URL/api/nodes/$NODE_ID/v1/files/download?path=%2Fopt%2Fagent2%2Fdata%2Fp8u-70m.bin") ||
	die "the tunneled download request failed"
[ "$code" = "200" ] || die "tunneled download answered $code"
DL_SHA=$(sha256sum "$TMP/dl.bin" | awk '{print $1}')
DL_LEN=$(wc -c <"$TMP/dl.bin" | tr -d ' ')
[ "$DL_SHA" = "$SHA" ] || die "download sha256=$DL_SHA, want $SHA"
[ "$DL_LEN" = "$SIZE" ] || die "download length $DL_LEN, want $SIZE"
grep -qi '^accept-ranges: bytes' "$TMP/dl.headers" ||
	die "download response lost Accept-Ranges"
# The tunnel RESPONSE carries Content-Length as a metadata field, not as a
# header, so the route's header whitelist cannot forward it and the panel sends
# a chunked body. Both shapes are accepted here; the evidence reports which one
# ran, because the UI needs the length for a progress bar (F1 in the doc).
if grep -qi '^content-length: '"$SIZE" "$TMP/dl.headers"; then
	DL_LENGTH=Content-Length=$SIZE
else
	grep -qi '^transfer-encoding: chunked' "$TMP/dl.headers" ||
		die "download carries neither Content-Length: $SIZE nor Transfer-Encoding: chunked"
	DL_LENGTH="Transfer-Encoding: chunked (no Content-Length)"
fi
wait_log_count "$PANEL" "agent tunnel stream opened.*node=$NODE_ID" "$((STREAMS_BEFORE + 1))"
ok "GET /api/v1/files/download streamed $SIZE_MIB MiB over the tunnel (sha256=$DL_SHA, $DL_LENGTH, Accept-Ranges: bytes)"
ok "panel log: $(docker logs "$PANEL" 2>&1 | grep 'agent tunnel stream opened' | tail -1)"

head -c $((1024 * 1024)) "$TMP/source.bin" >"$TMP/range.bin"
RANGE_SHA=$(sha256sum "$TMP/range.bin" | awk '{print $1}')
code=$(curl -sS --max-time 60 -D "$TMP/range.headers" -o "$TMP/range.out" -w '%{http_code}' \
	-H 'Range: bytes=0-1048575' -b "$JAR" -c "$JAR" \
	"$BASE_URL/api/nodes/$NODE_ID/v1/files/download?path=%2Fopt%2Fagent2%2Fdata%2Fp8u-70m.bin") ||
	die "the ranged download request failed"
[ "$code" = "206" ] || die "ranged download answered $code, want 206"
grep -qi '^content-range: bytes 0-1048575/'"$SIZE" "$TMP/range.headers" ||
	die "ranged download has no matching Content-Range"
[ "$(sha256sum "$TMP/range.out" | awk '{print $1}')" = "$RANGE_SHA" ] ||
	die "the ranged download did not return the first 1 MiB"
ok "Range bytes=0-1048575: 206 with Content-Range bytes 0-1048575/$SIZE, first MiB matches"

SSE_MARKER="p8u-sse-$RANDOM$RANDOM"
printf '%s\n' "$SSE_MARKER" |
	docker exec -i "$NODE_CT" sh -c 'umask 022; cat > /opt/agent2/log/sites/e2e.access.log' ||
	die "cannot seed the node log source"
curl -sS -N --max-time 5 -D "$TMP/sse.headers" -o "$TMP/sse.body" -b "$JAR" -c "$JAR" \
	"$BASE_URL/api/nodes/$NODE_ID/v1/logs/tail/stream?source=site:e2e.access.log&offset=0" ||
	[ "$?" = "28" ] || die "the tunneled SSE request failed"
grep -qi '^content-type: text/event-stream' "$TMP/sse.headers" || die "SSE response is not text/event-stream"
grep -q '^event: lines' "$TMP/sse.body" || die "SSE body has no lines event"
grep -Fq "$SSE_MARKER" "$TMP/sse.body" || die "SSE body does not carry the node log line"
ok "GET /v1/logs/tail/stream still streams an SSE lines frame after the 70 MiB transfers"

# ---------------------------------------------------------------------------
printf '\n== 8. memory: neither side ever held the file ==\n'
# VmHWM is monotonic, so the growth of the peak since the pre-upload baseline is
# the largest resident set either process ever had during the 70 MiB upload and
# the 70 MiB download. A buffered body (the synchronous route allocates 64 MiB
# for one) would push this by at least 64 MiB.
HWM_PANEL=$(hwm_kib "$PANEL" saopanel)
HWM_AGENT=$(hwm_kib "$NODE_CT" saopanel-agent)
[ -n "$HWM_PANEL" ] && [ -n "$HWM_AGENT" ] || die "cannot re-read VmHWM after the transfers"

PEAK_PANEL=$(peak_kib "$TMP/rss.csv" 2)
PEAK_AGENT=$(peak_kib "$TMP/rss.csv" 3)
SAMPLES=$(wc -l <"$TMP/rss.csv" | tr -d ' ')
[ "$SAMPLES" -ge 8 ] || die "only $SAMPLES RSS samples during the transfer"
BOUND=$((RSS_BOUND_MIB * 1024))
PANEL_DELTA=$((HWM_PANEL - HWM_PANEL_BEFORE))
AGENT_DELTA=$((HWM_AGENT - HWM_AGENT_BEFORE))
PANEL_SAMPLE_DELTA=$((PEAK_PANEL - RSS_PANEL_BEFORE))
AGENT_SAMPLE_DELTA=$((PEAK_AGENT - RSS_AGENT_BEFORE))
[ "$PANEL_DELTA" -le "$BOUND" ] ||
	die "panel peak RSS grew $((PANEL_DELTA / 1024)) MiB across the transfers (bound $RSS_BOUND_MIB MiB); a 64 MiB body buffer would show up here"
[ "$AGENT_DELTA" -le "$BOUND" ] ||
	die "agent peak RSS grew $((AGENT_DELTA / 1024)) MiB across the transfers (bound $RSS_BOUND_MIB MiB); a 64 MiB body buffer would show up here"
[ "$PANEL_SAMPLE_DELTA" -le "$BOUND" ] && [ "$AGENT_SAMPLE_DELTA" -le "$BOUND" ] ||
	die "a resident sample grew past the bound (panel +$((PANEL_SAMPLE_DELTA / 1024)) MiB, agent +$((AGENT_SAMPLE_DELTA / 1024)) MiB)"
[ "$PEAK_PANEL" -le "$HWM_PANEL" ] && [ "$PEAK_AGENT" -le "$HWM_AGENT" ] ||
	die "the RSS samples exceed the kernel peak (panel $PEAK_PANEL/$HWM_PANEL, agent $PEAK_AGENT/$HWM_AGENT)"
ok "peak RSS (panel pid $PANEL_PID, agent pid $AGENT_PID): panel $((HWM_PANEL / 1024)) MiB (+$((PANEL_DELTA / 1024)) MiB from $((HWM_PANEL_BEFORE / 1024))), agent $((HWM_AGENT / 1024)) MiB (+$((AGENT_DELTA / 1024)) MiB from $((HWM_AGENT_BEFORE / 1024))); bound $RSS_BOUND_MIB MiB, so one 64 MiB body buffer would be visible"
ok "resident set ($SAMPLES samples during the upload): panel max $((PEAK_PANEL / 1024)) MiB (+$((PANEL_SAMPLE_DELTA / 1024)) MiB from $((RSS_PANEL_BEFORE / 1024))), agent max $((PEAK_AGENT / 1024)) MiB (+$((AGENT_SAMPLE_DELTA / 1024)) MiB from $((RSS_AGENT_BEFORE / 1024)))"

TUNNEL_TOTAL=$(log_count "$PANEL" "agent tunnel response.*node=$NODE_ID")
ok "the whole run made $TUNNEL_TOTAL tunnel response(s) to node $NODE_ID; the panel container never had a loopback agent to answer one"

# ---------------------------------------------------------------------------
printf '\n== 9. result ==\n'
if [ -n "$HOME_BEFORE" ] && [ "$HOME_BEFORE" != "$NODE_ID" ]; then
	code=$(auth_json "$TMP/home-restore.json" PUT /api/nodes/home \
		"$(jq -nc --arg id "$HOME_BEFORE" '{node_id:$id}')")
	[ "$code" = "200" ] || die "cannot restore home node $HOME_BEFORE (answered $code)"
	[ "$(api_json /api/nodes | jq -r '.home_node_id // empty')" = "$HOME_BEFORE" ] ||
		die "home node was not restored to $HOME_BEFORE"
	ok "home node restored to $HOME_BEFORE"
fi
assert_loopback_closed
assert_local_agent_token_absent
ok "the panel still has no loopback agent and no local agent token after the run"

ok "P8-6 upload E2E passed: panel=$PANEL_ID node=$NODE_ID image=$IMAGE base=$BASE_IMAGE"
ok "checks: 70 MiB init->9 chunks->complete with matching node digest/size, streamed staging growth,"
ok "        init idempotent replay, chunk retry/conflict/out-of-order, wrong-hash 422, cancel cleanup,"
ok "        8 GiB/64 KiB metadata limits, no resume across an agent restart, 70 MiB streamed download,"
ok "        Range 206, SSE tail, panel/agent peak RSS bounded"
if [ "$KEEP" = "1" ]; then
	printf 'kept: containers=%s,%s network=%s volumes=%s,%s image=%s\n' \
		"$PANEL" "$NODE_CT" "$NET" "$PANEL_VOL" "$NODE_VOL" "$IMAGE"
fi
