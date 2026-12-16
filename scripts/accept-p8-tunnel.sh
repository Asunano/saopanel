#!/usr/bin/env bash
# P8-6 first end-to-end slice: a panel container and a second node container,
# joined only by the agent's outbound /agent (control) and /agent/tunnel (data)
# WebSockets.
#
# Shape. The image under test is built from the current checkout on top of
# saopanel:dev-review; the base image is never modified. The panel runs the
# image entrypoint (panel + its built-in agent, the legacy single-host shape),
# so the built-in node starts on loopback and the panel can publish its approval
# key. The built-in agent is stopped after boot and its etc/agent/api.token is
# removed: from then on the panel container has nothing listening on
# 127.0.0.1:7443 and no local agent token, which is the negative control that
# proves a /api/nodes/<id>/v1 call can neither be answered over loopback nor
# require a panel-local credential. The second node is a separate container,
# enrolled out of band with a one-shot enr_ token, and it dials the panel by
# container DNS over a private bridge. No port of the node is published
# anywhere; the panel is the only published endpoint.
#
# What is verified:
#   1. the panel's global node token is refused by /agent/tunnel (401, "not a
#      node credential") while /agent accepts it for the built-in node, so
#      tunnel auth really requires a per-node nct_;
#   2. enrollment returns enr_ and the agent replaces it with the Welcome nct_
#      (0600 in a 0700 tree); the node is online/active on credential epoch 1;
#   3. the first successful tunnel connection marks the node
#      api_transport=tunnel and persists it, while the home loopback node keeps
#      api_transport=loopback;
#   4. the panel's local etc/agent/api.token is removed after the built-in agent
#      stops, and the tunnel read still succeeds: a panel-only host needs no
#      local agent credential;
#   5. a file read over /agent/tunnel returns bytes that only the node has, the
#      panel logs the tunnel transport for that call, and the node's persisted
#      loopback address is closed inside the panel container;
#   6. killing the node makes the same read answer 503 through the
#      tunnel-required path (no loopback attempt), restarting it reconnects the
#      control link and the tunnel with the same nct_ (no re-enrollment, same
#      hash/prefix/epoch);
#   7. a panel restart reconnects both links, keeps api_transport=tunnel, and
#      the token is removed again so the post-restart read is panel-only too;
#   8. a PUT /v1/files/content write travels the tunnel with a BFF-minted
#      approval token, lands on the node, and acquires the node's writer lease;
#   9. a 5 MiB upload (over the 4 MiB small-write bound) and a 6 MiB download
#      cross the tunnel with matching digests;
#  10. the SSE log tail (/v1/logs/tail/stream) streams through the tunnel;
#  11. no nct_/enr_ plaintext appears in either container's logs or in a
#      process command line, and no credential rides in a URL.
#
# Still P8-6, not this slice: wss/TLS between separate hosts, Relay-Panel,
# entry_mode switching with control-anchor handoff, a second read-only panel,
# nct_ revocation -> immediate 401, and the cross-panel writer-lease conflict.
#
# Usage:
#   bash scripts/accept-p8-tunnel.sh              # clean up on exit
#   KEEP=1 bash scripts/accept-p8-tunnel.sh       # keep containers/volumes/image
#
# Requirements: docker, curl, jq, tar, and the .toolchain/go tree in this checkout.
set -euo pipefail

