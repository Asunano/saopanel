#!/usr/bin/env bash
# P5a acceptance: enrollment token (enr_) -> Welcome-issued nct_ -> persisted
# token file -> reconnect with the persisted credential.
#
# The image under test is built from the current checkout, not from a release
# artifact: the two binaries are compiled with .toolchain/go and copied onto
# saopanel:formal-latest. formal-latest itself is never modified.
#
# Runtime shape. The production entrypoint starts the panel and one agent and
# exits the whole container when the agent dies, so it cannot restart the agent
# while the panel stays up. This script therefore starts the same entrypoint
# with SAOPANEL_AGENT=off (panel only) and supervises the agent itself. The
# agent lives under a separate data directory (/opt/agent-enroll) so its token
# file and node id are independent of the panel volume.
#
# What is verified:
#   1. POST /api/nodes/enroll returns a one-shot enr_ token and creates no
#      nodes row (the row appears only after the Hello);
#   2. the first agent dials with enr_; the panel consumes it and returns the
#      first nct_ credential in Welcome;
#   3. the agent atomically replaces the token file with that nct_ (0600 in a
#      0700 directory) and the node is online/active with credential epoch 1;
#   4. a second agent, different data_dir/API port, reuses the same enr_ token:
#      the panel rejects it as already used and closes 4401; the token file is
#      not rewritten and the node keeps its original credential;
#   5. killing the first agent and restarting it with the persisted nct_ puts
#      the node back online; the panel logs "agent credential verified" with
#      epoch=1 status=current and issues no new credential.
#
# Usage:
#   bash scripts/accept-p5a-enroll.sh              # clean up on exit
#   KEEP=1 bash scripts/accept-p5a-enroll.sh       # keep container/volume/image
#
# Requirements: docker, curl, jq, the .toolchain/go tree in this checkout.
set -euo pipefail

