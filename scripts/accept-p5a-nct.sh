#!/usr/bin/env bash
# P5a acceptance: per-node nct_ credentials end to end.
#
# The image under test is built from the current checkout, not from a release
# artifact: the two binaries are compiled with .toolchain/go and copied onto
# saopanel:formal-latest. formal-latest itself is never modified.
#
# Runtime shape. The production entrypoint starts the panel and one agent, then
# exits the whole container when the agent dies, so it cannot restart the agent
# while the panel stays up. This script therefore starts the same entrypoint with
# SAOPANEL_AGENT=off (panel only) and supervises the built-in agent itself. The
# panel process is never restarted: the node token on disk changes while the
# panel keeps the old panel-wide token in memory, which is exactly what proves
# the new nct_ secret is authenticated as a per-node credential.
#
# What is verified:
#   1. rotate returns nct_<43 chars> with prefix/epoch and updates the API
#      projection of nodes.credential_prefix / credential_epoch;
#   2. the agent token file is replaced (0600, same 32 random bytes hashed);
#   3. a restarted agent connects with the nct_ secret: the panel logs
#      "agent credential verified" (node + epoch + status, never the token);
#   4. revoke answers 204, the node goes offline and the agent never gets a
#      successful "link up" again while it keeps retrying.
#
# Usage:
#   bash scripts/accept-p5a-nct.sh              # clean up on exit
#   KEEP=1 bash scripts/accept-p5a-nct.sh       # keep container/volume/image
#
# Requirements: docker, curl, jq, the .toolchain/go tree in this checkout.
set -euo pipefail