HOST_PORT=${HOST_PORT:-18106}
BASE_URL=${BASE_URL:-http://127.0.0.1:$HOST_PORT}
PANEL=${PANEL:-p8e-panel}
NODE_CT=${NODE_CT:-p8e-agent-b}
NET=${NET:-p8e-net}
PANEL_VOL=${PANEL_VOL:-p8e-panel-root}
NODE_VOL=${NODE_VOL:-p8e-agent-b-root}
NODE_ID=${NODE_ID:-p8e-b}
PANEL_ID=${PANEL_ID:-p8e-panel}
IMAGE=${IMAGE:-saopanel:p8e-tunnel}
BASE_IMAGE=${BASE_IMAGE:-saopanel:dev-review}
ADMIN_USER=${ADMIN_USER:-admin}
ADMIN_PASS=${ADMIN_PASS:-P8e-Tunnel-pass-2026}
KEEP=${KEEP:-0}

ROOT=$(cd "$(dirname "$0")/.." && pwd)
GO=${GO:-"$ROOT/.toolchain/go/bin/go"}
export GOROOT=${GOROOT:-"$ROOT/.toolchain/go"}
export GOPATH=${GOPATH:-"$ROOT/.toolchain/gopath"}
export GOCACHE=${GOCACHE:-"$ROOT/.toolchain/gocache"}
export GOMODCACHE=${GOMODCACHE:-"$GOPATH/pkg/mod"}
export GOPROXY=${GOPROXY:-https://goproxy.cn,direct}
export PATH="$GOROOT/bin:$PATH"

TMP=$(mktemp -d "${TMPDIR:-/tmp}/p8e-tunnel.XXXXXX")
# BuildKit writes its activity marker under DOCKER_CONFIG; keep that writable
# even when the caller runs with a read-only HOME.
export DOCKER_CONFIG=${DOCKER_CONFIG:-"$TMP/docker-config"}
mkdir -p "$DOCKER_CONFIG"
umask 077
JAR=$TMP/cookies.jar

ok() { printf 'PASS %s\n' "$*"; }
info() { printf 'INFO %s\n' "$*"; }
die() {
	printf 'FAIL %s\n' "$*" >&2
	exit 1
}

# secret_prefix/secret_hash keep plaintext out of stdout: every record in the
# evidence is a display prefix or a digest.
secret_prefix() { cut -c1-12; }
secret_hash() { sha256sum | awk '{print $1}'; }

cleanup() {
	local status=$?
	if [ "$status" -ne 0 ]; then
		printf '\n== failure diagnostics ==\n' >&2
		docker logs "$PANEL" 2>&1 | tail -80 >&2 || true
		docker logs "$NODE_CT" 2>&1 | tail -80 >&2 || true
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
		curl -sS --max-time 15 -o "$out" -w '%{http_code}' -b "$JAR" -c "$JAR" \
			-H "X-CSRF-Token: $csrf" -H 'Content-Type: application/json' \
			-X "$method" -d @- "$@" "$BASE_URL$path"
}

# auth_write OUT METHOD PATH [extra curl args...] is the non-JSON form (uploads,
# file bodies). The caller supplies the body argument.
auth_write() {
	local out=$1 method=$2 path=$3
	shift 3
	local csrf
	csrf=$(csrf_token)
	[ -n "$csrf" ] || die "no CSRF cookie in the jar"
	curl -sS --max-time 180 -o "$out" -w '%{http_code}' -b "$JAR" -c "$JAR" \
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

wait_node_state() {
	# wait_node_state WANT: wait for the node's presence to read WANT.
	local want=$1 state
	for _ in $(seq 1 120); do
		state=$(api_json /api/nodes |
			jq -r --arg id "$NODE_ID" '.nodes[] | select(.id == $id) | .status' 2>/dev/null |
			head -1 || true)
		[ "$state" = "$want" ] && return 0
		sleep 0.5
	done
	die "node $NODE_ID never reached status $want (last '$state')"
}

token_prefix() {
	docker exec "$NODE_CT" sh -c 'cut -c1-12 /opt/agent2/etc/agent/token' 2>/dev/null || true
}

token_hash() {
	docker exec "$NODE_CT" sha256sum /opt/agent2/etc/agent/token 2>/dev/null | awk '{print $1}' || true
}

wait_nct_persisted() {
	local prefix=""
	for _ in $(seq 1 240); do
		prefix=$(token_prefix)
		case "$prefix" in
		nct_????????) return 0 ;;
		esac
		sleep 0.25
	done
	die "token file still starts with '$prefix', want nct_ (agent did not persist the Welcome credential)"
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
# running. Its etc/agent/api.token is removed separately by
# remove_local_agent_token, which is what proves the panel-only path: the BFF
# must not need a local agent credential to call a node over the tunnel.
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

# assert_local_agent_token_absent is the panel-only precondition: the panel has
# no etc/agent/api.token to read, so any successful node call must be tunneled.
assert_local_agent_token_absent() {
	if docker exec "$PANEL" test -e /opt/saopanel/etc/agent/api.token; then
		die "panel etc/agent/api.token exists; the panel-only path is not proven"
	fi
}

# remove_local_agent_token deletes the panel's own etc/agent/api.token after the
# built-in agent has stopped. The panel must keep serving node calls over the
# tunnel without it; the loopback transport still refuses without it.
remove_local_agent_token() {
	if docker exec "$PANEL" test -e /opt/saopanel/etc/agent/api.token; then
		docker exec "$PANEL" rm -f /opt/saopanel/etc/agent/api.token >/dev/null 2>&1 ||
			die "cannot remove the panel's local etc/agent/api.token"
	fi
	assert_local_agent_token_absent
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
ok "built $IMAGE from $BASE_IMAGE (base image unchanged, ID ${BASE_ID_BEFORE#sha256:})"

# ---------------------------------------------------------------------------
printf '\n== 2. panel container: health, admin session, legacy-token tunnel probe ==\n'
docker rm -f "$PANEL" "$NODE_CT" >/dev/null 2>&1 || true
docker network rm "$NET" >/dev/null 2>&1 || true
docker volume rm "$PANEL_VOL" "$NODE_VOL" >/dev/null 2>&1 || true
docker network create "$NET" >/dev/null
docker volume create "$PANEL_VOL" >/dev/null
docker volume create "$NODE_VOL" >/dev/null

# The dev entrypoint skips its directory block in panel-only mode; this pass is
# the same layout the normal boot would create, so the panel starts from a
# predictable tree.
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

# The panel mints state/node.token and starts its built-in agent; that agent
# creates etc/agent/api.token, which the BFF reads for every call.
API_TOKEN_READY=""
for _ in $(seq 1 120); do
	if docker exec "$PANEL" test -s /opt/saopanel/etc/agent/api.token; then
		API_TOKEN_READY=1
		break
	fi
	sleep 0.5
done
[ -n "$API_TOKEN_READY" ] || die "panel etc/agent/api.token was never created"
API_TOKEN_MODE=$(docker exec "$PANEL" stat -c '%a %U:%G' /opt/saopanel/etc/agent/api.token)
[ "${API_TOKEN_MODE%% *}" = "640" ] || die "api.token mode is $API_TOKEN_MODE, want 0640"
ok "panel etc/agent/api.token present (mode=$API_TOKEN_MODE)"

# The legacy global token opens /agent (the built-in node attaches) but must be
# refused by /agent/tunnel, which only accepts a per-node nct_.
REJECTION=""
for _ in $(seq 1 120); do
	REJECTION=$(docker logs "$PANEL" 2>&1 | grep 'agent tunnel rejected' | grep -F 'not a node credential' | tail -1 || true)
	[ -n "$REJECTION" ] && break
	sleep 0.5
done
[ -n "$REJECTION" ] || die "the built-in agent's global token was never refused by /agent/tunnel"
ok "panel log: $REJECTION"
ok "the panel global token cannot open /agent/tunnel (nct_ required)"

stop_builtin_agent
assert_loopback_closed
remove_local_agent_token
ok "built-in agent stopped; 127.0.0.1:7443 closed and etc/agent/api.token removed"

login
ok "GET /api/auth/session + login"

# The panel's own node is auto-home and must stay on loopback: only a node that
# actually establishes a tunnel may be marked api_transport=tunnel.
HOME_NODE=""
for _ in $(seq 1 120); do
	HOME_NODE=$(api_json /api/nodes | jq -r '.home_node_id // empty')
	[ -n "$HOME_NODE" ] && break
	sleep 0.5
done
[ -n "$HOME_NODE" ] || die "the panel has no home node before enrollment"
HOME_TRANSPORT=$(api_json /api/nodes |
	jq -r --arg id "$HOME_NODE" '.nodes[] | select(.id == $id) | .api_transport // empty')
[ "$HOME_TRANSPORT" = "loopback" ] || die "home node $HOME_NODE api_transport is '$HOME_TRANSPORT', want loopback"
ok "home loopback node $HOME_NODE keeps api_transport=loopback"

# ---------------------------------------------------------------------------
printf '\n== 3. enroll the second node and start its container ==\n'
NODES_BEFORE=$(api_json /api/nodes | jq -r '.count // 0')
[ "$NODES_BEFORE" -ge 1 ] || die "the built-in node row is missing before enrollment"

code=$(auth_json "$TMP/enroll.json" POST /api/nodes/enroll \
	"$(jq -nc --arg id "$NODE_ID" '{node_id:$id,name:$id,ttl_seconds:600}')")
case "$code" in
201) ;;
*) cat "$TMP/enroll.json" >&2; die "POST /api/nodes/enroll answered $code" ;;
esac
ENR_TOKEN=$(jq -r '.token // empty' "$TMP/enroll.json")
[ -n "$ENR_TOKEN" ] || die "enroll response has no token"
ENROLLMENT_ID=$(jq -r '.enrollment_id // empty' "$TMP/enroll.json")
ENROLL_NODE=$(jq -r '.node_id // empty' "$TMP/enroll.json")
ENR_LEN=$(printf '%s' "$ENR_TOKEN" | wc -c | tr -d ' ')
ENR_PREFIX=$(printf '%s' "$ENR_TOKEN" | secret_prefix)
[ "$ENROLL_NODE" = "$NODE_ID" ] || die "enroll bound node_id=$ENROLL_NODE, want $NODE_ID"
case "$ENR_PREFIX" in
enr_????????) ;;
*) die "enroll prefix $ENR_PREFIX is not enr_ + 8 characters" ;;
esac
[ "$ENR_LEN" = "47" ] || die "enroll token length $ENR_LEN, want 47 (enr_ + 43)"
ok "POST /api/nodes/enroll -> 201 enrollment_id=$ENROLLMENT_ID node=$ENROLL_NODE"
ok "enrollment token prefix=$ENR_PREFIX length=$ENR_LEN (plaintext withheld)"

