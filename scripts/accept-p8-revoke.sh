#!/usr/bin/env bash
# P8-6 revocation E2E: what happens to a live tunneled node when its nct_
# credential is revoked through the panel API, and what it takes to serve that
# node's workload again.
#
# Shape. The image under test is built from the current checkout on top of
# saopanel:dev-review (the base image is never modified). The panel container
# runs the image entrypoint, then its built-in agent is stopped and its
# etc/agent/api.token removed, so the panel container has no listener on
# 127.0.0.1:7443 and no local agent credential. A second container enrols out
# of band with a one-shot enr_ token over a private bridge; it has no published
# port and reaches the panel only through its outbound /agent (control) and
# /agent/tunnel (data) WebSockets.
#
# What is verified:
#   1. the node enrols, the panel issues nct_, the agent persists it and both
#      sockets come up; a node-scoped file read returns the node's marker over
#      the tunnel with the panel's loopback port closed and no local token;
#   2. POST /api/nodes/{id}/revoke answers 204 and the row becomes
#      offline/revoked with revoked_at set; the panel closes the live tunnel
#      and the control session (observed in the panel log, timed);
#   3. the agent's own next tunnel dial is refused 401/403 before the upgrade,
#      its control reconnect is closed with 4401, no new tunnel/control session
#      is accepted, and a direct dial with the revoked nct_ answers 401 -
#      there is no fallback to loopback (the panel has no local agent token and
#      no local listener, and the read fails closed);
#   4. re-enrolling the same node_id is refused by the terminal row: the panel
#      consumes the fresh enr_, refuses the Hello at attach and issues no new
#      nct_. A new node_id does recover the service path: it enrols, tunnels and
#      serves a read again. The old nct_ stays dead.
#   5. no nct_/enr_ plaintext appears in any container log, in a process command
#      line or in a Bearer header log; the tunnel URL carries no query.
#   6. every container, network, volume, image and temp file is removed by
#      default (KEEP=1 keeps them for inspection).
#
# Status-code note. A revoked row is terminal: the panel's read resolver answers
# 404 node_not_found (docs/design/agent-api.md section 14.6) and never calls the
# BFF, so the requested "panel read 503" is not the implemented contract for a
# revoked node. A 503 agent_api_unavailable is accepted too (that is the
# tunnel-required refusal for a non-terminal node with no live tunnel); the
# script records which one the panel actually answered instead of assuming.
#
# Usage:
#   bash scripts/accept-p8-revoke.sh              # clean up on exit
#   KEEP=1 bash scripts/accept-p8-revoke.sh       # keep containers/volumes/image
#
# Requirements: docker, curl, jq, tar, sha256sum and the .toolchain/go tree in
# this checkout.
set -euo pipefail