BASE_URL=${BASE_URL:-http://127.0.0.1:18098}
HOST_PORT=${HOST_PORT:-18098}
CONTAINER=${CONTAINER:-p5a-nct}
VOLUME=${VOLUME:-p5a-nct-root}
IMAGE=${IMAGE:-saopanel:p5a-nct}
BASE_IMAGE=${BASE_IMAGE:-saopanel:formal-latest}
ADMIN_USER=${ADMIN_USER:-admin}
ADMIN_PASS=${ADMIN_PASS:-P5a-nct-pass-2026}
KEEP=${KEEP:-0}

ROOT=$(cd "$(dirname "$0")/.." && pwd)
GO=${GO:-"$ROOT/.toolchain/go/bin/go"}
GOPATH=${GOPATH:-"$ROOT/.toolchain/gopath"}
GOCACHE=${GOCACHE:-"$ROOT/.toolchain/gocache"}

TMP=$(mktemp -d "${TMPDIR:-/tmp}/p5a-nct.XXXXXX")
# BuildKit writes its activity marker under DOCKER_CONFIG; keep that writable
# even when the caller runs with a read-only HOME.
export DOCKER_CONFIG=${DOCKER_CONFIG:-"$TMP/docker-config"}
mkdir -p "$DOCKER_CONFIG"
JAR=$TMP/cookies.jar
ROTATE_JSON=$TMP/rotate.json
AGENT_LOG=/tmp/p5a-agent.log
ok() { printf 'PASS %s\n' "$*"; }
info() { printf 'INFO %s\n' "$*"; }
die() {
	printf 'FAIL %s\n' "$*" >&2
	exit 1
}

cleanup() {
	local status=$?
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

# api_json PATH prints the GET body. The cookie jar is updated in place so the
# CSRF cookie survives login.
api_json() {
	curl -sS --max-time 10 -b "$JAR" -c "$JAR" "$BASE_URL$1"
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
		curl -sS --max-time 10 -o "$out" -w '%{http_code}' -b "$JAR" -c "$JAR" \
			-H "X-CSRF-Token: $csrf" -H 'Content-Type: application/json' \
			-X "$method" -d @- "$@" "$BASE_URL$path"
}

json_get() {
	# json_get FILE JQ_EXPR
	jq -r "$2 // empty" "$1" 2>/dev/null || true
}

node_expr() {
	printf '.nodes[] | select(.id == $id) | %s // empty' "$1"
}

# ---------------------------------------------------------------------------
printf '== 1. build the current tree and the temporary image ==\n'
[ -x "$GO" ] || die "go toolchain not found at $GO"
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
ok "built $IMAGE from $BASE_IMAGE (base image unchanged)"

docker rm -f "$CONTAINER" >/dev/null 2>&1 || true
docker volume rm "$VOLUME" >/dev/null 2>&1 || true
docker volume create "$VOLUME" >/dev/null

# Panel-only mode skips the entrypoint's directory/chown block, so prepare the
# same layout the normal entrypoint would create before the panel starts.
docker run --rm -v "$VOLUME:/opt/saopanel" --entrypoint sh "$IMAGE" -c '
set -eu
mkdir -p /opt/saopanel/state/site-conf /opt/saopanel/state/site-trash \
	/opt/saopanel/state/certs /opt/saopanel/state/acme /opt/saopanel/state/backups \
	/opt/saopanel/state/snapshots /opt/saopanel/state/work /opt/saopanel/state/secrets \
	/opt/saopanel/log/sites /opt/saopanel/log/apps /opt/saopanel/log/audit \
	/opt/saopanel/data /opt/saopanel/etc/agent /opt/saopanel/share/manifests \
	/opt/saopanel/www /opt/saopanel/apps
chown -R saopanel:saopanel /opt/saopanel/state /opt/saopanel/data /opt/saopanel/log /opt/saopanel/share
chmod 0750 /opt/saopanel/state /opt/saopanel/log /opt/saopanel/log/sites /opt/saopanel/log/apps
chmod 0700 /opt/saopanel/state/secrets /opt/saopanel/state/certs
chown root:saopanel /opt/saopanel/etc/agent
chmod 1770 /opt/saopanel/etc/agent
chown -R www-php:www-php /opt/saopanel/www
' >/dev/null || die "volume preparation failed"
ok "prepared $VOLUME for the panel-only entrypoint"

# ---------------------------------------------------------------------------
printf '\n== 2. start the panel and wait for health/setup/login ==\n'
docker run -d --name "$CONTAINER" \
	-p "$HOST_PORT:8080" \
	-v "$VOLUME:/opt/saopanel" \
	-e SAOPANEL_ENTRANCE=off \
	-e SAOPANEL_AGENT=off \
	-e SAOPANEL_LOG_LEVEL=debug \
	"$IMAGE" >/dev/null || die "docker run failed"

healthy=""
for _ in $(seq 1 80); do
	if curl -fsS --max-time 2 "$BASE_URL/healthz" >/dev/null 2>&1; then
		healthy=1
		break
	fi
	if ! docker inspect -f '{{.State.Running}}' "$CONTAINER" 2>/dev/null | grep -q true; then
		docker logs "$CONTAINER" 2>&1 | tail -40 >&2 || true
		die "panel container exited before /healthz"
	fi
	sleep 0.5
done
[ -n "$healthy" ] || die "panel did not become healthy"
ok "panel healthy at $BASE_URL/healthz (container $CONTAINER)"

session_code=$(curl -sS --max-time 10 -o "$TMP/session.json" -w '%{http_code}' \
	-c "$JAR" -b "$JAR" "$BASE_URL/api/auth/session")
[ "$session_code" = "200" ] || die "session bootstrap answered $session_code"
setup_required=$(json_get "$TMP/session.json" '.setup_required')

if [ "$setup_required" = "true" ]; then
	code=$(auth_json "$TMP/setup.json" POST /api/auth/setup \
		"$(jq -nc --arg u "$ADMIN_USER" --arg p "$ADMIN_PASS" '{username:$u,password:$p}')")
	case "$code" in
	200) ok "administrator created via /api/auth/setup" ;;
	409) info "administrator already exists (reused volume)" ;;
	*) cat "$TMP/setup.json" >&2; die "setup answered $code" ;;
	esac
else
	info "administrator already present"
fi

code=$(auth_json "$TMP/login.json" POST /api/auth/login \
	"$(jq -nc --arg u "$ADMIN_USER" --arg p "$ADMIN_PASS" '{username:$u,password:$p}')")
case "$code" in
200) ok "login as $ADMIN_USER succeeded" ;;
202) die "login requires a second factor; this acceptance cannot continue" ;;
*) cat "$TMP/login.json" >&2; die "login answered $code" ;;
esac