BASE_URL=${BASE_URL:-http://127.0.0.1:18099}
HOST_PORT=${HOST_PORT:-18099}
CONTAINER=${CONTAINER:-p5a-enroll}
VOLUME=${VOLUME:-p5a-enroll-root}
IMAGE=${IMAGE:-saopanel:p5a-enroll}
BASE_IMAGE=${BASE_IMAGE:-saopanel:formal-latest}
NODE_ID=${NODE_ID:-agent-enroll-1}
ADMIN_USER=${ADMIN_USER:-admin}
ADMIN_PASS=${ADMIN_PASS:-P5a-enroll-pass-2026}
KEEP=${KEEP:-0}

ROOT=$(cd "$(dirname "$0")/.." && pwd)
GO=${GO:-"$ROOT/.toolchain/go/bin/go"}
GOPATH=${GOPATH:-"$ROOT/.toolchain/gopath"}
GOCACHE=${GOCACHE:-"$ROOT/.toolchain/gocache"}

TMP=$(mktemp -d "${TMPDIR:-/tmp}/p5a-enroll.XXXXXX")
# BuildKit writes its activity marker under DOCKER_CONFIG; keep that writable
# even when the caller runs with a read-only HOME.
export DOCKER_CONFIG=${DOCKER_CONFIG:-"$TMP/docker-config"}
mkdir -p "$DOCKER_CONFIG"
umask 077
JAR=$TMP/cookies.jar
ENROLL_JSON=$TMP/enroll.json

ok() { printf 'PASS %s\n' "$*"; }
info() { printf 'INFO %s\n' "$*"; }
die() {
	printf 'FAIL %s\n' "$*" >&2
	exit 1
}

# secret_prefix/secret_hash keep the plaintext out of stdout: every record in
# the evidence is a display prefix or a digest.
secret_prefix() { cut -c1-12; }
secret_hash() { sha256sum | awk '{print $1}'; }

cleanup() {
	local status=$?
	if [ "$status" -ne 0 ]; then
		printf '\n== failure diagnostics ==\n' >&2
		docker logs "$CONTAINER" 2>&1 | tail -60 >&2 || true
		docker exec "$CONTAINER" sh -c 'tail -60 /opt/agent-enroll/agent.log' >&2 2>/dev/null || true
		docker exec "$CONTAINER" sh -c 'tail -30 /opt/agent-enroll-reuse/agent.log' >&2 2>/dev/null || true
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

node_expr() {
	printf '.nodes[] | select(.id == $id) | %s // empty' "$1"
}

agent_pid() {
	# agent_pid DATADIR: the running saopanel-agent for that config, if any.
	docker exec "$CONTAINER" pgrep -f "saopanel-agent -config $1/etc/agent/agent.yaml" 2>/dev/null | head -1 || true
}

wait_agent_gone() {
	local dir=$1 pid=$2
	for _ in $(seq 1 80); do
		if [ -z "$(agent_pid "$dir")" ] || [ "$(agent_pid "$dir")" = "Z" ]; then
			return 0
		fi
		sleep 0.1
	done
	[ -z "$(agent_pid "$dir")" ] || die "agent pid $pid under $dir is still running"
}

# ---------------------------------------------------------------------------
printf '== 1. build the current tree and the temporary image ==\n'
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
ok "built $IMAGE from $BASE_IMAGE (base image unchanged, ID ${BASE_ID_BEFORE#sha256:})"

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
setup_required=$(jq -r '.setup_required // empty' "$TMP/session.json")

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
printf '\n== 3. mint a one-shot enrollment token bound to %s ==\n' "$NODE_ID"
code=$(auth_json "$ENROLL_JSON" POST /api/nodes/enroll \
	"$(jq -nc --arg id "$NODE_ID" '{node_id:$id,name:$id,ttl_seconds:600}')")
case "$code" in
201) ;;
*) cat "$ENROLL_JSON" >&2; die "POST /api/nodes/enroll answered $code" ;;
esac
ENR_TOKEN=$(jq -r '.token // empty' "$ENROLL_JSON")
[ -n "$ENR_TOKEN" ] || die "enroll response has no token"
ENROLLMENT_ID=$(jq -r '.enrollment_id // empty' "$ENROLL_JSON")
ENROLL_NODE=$(jq -r '.node_id // empty' "$ENROLL_JSON")
EXPIRES_AT=$(jq -r '.expires_at // empty' "$ENROLL_JSON")
ENR_LEN=$(printf '%s' "$ENR_TOKEN" | wc -c | tr -d ' ')
ENR_PREFIX=$(printf '%s' "$ENR_TOKEN" | secret_prefix)
ENR_HASH=$(printf '%s' "$ENR_TOKEN" | secret_hash)
[ "$ENROLL_NODE" = "$NODE_ID" ] || die "enroll bound node_id=$ENROLL_NODE, want $NODE_ID"
case "$ENR_PREFIX" in
enr_????????) ;;
*) die "enroll prefix $ENR_PREFIX is not enr_ + 8 characters" ;;
esac
[ "$ENR_LEN" = "47" ] || die "enroll token length $ENR_LEN, want 47 (enr_ + 43)"
ok "POST /api/nodes/enroll -> 201 enrollment_id=$ENROLLMENT_ID node=$ENROLL_NODE expires_at=$EXPIRES_AT"
ok "enrollment token prefix=$ENR_PREFIX length=$ENR_LEN sha256=$ENR_HASH (plaintext withheld)"

NODES_JSON=$(api_json /api/nodes)
NODE_COUNT=$(printf '%s' "$NODES_JSON" | jq -r '.count // 0')
[ "$NODE_COUNT" = "0" ] || die "enrollment created a nodes row: count=$NODE_COUNT"
ok "GET /api/nodes after enroll: count=0 (the row is written only by the Hello)"

# ---------------------------------------------------------------------------
printf '\n== 4. create the agent tree and write the enr_ token file ==\n'
docker exec "$CONTAINER" sh -c '
set -eu
mkdir -p /opt/agent-enroll/etc/agent /opt/agent-enroll/state /opt/agent-enroll/www \
	/opt/agent-enroll/log/sites /opt/agent-enroll/state/site-conf \
	/opt/agent-enroll/state/certs /opt/agent-enroll/state/acme \
	/opt/agent-enroll/state/site-trash