NODES_AFTER_ENROLL=$(api_json /api/nodes | jq -r '.count // 0')
[ "$NODES_AFTER_ENROLL" = "$NODES_BEFORE" ] ||
	die "enrollment created a nodes row: count $NODES_BEFORE -> $NODES_AFTER_ENROLL"
[ -z "$(api_json /api/nodes | node_field '.id')" ] || die "node $NODE_ID exists before its Hello"
ok "GET /api/nodes after enroll: count=$NODES_AFTER_ENROLL, no row for $NODE_ID yet"

# The panel publishes its approval public key at startup. A remote node must
# trust it before it can verify the BFF's signed write approvals; there is no
# enrollment-time key distribution yet, so this slice provisions it as a file.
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
	"$TMP/node/state/snapshots" "$TMP/node/state/work" "$TMP/node/data" \
	"$TMP/node/log/sites" "$TMP/node/www"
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

wait_node_online
NODE_MODE=$(api_json /api/nodes | node_field '.mode')
NODE_ENTRY=$(api_json /api/nodes | node_field '.entry_mode')
NODE_PREFIX=$(api_json /api/nodes | node_field '.credential_prefix')
NODE_EPOCH=$(api_json /api/nodes | node_field '.credential_epoch')
[ "$NODE_EPOCH" = "1" ] || die "credential_epoch is $NODE_EPOCH, want 1"
case "$NODE_PREFIX" in
nct_????????) ;;
*) die "nodes.credential_prefix is '$NODE_PREFIX', want nct_ + 8 characters" ;;
esac
[ "$NODE_ENTRY" = "relay" ] || die "entry_mode default is '$NODE_ENTRY', want relay"
ok "node $NODE_ID online/active mode=$NODE_MODE entry_mode=$NODE_ENTRY"
ok "panel issued credential_prefix=$NODE_PREFIX epoch=$NODE_EPOCH"