# ---------------------------------------------------------------------------
printf '\n== 3. register the home node ==\n'
# The panel-only entrypoint does not create agent.yaml; write the same config
# the normal entrypoint would generate.
umask 077
cat >"$TMP/agent.yaml" <<'YAML'
data_dir: "/opt/saopanel"
server: "ws://127.0.0.1:8080/agent"
site:
  site_conf_dir: "/opt/saopanel/state/site-conf"
  web_root: "/opt/saopanel/www"
  log_dir: "/opt/saopanel/log/sites"
  site_trash_dir: "/opt/saopanel/state/site-trash"
  cert_dir: "/opt/saopanel/state/certs"
  acme_root: "/opt/saopanel/state/acme"
YAML
umask 022
docker cp "$TMP/agent.yaml" "$CONTAINER:/opt/saopanel/etc/agent/agent.yaml" >/dev/null
docker exec "$CONTAINER" sh -c 'chown root:root /opt/saopanel/etc/agent/agent.yaml && chmod 0600 /opt/saopanel/etc/agent/agent.yaml'

# The panel mints state/node.token on startup; wait for it before the agent.
for _ in $(seq 1 60); do
	if docker exec "$CONTAINER" test -s /opt/saopanel/state/node.token >/dev/null 2>&1; then break; fi
	sleep 0.5
done
docker exec "$CONTAINER" test -s /opt/saopanel/state/node.token >/dev/null 2>&1 ||
	die "panel did not write state/node.token"

docker exec -d "$CONTAINER" sh -c 'exec /usr/local/bin/saopanel-agent -config /opt/saopanel/etc/agent/agent.yaml -token-file /opt/saopanel/state/node.token >>/tmp/p5a-agent.log 2>&1' ||
	die "cannot start the agent"

NODES_JSON=""
NODE_ID=""
for _ in $(seq 1 80); do
	NODES_JSON=$(api_json /api/nodes || true)
	NODE_ID=$(printf '%s' "$NODES_JSON" | jq -r '.nodes[0].id // empty' 2>/dev/null || true)
	[ -n "$NODE_ID" ] || {
		sleep 0.5
		continue
	}
	if printf '%s' "$NODES_JSON" | jq -e --arg id "$NODE_ID" '[.nodes[] | select(.id == $id) | .status == "online"] | any' >/dev/null 2>&1; then
		break
	fi
	sleep 0.5
done
[ -n "$NODE_ID" ] || die "no node registered"
NODE_STATUS=$(printf '%s' "$NODES_JSON" | jq -r --arg id "$NODE_ID" "$(node_expr .status)")
NODE_LIFECYCLE=$(printf '%s' "$NODES_JSON" | jq -r --arg id "$NODE_ID" "$(node_expr .lifecycle)")
NODE_HOME=$(printf '%s' "$NODES_JSON" | jq -r --arg id "$NODE_ID" "$(node_expr .home)")
PREFIX_BEFORE=$(printf '%s' "$NODES_JSON" | jq -r --arg id "$NODE_ID" "$(node_expr .credential_prefix)")
EPOCH_BEFORE=$(printf '%s' "$NODES_JSON" | jq -r --arg id "$NODE_ID" "$(node_expr .credential_epoch)")
[ "$NODE_STATUS" = "online" ] || die "node $NODE_ID did not come online"
ok "GET /api/nodes: id=$NODE_ID status=$NODE_STATUS lifecycle=$NODE_LIFECYCLE home=$NODE_HOME"
ok "before rotate: credential_prefix=${PREFIX_BEFORE:-<empty>} credential_epoch=$EPOCH_BEFORE"

# The agent's token file is the panel-wide token minted at startup. Record only
# its digest and prefix; the plaintext never reaches stdout.
OLD_HASH=$(docker exec "$CONTAINER" cat /opt/saopanel/state/node.token | tr -d '\r\n' | sha256sum | awk '{print $1}')
OLD_PREFIX=$(docker exec "$CONTAINER" cat /opt/saopanel/state/node.token | tr -d '\r\n' | cut -c1-12)
OLD_MODE=$(docker exec "$CONTAINER" ls -l /opt/saopanel/state/node.token | awk '{print $1, $3 ":" $4}')
ok "old token file: sha256=$OLD_HASH prefix=$OLD_PREFIX mode=$OLD_MODE"