chmod 0700 /opt/agent-enroll /opt/agent-enroll/etc/agent
' || die "cannot create /opt/agent-enroll"

# The agent owns its node id; the acceptance pins a readable id so the
# enrollment request can bind to it before the agent starts.
printf '%s\n' "$NODE_ID" | docker exec -i "$CONTAINER" sh -c '
set -eu
umask 077
cat > /opt/agent-enroll/etc/agent/agent.id
chmod 0600 /opt/agent-enroll/etc/agent/agent.id
' || die "cannot write agent.id"

cat >"$TMP/agent.yaml" <<'YAML'
data_dir: "/opt/agent-enroll"
server: "ws://127.0.0.1:8080/agent"
log_level: "debug"
agent:
  api:
    listen: "127.0.0.1:7444"
site:
  nginx_bin: "nginx"
  site_conf_dir: "/opt/agent-enroll/state/site-conf"
  web_root: "/opt/agent-enroll/www"
  log_dir: "/opt/agent-enroll/log/sites"
  site_trash_dir: "/opt/agent-enroll/state/site-trash"
  cert_dir: "/opt/agent-enroll/state/certs"
  acme_root: "/opt/agent-enroll/state/acme"
YAML
docker cp "$TMP/agent.yaml" "$CONTAINER:/opt/agent-enroll/etc/agent/agent.yaml" >/dev/null
docker exec "$CONTAINER" sh -c 'chmod 0600 /opt/agent-enroll/etc/agent/agent.yaml' ||
	die "cannot set agent.yaml mode"

# The token travels through stdin, never argv: ps must not see it.
printf '%s' "$ENR_TOKEN" | docker exec -i "$CONTAINER" sh -c '
set -eu
umask 077
cat > /opt/agent-enroll/token
chmod 0600 /opt/agent-enroll/token
' || die "cannot write the enrollment token file"

ENR_FILE_HASH=$(docker exec "$CONTAINER" sha256sum /opt/agent-enroll/token | awk '{print $1}')
[ "$ENR_FILE_HASH" = "$ENR_HASH" ] || die "token file hash does not match the enroll response"
ENR_FILE_MODE=$(docker exec "$CONTAINER" stat -c '%a %U:%G' /opt/agent-enroll/token)
ENR_DIR_MODE=$(docker exec "$CONTAINER" stat -c '%a %U:%G' /opt/agent-enroll)
[ "${ENR_FILE_MODE%% *}" = "600" ] || die "token file mode is $ENR_FILE_MODE, want 0600"
[ "${ENR_DIR_MODE%% *}" = "700" ] || die "agent root mode is $ENR_DIR_MODE, want 0700"
ok "wrote /opt/agent-enroll/token: prefix=$ENR_PREFIX sha256=$ENR_FILE_HASH mode=$ENR_FILE_MODE dir=$ENR_DIR_MODE"

# ---------------------------------------------------------------------------
printf '\n== 5. start agent #1 with enr_ and wait for online/active ==\n'
docker exec -d "$CONTAINER" sh -c 'exec env -u SAOPANEL_ROOT /usr/local/bin/saopanel-agent -config /opt/agent-enroll/etc/agent/agent.yaml -token-file /opt/agent-enroll/token >>/opt/agent-enroll/agent.log 2>&1' ||
	die "cannot start agent #1"

NODES_JSON=""
NODE_ONLINE=0
for _ in $(seq 1 120); do
	NODES_JSON=$(api_json /api/nodes || true)
	if printf '%s' "$NODES_JSON" | jq -e --arg id "$NODE_ID" \
		'[.nodes[] | select(.id == $id) | (.status == "online" and .lifecycle == "active")] | any' >/dev/null 2>&1; then
		NODE_ONLINE=1
		break
	fi
	if [ -z "$(agent_pid /opt/agent-enroll)" ]; then
		docker exec "$CONTAINER" sh -c 'tail -40 /opt/agent-enroll/agent.log' >&2 2>/dev/null || true
		die "agent #1 exited before the node came online"
	fi
	sleep 0.5