HOST_PORT=${HOST_PORT:-18111}
BASE_URL=${BASE_URL:-http://127.0.0.1:$HOST_PORT}
PANEL=${PANEL:-p8r-panel}
PANEL_ID=${PANEL_ID:-p8r-panel}
NODE_CT=${NODE_CT:-p8r-agent-b}
NODE2_CT=${NODE2_CT:-p8r-agent-c}
NET=${NET:-p8r-net}
PANEL_VOL=${PANEL_VOL:-p8r-panel-root}
NODE_VOL=${NODE_VOL:-p8r-agent-b-root}
NODE2_VOL=${NODE2_VOL:-p8r-agent-c-root}
NODE_ID=${NODE_ID:-p8r-b}
NODE2_ID=${NODE2_ID:-p8r-c}
IMAGE=${IMAGE:-saopanel:p8r-revoke}
BASE_IMAGE=${BASE_IMAGE:-saopanel:dev-review}
ADMIN_USER=${ADMIN_USER:-admin}
ADMIN_PASS=${ADMIN_PASS:-P8r-Revoke-pass-2026}
KEEP=${KEEP:-0}

ROOT=$(cd "$(dirname "$0")/.." && pwd)
GO=${GO:-"$ROOT/.toolchain/go/bin/go"}
export GOROOT=${GOROOT:-"$ROOT/.toolchain/go"}
export GOPATH=${GOPATH:-"$ROOT/.toolchain/gopath"}
export GOCACHE=${GOCACHE:-"$ROOT/.toolchain/gocache"}
export GOMODCACHE=${GOMODCACHE:-"$GOPATH/pkg/mod"}
export GOPROXY=${GOPROXY:-https://goproxy.cn,direct}
export PATH="$GOROOT/bin:$PATH"

TMP=$(mktemp -d "${TMPDIR:-/tmp}/p8r-revoke.XXXXXX")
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

# Every record in the evidence is a display prefix or a digest; plaintext stays
# in 0600 files under $TMP and is never printed.
secret_prefix() { cut -c1-12; }
secret_hash() { sha256sum | awk '{print $1}'; }

cleanup() {
	local status=$?
	if [ "$status" -ne 0 ]; then
		printf '\n== failure diagnostics ==\n' >&2
		docker logs "$PANEL" 2>&1 | tail -60 >&2 || true
		docker logs "$NODE_CT" 2>&1 | tail -60 >&2 || true
		docker logs "$NODE2_CT" 2>&1 | tail -60 >&2 || true
	fi
	if [ "$KEEP" = "1" ]; then
		printf 'KEEP containers=%s,%s,%s network=%s volumes=%s,%s,%s image=%s\n' \
			"$PANEL" "$NODE_CT" "$NODE2_CT" "$NET" "$PANEL_VOL" "$NODE_VOL" "$NODE2_VOL" "$IMAGE" >&2
	else
		docker rm -f "$NODE2_CT" >/dev/null 2>&1 || true
		docker rm -f "$NODE_CT" >/dev/null 2>&1 || true
		docker rm -f "$PANEL" >/dev/null 2>&1 || true
		docker network rm "$NET" >/dev/null 2>&1 || true
		docker volume rm "$NODE2_VOL" >/dev/null 2>&1 || true
		docker volume rm "$NODE_VOL" >/dev/null 2>&1 || true
		docker volume rm "$PANEL_VOL" >/dev/null 2>&1 || true
		docker rmi "$IMAGE" >/dev/null 2>&1 || true
	fi
	rm -rf "$TMP"
	return "$status"
}
trap cleanup EXIT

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
		curl -sS --max-time 20 -o "$out" -w '%{http_code}' -b "$JAR" -c "$JAR" \
			-H "X-CSRF-Token: $csrf" -H 'Content-Type: application/json' \
			-X "$method" -d @- "$@" "$BASE_URL$path"
}

node_field() {
	# node_field NODE_ID JQ_EXPR: one field of that node, empty when absent.
	local id=$1 expr=$2
	api_json /api/nodes 2>/dev/null |
		jq -r --arg id "$id" ".nodes[] | select(.id == \$id) | $expr // empty" 2>/dev/null || true
}

log_count() {
	# log_count CONTAINER ERE: matching lines so far (0 when none).
	docker logs "$1" 2>&1 | grep -Ec -- "$2" 2>/dev/null || true
}

wait_log_count() {
	# wait_log_count CONTAINER ERE MIN: wait for at least MIN matching lines.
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
	# wait_node_online NODE_ID
	local id=$1 state
	for _ in $(seq 1 240); do
		state=$(node_field "$id" '.status + "/" + .lifecycle')
		[ "$state" = "online/active" ] && return 0
		sleep 0.5
	done
	die "node $id never reached online/active (last '$state')"
}

wait_node_revoked() {
	# wait_node_revoked NODE_ID: offline/revoked with revoked_at set.
	local id=$1 status lifecycle revoked
	for _ in $(seq 1 120); do
		status=$(node_field "$id" '.status')
		lifecycle=$(node_field "$id" '.lifecycle')
		revoked=$(node_field "$id" '.revoked_at')
		if [ "$status" = "offline" ] && [ "$lifecycle" = "revoked" ] && [ -n "$revoked" ]; then
			return 0
		fi
		sleep 0.5
	done
	die "node $id never reached offline/revoked with revoked_at (last $status/$lifecycle/$revoked)"
}

token_prefix() {
	docker exec "$1" sh -c 'cut -c1-12 /opt/agent2/etc/agent/token' 2>/dev/null || true
}

token_hash() {
	docker exec "$1" sha256sum /opt/agent2/etc/agent/token 2>/dev/null | awk '{print $1}' || true
}

wait_nct_persisted() {
	local ct=$1 prefix=""
	for _ in $(seq 1 240); do
		prefix=$(token_prefix "$ct")
		case "$prefix" in
		nct_????????) return 0 ;;
		esac
		sleep 0.25
	done
	die "token file of $ct still starts with '$prefix', want nct_"
}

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
		die "something listens on 127.0.0.1:7443 inside the panel container; a loopback fallback could answer"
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

prepare_node_volume() {
	# prepare_node_volume VOL NODE_ID TOKEN: build the agent tree on the host,
	# then unpack it into the volume with 0700/0600 modes. The token travels
	# through a file, never through argv or the environment.
	local vol=$1 id=$2 token=$3
	local dir=$TMP/node-$id
	rm -rf "$dir"
	mkdir -p "$dir/etc/agent" "$dir/state/site-conf" "$dir/state/certs" \
		"$dir/state/acme" "$dir/state/site-trash" "$dir/state/backups" \
		"$dir/state/snapshots" "$dir/state/work" "$dir/data" \
		"$dir/log/sites" "$dir/www"
	printf '%s\n' "$id" >"$dir/etc/agent/agent.id"
	cat >"$dir/etc/agent/agent.yaml" <<YAML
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
	printf '%s' "$token" >"$dir/etc/agent/token"
	cp "$TMP/panel_ed25519.pub" "$dir/etc/agent/panel_ed25519.pub"
	chmod 0700 "$dir" "$dir/etc/agent"
	chmod 0600 "$dir/etc/agent/agent.yaml" "$dir/etc/agent/agent.id" "$dir/etc/agent/token"
	chmod 0644 "$dir/etc/agent/panel_ed25519.pub"
	tar -C "$dir" -cf - . |
		docker run --rm -i -v "$vol:/opt/agent2" --entrypoint sh "$IMAGE" -c '
set -eu
mkdir -p /opt/agent2
tar -xf - -C /opt/agent2
chmod 0700 /opt/agent2 /opt/agent2/etc/agent
chmod 0600 /opt/agent2/etc/agent/agent.yaml /opt/agent2/etc/agent/agent.id /opt/agent2/etc/agent/token
chmod 0644 /opt/agent2/etc/agent/panel_ed25519.pub
' || die "cannot populate $vol"
}