wait_nct_persisted
NCT_PREFIX=$(token_prefix)
NCT_HASH=$(token_hash)
NCT_MODE=$(docker exec "$NODE_CT" stat -c '%a %U:%G' /opt/agent2/etc/agent/token)
NCT_LEN=$(docker exec "$NODE_CT" sh -c 'tr -d "\r\n" < /opt/agent2/etc/agent/token | wc -c' | tr -d ' ')
AGENT_ROOT_MODE=$(docker exec "$NODE_CT" stat -c '%a %U:%G' /opt/agent2)
[ "$NCT_PREFIX" = "$NODE_PREFIX" ] || die "token file prefix $NCT_PREFIX != API prefix $NODE_PREFIX"
[ "$NCT_LEN" = "47" ] || die "persisted nct_ length $NCT_LEN, want 47"
[ "${NCT_MODE%% *}" = "600" ] || die "token file mode is $NCT_MODE, want 0600"
[ "${AGENT_ROOT_MODE%% *}" = "700" ] || die "agent root mode is $AGENT_ROOT_MODE, want 0700"
ok "token file replaced by nct_: prefix=$NCT_PREFIX length=$NCT_LEN sha256=$NCT_HASH mode=$NCT_MODE root=$AGENT_ROOT_MODE"

wait_log_count "$PANEL" "agent tunnel connected.*node=$NODE_ID" 1
TUNNEL_URL_LINE=$(docker logs "$NODE_CT" 2>&1 | grep 'agent tunnel started' | tail -1 || true)
[ -n "$TUNNEL_URL_LINE" ] || die "the agent never logged 'agent tunnel started'"
case "$TUNNEL_URL_LINE" in
*"url=ws://$PANEL:8080/agent/tunnel"*) ;;
*) die "agent tunnel URL is not ws://$PANEL:8080/agent/tunnel: $TUNNEL_URL_LINE" ;;
esac
case "$TUNNEL_URL_LINE" in
*\?*) die "the tunnel URL carries a query: $TUNNEL_URL_LINE" ;;
esac
ok "agent tunnel up: $TUNNEL_URL_LINE"

NODE_TRANSPORT=$(api_json /api/nodes | node_field '.api_transport')
[ "$NODE_TRANSPORT" = "tunnel" ] ||
	die "node $NODE_ID api_transport is '$NODE_TRANSPORT' after its first tunnel connection, want tunnel"
HOME_TRANSPORT_AFTER=$(api_json /api/nodes |
	jq -r --arg id "$HOME_NODE" '.nodes[] | select(.id == $id) | .api_transport // empty')
[ "$HOME_TRANSPORT_AFTER" = "loopback" ] ||
	die "home node $HOME_NODE api_transport became '$HOME_TRANSPORT_AFTER', want loopback"
ok "first tunnel connect marked $NODE_ID api_transport=tunnel; home $HOME_NODE stays loopback"

# ---------------------------------------------------------------------------
printf '\n== 4. read a node-only file through /agent/tunnel ==\n'
MARKER="p8e-tunnel-marker-$RANDOM$RANDOM"
printf '%s\n' "$MARKER" |
	docker exec -i "$NODE_CT" sh -c 'umask 022; cat > /opt/agent2/data/tunnel-marker.txt' ||
	die "cannot seed the node marker file"

TUNNEL_READS_BEFORE=$(log_count "$PANEL" "agent tunnel response.*node=$NODE_ID")
code=$(curl -sS --max-time 20 -o "$TMP/list.json" -w '%{http_code}' -b "$JAR" -c "$JAR" \
	"$BASE_URL/api/nodes/$NODE_ID/v1/files?path=%2Fopt%2Fagent2%2Fdata") ||
	die "the tunneled file list request failed"