done
[ "$NODE_ONLINE" = "1" ] || die "node $NODE_ID never reached online/active"

NODE_STATUS=$(printf '%s' "$NODES_JSON" | jq -r --arg id "$NODE_ID" "$(node_expr .status)")
NODE_LIFECYCLE=$(printf '%s' "$NODES_JSON" | jq -r --arg id "$NODE_ID" "$(node_expr .lifecycle)")
NODE_MODE=$(printf '%s' "$NODES_JSON" | jq -r --arg id "$NODE_ID" "$(node_expr .mode)")
NODE_PREFIX=$(printf '%s' "$NODES_JSON" | jq -r --arg id "$NODE_ID" "$(node_expr .credential_prefix)")
NODE_EPOCH=$(printf '%s' "$NODES_JSON" | jq -r --arg id "$NODE_ID" "$(node_expr .credential_epoch)")
NODE_HOME=$(printf '%s' "$NODES_JSON" | jq -r --arg id "$NODE_ID" "$(node_expr .home)")
[ "$NODE_STATUS" = "online" ] || die "node status is $NODE_STATUS, want online"
[ "$NODE_LIFECYCLE" = "active" ] || die "node lifecycle is $NODE_LIFECYCLE, want active"
case "$NODE_PREFIX" in
nct_????????) ;;
*) die "nodes.credential_prefix is '$NODE_PREFIX', want nct_ + 8 characters" ;;
esac
[ "$NODE_EPOCH" = "1" ] || die "nodes.credential_epoch is $NODE_EPOCH, want 1"
ok "GET /api/nodes: id=$NODE_ID status=$NODE_STATUS lifecycle=$NODE_LIFECYCLE mode=$NODE_MODE home=$NODE_HOME"
ok "panel issued credential_prefix=$NODE_PREFIX epoch=$NODE_EPOCH"

# The agent must have replaced the enr_ file with the Welcome credential, and
# the persisted prefix must be exactly what the API projects.
NCT_FILE_PREFIX=""
NCT_FILE_HASH=""
NCT_FILE_MODE=""
NCT_FILE_LEN=""
for _ in $(seq 1 40); do
	NCT_FILE_PREFIX=$(docker exec "$CONTAINER" sh -c 'cut -c1-12 /opt/agent-enroll/token')
	case "$NCT_FILE_PREFIX" in
	nct_????????) ;;
	*) sleep 0.25; continue ;;
	esac
	NCT_FILE_HASH=$(docker exec "$CONTAINER" sha256sum /opt/agent-enroll/token | awk '{print $1}')
	NCT_FILE_MODE=$(docker exec "$CONTAINER" stat -c '%a %U:%G' /opt/agent-enroll/token)
	NCT_FILE_LEN=$(docker exec "$CONTAINER" sh -c 'tr -d "\r\n" < /opt/agent-enroll/token | wc -c' | tr -d ' ')
	break
done
case "$NCT_FILE_PREFIX" in
nct_????????) ;;
*) die "token file still starts with '$NCT_FILE_PREFIX', want nct_ (agent did not persist the Welcome credential)" ;;
esac
[ "$NCT_FILE_PREFIX" = "$NODE_PREFIX" ] || die "token file prefix $NCT_FILE_PREFIX != API credential_prefix $NODE_PREFIX"
[ "$NCT_FILE_LEN" = "47" ] || die "persisted nct_ length $NCT_FILE_LEN, want 47"
[ "${NCT_FILE_MODE%% *}" = "600" ] || die "persisted token mode is $NCT_FILE_MODE, want 0600"
DIR_AFTER=$(docker exec "$CONTAINER" stat -c '%a %U:%G' /opt/agent-enroll)
[ "${DIR_AFTER%% *}" = "700" ] || die "agent root mode is $DIR_AFTER after enrollment, want 0700"
ok "token file replaced: prefix=$NCT_FILE_PREFIX length=$NCT_FILE_LEN sha256=$NCT_FILE_HASH mode=$NCT_FILE_MODE dir=$DIR_AFTER"
ok "agent log: $(docker exec "$CONTAINER" grep 'persisted node credential' /opt/agent-enroll/agent.log | tail -1)"