# ---------------------------------------------------------------------------
printf '\n== 4. rotate to a per-node nct_ credential ==\n'
code=$(auth_json "$ROTATE_JSON" POST "/api/nodes/$NODE_ID/rotate" '{}')
[ "$code" = "200" ] || {
	cat "$ROTATE_JSON" >&2
	die "rotate answered $code"
}
ROTATE_NODE=$(json_get "$ROTATE_JSON" '.node_id')
ROTATE_PREFIX=$(json_get "$ROTATE_JSON" '.prefix')
ROTATE_EPOCH=$(json_get "$ROTATE_JSON" '.epoch')
TOKEN_LEN=$(jq -r '.token | length' "$ROTATE_JSON")
TOKEN_HASH=$(jq -j '.token' "$ROTATE_JSON" | sha256sum | awk '{print $1}')
[ "$ROTATE_NODE" = "$NODE_ID" ] || die "rotate returned node_id=$ROTATE_NODE, want $NODE_ID"
[ "$TOKEN_HASH" != "$OLD_HASH" ] || die "rotate returned the old panel-wide token"
case "$ROTATE_PREFIX" in
nct_????????) ;;
*) die "rotate prefix $ROTATE_PREFIX is not nct_ + 8 characters" ;;
esac
[ "$TOKEN_LEN" = "47" ] || die "rotate token length $TOKEN_LEN, want 47 (nct_ + 43)"
EXPECTED_EPOCH=$((EPOCH_BEFORE + 1))
[ "$ROTATE_EPOCH" = "$EXPECTED_EPOCH" ] || die "rotate epoch $ROTATE_EPOCH, want $EXPECTED_EPOCH"
ok "POST /api/nodes/$NODE_ID/rotate -> 200 node=$ROTATE_NODE prefix=$ROTATE_PREFIX epoch=$ROTATE_EPOCH len=$TOKEN_LEN"
ok "rotate token sha256=$TOKEN_HASH (plaintext withheld)"

NODES_JSON=$(api_json /api/nodes)
PREFIX_AFTER=$(printf '%s' "$NODES_JSON" | jq -r --arg id "$NODE_ID" "$(node_expr .credential_prefix)")
EPOCH_AFTER=$(printf '%s' "$NODES_JSON" | jq -r --arg id "$NODE_ID" "$(node_expr .credential_epoch)")
[ "$PREFIX_AFTER" = "$ROTATE_PREFIX" ] || die "nodes.credential_prefix=$PREFIX_AFTER, want $ROTATE_PREFIX"
[ "$EPOCH_AFTER" = "$ROTATE_EPOCH" ] || die "nodes.credential_epoch=$EPOCH_AFTER, want $ROTATE_EPOCH"
ok "GET /api/nodes after rotate: credential_prefix=$PREFIX_AFTER credential_epoch=$EPOCH_AFTER"
info "node_credentials history has no readable API/sqlite in the image; only the current projection above is recorded"

# ---------------------------------------------------------------------------
printf '\n== 5. replace the agent token file ==\n'
jq -j '.token' "$ROTATE_JSON" | docker exec -i "$CONTAINER" sh -c '
set -eu
umask 077
tmp=/opt/saopanel/state/node.token.nct
cat >"$tmp"
chmod 0600 "$tmp"
chown saopanel:saopanel "$tmp"
mv "$tmp" /opt/saopanel/state/node.token
' >/dev/null || die "writing the nct_ token file failed"

NEW_FILE_HASH=$(docker exec "$CONTAINER" cat /opt/saopanel/state/node.token | tr -d '\r\n' | sha256sum | awk '{print $1}')
NEW_MODE=$(docker exec "$CONTAINER" ls -l /opt/saopanel/state/node.token | awk '{print $1, $3 ":" $4}')
[ "$NEW_FILE_HASH" = "$TOKEN_HASH" ] || die "token file hash $NEW_FILE_HASH does not match rotate response"
ok "state/node.token replaced: sha256=$NEW_FILE_HASH mode=$NEW_MODE (matches rotate response)"