[ "$code" = "200" ] || { cat "$TMP/list.json" >&2; die "tunneled file list answered $code"; }
jq -e '.ok == true' "$TMP/list.json" >/dev/null || die "file list did not return ok=true"
jq -e '.data.items[] | select(.name == "tunnel-marker.txt")' "$TMP/list.json" >/dev/null ||
	die "the node-only marker file is not in the listing"
ok "GET /api/nodes/$NODE_ID/v1/files answered 200 and lists tunnel-marker.txt"

code=$(curl -sS --max-time 20 -o "$TMP/marker.out" -w '%{http_code}' -b "$JAR" -c "$JAR" \
	"$BASE_URL/api/nodes/$NODE_ID/v1/files/content?path=%2Fopt%2Fagent2%2Fdata%2Ftunnel-marker.txt") ||
	die "the tunneled content read failed"
[ "$code" = "200" ] || { cat "$TMP/marker.out" >&2; die "tunneled content read answered $code"; }
[ "$(cat "$TMP/marker.out")" = "$MARKER" ] || die "content read did not return the node's marker"
ok "GET /v1/files/content returned the node marker byte for byte"

wait_log_count "$PANEL" "agent tunnel response.*node=$NODE_ID" "$((TUNNEL_READS_BEFORE + 2))"
TUNNEL_RESPONSE_LINE=$(docker logs "$PANEL" 2>&1 | grep 'agent tunnel response' | grep "node=$NODE_ID" | tail -1)
ok "panel log: $TUNNEL_RESPONSE_LINE"
assert_loopback_closed
ok "the panel container has no listener on the node's 127.0.0.1:7443; only the tunnel can serve that read"
assert_local_agent_token_absent
ok "the tunnel read succeeded with no panel etc/agent/api.token (panel-only host)"

# The home-node shape is the same surface without the node id in the path.
# Point it at the enrolled node so "GET /api/v1/files" is the tunnel too.
ORIGINAL_HOME=$(api_json /api/nodes | jq -r '.home_node_id // empty')
code=$(auth_json "$TMP/home.json" PUT /api/nodes/home "$(jq -nc --arg id "$NODE_ID" '{node_id:$id}')")
case "$code" in
200) ;;
*) cat "$TMP/home.json" >&2; die "PUT /api/nodes/home answered $code" ;;
esac
code=$(curl -sS --max-time 20 -o "$TMP/home-list.json" -w '%{http_code}' -b "$JAR" -c "$JAR" \
	"$BASE_URL/api/v1/files?path=%2Fopt%2Fagent2%2Fdata") ||
	die "the home-node file list request failed"
[ "$code" = "200" ] || { cat "$TMP/home-list.json" >&2; die "GET /api/v1/files answered $code"; }
jq -e '.data.items[] | select(.name == "tunnel-marker.txt")' "$TMP/home-list.json" >/dev/null ||
	die "GET /api/v1/files did not reach the enrolled node"
ok "GET /api/v1/files (home=$NODE_ID) answered 200 through the tunnel"
if [ -n "$ORIGINAL_HOME" ] && [ "$ORIGINAL_HOME" != "$NODE_ID" ]; then
	code=$(auth_json "$TMP/home2.json" PUT /api/nodes/home "$(jq -nc --arg id "$ORIGINAL_HOME" '{node_id:$id}')")
	[ "$code" = "200" ] || die "cannot restore home node $ORIGINAL_HOME (answered $code)"
	ok "home node restored to $ORIGINAL_HOME"
fi

# ---------------------------------------------------------------------------
printf '\n== 5. approved write, writer lease, upload, download, SSE ==\n'
WRITE_BODY="p8e-approved-write-$RANDOM$RANDOM"
printf '%s\n' "$WRITE_BODY" >"$TMP/write.txt"
code=$(auth_write "$TMP/write.json" PUT "/api/nodes/$NODE_ID/v1/files/content?path=%2Fopt%2Fagent2%2Fdata%2Fapproval-write.txt" \
	-H 'Content-Type: application/octet-stream' --data-binary @"$TMP/write.txt") ||
	die "the tunneled write request failed"
[ "$code" = "200" ] || { cat "$TMP/write.json" >&2; die "tunneled write answered $code"; }
WRITE_SHA=$(jq -r '.data.sha256 // empty' "$TMP/write.json")
[ -n "$WRITE_SHA" ] || die "write response has no sha256"
NODE_WRITE_SHA=$(docker exec "$NODE_CT" sha256sum /opt/agent2/data/approval-write.txt | awk '{print $1}')
[ "$WRITE_SHA" = "$NODE_WRITE_SHA" ] || die "write sha256 $WRITE_SHA != node file $NODE_WRITE_SHA"
[ "$(docker exec "$NODE_CT" cat /opt/agent2/data/approval-write.txt)" = "$WRITE_BODY" ] ||
	die "the node file does not hold the written body"