start_node() {
	# start_node CONTAINER NODE_ID VOLUME
	local ct=$1 id=$2 vol=$3
	docker run -d --name "$ct" --network "$NET" --hostname "$id" \
		-v "$vol:/opt/agent2" \
		--entrypoint /usr/local/bin/saopanel-agent \
		"$IMAGE" -config /opt/agent2/etc/agent/agent.yaml -token-file /opt/agent2/etc/agent/token \
		>/dev/null || die "docker run of $ct failed"
}

write_token_in_volume() {
	# write_token_in_volume VOLUME TOKEN: replace the token file while the
	# container is stopped. stdin, not argv.
	local vol=$1 token=$2
	printf '%s' "$token" |
		docker run --rm -i -v "$vol:/opt/agent2" --entrypoint sh "$IMAGE" -c '
set -eu
umask 077
cat > /opt/agent2/etc/agent/token
chmod 0600 /opt/agent2/etc/agent/token
' || die "cannot replace the token in $vol"
}

seed_marker() {
	# seed_marker CONTAINER MARKER: a file only the node has.
	local ct=$1 marker=$2
	printf '%s\n' "$marker" |
		docker exec -i "$ct" sh -c 'umask 022; cat > /opt/agent2/data/revoke-marker.txt' ||
		die "cannot seed the marker on $ct"
}

assert_marker_read() {
	# assert_marker_read NODE_ID CONTAINER MARKER LABEL
	local id=$1 ct=$2 marker=$3 label=$4 code
	code=$(curl -sS --max-time 20 -o "$TMP/list-$id.json" -w '%{http_code}' -b "$JAR" -c "$JAR" \
		"$BASE_URL/api/nodes/$id/v1/files?path=%2Fopt%2Fagent2%2Fdata") ||
		die "the $label file list request failed"
	[ "$code" = "200" ] || { cat "$TMP/list-$id.json" >&2; die "$label file list answered $code"; }
	jq -e '.ok == true' "$TMP/list-$id.json" >/dev/null || die "$label file list did not return ok=true"
	jq -e '.data.items[] | select(.name == "revoke-marker.txt")' "$TMP/list-$id.json" >/dev/null ||
		die "$label list has no revoke-marker.txt"
	code=$(curl -sS --max-time 20 -o "$TMP/marker-$id.out" -w '%{http_code}' -b "$JAR" -c "$JAR" \
		"$BASE_URL/api/nodes/$id/v1/files/content?path=%2Fopt%2Fagent2%2Fdata%2Frevoke-marker.txt") ||
		die "the $label content read failed"
	[ "$code" = "200" ] || { cat "$TMP/marker-$id.out" >&2; die "$label content read answered $code"; }
	[ "$(cat "$TMP/marker-$id.out")" = "$marker" ] || die "$label content read lost the marker"
}

direct_tunnel_dial() {
	# direct_tunnel_dial HEADER_FILE OUT: a pre-upgrade tunnel dial with the
	# credential in the Authorization header (read by curl from a 0600 file, so
	# the secret never enters curl's argv).
	local hdr=$1 out=$2 code
	code=$(curl -sS --max-time 10 -o "$out" -w '%{http_code}' \
		-H @"$hdr" \
		-H 'Connection: Upgrade' -H 'Upgrade: websocket' \
		-H 'Sec-WebSocket-Version: 13' \
		-H 'Sec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==' \
		"$BASE_URL/agent/tunnel" 2>/dev/null) || true
	printf '%s' "$code"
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
printf '\n== 2. panel container: health, admin session, panel-only host ==\n'
docker rm -f "$PANEL" "$NODE_CT" "$NODE2_CT" >/dev/null 2>&1 || true
docker network rm "$NET" >/dev/null 2>&1 || true
docker volume rm "$PANEL_VOL" "$NODE_VOL" "$NODE2_VOL" >/dev/null 2>&1 || true
docker network create "$NET" >/dev/null
docker volume create "$PANEL_VOL" >/dev/null
docker volume create "$NODE_VOL" >/dev/null
docker volume create "$NODE2_VOL" >/dev/null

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
ok "created network $NET and volumes $PANEL_VOL/$NODE_VOL/$NODE2_VOL"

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
API_TOKEN_MODE=$(docker exec "$PANEL" stat -c '%a %U:%G' /opt/saopanel/etc/agent/api.token)
[ "${API_TOKEN_MODE%% *}" = "640" ] || die "api.token mode is $API_TOKEN_MODE, want 0640"
ok "panel etc/agent/api.token present (mode=$API_TOKEN_MODE)"

stop_builtin_agent
assert_loopback_closed
remove_local_agent_token
ok "built-in agent stopped; 127.0.0.1:7443 closed and etc/agent/api.token removed"

login
ok "GET /api/auth/session + login"

HOME_NODE=""
for _ in $(seq 1 120); do
	HOME_NODE=$(api_json /api/nodes | jq -r '.home_node_id // empty')
	[ -n "$HOME_NODE" ] && break
	sleep 0.5
done
[ -n "$HOME_NODE" ] || die "the panel has no home node before enrollment"
HOME_TRANSPORT=$(node_field "$HOME_NODE" '.api_transport')
[ "$HOME_TRANSPORT" = "loopback" ] ||
	die "home node $HOME_NODE api_transport is '$HOME_TRANSPORT', want loopback"
ok "home loopback node $HOME_NODE keeps api_transport=loopback"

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

# ---------------------------------------------------------------------------
printf '\n== 3. enroll the second node and bring its tunnel up ==\n'
code=$(auth_json "$TMP/enroll.json" POST /api/nodes/enroll \
	"$(jq -nc --arg id "$NODE_ID" '{node_id:$id,name:$id,ttl_seconds:600}')")
case "$code" in
201) ;;
*) cat "$TMP/enroll.json" >&2; die "POST /api/nodes/enroll answered $code" ;;
esac
ENR_TOKEN=$(jq -r '.token // empty' "$TMP/enroll.json")
[ -n "$ENR_TOKEN" ] || die "enroll response has no token"
ENROLLMENT_ID=$(jq -r '.enrollment_id // empty' "$TMP/enroll.json")
ENR_LEN=$(printf '%s' "$ENR_TOKEN" | wc -c | tr -d ' ')
ENR_PREFIX=$(printf '%s' "$ENR_TOKEN" | secret_prefix)
ENR_HASH=$(printf '%s' "$ENR_TOKEN" | secret_hash)
printf '%s' "$ENR_TOKEN" >"$TMP/enr-b.txt"
chmod 0600 "$TMP/enr-b.txt"
case "$ENR_PREFIX" in
enr_????????) ;;
*) die "enroll prefix $ENR_PREFIX is not enr_ + 8 characters" ;;
esac
[ "$ENR_LEN" = "47" ] || die "enroll token length $ENR_LEN, want 47 (enr_ + 43)"
ok "POST /api/nodes/enroll -> 201 enrollment_id=$ENROLLMENT_ID node=$NODE_ID"
ok "enrollment token prefix=$ENR_PREFIX length=$ENR_LEN sha256=$ENR_HASH (plaintext withheld)"