# ---------------------------------------------------------------------------
printf '\n== 6. restart the agent and require the nct_ path ==\n'
OLD_PID=$(docker exec "$CONTAINER" pgrep -a saopanel-agent | awk '{print $1}' | head -1 || true)
[ -n "$OLD_PID" ] || die "no running saopanel-agent to restart"
docker exec "$CONTAINER" kill -TERM "$OLD_PID" >/dev/null 2>&1 || die "cannot kill agent pid $OLD_PID"
for _ in $(seq 1 80); do
	state=$(docker exec "$CONTAINER" sh -c 'p=$(pgrep -a saopanel-agent | cut -d" " -f1 | head -1); if [ -z "$p" ]; then echo gone; else cut -d" " -f3 /proc/$p/stat 2>/dev/null || echo gone; fi')
	case "$state" in
	gone | Z) break ;;
	esac
	sleep 0.1
done
case "$state" in
gone | Z) ok "killed old agent pid=$OLD_PID (entrypoint does not respawn it; agent is supervised here)" ;;
*) die "old agent pid $OLD_PID is still running (state $state)" ;;
esac

docker exec "$CONTAINER" sh -c 'mv /tmp/p5a-agent.log /tmp/p5a-agent.initial.log 2>/dev/null || true; : > /tmp/p5a-agent.log'
PANEL_UP_BEFORE_RESTART=$(docker logs "$CONTAINER" 2>&1 | grep -c 'agent connected' || true)

docker exec -d "$CONTAINER" sh -c 'exec /usr/local/bin/saopanel-agent -config /opt/saopanel/etc/agent/agent.yaml -token-file /opt/saopanel/state/node.token >>/tmp/p5a-agent.log 2>&1' ||
	die "cannot start the restarted agent"

NEW_PID=""
NODES_JSON=""
for _ in $(seq 1 80); do
	NODES_JSON=$(api_json /api/nodes || true)
	status=$(printf '%s' "$NODES_JSON" | jq -r --arg id "$NODE_ID" "$(node_expr .status)" 2>/dev/null || true)
	NEW_PID=$(docker exec "$CONTAINER" pgrep -a saopanel-agent | awk '{print $1}' | head -1 || true)
	if [ "$status" = "online" ] && [ -n "$NEW_PID" ] && [ "$NEW_PID" != "$OLD_PID" ]; then
		break
	fi
	sleep 0.5
done
[ "$status" = "online" ] || die "restarted agent did not bring node $NODE_ID online (status=$status)"
ok "agent restarted pid=$OLD_PID -> $NEW_PID; node $NODE_ID online"

VERIFIED=""
for _ in $(seq 1 40); do
	VERIFIED=$(docker logs "$CONTAINER" 2>&1 | grep 'agent credential verified' | tail -1 || true)
	if [ -n "$VERIFIED" ]; then break; fi
	sleep 0.5
done
[ -n "$VERIFIED" ] || die "panel never logged 'agent credential verified' for the nct_ handshake"
case "$VERIFIED" in
*"node=$NODE_ID"*"epoch=$ROTATE_EPOCH"*"status=current"*) ;;
*) die "verified log line did not name node=$NODE_ID epoch=$ROTATE_EPOCH status=current: $VERIFIED" ;;
esac
ok "panel log: $VERIFIED"

CONNECTED_AFTER_RESTART=$(docker logs "$CONTAINER" 2>&1 | grep -c 'agent connected' || true)
[ "$CONNECTED_AFTER_RESTART" -gt "$PANEL_UP_BEFORE_RESTART" ] ||
	die "panel did not log a new agent connection after restart"
AGENT_LINK_UP=$(docker exec "$CONTAINER" grep 'link up' "$AGENT_LOG" | tail -1 || true)
[ -n "$AGENT_LINK_UP" ] || die "restarted agent never logged 'link up'"
ok "agent log: $AGENT_LINK_UP"