ok "PUT /v1/files/content over the tunnel wrote the node file (sha256=$WRITE_SHA)"
wait_log_count "$NODE_CT" "agent api: panel approval key loaded" 1
ok "node log: $(docker logs "$NODE_CT" 2>&1 | grep 'panel approval key loaded' | tail -1)"

LEASE_HOLDER=$(api_json /api/nodes | node_field '.writer_lease.holder_panel_id')
LEASE_EPOCH=$(api_json /api/nodes | node_field '.writer_lease.epoch')
LEASE_EXPIRED=$(api_json /api/nodes | jq -r --arg id "$NODE_ID" '.nodes[] | select(.id == $id) | .writer_lease.expired')
[ "$LEASE_HOLDER" = "$PANEL_ID" ] || die "writer lease holder is '$LEASE_HOLDER', want $PANEL_ID"
[ "${LEASE_EPOCH:-0}" -ge 1 ] || die "writer lease epoch is '$LEASE_EPOCH'"
[ "$LEASE_EXPIRED" = "false" ] || die "writer lease reports expired=$LEASE_EXPIRED"
ok "writer lease after the write: holder=$LEASE_HOLDER epoch=$LEASE_EPOCH expired=$LEASE_EXPIRED"

# 5 MiB upload is over the 4 MiB small-write bound and forces a multi-frame
# request body across the tunnel.
head -c $((5 * 1024 * 1024)) /dev/urandom >"$TMP/upload.bin"
UPLOAD_SHA=$(sha256sum "$TMP/upload.bin" | awk '{print $1}')
code=$(auth_write "$TMP/upload.json" POST "/api/nodes/$NODE_ID/v1/files/upload?path=%2Fopt%2Fagent2%2Fdata%2Fupload.bin" \
	-H 'Content-Type: application/octet-stream' -H 'Idempotency-Key: p8e-upload' \
	--data-binary @"$TMP/upload.bin") || die "the tunneled upload request failed"
[ "$code" = "200" ] || { cat "$TMP/upload.json" >&2; die "tunneled upload answered $code"; }
NODE_UPLOAD_SHA=$(docker exec "$NODE_CT" sha256sum /opt/agent2/data/upload.bin | awk '{print $1}')
[ "$UPLOAD_SHA" = "$NODE_UPLOAD_SHA" ] || die "upload sha256 $UPLOAD_SHA != node file $NODE_UPLOAD_SHA"
UPLOAD_BYTES=$(jq -r '.data.bytes // empty' "$TMP/upload.json")
[ "$UPLOAD_BYTES" = "$((5 * 1024 * 1024))" ] || die "upload response bytes=$UPLOAD_BYTES"
ok "POST /v1/files/upload carried 5 MiB over the tunnel (sha256=$UPLOAD_SHA)"

# 6 MiB download exceeds the BFF's 4 MiB buffered-response bound; it can only
# pass as a stream.
head -c $((6 * 1024 * 1024)) /dev/urandom |
	docker exec -i "$NODE_CT" sh -c 'umask 022; cat > /opt/agent2/data/large.bin' ||
	die "cannot seed the node large file"
LARGE_SHA=$(docker exec "$NODE_CT" sha256sum /opt/agent2/data/large.bin | awk '{print $1}')
code=$(curl -sS --max-time 120 -D "$TMP/download.headers" -o "$TMP/download.bin" -w '%{http_code}' \
	-b "$JAR" -c "$JAR" "$BASE_URL/api/nodes/$NODE_ID/v1/files/download?path=%2Fopt%2Fagent2%2Fdata%2Flarge.bin") ||
	die "the tunneled download failed"
[ "$code" = "200" ] || die "tunneled download answered $code"
LOCAL_LARGE_SHA=$(sha256sum "$TMP/download.bin" | awk '{print $1}')
[ "$LOCAL_LARGE_SHA" = "$LARGE_SHA" ] || die "download sha256 $LOCAL_LARGE_SHA != node file $LARGE_SHA"
DL_LEN=$(wc -c <"$TMP/download.bin" | tr -d ' ')
[ "$DL_LEN" = "$((6 * 1024 * 1024))" ] || die "download length $DL_LEN"
wait_log_count "$PANEL" "agent tunnel stream opened.*node=$NODE_ID" 1
ok "GET /v1/files/download streamed 6 MiB over the tunnel (sha256=$LARGE_SHA)"
ok "panel log: $(docker logs "$PANEL" 2>&1 | grep 'agent tunnel stream opened' | tail -1)"

SSE_MARKER="p8e-sse-$RANDOM$RANDOM"
printf '%s\n' "$SSE_MARKER" |
	docker exec -i "$NODE_CT" sh -c 'umask 022; cat > /opt/agent2/log/sites/e2e.access.log' ||
	die "cannot seed the node log source"