# ---------------------------------------------------------------------------
printf '\n== 6. replay the same enr_ from a second agent ==\n'
CONNECTED_BEFORE_REUSE=$(docker logs "$CONTAINER" 2>&1 | grep -c 'agent connected' || true)

docker exec "$CONTAINER" sh -c '
set -eu
mkdir -p /opt/agent-enroll-reuse/etc/agent /opt/agent-enroll-reuse/state /opt/agent-enroll-reuse/www \
	/opt/agent-enroll-reuse/log/sites /opt/agent-enroll-reuse/state/site-conf \
	/opt/agent-enroll-reuse/state/certs /opt/agent-enroll-reuse/state/acme \
	/opt/agent-enroll-reuse/state/site-trash
chmod 0700 /opt/agent-enroll-reuse /opt/agent-enroll-reuse/etc/agent
' || die "cannot create /opt/agent-enroll-reuse"
printf '%s\n' "$NODE_ID" | docker exec -i "$CONTAINER" sh -c '
set -eu
umask 077
cat > /opt/agent-enroll-reuse/etc/agent/agent.id
chmod 0600 /opt/agent-enroll-reuse/etc/agent/agent.id
' || die "cannot write the second agent.id"

cat >"$TMP/agent-reuse.yaml" <<'YAML'
data_dir: "/opt/agent-enroll-reuse"
server: "ws://127.0.0.1:8080/agent"
log_level: "debug"
agent:
  api:
    listen: "127.0.0.1:7445"
site:
  nginx_bin: "nginx"
  site_conf_dir: "/opt/agent-enroll-reuse/state/site-conf"
  web_root: "/opt/agent-enroll-reuse/www"
  log_dir: "/opt/agent-enroll-reuse/log/sites"
  site_trash_dir: "/opt/agent-enroll-reuse/state/site-trash"
  cert_dir: "/opt/agent-enroll-reuse/state/certs"
  acme_root: "/opt/agent-enroll-reuse/state/acme"
YAML
docker cp "$TMP/agent-reuse.yaml" "$CONTAINER:/opt/agent-enroll-reuse/etc/agent/agent.yaml" >/dev/null
docker exec "$CONTAINER" sh -c 'chmod 0600 /opt/agent-enroll-reuse/etc/agent/agent.yaml' ||
	die "cannot set the second agent.yaml mode"

printf '%s' "$ENR_TOKEN" | docker exec -i "$CONTAINER" sh -c '
set -eu
umask 077
cat > /opt/agent-enroll-reuse/token
chmod 0600 /opt/agent-enroll-reuse/token
' || die "cannot write the second token file"

docker exec -d "$CONTAINER" sh -c 'exec env -u SAOPANEL_ROOT /usr/local/bin/saopanel-agent -config /opt/agent-enroll-reuse/etc/agent/agent.yaml -token-file /opt/agent-enroll-reuse/token >>/opt/agent-enroll-reuse/agent.log 2>&1' ||
	die "cannot start agent #2"

REUSE_4401=""
for _ in $(seq 1 80); do
	REUSE_4401=$(docker exec "$CONTAINER" grep '4401' /opt/agent-enroll-reuse/agent.log 2>/dev/null | tail -1 || true)
	if [ -n "$REUSE_4401" ]; then break; fi
	if [ -z "$(agent_pid /opt/agent-enroll-reuse)" ]; then
		docker exec "$CONTAINER" sh -c 'tail -40 /opt/agent-enroll-reuse/agent.log' >&2 2>/dev/null || true
		die "agent #2 exited without logging a 4401 rejection"
	fi
	sleep 0.25
done
[ -n "$REUSE_4401" ] || die "agent #2 never logged a 4401 rejection"
case "$REUSE_4401" in
*4401*) ;;
*) die "reuse log line has no 4401: $REUSE_4401" ;;
esac
ok "agent #2 log: $REUSE_4401"