# ---------------------------------------------------------------------------
printf '\n== 7. revoke and require the node to stay offline ==\n'
code=$(auth_json "$TMP/revoke.json" POST "/api/nodes/$NODE_ID/revoke" '{}')
[ "$code" = "204" ] || {
	cat "$TMP/revoke.json" >&2
	die "revoke answered $code"
}
ok "POST /api/nodes/$NODE_ID/revoke -> 204"

REVOKED_AT=""
FINAL_STATUS=""
FINAL_LIFECYCLE=""
for _ in $(seq 1 60); do
	NODES_JSON=$(api_json /api/nodes || true)
	FINAL_STATUS=$(printf '%s' "$NODES_JSON" | jq -r --arg id "$NODE_ID" "$(node_expr .status)" 2>/dev/null || true)
	FINAL_LIFECYCLE=$(printf '%s' "$NODES_JSON" | jq -r --arg id "$NODE_ID" "$(node_expr .lifecycle)" 2>/dev/null || true)
	REVOKED_AT=$(printf '%s' "$NODES_JSON" | jq -r --arg id "$NODE_ID" "$(node_expr .revoked_at)" 2>/dev/null || true)
	if [ "$FINAL_STATUS" = "offline" ] && [ "$FINAL_LIFECYCLE" = "revoked" ]; then
		break
	fi
	sleep 0.5
done
[ "$FINAL_STATUS" = "offline" ] || die "node status after revoke is $FINAL_STATUS, want offline"
[ "$FINAL_LIFECYCLE" = "revoked" ] || die "node lifecycle after revoke is $FINAL_LIFECYCLE, want revoked"
ok "GET /api/nodes after revoke: status=$FINAL_STATUS lifecycle=$FINAL_LIFECYCLE revoked_at=$REVOKED_AT"

UP_BEFORE_REVOKE=$(docker exec "$CONTAINER" grep -c 'link up' "$AGENT_LOG" || true)
PANEL_CONNECTED_BEFORE_REVOKE=$(docker logs "$CONTAINER" 2>&1 | grep -c 'agent connected' || true)
REJECTED=""
for _ in $(seq 1 40); do
	REJECTED=$(docker logs "$CONTAINER" 2>&1 | grep 'agent credential rejected' | tail -1 || true)
	if [ -n "$REJECTED" ]; then break; fi
	sleep 0.5
done
[ -n "$REJECTED" ] || die "panel never logged 'agent credential rejected' after revoke"
ok "panel log: $REJECTED"

sleep 3
UP_AFTER_REVOKE=$(docker exec "$CONTAINER" grep -c 'link up' "$AGENT_LOG" || true)
PANEL_CONNECTED_AFTER_REVOKE=$(docker logs "$CONTAINER" 2>&1 | grep -c 'agent connected' || true)
[ "$UP_AFTER_REVOKE" = "$UP_BEFORE_REVOKE" ] || die "agent logged a new successful link up after revoke ($UP_BEFORE_REVOKE -> $UP_AFTER_REVOKE)"
[ "$PANEL_CONNECTED_AFTER_REVOKE" = "$PANEL_CONNECTED_BEFORE_REVOKE" ] ||
	die "panel accepted a new agent connection after revoke ($PANEL_CONNECTED_BEFORE_REVOKE -> $PANEL_CONNECTED_AFTER_REVOKE)"
AGENT_RETRY=$(docker exec "$CONTAINER" grep 'link down' "$AGENT_LOG" | tail -1 || true)
info "agent retry after revoke: ${AGENT_RETRY:-<none observed yet>}"
ok "no successful reconnect: agent link_up count $UP_BEFORE_REVOKE -> $UP_AFTER_REVOKE; panel agent_connected count $PANEL_CONNECTED_BEFORE_REVOKE -> $PANEL_CONNECTED_AFTER_REVOKE"

# ---------------------------------------------------------------------------
printf '\n== result ==\n'
ok "P5a nct_ rotate/restart/revoke acceptance passed"
if [ "$KEEP" = "1" ]; then
	printf 'kept: container=%s volume=%s image=%s\n' "$CONTAINER" "$VOLUME" "$IMAGE"
fi