prepare_node_volume "$NODE_VOL" "$NODE_ID" "$ENR_TOKEN"
ok "populated $NODE_VOL: agent.id=$NODE_ID, enr_ token 0600, panel pubkey 0644"

start_node "$NODE_CT" "$NODE_ID" "$NODE_VOL"
ok "node container $NODE_CT started on $NET (no published ports)"

wait_node_online "$NODE_ID"
NODE_MODE=$(node_field "$NODE_ID" '.mode')
NODE_ENTRY=$(node_field "$NODE_ID" '.entry_mode')
NODE_PREFIX=$(node_field "$NODE_ID" '.credential_prefix')
NODE_EPOCH=$(node_field "$NODE_ID" '.credential_epoch')
[ "$NODE_EPOCH" = "1" ] || die "credential_epoch is $NODE_EPOCH, want 1"
case "$NODE_PREFIX" in
nct_????????) ;;
*) die "nodes.credential_prefix is '$NODE_PREFIX', want nct_ + 8 characters" ;;
esac
[ "$NODE_ENTRY" = "relay" ] || die "entry_mode default is '$NODE_ENTRY', want relay"
ok "node $NODE_ID online/active mode=$NODE_MODE entry_mode=$NODE_ENTRY"
ok "panel issued credential_prefix=$NODE_PREFIX epoch=$NODE_EPOCH"

wait_nct_persisted "$NODE_CT"
NCT_PREFIX=$(token_prefix "$NODE_CT")
NCT_HASH=$(token_hash "$NODE_CT")
NCT_MODE=$(docker exec "$NODE_CT" stat -c '%a %U:%G' /opt/agent2/etc/agent/token)
NCT_LEN=$(docker exec "$NODE_CT" sh -c 'tr -d "\r\n" < /opt/agent2/etc/agent/token | wc -c' | tr -d ' ')
AGENT_ROOT_MODE=$(docker exec "$NODE_CT" stat -c '%a %U:%G' /opt/agent2)
[ "$NCT_PREFIX" = "$NODE_PREFIX" ] || die "token file prefix $NCT_PREFIX != API prefix $NODE_PREFIX"
[ "$NCT_LEN" = "47" ] || die "persisted nct_ length $NCT_LEN, want 47"
[ "${NCT_MODE%% *}" = "600" ] || die "token file mode is $NCT_MODE, want 0600"
[ "${AGENT_ROOT_MODE%% *}" = "700" ] || die "agent root mode is $AGENT_ROOT_MODE, want 0700"
ok "token file replaced by nct_: prefix=$NCT_PREFIX length=$NCT_LEN sha256=$NCT_HASH mode=$NCT_MODE root=$AGENT_ROOT_MODE"

docker exec "$NODE_CT" cat /opt/agent2/etc/agent/token >"$TMP/nct-b.txt"
chmod 0600 "$TMP/nct-b.txt"
[ -s "$TMP/nct-b.txt" ] || die "cannot read the node's persisted credential"
printf 'Authorization: Bearer %s\n' "$(cat "$TMP/nct-b.txt")" >"$TMP/auth-b.hdr"
chmod 0600 "$TMP/auth-b.hdr"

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