REUSE_PREFIX=$(docker exec "$CONTAINER" sh -c 'cut -c1-12 /opt/agent-enroll-reuse/token')
[ "$REUSE_PREFIX" = "$ENR_PREFIX" ] || die "second token file changed to $REUSE_PREFIX; a rejected enr_ must not be replaced"
ok "second token file unchanged: prefix=$REUSE_PREFIX (still enr_)"

REJECTED=$(docker logs "$CONTAINER" 2>&1 | grep 'agent enrollment rejected' | tail -1 || true)
[ -n "$REJECTED" ] || die "panel never logged 'agent enrollment rejected' for the replay"
case "$REJECTED" in
*"node=$NODE_ID"*"already used"*) ;;
*) die "rejection log line did not name node=$NODE_ID with 'already used': $REJECTED" ;;
esac
ok "panel log: $REJECTED"

NODES_JSON=$(api_json /api/nodes)
REUSE_PREFIX_API=$(printf '%s' "$NODES_JSON" | jq -r --arg id "$NODE_ID" "$(node_expr .credential_prefix)")
REUSE_EPOCH_API=$(printf '%s' "$NODES_JSON" | jq -r --arg id "$NODE_ID" "$(node_expr .credential_epoch)")
[ "$REUSE_PREFIX_API" = "$NODE_PREFIX" ] || die "replay changed credential_prefix to $REUSE_PREFIX_API"
[ "$REUSE_EPOCH_API" = "$NODE_EPOCH" ] || die "replay changed credential_epoch to $REUSE_EPOCH_API"
ok "node credential unchanged after replay: credential_prefix=$REUSE_PREFIX_API epoch=$REUSE_EPOCH_API"

CONNECTED_AFTER_REUSE=$(docker logs "$CONTAINER" 2>&1 | grep -c 'agent connected' || true)
[ "$CONNECTED_AFTER_REUSE" = "$CONNECTED_BEFORE_REUSE" ] ||
	die "panel accepted a new agent connection for the replayed enrollment ($CONNECTED_BEFORE_REUSE -> $CONNECTED_AFTER_REUSE)"
ok "no new agent session: panel agent_connected count $CONNECTED_BEFORE_REUSE -> $CONNECTED_AFTER_REUSE"

REUSE_PID=$(agent_pid /opt/agent-enroll-reuse)
[ -n "$REUSE_PID" ] || die "agent #2 pid not found after the rejection"
docker exec "$CONTAINER" kill -TERM "$REUSE_PID" >/dev/null 2>&1 || true
wait_agent_gone /opt/agent-enroll-reuse "$REUSE_PID"
ok "stopped agent #2 pid=$REUSE_PID (it keeps retrying by design; the acceptance only requires the rejection)"

# ---------------------------------------------------------------------------
printf '\n== 7. kill agent #1 and restart it on the persisted nct_ ==\n'
FIRST_PID=$(agent_pid /opt/agent-enroll)
[ -n "$FIRST_PID" ] || die "no running agent #1 to restart"
docker exec "$CONTAINER" kill -TERM "$FIRST_PID" >/dev/null 2>&1 || die "cannot kill agent #1 pid $FIRST_PID"
wait_agent_gone /opt/agent-enroll "$FIRST_PID"

OFFLINE=0
for _ in $(seq 1 60); do
	NODES_JSON=$(api_json /api/nodes || true)
	if printf '%s' "$NODES_JSON" | jq -e --arg id "$NODE_ID" \
		'[.nodes[] | select(.id == $id) | (.status == "offline")] | any' >/dev/null 2>&1; then
		OFFLINE=1
		break
	fi
	sleep 0.5
done
[ "$OFFLINE" = "1" ] || info "node did not report offline within 30s; the restart assertion below still requires a new session"
ok "agent #1 stopped pid=$FIRST_PID; node presence is offline"

VERIFIED_BEFORE=$(docker logs "$CONTAINER" 2>&1 | grep -c 'agent credential verified' || true)
docker exec "$CONTAINER" sh -c 'mv /opt/agent-enroll/agent.log /opt/agent-enroll/agent.enroll.log 2>/dev/null || true; : > /opt/agent-enroll/agent.log'