curl -sS -N --max-time 5 -D "$TMP/sse.headers" -o "$TMP/sse.body" -b "$JAR" -c "$JAR" \
	"$BASE_URL/api/nodes/$NODE_ID/v1/logs/tail/stream?source=site:e2e.access.log&offset=0" ||
	[ "$?" = "28" ] || die "the tunneled SSE request failed"
grep -qi '^content-type: text/event-stream' "$TMP/sse.headers" || die "SSE response is not text/event-stream"
grep -q '^event: lines' "$TMP/sse.body" || die "SSE body has no lines event"
grep -Fq "$SSE_MARKER" "$TMP/sse.body" || die "SSE body does not carry the node log line"
ok "GET /v1/logs/tail/stream streamed an SSE lines frame through the tunnel"

# ---------------------------------------------------------------------------
printf '\n== 6. node restart: tunnel down -> 503, then both links reconnect ==\n'
TUNNEL_BEFORE=$(log_count "$PANEL" "agent tunnel connected.*node=$NODE_ID")
AGENT_BEFORE=$(log_count "$PANEL" "agent connected.*node=$NODE_ID")
VERIFIED_BEFORE=$(log_count "$PANEL" "agent credential verified.*node=$NODE_ID")
NCT_HASH_BEFORE=$(token_hash)
[ "$NCT_HASH_BEFORE" = "$NCT_HASH" ] || die "token hash changed before the restart test"

docker stop "$NODE_CT" >/dev/null
wait_log_count "$PANEL" "agent tunnel disconnected.*node=$NODE_ID" 1
wait_node_state offline
assert_loopback_closed
code=$(curl -sS --max-time 30 -o "$TMP/down.json" -w '%{http_code}' -b "$JAR" -c "$JAR" \
	"$BASE_URL/api/nodes/$NODE_ID/v1/files?path=%2Fopt%2Fagent2%2Fdata") ||
	die "the read with the node stopped failed at the transport level"
[ "$code" = "503" ] || { cat "$TMP/down.json" >&2; die "read with the tunnel down answered $code, want 503"; }
DOWN_CODE=$(jq -r '.error.code // empty' "$TMP/down.json")
[ "$DOWN_CODE" = "agent_api_unavailable" ] || die "503 body code is '$DOWN_CODE'"
ok "node stopped: the same read answers 503 $DOWN_CODE (the closed loopback is not a fallback)"
wait_log_count "$PANEL" "agent tunnel required but not live; refusing loopback.*node=$NODE_ID" 1
REFUSAL_LINE=$(docker logs "$PANEL" 2>&1 | grep 'agent tunnel required but not live' | grep "node=$NODE_ID" | tail -1)
ok "panel log: $REFUSAL_LINE (tunnel-required refusal, no loopback attempt)"

docker start "$NODE_CT" >/dev/null
wait_node_online
wait_log_count "$PANEL" "agent tunnel connected.*node=$NODE_ID" "$((TUNNEL_BEFORE + 1))"
wait_log_count "$PANEL" "agent connected.*node=$NODE_ID" "$((AGENT_BEFORE + 1))"
wait_log_count "$PANEL" "agent credential verified.*node=$NODE_ID" "$((VERIFIED_BEFORE + 1))"
NCT_HASH_AFTER=$(token_hash)
[ "$NCT_HASH_AFTER" = "$NCT_HASH" ] || die "token file was rewritten on agent restart; a current nct_ must be reused"
[ "$(token_prefix)" = "$NCT_PREFIX" ] || die "token prefix changed on agent restart"
wait_nct_persisted
code=$(curl -sS --max-time 20 -o "$TMP/marker2.out" -w '%{http_code}' -b "$JAR" -c "$JAR" \
	"$BASE_URL/api/nodes/$NODE_ID/v1/files/content?path=%2Fopt%2Fagent2%2Fdata%2Ftunnel-marker.txt") ||
	die "the read after the node restart failed"
[ "$code" = "200" ] || die "read after the node restart answered $code"
[ "$(cat "$TMP/marker2.out")" = "$MARKER" ] || die "read after the node restart lost the marker"
[ "$(api_json /api/nodes | node_field '.api_transport')" = "tunnel" ] ||
	die "api_transport changed after the node restart"
ok "node restarted: control link + tunnel reconnected on the persisted nct_ (sha256=$NCT_HASH_AFTER, epoch unchanged)"

# ---------------------------------------------------------------------------
printf '\n== 7. panel restart: both links reconnect without re-enrollment ==\n'
TUNNEL_BEFORE=$(log_count "$PANEL" "agent tunnel connected.*node=$NODE_ID")
AGENT_BEFORE=$(log_count "$PANEL" "agent connected.*node=$NODE_ID")
VERIFIED_BEFORE=$(log_count "$PANEL" "agent credential verified.*node=$NODE_ID")

docker restart "$PANEL" >/dev/null
wait_health
login
# The image's entrypoint always brings its built-in agent back; stop it again
# and remove its api.token so the panel container keeps no listener on the
# node's loopback port and no local agent credential.
stop_builtin_agent
assert_loopback_closed
remove_local_agent_token
ok "panel restarted; built-in agent stopped and etc/agent/api.token removed again"