NODE_TRANSPORT=$(node_field "$NODE_ID" '.api_transport')
[ "$NODE_TRANSPORT" = "tunnel" ] ||
	die "node $NODE_ID api_transport is '$NODE_TRANSPORT' after its first tunnel connection, want tunnel"
HOME_TRANSPORT_AFTER=$(node_field "$HOME_NODE" '.api_transport')
[ "$HOME_TRANSPORT_AFTER" = "loopback" ] ||
	die "home node $HOME_NODE api_transport became '$HOME_TRANSPORT_AFTER', want loopback"
ok "first tunnel connect marked $NODE_ID api_transport=tunnel; home $HOME_NODE stays loopback"

# The credential must not be in the agent command line even while it is live.
if docker exec "$NODE_CT" sh -c 'tr "\000" "\n" < /proc/1/cmdline' | grep -Fq -f "$TMP/nct-b.txt"; then
	die "the node credential appears in the agent process command line"
fi
ok "no nct_ plaintext in the node process command line"

# ---------------------------------------------------------------------------
printf '\n== 4. prove a node-scoped read works over the tunnel ==\n'
MARKER="p8r-revoke-marker-$RANDOM$RANDOM"
seed_marker "$NODE_CT" "$MARKER"
TUNNEL_READS_BEFORE=$(log_count "$PANEL" "agent tunnel response.*node=$NODE_ID")
assert_marker_read "$NODE_ID" "$NODE_CT" "$MARKER" "pre-revoke"
wait_log_count "$PANEL" "agent tunnel response.*node=$NODE_ID" "$((TUNNEL_READS_BEFORE + 2))"
TUNNEL_RESPONSE_LINE=$(docker logs "$PANEL" 2>&1 | grep 'agent tunnel response' | grep "node=$NODE_ID" | tail -1)
ok "GET /api/nodes/$NODE_ID/v1/files (list + content) answered 200 over the tunnel"
ok "panel log: $TUNNEL_RESPONSE_LINE"
assert_loopback_closed
assert_local_agent_token_absent
ok "the panel has no local agent token and no listener on 127.0.0.1:7443"

# ---------------------------------------------------------------------------
printf '\n== 5. revoke the node credential and watch both doors close ==\n'
TUNNEL_CONNECTED_BEFORE=$(log_count "$PANEL" "agent tunnel connected.*node=$NODE_ID")
TUNNEL_DISCONNECTED_BEFORE=$(log_count "$PANEL" "agent tunnel disconnected.*node=$NODE_ID")
AGENT_CONNECTED_BEFORE=$(log_count "$PANEL" "agent connected.*node=$NODE_ID")
AGENT_DISCONNECTED_BEFORE=$(log_count "$PANEL" "agent disconnected.*node=$NODE_ID")
TUNNEL_RESP_BEFORE=$(log_count "$PANEL" "agent tunnel response.*node=$NODE_ID")
LINK_UP_BEFORE=$(log_count "$NODE_CT" "link up")
REVOKE_START_NS=$(date +%s%N)

code=$(auth_json "$TMP/revoke.json" POST "/api/nodes/$NODE_ID/revoke" '{}')
[ "$code" = "204" ] || { cat "$TMP/revoke.json" >&2; die "revoke answered $code, want 204"; }
[ ! -s "$TMP/revoke.json" ] || die "revoke returned a body; a credential must not be echoed"
ok "POST /api/nodes/$NODE_ID/revoke -> 204 with an empty body"

wait_node_revoked "$NODE_ID"
NODE_REVOKED_AT=$(node_field "$NODE_ID" '.revoked_at')
NODE_HAS_API=$(node_field "$NODE_ID" '.has_agent_api | tostring')
ok "GET /api/nodes after revoke: status=offline lifecycle=revoked revoked_at=$NODE_REVOKED_AT has_agent_api=$NODE_HAS_API"
[ "$NODE_HAS_API" = "false" ] || die "a revoked node still exposes has_agent_api=$NODE_HAS_API"

# The tunnel and the control session must both end; the panel logs the
# disconnect after the handler already returned, so wait for it and time it.
wait_log_count "$PANEL" "agent tunnel disconnected.*node=$NODE_ID" "$((TUNNEL_DISCONNECTED_BEFORE + 1))"
REVOKE_ELAPSED_MS=$((($(date +%s%N) - REVOKE_START_NS) / 1000000))
[ "$REVOKE_ELAPSED_MS" -le 10000 ] ||
	die "the live tunnel stayed open for ${REVOKE_ELAPSED_MS}ms after revoke, want <= 10000ms"
wait_log_count "$PANEL" "agent disconnected.*node=$NODE_ID" "$((AGENT_DISCONNECTED_BEFORE + 1))"
ok "revoked at t+0: panel closed the live tunnel and the control session (${REVOKE_ELAPSED_MS}ms)"
TUNNEL_DISCONNECT_LINE=$(docker logs "$PANEL" 2>&1 | grep 'agent tunnel disconnected' | grep "node=$NODE_ID" | tail -1)
AGENT_DISCONNECT_LINE=$(docker logs "$PANEL" 2>&1 | grep 'agent disconnected' | grep "node=$NODE_ID" | tail -1)
ok "panel log: $TUNNEL_DISCONNECT_LINE"
ok "panel log: $AGENT_DISCONNECT_LINE"