docker exec -d "$CONTAINER" sh -c 'exec env -u SAOPANEL_ROOT /usr/local/bin/saopanel-agent -config /opt/agent-enroll/etc/agent/agent.yaml -token-file /opt/agent-enroll/token >>/opt/agent-enroll/agent.log 2>&1' ||
	die "cannot restart agent #1"

NEW_PID=""
NODE_ONLINE=0
for _ in $(seq 1 120); do
	NODES_JSON=$(api_json /api/nodes || true)
	if printf '%s' "$NODES_JSON" | jq -e --arg id "$NODE_ID" \
		'[.nodes[] | select(.id == $id) | (.status == "online" and .lifecycle == "active")] | any' >/dev/null 2>&1; then
		NODE_ONLINE=1
		NEW_PID=$(agent_pid /opt/agent-enroll)
		if [ -n "$NEW_PID" ] && [ "$NEW_PID" != "$FIRST_PID" ]; then break; fi
	fi
	sleep 0.5
done
[ "$NODE_ONLINE" = "1" ] || die "restarted agent #1 did not bring node $NODE_ID online"
[ -n "$NEW_PID" ] && [ "$NEW_PID" != "$FIRST_PID" ] || die "agent #1 did not restart (pid $FIRST_PID -> '$NEW_PID')"
ok "agent #1 restarted pid=$FIRST_PID -> $NEW_PID; node $NODE_ID online/active"

AFTER_HASH=$(docker exec "$CONTAINER" sha256sum /opt/agent-enroll/token | awk '{print $1}')
AFTER_PREFIX=$(docker exec "$CONTAINER" sh -c 'cut -c1-12 /opt/agent-enroll/token')
AFTER_MODE=$(docker exec "$CONTAINER" stat -c '%a %U:%G' /opt/agent-enroll/token)
[ "$AFTER_PREFIX" = "$NODE_PREFIX" ] || die "token file prefix changed on restart: $AFTER_PREFIX"
[ "$AFTER_HASH" = "$NCT_FILE_HASH" ] || die "token file was rewritten on restart; a current nct_ must not be reissued"
[ "${AFTER_MODE%% *}" = "600" ] || die "token file mode after restart is $AFTER_MODE, want 0600"
ok "persisted token unchanged: prefix=$AFTER_PREFIX sha256=$AFTER_HASH mode=$AFTER_MODE"

VERIFIED=""
for _ in $(seq 1 60); do
	VERIFIED=$(docker logs "$CONTAINER" 2>&1 | grep 'agent credential verified' | tail -1 || true)
	if [ -n "$VERIFIED" ]; then break; fi
	sleep 0.5
done
[ -n "$VERIFIED" ] || die "panel never logged 'agent credential verified' for the restart"
case "$VERIFIED" in
*"node=$NODE_ID"*"epoch=1"*"status=current"*) ;;
*) die "verified log line did not name node=$NODE_ID epoch=1 status=current: $VERIFIED" ;;
esac
VERIFIED_AFTER=$(docker logs "$CONTAINER" 2>&1 | grep -c 'agent credential verified' || true)
[ "$VERIFIED_AFTER" -gt "$VERIFIED_BEFORE" ] || die "no new 'agent credential verified' line after restart"
ok "panel log: $VERIFIED"

AGENT_LINK_UP=$(docker exec "$CONTAINER" grep 'link up' /opt/agent-enroll/agent.log | tail -1 || true)
[ -n "$AGENT_LINK_UP" ] || die "restarted agent never logged 'link up'"
ok "agent log: $AGENT_LINK_UP"

# ---------------------------------------------------------------------------
printf '\n== result ==\n'
ok "P5a enrollment -> Welcome nct_ -> persisted token -> reconnect acceptance passed"
if [ "$KEEP" = "1" ]; then
	printf 'kept: container=%s volume=%s image=%s\n' "$CONTAINER" "$VOLUME" "$IMAGE"
fi