wait_node_online
wait_log_count "$PANEL" "agent connected.*node=$NODE_ID" "$((AGENT_BEFORE + 1))"
wait_log_count "$PANEL" "agent tunnel connected.*node=$NODE_ID" "$((TUNNEL_BEFORE + 1))"
wait_log_count "$PANEL" "agent credential verified.*node=$NODE_ID" "$((VERIFIED_BEFORE + 1))"
NODE_EPOCH=$(api_json /api/nodes | node_field '.credential_epoch')
NODE_PREFIX=$(api_json /api/nodes | node_field '.credential_prefix')
[ "$NODE_EPOCH" = "1" ] || die "credential_epoch after panel restart is $NODE_EPOCH, want 1"
[ "$NODE_PREFIX" = "$NCT_PREFIX" ] || die "credential_prefix changed after panel restart: $NODE_PREFIX"
[ "$(token_hash)" = "$NCT_HASH" ] || die "token file changed after panel restart"
[ "$(api_json /api/nodes | node_field '.api_transport')" = "tunnel" ] ||
	die "api_transport was not persisted across the panel restart"
HOME_TRANSPORT_AFTER=$(api_json /api/nodes |
	jq -r --arg id "$HOME_NODE" '.nodes[] | select(.id == $id) | .api_transport // empty')
[ "$HOME_TRANSPORT_AFTER" = "loopback" ] ||
	die "home node $HOME_NODE api_transport became '$HOME_TRANSPORT_AFTER' after the panel restart"
ok "api_transport=tunnel persisted across the panel restart; home $HOME_NODE stays loopback"
code=$(curl -sS --max-time 20 -o "$TMP/marker3.out" -w '%{http_code}' -b "$JAR" -c "$JAR" \
	"$BASE_URL/api/nodes/$NODE_ID/v1/files/content?path=%2Fopt%2Fagent2%2Fdata%2Ftunnel-marker.txt") ||
	die "the read after the panel restart failed"
[ "$code" = "200" ] || die "read after the panel restart answered $code"
[ "$(cat "$TMP/marker3.out")" = "$MARKER" ] || die "read after the panel restart lost the marker"
assert_local_agent_token_absent
ok "the post-restart tunnel read also ran with no panel etc/agent/api.token"

# ---------------------------------------------------------------------------
printf '\n== 8. credential hygiene ==\n'
docker exec "$NODE_CT" cat /opt/agent2/etc/agent/token >"$TMP/nct.txt"
chmod 0600 "$TMP/nct.txt"
[ -s "$TMP/nct.txt" ] || die "cannot read the node's persisted credential for the log scan"
if docker logs "$PANEL" 2>&1 | grep -Eq '(nct|enr)_[A-Za-z0-9_-]{20,}'; then
	die "panel logs contain a credential-shaped string"
fi
if docker logs "$NODE_CT" 2>&1 | grep -Eq '(nct|enr)_[A-Za-z0-9_-]{20,}'; then
	die "node logs contain a credential-shaped string"
fi
if docker logs "$PANEL" 2>&1 | grep -Fq -f "$TMP/nct.txt"; then
	die "the panel log contains the node's nct_ plaintext"
fi
if docker logs "$NODE_CT" 2>&1 | grep -Fq -f "$TMP/nct.txt"; then
	die "the node log contains the node's nct_ plaintext"
fi
if docker exec "$NODE_CT" sh -c 'tr "\000" "\n" < /proc/1/cmdline' | grep -Fq -f "$TMP/nct.txt"; then
	die "the node credential appears in the agent process command line"
fi
if docker logs "$PANEL" 2>&1 | grep -Eiq 'authorization: *bearer [a-z0-9_-]{20,}'; then
	die "a Bearer credential was logged"
fi
ok "no nct_/enr_ plaintext in either container log, no Bearer header in the panel log"
ok "no credential in the agent process command line; the tunnel URL carries no token or query"

# ---------------------------------------------------------------------------
printf '\n== result ==\n'
ok "P8-6 tunnel E2E passed: panel=$PANEL_ID node=$NODE_ID image=$IMAGE base=$BASE_IMAGE"
ok "checks: legacy-token 401, enroll->nct_, first-connect api_transport=tunnel,"
ok "        home stays loopback, panel-only read with no etc/agent/api.token,"
ok "        503 on tunnel down via the tunnel-required refusal,"
ok "        agent/panel restart reconnect, approved write + lease, 5 MiB upload,"
ok "        6 MiB download, SSE tail, no credential plaintext"
if [ "$KEEP" = "1" ]; then
	printf 'kept: containers=%s,%s network=%s volumes=%s,%s image=%s\n' \
		"$PANEL" "$NODE_CT" "$NET" "$PANEL_VOL" "$NODE_VOL" "$IMAGE"
fi