# The agent keeps retrying with the credential it still has on disk. The tunnel
# dial is refused before the WebSocket upgrade; the control reconnect upgrades
# and is then closed 4401 because the credential no longer binds.
wait_log_count "$PANEL" "agent tunnel rejected.*credential revoked" 1
wait_log_count "$PANEL" "agent credential rejected.*node=$NODE_ID.*credential revoked" 1
ok "panel log: $(docker logs "$PANEL" 2>&1 | grep 'agent tunnel rejected' | grep 'credential revoked' | tail -1)"
ok "panel log: $(docker logs "$PANEL" 2>&1 | grep 'agent credential rejected' | grep "node=$NODE_ID" | tail -1)"

wait_log_count "$NODE_CT" "tunnel down.*http 40[13]" 1
TUNNEL_DOWN_LINE=$(docker logs "$NODE_CT" 2>&1 | grep -E 'tunnel down.*http 40[13]' | tail -1)
case "$TUNNEL_DOWN_LINE" in
*"http 401"*|*"http 403"*) ;;
*) die "the agent's post-revoke tunnel dial was not refused 401/403: $TUNNEL_DOWN_LINE" ;;
esac
ok "agent log: $TUNNEL_DOWN_LINE"

wait_log_count "$NODE_CT" "4401" 1
LINK_4401_LINE=$(docker logs "$NODE_CT" 2>&1 | grep '4401' | tail -1)
ok "agent log: $LINK_4401_LINE"

# The revoked credential must not be resurrected by a reconnect: no new tunnel,
# no new control session, no new successful link, and no tunneled read.
sleep 2
TUNNEL_CONNECTED_AFTER=$(log_count "$PANEL" "agent tunnel connected.*node=$NODE_ID")
AGENT_CONNECTED_AFTER=$(log_count "$PANEL" "agent connected.*node=$NODE_ID")
LINK_UP_AFTER=$(log_count "$NODE_CT" "link up")
[ "$TUNNEL_CONNECTED_AFTER" = "$TUNNEL_CONNECTED_BEFORE" ] ||
	die "a revoked nct_ opened a new tunnel ($TUNNEL_CONNECTED_BEFORE -> $TUNNEL_CONNECTED_AFTER)"
[ "$AGENT_CONNECTED_AFTER" = "$AGENT_CONNECTED_BEFORE" ] ||
	die "a revoked nct_ opened a new control session ($AGENT_CONNECTED_BEFORE -> $AGENT_CONNECTED_AFTER)"
[ "$LINK_UP_AFTER" = "$LINK_UP_BEFORE" ] ||
	die "the agent logged a new successful link up after revoke ($LINK_UP_BEFORE -> $LINK_UP_AFTER)"
ok "no new tunnel/control session and no new 'link up' after revoke (counts unchanged)"

# A direct dial with the revoked nct_ is the cleanest status-code evidence: the
# panel refuses it before the upgrade.
DIRECT_CODE=$(direct_tunnel_dial "$TMP/auth-b.hdr" "$TMP/direct-dial.json")
case "$DIRECT_CODE" in
401|403) ;;
*) cat "$TMP/direct-dial.json" >&2; die "direct tunnel dial with the revoked nct_ answered $DIRECT_CODE, want 401/403" ;;
esac
DIRECT_ERR=$(jq -r '.error.code // empty' "$TMP/direct-dial.json" 2>/dev/null || true)
[ "$DIRECT_ERR" = "unauthenticated" ] || die "direct dial error code is '$DIRECT_ERR', want unauthenticated"
ok "direct GET /agent/tunnel with the revoked nct_ -> $DIRECT_CODE $DIRECT_ERR"

# The panel read fails closed. A terminal row is answered 404 without calling
# the BFF (agent-api section 14.6); 503 is accepted as the tunnel-required
# refusal if the panel ever moves revocation to that path instead.
code=$(curl -sS --max-time 30 -o "$TMP/revoked-read.json" -w '%{http_code}' -b "$JAR" -c "$JAR" \
	"$BASE_URL/api/nodes/$NODE_ID/v1/files?path=%2Fopt%2Fagent2%2Fdata") ||
	die "the read after revoke failed at the transport level"
READ_CODE=$(jq -r '.error.code // empty' "$TMP/revoked-read.json" 2>/dev/null || true)
case "$code:$READ_CODE" in
404:node_not_found)
	ok "read after revoke -> 404 node_not_found (terminal row: the BFF is not called, so no fallback)"
	;;
503:agent_api_unavailable)
	wait_log_count "$PANEL" "agent tunnel required but not live; refusing loopback.*node=$NODE_ID" 1
	ok "read after revoke -> 503 agent_api_unavailable (tunnel-required refusal, no loopback)"
	;;
*)
	cat "$TMP/revoked-read.json" >&2
	die "read after revoke answered $code $READ_CODE, want 404 node_not_found or 503 agent_api_unavailable"
	;;
esac
TUNNEL_RESP_AFTER=$(log_count "$PANEL" "agent tunnel response.*node=$NODE_ID")
[ "$TUNNEL_RESP_AFTER" = "$TUNNEL_RESP_BEFORE" ] ||
	die "a read after revoke still produced a tunnel response ($TUNNEL_RESP_BEFORE -> $TUNNEL_RESP_AFTER)"
ok "no post-revoke tunnel response; api_transport stays '$(node_field "$NODE_ID" '.api_transport')' but is unreachable"
assert_loopback_closed
assert_local_agent_token_absent
ok "the revoked node has no loopback fallback: panel loopback closed, no local agent token"

# ---------------------------------------------------------------------------
printf '\n== 6. re-enrolling the same node_id is refused by the terminal row ==\n'
code=$(auth_json "$TMP/enroll-same.json" POST /api/nodes/enroll \
	"$(jq -nc --arg id "$NODE_ID" '{node_id:$id,name:$id,ttl_seconds:600}')")
case "$code" in
201) ;;
*) cat "$TMP/enroll-same.json" >&2; die "same-id re-enroll answered $code" ;;
esac
ENR2_TOKEN=$(jq -r '.token // empty' "$TMP/enroll-same.json")
[ -n "$ENR2_TOKEN" ] || die "same-id enroll response has no token"
printf '%s' "$ENR2_TOKEN" >"$TMP/enr-b2.txt"
chmod 0600 "$TMP/enr-b2.txt"
ok "POST /api/nodes/enroll (same node_id) -> 201 prefix=$(printf '%s' "$ENR2_TOKEN" | secret_prefix) (plaintext withheld)"

AGENT_CONNECTED_BEFORE2=$(log_count "$PANEL" "agent connected.*node=$NODE_ID")
CRED_VERIFIED_BEFORE2=$(log_count "$PANEL" "agent credential verified.*node=$NODE_ID")
AGENT_REJECTED_BEFORE=$(log_count "$PANEL" "agent rejected.*node=$NODE_ID.*node revoked")

docker stop "$NODE_CT" >/dev/null
write_token_in_volume "$NODE_VOL" "$ENR2_TOKEN"
docker start "$NODE_CT" >/dev/null
ok "node restarted with the fresh enr_ in place of the revoked nct_"

wait_log_count "$PANEL" "agent rejected.*node=$NODE_ID.*node revoked" "$((AGENT_REJECTED_BEFORE + 1))"
AGENT_REJECTED_LINE=$(docker logs "$PANEL" 2>&1 | grep 'agent rejected' | grep "node=$NODE_ID" | grep 'node revoked' | tail -1)
ok "panel log: $AGENT_REJECTED_LINE"
wait_log_count "$NODE_CT" "4401" 1

sleep 2
AGENT_CONNECTED_AFTER2=$(log_count "$PANEL" "agent connected.*node=$NODE_ID")
CRED_VERIFIED_AFTER2=$(log_count "$PANEL" "agent credential verified.*node=$NODE_ID")
[ "$AGENT_CONNECTED_AFTER2" = "$AGENT_CONNECTED_BEFORE2" ] ||
	die "a revoked node attached again after same-id re-enrollment ($AGENT_CONNECTED_BEFORE2 -> $AGENT_CONNECTED_AFTER2)"
[ "$CRED_VERIFIED_AFTER2" = "$CRED_VERIFIED_BEFORE2" ] ||
	die "the revoked row accepted a credential again ($CRED_VERIFIED_BEFORE2 -> $CRED_VERIFIED_AFTER2)"
[ "$(node_field "$NODE_ID" '.lifecycle')" = "revoked" ] || die "the row left the revoked lifecycle"
ok "same-id re-enrollment refused: no new attach, no new credential verification, lifecycle stays revoked"
info "the refused attach consumed the fresh enr_ (one-shot); a revoked node needs a new node_id"

# ---------------------------------------------------------------------------
printf '\n== 7. a new node_id and a new credential recover the service path ==\n'
docker stop "$NODE_CT" >/dev/null 2>&1 || true

code=$(auth_json "$TMP/enroll-new.json" POST /api/nodes/enroll \
	"$(jq -nc --arg id "$NODE2_ID" '{node_id:$id,name:$id,ttl_seconds:600}')")
case "$code" in
201) ;;
*) cat "$TMP/enroll-new.json" >&2; die "new-node enroll answered $code" ;;
esac
ENR3_TOKEN=$(jq -r '.token // empty' "$TMP/enroll-new.json")
[ -n "$ENR3_TOKEN" ] || die "new-node enroll response has no token"
printf '%s' "$ENR3_TOKEN" >"$TMP/enr-c.txt"
chmod 0600 "$TMP/enr-c.txt"
ok "POST /api/nodes/enroll node=$NODE2_ID -> 201 prefix=$(printf '%s' "$ENR3_TOKEN" | secret_prefix) (plaintext withheld)"

prepare_node_volume "$NODE2_VOL" "$NODE2_ID" "$ENR3_TOKEN"
start_node "$NODE2_CT" "$NODE2_ID" "$NODE2_VOL"
wait_node_online "$NODE2_ID"
wait_nct_persisted "$NODE2_CT"
NODE2_PREFIX=$(node_field "$NODE2_ID" '.credential_prefix')
NODE2_EPOCH=$(node_field "$NODE2_ID" '.credential_epoch')
[ "$NODE2_EPOCH" = "1" ] || die "new node credential_epoch is $NODE2_EPOCH, want 1"
[ "$(token_prefix "$NODE2_CT")" = "$NODE2_PREFIX" ] || die "new node token prefix != API prefix"
wait_log_count "$PANEL" "agent tunnel connected.*node=$NODE2_ID" 1
[ "$(node_field "$NODE2_ID" '.api_transport')" = "tunnel" ] || die "new node is not on the tunnel"
ok "node $NODE2_ID online/active on a fresh nct_ prefix=$NODE2_PREFIX epoch=$NODE2_EPOCH api_transport=tunnel"

docker exec "$NODE2_CT" cat /opt/agent2/etc/agent/token >"$TMP/nct-c.txt"
chmod 0600 "$TMP/nct-c.txt"
[ -s "$TMP/nct-c.txt" ] || die "cannot read the new node's credential"
printf 'Authorization: Bearer %s\n' "$(cat "$TMP/nct-c.txt")" >"$TMP/auth-c.hdr"
chmod 0600 "$TMP/auth-c.hdr"

MARKER2="p8r-recovery-marker-$RANDOM$RANDOM"
seed_marker "$NODE2_CT" "$MARKER2"
READS2_BEFORE=$(log_count "$PANEL" "agent tunnel response.*node=$NODE2_ID")
assert_marker_read "$NODE2_ID" "$NODE2_CT" "$MARKER2" "recovery"
wait_log_count "$PANEL" "agent tunnel response.*node=$NODE2_ID" "$((READS2_BEFORE + 2))"
ok "GET /api/nodes/$NODE2_ID/v1/files (list + content) answered 200; the service path recovered"

code=$(curl -sS --max-time 20 -o "$TMP/old-read.json" -w '%{http_code}' -b "$JAR" -c "$JAR" \
	"$BASE_URL/api/nodes/$NODE_ID/v1/files?path=%2Fopt%2Fagent2%2Fdata") ||
	die "the old-node read after recovery failed at the transport level"
[ "$code" = "404" ] || die "the revoked node became addressable again (answered $code)"
[ "$(jq -r '.error.code // empty' "$TMP/old-read.json")" = "node_not_found" ] ||
	die "the old-node read error code changed"
OLD_DIRECT=$(direct_tunnel_dial "$TMP/auth-b.hdr" "$TMP/old-direct.json")
case "$OLD_DIRECT" in
401|403) ;;
*) die "the old nct_ was resurrected by the new enrollment (direct dial answered $OLD_DIRECT)" ;;
esac
ok "old node stays revoked: read 404 node_not_found, old nct_ dial still $OLD_DIRECT"

# ---------------------------------------------------------------------------
printf '\n== 8. credential hygiene ==\n'
if docker logs "$PANEL" 2>&1 | grep -Eq '(nct|enr)_[A-Za-z0-9_-]{20,}'; then
	die "panel logs contain a credential-shaped string"
fi
for ct in "$NODE_CT" "$NODE2_CT"; do
	if docker logs "$ct" 2>&1 | grep -Eq '(nct|enr)_[A-Za-z0-9_-]{20,}'; then
		die "container $ct logs contain a credential-shaped string"
	fi
done
for token_file in "$TMP/nct-b.txt" "$TMP/enr-b.txt" "$TMP/enr-b2.txt" "$TMP/nct-c.txt" "$TMP/enr-c.txt"; do
	for ct in "$PANEL" "$NODE_CT" "$NODE2_CT"; do
		if docker logs "$ct" 2>&1 | grep -Fq -f "$token_file"; then
			die "container $ct logs contain the plaintext from $(basename "$token_file")"
		fi
	done
done
if docker logs "$PANEL" 2>&1 | grep -Eiq 'authorization: *bearer [a-z0-9_-]{20,}'; then
	die "a Bearer credential was logged"
fi
for ct in "$PANEL" "$NODE2_CT"; do
	if docker exec "$ct" sh -c 'tr "\000" "\n" < /proc/1/cmdline' 2>/dev/null |
		grep -Fq -f "$TMP/nct-b.txt" -f "$TMP/nct-c.txt"; then
		die "a credential appears in the $ct process command line"
	fi
done
ok "no nct_/enr_ plaintext in any container log, no Bearer header in the panel log"
ok "no credential in the panel or new-node process command line; the tunnel URL carries no query"

# ---------------------------------------------------------------------------
printf '\n== result ==\n'
ok "P8-6 revocation E2E passed: panel=$PANEL_ID revoked=$NODE_ID recovered=$NODE2_ID image=$IMAGE base=$BASE_IMAGE"
ok "checks: enroll->nct_, tunnel read 200, revoke 204, live tunnel+control closed,"
ok "        post-revoke tunnel dial 401, control 4401, no new session/link,"
ok "        revoked-node read fails closed with no fallback, same-id re-enroll refused,"
ok "        new node_id + nct_ recovers the read, old credential stays dead,"
ok "        no credential plaintext in logs/argv"
if [ "$KEEP" = "1" ]; then
	printf 'kept: containers=%s,%s,%s network=%s volumes=%s,%s,%s image=%s\n' \
		"$PANEL" "$NODE_CT" "$NODE2_CT" "$NET" "$PANEL_VOL" "$NODE_VOL" "$NODE2_VOL" "$IMAGE"
fi
