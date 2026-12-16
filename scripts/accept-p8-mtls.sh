#!/usr/bin/env bash
# P8-6 E2E: a panel and its agent on one machine, joined by the P8-5 mTLS data
# plane instead of the tunnel. This is the direct-TLS slice of P8-6; Relay-Panel,
# entry_mode switching and the control-anchor handoff stay out of scope.
#
# Shape. One container (the dev image's entrypoint starts the panel and its
# built-in agent, each as its own process) in the host's network namespace, so
# the test can reach the TLS listener on the host's 127.0.0.1 and see real TLS
# alerts; the docker userland proxy on a published port rewrites a handshake
# failure into a bare reset. The agent's HTTP API listens on host loopback with
# agent.api.transport=mtls, so it serves HTTPS and requires a client
# certificate; it also starts no tunnel client. The panel gets its client
# identity from nodes.mtls (the container form: SAOPANEL_NODE_MTLS_*), and the
# node row's api_transport is switched to mtls through the panel database.
#
# Why a helper writes the row: P8-5 deliberately ships no admin HTTP setter for
# nodes.api_transport, and the registry cache only reloads a row at panel
# startup. The script therefore stops the panel, runs a small generated Go
# helper (internal/core/store + nodehub.SetAPITransport, no new API and no
# hand-written SQL), and starts the panel again. That is also the operator
# flow today: set the row, restart the panel.
#
# What is verified:
#   1. certificates: one CA, a server cert with SAN 127.0.0.1 + localhost, a
#      panel client cert, and a rogue CA/identity for the negative cases;
#   2. the agent starts with transport mtls, reports its advertised https
#      origin in Hello, and logs "agent tunnel disabled
#      reason=agent.api.transport=mtls";
#   3. the listener is TLS-only: a plaintext HTTP request is refused (400, "an
#      HTTP request to an HTTPS server"), no client certificate and a rogue
#      client identity both fail the handshake, a trusted client cert completes
#      TLS (401 from the bearer gate, so mTLS is machine identity, not
#      authorization);
#   4. before the row is switched the same read answers 503 (the https address
#      is not used over the loopback transport) and reaches the agent zero
#      times; after the switch it answers 200 and lists a node-only marker;
#   5. every successful call is logged by the panel as agent mtls response with
#      addr=https://..., and the agent logs the matching /v1/files request;
#   6. an approved PUT /v1/files/content lands on the node, its sha256 matches,
#      and the node's writer lease goes to this panel;
#   7. a panel with a rogue client identity answers 503 and the agent records a
#      TLS handshake error, not an HTTP request; a panel with no nodes.mtls
#      answers 503 and never reaches the agent. Neither case opens a tunnel or
#      falls back to loopback;
#   8. a panel whose CA does not sign the agent's server certificate answers
#      503 (x509 unknown authority): the server is verified, no
#      InsecureSkipVerify;
#   9. no private key or client key material appears in any boot's logs, and
#      the key files are 0600;
#  10. cleanup removes the container, volume, image and temp tree, and
#      docker system df shows no new container/volume and only the base images.
#
# The temp tree lives under build/ (gitignored) rather than /tmp: the Docker
# daemon resolves bind-mount sources in its own namespace, where this session's
# /tmp is not the workspace's.
#
# Usage:
#   bash scripts/accept-p8-mtls.sh              # clean up on exit
#   KEEP=1 bash scripts/accept-p8-mtls.sh       # keep for inspection
#
# Requirements: docker, curl, jq, openssl, tar, sha256sum and the .toolchain/go
# tree in this checkout. Ports/names: HOST_PORT, AGENT_PORT, PANEL, VOL, IMAGE,
# BASE_IMAGE, PANEL_ID, ADMIN_USER, ADMIN_PASS.
set -euo pipefail

HOST_PORT=${HOST_PORT:-18108}
AGENT_PORT=${AGENT_PORT:-17443}
PANEL=${PANEL:-p8m-panel}
VOL=${VOL:-p8m-panel-root}
IMAGE=${IMAGE:-saopanel:p8m-mtls}
BASE_IMAGE=${BASE_IMAGE:-saopanel:dev-review}
PANEL_ID=${PANEL_ID:-p8m-panel}
ADMIN_USER=${ADMIN_USER:-admin}
ADMIN_PASS=${ADMIN_PASS:-P8m-Mtls-pass-2026}
KEEP=${KEEP:-0}

ROOT=$(cd "$(dirname "$0")/.." && pwd)
GO=${GO:-"$ROOT/.toolchain/go/bin/go"}
export GOROOT=${GOROOT:-"$ROOT/.toolchain/go"}
export GOPATH=${GOPATH:-"$ROOT/.toolchain/gopath"}
export GOCACHE=${GOCACHE:-"$ROOT/.toolchain/gocache"}
export GOMODCACHE=${GOMODCACHE:-"$GOPATH/pkg/mod"}
export GOPROXY=${GOPROXY:-https://goproxy.cn,direct}
export PATH="$GOROOT/bin:$PATH"
export CGO_ENABLED=0

TMP=$ROOT/build/p8m-mtls.$$
rm -rf "$TMP"
mkdir -p "$TMP/build" "$TMP/pki" "$TMP/logs"
# BuildKit writes its activity marker under DOCKER_CONFIG; keep that writable
# even when the caller runs with a read-only HOME.
export DOCKER_CONFIG=${DOCKER_CONFIG:-"$TMP/docker-config"}
mkdir -p "$DOCKER_CONFIG"
umask 077
JAR=$TMP/cookies.jar
HELPER_SRC=$TMP/helper
BASE_URL=http://127.0.0.1:$HOST_PORT
AGENT_URL=https://127.0.0.1:$AGENT_PORT
CERT_DIR=/opt/saopanel/etc/agent/pki
PANEL_CERT_DIR=/opt/saopanel/state/secrets/p8-mtls
BOOTS=0

ok() { printf 'PASS %s\n' "$*"; }
info() { printf 'INFO %s\n' "$*"; }
die() {
	printf 'FAIL %s\n' "$*" >&2
	exit 1
}

cleanup_accept() {
	docker rm -f "$PANEL" >/dev/null 2>&1 || true
	docker volume rm "$VOL" >/dev/null 2>&1 || true
	docker rmi "$IMAGE" >/dev/null 2>&1 || true
	# The temporary image's layers are the only thing this run adds to the
	# daemon-wide build cache; drop them again so the run leaves no footprint.
	docker builder prune -f >/dev/null 2>&1 || true
}

cleanup() {
	local status=$?
	if [ "$status" -ne 0 ] && [ "$BOOTS" -gt 0 ]; then
		printf '\n== failure diagnostics (current boot) ==\n' >&2
		docker logs "$PANEL" 2>&1 | tail -80 >&2 || true
	fi
	if [ "$KEEP" = "1" ]; then
		printf 'KEEP container=%s volume=%s image=%s tmp=%s\n' \
			"$PANEL" "$VOL" "$IMAGE" "$TMP" >&2
	else
		cleanup_accept
		rm -rf "$TMP"
	fi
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
		curl -sS --max-time 15 -o "$out" -w '%{http_code}' -b "$JAR" -c "$JAR" \
			-H "X-CSRF-Token: $csrf" -H 'Content-Type: application/json' \
			-X "$method" -d @- "$@" "$BASE_URL$path"
}

auth_write() {
	# auth_write OUT METHOD PATH [extra curl args...] is the non-JSON form.
	local out=$1 method=$2 path=$3
	shift 3
	local csrf
	csrf=$(csrf_token)
	[ -n "$csrf" ] || die "no CSRF cookie in the jar"
	curl -sS --max-time 180 -o "$out" -w '%{http_code}' -b "$JAR" -c "$JAR" \
		-H "X-CSRF-Token: $csrf" -X "$method" "$@" "$BASE_URL$path"
}

node_field() {
	# node_field JQ_EXPR: one field of the home node, empty when absent.
	jq -r --arg id "$NODE_ID" ".nodes[] | select(.id == \$id) | $1 // empty"
}

log_count() {
	# log_count PATTERN: matching lines in the current container's log.
	local count
	count=$(docker logs "$PANEL" 2>&1 | grep -c -- "$1" 2>/dev/null || true)
	printf '%s' "${count:-0}"
}

wait_log_count() {
	# wait_log_count PATTERN MIN: wait for at least MIN matching lines.
	local pattern=$1 min=$2 count
	for _ in $(seq 1 240); do
		count=$(log_count "$pattern")
		[ "$count" -ge "$min" ] && return 0
		sleep 0.5
	done
	die "container $PANEL never logged $min line(s) matching '$pattern'"
}

wait_health() {
	for _ in $(seq 1 160); do
		curl -fsS --max-time 2 "$BASE_URL/healthz" >/dev/null 2>&1 && return 0
		if ! docker inspect -f '{{.State.Running}}' "$PANEL" 2>/dev/null | grep -q true; then
			docker logs "$PANEL" 2>&1 | tail -40 >&2 || true
			die "panel container exited before /healthz"
		fi
		sleep 0.5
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
	fi
	code=$(auth_json "$TMP/login.json" POST /api/auth/login \
		"$(jq -nc --arg u "$ADMIN_USER" --arg p "$ADMIN_PASS" '{username:$u,password:$p}')")
	case "$code" in
	200) info "login as $ADMIN_USER succeeded" ;;
	202) die "login requires a second factor; this acceptance cannot continue" ;;
	*) cat "$TMP/login.json" >&2; die "login answered $code" ;;
	esac
}

wait_node_online() {
	local state
	for _ in $(seq 1 240); do
		state=$(api_json /api/nodes |
			jq -r --arg id "$NODE_ID" '.nodes[] | select(.id == $id) | .status' 2>/dev/null |
			head -1 || true)
		[ "$state" = "online" ] && return 0
		sleep 0.5
	done
	die "node $NODE_ID never reached status online (last '$state')"
}

home_node_id() {
	api_json /api/nodes | jq -r '.home_node_id // empty'
}

# start_panel starts the container with an optional nodes.mtls identity. The
# agent starts from the agent.yaml prepared in the volume; there is no
# panel.yaml here, so nodes.mtls comes from its documented environment form.
start_panel() {
	docker rm -f "$PANEL" >/dev/null 2>&1 || true
	docker run -d --name "$PANEL" --network host \
		-v "$VOL:/opt/saopanel" \
		-e SAOPANEL_LISTEN="127.0.0.1:$HOST_PORT" \
		-e SAOPANEL_ENTRANCE=off \
		-e SAOPANEL_PANEL_ID="$PANEL_ID" \
		-e SAOPANEL_LOG_LEVEL=debug \
		"$@" "$IMAGE" >/dev/null || die "docker run of the panel failed"
	BOOTS=$((BOOTS + 1))
	wait_health
	docker logs "$PANEL" >"$TMP/logs/boot$BOOTS.log" 2>&1 || true
	login
}

mtls_env_proper() {
	printf '%s\n' \
		-e "SAOPANEL_NODE_MTLS_CERT_FILE=$PANEL_CERT_DIR/panel.crt" \
		-e "SAOPANEL_NODE_MTLS_KEY_FILE=$PANEL_CERT_DIR/panel.key" \
		-e "SAOPANEL_NODE_MTLS_CA_FILE=$PANEL_CERT_DIR/ca.crt"
}

mtls_env_rogue_client() {
	printf '%s\n' \
		-e "SAOPANEL_NODE_MTLS_CERT_FILE=$PANEL_CERT_DIR/rogue.crt" \
		-e "SAOPANEL_NODE_MTLS_KEY_FILE=$PANEL_CERT_DIR/rogue.key" \
		-e "SAOPANEL_NODE_MTLS_CA_FILE=$PANEL_CERT_DIR/ca.crt"
}

# snapshot_logs saves one boot's log before the container is recreated; the
# secret scan at the end reads every boot, not just the last one.
snapshot_logs() {
	docker logs "$PANEL" >"$TMP/logs/boot$BOOTS.log" 2>&1 || true
}

boot_log_count() {
	# boot_log_count N PATTERN: matching lines in boot N's saved log.
	local count
	count=$(grep -c -- "$2" "$TMP/logs/boot$1.log" 2>/dev/null || true)
	printf '%s' "${count:-0}"
}

tot_log() {
	# tot_log PATTERN: matching lines across every saved boot log.
	local count
	count=$(grep -h -c -- "$1" "$TMP"/logs/boot*.log 2>/dev/null | awk '{s+=$1} END{print s+0}' || true)
	printf '%s' "${count:-0}"
}

# preflight removes leftovers from an interrupted run and records the baseline
# the final df check compares against.
preflight() {
	for tool in docker curl jq openssl tar sha256sum; do
		command -v "$tool" >/dev/null || die "$tool is required"
	done
	[ -x "$GO" ] || die "go toolchain not found at $GO"
	cleanup_accept
	docker ps -a --format '{{.Names}}' >"$TMP/ps.before"
	docker volume ls -q >"$TMP/volumes.before"
	docker images --format '{{.Repository}}:{{.Tag}}' | sort >"$TMP/images.before"
	docker system df >"$TMP/df.before" 2>&1 || true
}

# ---------------------------------------------------------------------------
printf '== 1. build the current tree and a temporary image ==\n'
preflight
BASE_ID_BEFORE=$(docker image inspect -f '{{.Id}}' "$BASE_IMAGE" 2>/dev/null || true)
[ -n "$BASE_ID_BEFORE" ] || die "base image $BASE_IMAGE is missing"
mkdir -p "$HELPER_SRC"
cat >"$HELPER_SRC/main.go" <<'HELPER'
// p8nodeset is generated by scripts/accept-p8-mtls.sh under build/ (gitignored)
// and never shipped. P8-5 has no admin HTTP setter for nodes.api_transport, so
// the acceptance stops the panel and writes the row through the same store and
// nodehub validation the panel uses, then restarts it to reload the registry.
package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"time"

	"saopanel/internal/core/nodehub"
	"saopanel/internal/core/store"
)

func main() {
	dbPath := flag.String("db", "", "panel database (state/saopanel.db)")
	nodeID := flag.String("node", "", "node id")
	transport := flag.String("transport", "", "loopback | tunnel | mtls")
	flag.Parse()
	if *dbPath == "" || *nodeID == "" || *transport == "" {
		fail("usage: p8nodeset -db <path> -node <id> -transport <loopback|tunnel|mtls>")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db, err := store.Open(ctx, *dbPath)
	if err != nil {
		fail("open panel database: " + err.Error())
	}
	defer db.Close()

	reg := nodehub.NewRegistry(nodehub.RegistryOptions{DB: db})
	if err := reg.SetAPITransport(ctx, *nodeID, *transport); err != nil {
		fail("set api_transport: " + err.Error())
	}

	var got, addr string
	if err := db.SQL().QueryRowContext(ctx,
		`SELECT api_transport FROM nodes WHERE node_id = ?`, *nodeID).Scan(&got); err != nil {
		fail("read back api_transport: " + err.Error())
	}
	switch err := db.SQL().QueryRowContext(ctx,
		`SELECT addr FROM node_api_addrs WHERE node_id = ?`, *nodeID).Scan(&addr); {
	case errors.Is(err, sql.ErrNoRows):
		addr = ""
	case err != nil:
		fail("read node api address: " + err.Error())
	}
	emit(map[string]any{"node_id": *nodeID, "api_transport": got, "api_addr": addr})
}

func emit(v any) {
	enc := json.NewEncoder(os.Stdout)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		fail("encode: " + err.Error())
	}
}

func fail(msg string) {
	fmt.Fprintln(os.Stderr, "p8nodeset:", msg)
	os.Exit(1)
}
HELPER
(
	cd "$ROOT"
	"$GO" build -trimpath -buildvcs=false -ldflags '-s -w' -o "$TMP/build/saopanel" ./cmd/saopanel
	"$GO" build -trimpath -buildvcs=false -ldflags '-s -w' -o "$TMP/build/saopanel-agent" ./cmd/agent
	"$GO" build -trimpath -buildvcs=false -ldflags '-s -w' -o "$TMP/build/p8nodeset" \
		"./build/p8m-mtls.$$/helper"
) || die "go build failed"
rm -rf "$HELPER_SRC"
ok "built saopanel, saopanel-agent and the generated p8nodeset helper"

cat >"$TMP/build/Dockerfile" <<EOF
FROM $BASE_IMAGE
COPY saopanel /usr/local/bin/saopanel
COPY saopanel-agent /usr/local/bin/saopanel-agent
EOF
if ! docker build -q -t "$IMAGE" "$TMP/build" >"$TMP/build-image.log" 2>&1; then
	cat "$TMP/build-image.log" >&2
	die "docker build of $IMAGE failed"
fi
BASE_ID_AFTER=$(docker image inspect -f '{{.Id}}' "$BASE_IMAGE")
[ "$BASE_ID_AFTER" = "$BASE_ID_BEFORE" ] || die "base image changed during the acceptance"
ok "built $IMAGE from $BASE_IMAGE (base image unchanged, ID ${BASE_ID_BEFORE#sha256:})"

# ---------------------------------------------------------------------------
printf '\n== 2. certificates: CA, server SAN 127.0.0.1/localhost, panel client ==\n'
ca="$TMP/pki/ca.crt"
ca_key="$TMP/pki/ca.key"
server="$TMP/pki/server.crt"
panel_client="$TMP/pki/panel.crt"

openssl genrsa -out "$ca_key" 2048 2>/dev/null
openssl req -x509 -new -key "$ca_key" -sha256 -days 3 \
	-subj "/CN=saopanel-p8-mtls-ca" -out "$ca" \
	-addext "basicConstraints=critical,CA:TRUE" \
	-addext "keyUsage=critical,keyCertSign,cRLSign" 2>/dev/null
openssl genrsa -out "$TMP/pki/server.key" 2048 2>/dev/null
openssl req -new -key "$TMP/pki/server.key" -subj "/CN=p8-mtls-agent" \
	-out "$TMP/pki/server.csr" 2>/dev/null
openssl x509 -req -in "$TMP/pki/server.csr" -CA "$ca" -CAkey "$ca_key" \
	-CAcreateserial -days 3 -sha256 \
	-extfile <(printf 'subjectAltName=IP:127.0.0.1,DNS:localhost\nkeyUsage=critical,digitalSignature,keyEncipherment\nextendedKeyUsage=serverAuth\n') \
	-out "$server" 2>/dev/null
openssl genrsa -out "$TMP/pki/panel.key" 2048 2>/dev/null
openssl req -new -key "$TMP/pki/panel.key" -subj "/CN=p8-mtls-panel-client" \
	-out "$TMP/pki/panel.csr" 2>/dev/null
openssl x509 -req -in "$TMP/pki/panel.csr" -CA "$ca" -CAkey "$ca_key" \
	-CAcreateserial -days 3 -sha256 \
	-extfile <(printf 'keyUsage=critical,digitalSignature,keyEncipherment\nextendedKeyUsage=clientAuth\n') \
	-out "$panel_client" 2>/dev/null

# The rogue CA is only ever used to prove the checks are real: a client signed
# by it must be refused, and later a server signed by it must not be trusted by
# the panel's configured CA.
openssl genrsa -out "$TMP/pki/rogue-ca.key" 2048 2>/dev/null
openssl req -x509 -new -key "$TMP/pki/rogue-ca.key" -sha256 -days 3 \
	-subj "/CN=p8-mtls-rogue-ca" -out "$TMP/pki/rogue-ca.crt" 2>/dev/null
openssl genrsa -out "$TMP/pki/rogue.key" 2048 2>/dev/null
openssl req -new -key "$TMP/pki/rogue.key" -subj "/CN=p8-mtls-rogue-client" \
	-out "$TMP/pki/rogue.csr" 2>/dev/null
openssl x509 -req -in "$TMP/pki/rogue.csr" -CA "$TMP/pki/rogue-ca.crt" \
	-CAkey "$TMP/pki/rogue-ca.key" -CAcreateserial -days 3 -sha256 \
	-extfile <(printf 'keyUsage=critical,digitalSignature,keyEncipherment\nextendedKeyUsage=clientAuth\n') \
	-out "$TMP/pki/rogue.crt" 2>/dev/null
openssl genrsa -out "$TMP/pki/rogue-server.key" 2048 2>/dev/null
openssl req -new -key "$TMP/pki/rogue-server.key" -subj "/CN=p8-mtls-rogue-server" \
	-out "$TMP/pki/rogue-server.csr" 2>/dev/null
openssl x509 -req -in "$TMP/pki/rogue-server.csr" -CA "$TMP/pki/rogue-ca.crt" \
	-CAkey "$TMP/pki/rogue-ca.key" -CAcreateserial -days 3 -sha256 \
	-extfile <(printf 'subjectAltName=IP:127.0.0.1,DNS:localhost\nkeyUsage=critical,digitalSignature,keyEncipherment\nextendedKeyUsage=serverAuth\n') \
	-out "$TMP/pki/rogue-server.crt" 2>/dev/null

openssl verify -CAfile "$ca" "$server" >/dev/null || die "server cert does not chain to the CA"
openssl verify -CAfile "$ca" "$panel_client" >/dev/null || die "panel client cert does not chain to the CA"
SAN=$(openssl x509 -in "$server" -noout -ext subjectAltName)
printf '%s\n' "$SAN" | grep -q 'IP Address:127.0.0.1' ||
	die "server cert has no IP 127.0.0.1 SAN: $SAN"
printf '%s\n' "$SAN" | grep -q 'DNS:localhost' ||
	die "server cert has no DNS localhost SAN: $SAN"
if openssl verify -CAfile "$ca" "$TMP/pki/rogue.crt" >/dev/null 2>&1; then
	die "the rogue client cert verifies against the real CA; the negative case is not a negative"
fi
ok "CA, server (SAN IP:127.0.0.1,DNS:localhost), panel client and rogue CA/identity generated"
ok "server and panel certs chain to the CA; the rogue identity does not"
printf 'INFO sha256 server=%s panel_client=%s\n' \
	"$(sha256sum "$server" | awk '{print $1}' | cut -c1-16)" \
	"$(sha256sum "$panel_client" | awk '{print $1}' | cut -c1-16)"

# ---------------------------------------------------------------------------
printf '\n== 3. volume layout and the agent mTLS configuration ==\n'
docker volume create "$VOL" >/dev/null
docker run --rm -v "$VOL:/opt/saopanel" -v "$TMP/pki:/pki:ro" \
	--entrypoint sh "$IMAGE" -c '
set -eu
umask 022
R=/opt/saopanel
mkdir -p "$R"/state/site-conf "$R"/state/site-trash "$R"/state/certs "$R"/state/acme \
  "$R"/state/backups "$R"/state/snapshots "$R"/state/work \
  "$R"/state/secrets/p8-mtls "$R"/log/sites "$R"/log/apps "$R"/data \
  "$R"/etc/agent/pki "$R"/share/manifests "$R"/www "$R"/apps
cp /pki/ca.crt "$R"/etc/agent/pki/ca.crt
cp /pki/server.crt "$R"/etc/agent/pki/server.crt
cp /pki/server.key "$R"/etc/agent/pki/server.key
cp /pki/rogue-server.crt "$R"/etc/agent/pki/rogue-server.crt
cp /pki/rogue-server.key "$R"/etc/agent/pki/rogue-server.key
cp /pki/ca.crt "$R"/state/secrets/p8-mtls/ca.crt
cp /pki/panel.crt "$R"/state/secrets/p8-mtls/panel.crt
cp /pki/panel.key "$R"/state/secrets/p8-mtls/panel.key
cp /pki/rogue.crt "$R"/state/secrets/p8-mtls/rogue.crt
cp /pki/rogue.key "$R"/state/secrets/p8-mtls/rogue.key
chmod 0600 "$R"/etc/agent/pki/*.key "$R"/state/secrets/p8-mtls/*.key
chmod 0644 "$R"/etc/agent/pki/*.crt "$R"/state/secrets/p8-mtls/*.crt
' || die "volume preparation failed"

cat >"$TMP/agent.yaml" <<EOF
data_dir: /opt/saopanel
server: "ws://127.0.0.1:$HOST_PORT/agent"
log_level: debug

agent:
  api:
    enabled: true
    transport: mtls
    listen: "127.0.0.1:$AGENT_PORT"
    advertise: "127.0.0.1:$AGENT_PORT"
    cert_file: /opt/saopanel/etc/agent/pki/server.crt
    key_file: /opt/saopanel/etc/agent/pki/server.key
    client_ca_file: /opt/saopanel/etc/agent/pki/ca.crt

site:
  site_conf_dir: /opt/saopanel/state/site-conf
  web_root: /opt/saopanel/www
  log_dir: /opt/saopanel/log/sites
  site_trash_dir: /opt/saopanel/state/site-trash
  cert_dir: /opt/saopanel/state/certs
  acme_root: /opt/saopanel/state/acme
EOF
docker run --rm -v "$VOL:/opt/saopanel" -v "$TMP/agent.yaml:/agent.yaml:ro" \
	--entrypoint sh "$IMAGE" -c '
cp /agent.yaml /opt/saopanel/etc/agent/agent.yaml
chmod 0600 /opt/saopanel/etc/agent/agent.yaml
' || die "cannot install agent.yaml"
MODE_AGENT=$(docker run --rm -v "$VOL:/opt/saopanel" --entrypoint stat "$IMAGE" \
	-c '%a' /opt/saopanel/etc/agent/agent.yaml)
[ "$MODE_AGENT" = "600" ] || die "agent.yaml mode is $MODE_AGENT, want 0600"
MODE_KEYS=$(docker run --rm -v "$VOL:/opt/saopanel" --entrypoint stat "$IMAGE" \
	-c '%a' /opt/saopanel/etc/agent/pki/server.key)
[ "$MODE_KEYS" = "600" ] || die "server.key mode is $MODE_KEYS, want 0600"
MODE_PANEL_KEY=$(docker run --rm -v "$VOL:/opt/saopanel" --entrypoint stat "$IMAGE" \
	-c '%a' /opt/saopanel/state/secrets/p8-mtls/panel.key)
[ "$MODE_PANEL_KEY" = "600" ] || die "panel.key mode is $MODE_PANEL_KEY, want 0600"
ok "volume layout created; agent.yaml and both private keys are mode 0600"

# ---------------------------------------------------------------------------
printf '\n== 4. boot 1: agent on mTLS, panel with nodes.mtls, row still loopback ==\n'
mapfile -t PROPER_ENV < <(mtls_env_proper)
start_panel "${PROPER_ENV[@]}"
wait_log_count "agent HTTP API listening.*transport=mtls.*url=https://127.0.0.1:$AGENT_PORT" 1
AGENT_LISTEN_LINE=$(docker logs "$PANEL" 2>&1 | grep 'agent HTTP API listening' | tail -1)
ok "agent listener is mTLS: $AGENT_LISTEN_LINE"
wait_log_count 'agent tunnel disabled.*agent.api.transport=mtls' 1
TUNNEL_DISABLED_LINE=$(docker logs "$PANEL" 2>&1 | grep 'agent tunnel disabled' | tail -1)
ok "no tunnel client: $TUNNEL_DISABLED_LINE"
grep -qF 'node mTLS client configured' "$TMP/logs/boot1.log" ||
	die "panel did not load the nodes.mtls client identity"
ok "panel loaded its mTLS client identity from nodes.mtls env ($PANEL_CERT_DIR/panel.crt)"

# The panel assigns home_node_id when the built-in agent's Hello lands, which
# can be a few milliseconds after the admin session becomes usable: the panel
# and the agent are two processes in one container. Wait for the row instead of
# racing the WebSocket; a failed registration still ends in the same die.
for _ in $(seq 1 120); do
	NODE_ID=$(home_node_id)
	[ -n "$NODE_ID" ] && break
	sleep 0.25
done
[ -n "$NODE_ID" ] || die "the panel has no home node"

wait_node_online
COUNT=$(api_json /api/nodes | jq -r '.nodes | length')
[ "$COUNT" = "1" ] || die "expected exactly the built-in node, got $COUNT rows"
TRANSPORT_BEFORE=$(api_json /api/nodes | node_field '.api_transport')
[ "$TRANSPORT_BEFORE" = "loopback" ] ||
	die "node $NODE_ID api_transport is '$TRANSPORT_BEFORE', want loopback before the switch"
ok "home node $NODE_ID online with api_transport=$TRANSPORT_BEFORE and api_addr=https://127.0.0.1:$AGENT_PORT (from advertise)"

# ---------------------------------------------------------------------------
printf '\n== 5. wire probes against the mTLS listener (host loopback port %s) ==\n' "$AGENT_PORT"
# The host and the container share the loopback here, so the first probe sees
# the listener's own refusal; the in-container probe repeats it on the
# container's own stack and is what the operator would see there.
PLAIN_CODE=$(curl -sS -o "$TMP/plaintext.body" -w '%{http_code}' --max-time 5 \
	"http://127.0.0.1:$AGENT_PORT/v1/files" 2>"$TMP/plaintext.err" || true)
[ "$PLAIN_CODE" != "200" ] || die "plaintext HTTP to the agent answered 200"
if grep -q '"ok":true' "$TMP/plaintext.body"; then
	die "the mTLS listener served a plaintext API call"
fi
PLAIN_RAW=$(docker exec "$PANEL" sh -c \
	"printf 'GET /v1/files HTTP/1.0\\r\\n\\r\\n' | nc -w 2 127.0.0.1 $AGENT_PORT" 2>/dev/null || true)
printf '%s' "$PLAIN_RAW" | grep -q '400 Bad Request' ||
	die "the TLS listener did not answer a plaintext request with 400: $PLAIN_RAW"
printf '%s' "$PLAIN_RAW" | grep -q 'Client sent an HTTP request to an HTTPS server' ||
	die "the plaintext refusal is not the TLS listener's message: $PLAIN_RAW"
ok "plaintext HTTP is refused: the listener answers 400 'Client sent an HTTP request to an HTTPS server' and never an API body"

NOCERT_CODE=$(curl -sS -o /dev/null -w '%{http_code}' --max-time 5 --cacert "$ca" \
	"$AGENT_URL/v1/files" 2>"$TMP/nocert.err" || true)
[ -z "$NOCERT_CODE" ] || [ "$NOCERT_CODE" = "000" ] ||
	die "a client without a certificate got HTTP $NOCERT_CODE"
grep -qi 'certificate required' "$TMP/nocert.err" ||
	die "no-certificate error is not a TLS client-auth refusal: $(cat "$TMP/nocert.err")"
ok "no client certificate fails the handshake: $(tail -1 "$TMP/nocert.err")"

ROGUE_CODE=$(curl -sS -o /dev/null -w '%{http_code}' --max-time 5 --cacert "$ca" \
	--cert "$TMP/pki/rogue.crt" --key "$TMP/pki/rogue.key" "$AGENT_URL/v1/files" \
	2>"$TMP/rogue.err" || true)
[ -z "$ROGUE_CODE" ] || [ "$ROGUE_CODE" = "000" ] ||
	die "a rogue client certificate got HTTP $ROGUE_CODE"
grep -qi 'unknown ca' "$TMP/rogue.err" ||
	die "rogue-certificate error is not an unknown-CA refusal: $(cat "$TMP/rogue.err")"
ok "a client cert from another CA fails the handshake: $(tail -1 "$TMP/rogue.err")"

PANEL_CODE=$(curl -sS -o "$TMP/panel-direct.json" -w '%{http_code}' --max-time 5 \
	--cacert "$ca" --cert "$TMP/pki/panel.crt" --key "$TMP/pki/panel.key" \
	"$AGENT_URL/v1/files" || true)
[ "$PANEL_CODE" = "401" ] ||
	die "the trusted client cert did not reach the bearer gate (HTTP $PANEL_CODE)"
DIRECT_ERR=$(jq -r '.error.code // empty' "$TMP/panel-direct.json")
[ "$DIRECT_ERR" = "unauthenticated" ] ||
	die "trusted client cert reached the API but not the auth gate: $(cat "$TMP/panel-direct.json")"
ok "a trusted client cert completes TLS; the bearer gate still answers 401 $DIRECT_ERR (mTLS is machine identity, not authorization)"

LOCALHOST_CODE=$(curl -sS -o /dev/null -w '%{http_code}' --max-time 5 \
	--cacert "$ca" --cert "$TMP/pki/panel.crt" --key "$TMP/pki/panel.key" \
	--resolve "localhost:$AGENT_PORT:127.0.0.1" \
	"https://localhost:$AGENT_PORT/v1/files" || true)
[ "$LOCALHOST_CODE" = "401" ] ||
	die "the DNS localhost SAN did not verify (HTTP $LOCALHOST_CODE)"
ok "the certificate's DNS localhost SAN verifies too (HTTP 401 from the same bearer gate)"

# ---------------------------------------------------------------------------
printf '\n== 6. before the row switch the https address is not used over loopback ==\n'
PRE_AGENT=$(log_count 'agent api.*path=/v1/files')
PRE_CODE=$(curl -sS -o "$TMP/pre-switch.json" -w '%{http_code}' --max-time 20 \
	-b "$JAR" -c "$JAR" "$BASE_URL/api/v1/files?path=%2Fopt%2Fsaopanel%2Fdata" || true)
PRE_ERR=$(jq -r '.error.code // empty' "$TMP/pre-switch.json")
[ "$PRE_CODE" = "503" ] || die "pre-switch read answered $PRE_CODE, want 503: $(cat "$TMP/pre-switch.json")"
[ "$PRE_ERR" = "agent_api_unavailable" ] || die "pre-switch read error is '$PRE_ERR'"
sleep 0.5
POST_AGENT=$(log_count 'agent api.*path=/v1/files')
[ "$PRE_AGENT" = "$POST_AGENT" ] ||
	die "the pre-switch 503 reached the agent ($PRE_AGENT -> $POST_AGENT request lines)"
ok "api_transport=loopback with an https address answers 503 $PRE_ERR and reaches the agent zero times (no silent scheme downgrade)"

# ---------------------------------------------------------------------------
printf '\n== 7. switch nodes.api_transport=mtls and restart the panel ==\n'
snapshot_logs
docker stop "$PANEL" >/dev/null || die "cannot stop the panel"
SET_OUT=$(docker run --rm -v "$VOL:/mnt" -v "$TMP/build:/helper:ro" \
	--entrypoint /helper/p8nodeset "$IMAGE" \
	-db /mnt/state/saopanel.db -node "$NODE_ID" -transport mtls) ||
	die "p8nodeset failed to set api_transport=mtls"
SET_TRANSPORT=$(printf '%s' "$SET_OUT" | jq -r '.api_transport')
SET_ADDR=$(printf '%s' "$SET_OUT" | jq -r '.api_addr')
[ "$SET_TRANSPORT" = "mtls" ] || die "helper read back api_transport='$SET_TRANSPORT'"
[ "$SET_ADDR" = "https://127.0.0.1:$AGENT_PORT" ] ||
	die "node api address is '$SET_ADDR', want the advertised https origin"
ok "node $NODE_ID row now has api_transport=mtls and api_addr=$SET_ADDR (helper, panel stopped)"

start_panel "${PROPER_ENV[@]}"
wait_node_online
TRANSPORT_AFTER=$(api_json /api/nodes | node_field '.api_transport')
[ "$TRANSPORT_AFTER" = "mtls" ] ||
	die "node api_transport after the restart is '$TRANSPORT_AFTER', want mtls"
ok "the restarted panel reads api_transport=mtls from the database"

# ---------------------------------------------------------------------------
printf '\n== 8. reads over mTLS, no plaintext, no tunnel ==\n'
MARKER="p8m-mtls-marker-$RANDOM$RANDOM"
printf '%s\n' "$MARKER" |
	docker exec -i "$PANEL" sh -c 'umask 022; cat > /opt/saopanel/data/mtls-marker.txt' ||
	die "cannot seed the node marker file"
MTLS_BEFORE=$(log_count "agent mtls response.*addr=https://127.0.0.1:$AGENT_PORT")
READ_CODE=$(curl -sS -o "$TMP/list.json" -w '%{http_code}' --max-time 20 \
	-b "$JAR" -c "$JAR" "$BASE_URL/api/v1/files?path=%2Fopt%2Fsaopanel%2Fdata" || true)
[ "$READ_CODE" = "200" ] || die "GET /api/v1/files over mTLS answered $READ_CODE: $(cat "$TMP/list.json")"
jq -e '.data.items[] | select(.name == "mtls-marker.txt")' "$TMP/list.json" >/dev/null ||
	die "the mTLS file list does not include the node marker"
CONTENT_CODE=$(curl -sS -o "$TMP/marker.out" -w '%{http_code}' --max-time 20 \
	-b "$JAR" -c "$JAR" "$BASE_URL/api/v1/files/content?path=%2Fopt%2Fsaopanel%2Fdata%2Fmtls-marker.txt" || true)
[ "$CONTENT_CODE" = "200" ] || die "GET /api/v1/files/content over mTLS answered $CONTENT_CODE"
[ "$(cat "$TMP/marker.out")" = "$MARKER" ] || die "the mTLS content read did not return the marker"
ok "GET /api/v1/files and /api/v1/files/content answer 200 over mTLS and return the node marker"

wait_log_count "agent mtls response.*addr=https://127.0.0.1:$AGENT_PORT" "$((MTLS_BEFORE + 2))"
MTLS_LINE=$(docker logs "$PANEL" 2>&1 | grep 'agent mtls response' | tail -1)
ok "panel log: $MTLS_LINE"
AGENT_ACCESS=$(docker logs "$PANEL" 2>&1 | grep 'agent api' | grep 'path=/v1/files' | tail -1)
[ -n "$AGENT_ACCESS" ] || die "the agent did not log the mTLS API request"
ok "agent log: $AGENT_ACCESS (the request arrived at the agent over TLS)"
if docker logs "$PANEL" 2>&1 | grep 'agent mtls' | grep -q 'addr=http://'; then
	die "the panel made an mTLS call to an http:// address"
fi
if docker logs "$PANEL" 2>&1 | grep -q "http://127.0.0.1:$AGENT_PORT"; then
	die "the panel log names the agent API over plain http"
fi
ok "no panel-side agent call used plaintext http"

TUNNEL_PANEL=$(log_count 'agent tunnel \(connected\|response\|stream\|started\)')
[ "$TUNNEL_PANEL" = "0" ] || die "the panel logged $TUNNEL_PANEL tunnel data-plane line(s)"
TUNNEL_AGENT=$(tot_log 'agent tunnel started')
[ "$TUNNEL_AGENT" = "0" ] || die "the agent started a tunnel $TUNNEL_AGENT time(s)"
grep -q 'agent tunnel disabled.*agent.api.transport=mtls' "$TMP/logs/boot2.log" ||
	die "boot 2 did not record the mtls tunnel-disabled line"
[ "$TUNNEL_DISABLED_LINE" != "" ] || die "the tunnel-disabled line was not captured"
ok "no tunnel connection exists: the agent never starts one and the panel logs no tunnel data-plane line"

# ---------------------------------------------------------------------------
printf '\n== 9. approved write over mTLS ==\n'
WRITE_BODY="p8m-mtls-approved-write-$RANDOM$RANDOM"
printf '%s\n' "$WRITE_BODY" >"$TMP/write.txt"
WRITE_CODE=$(auth_write "$TMP/write.json" PUT \
	"/api/v1/files/content?path=%2Fopt%2Fsaopanel%2Fdata%2Fmtls-write.txt" \
	-H 'Content-Type: application/octet-stream' --data-binary @"$TMP/write.txt" || true)
[ "$WRITE_CODE" = "200" ] || die "PUT /v1/files/content over mTLS answered $WRITE_CODE: $(cat "$TMP/write.json")"
WRITE_SHA=$(jq -r '.data.sha256 // empty' "$TMP/write.json")
[ -n "$WRITE_SHA" ] || die "the write response has no sha256"
NODE_SHA=$(docker exec "$PANEL" sha256sum /opt/saopanel/data/mtls-write.txt | awk '{print $1}')
[ "$WRITE_SHA" = "$NODE_SHA" ] || die "write sha256 $WRITE_SHA != node file $NODE_SHA"
[ "$(docker exec "$PANEL" cat /opt/saopanel/data/mtls-write.txt)" = "$WRITE_BODY" ] ||
	die "the node file does not hold the written body"
ok "PUT /v1/files/content wrote the node file over mTLS (sha256=$WRITE_SHA)"
grep -q 'agent api: panel approval key loaded' "$TMP/logs/boot2.log" ||
	die "the agent never loaded the panel approval key"
ok "agent approved the write with the panel's signed token (panel approval key loaded)"
LEASE_HOLDER=$(api_json /api/nodes | node_field '.writer_lease.holder_panel_id')
LEASE_EPOCH=$(api_json /api/nodes | node_field '.writer_lease.epoch')
LEASE_EXPIRED=$(api_json /api/nodes | jq -r --arg id "$NODE_ID" '.nodes[] | select(.id == $id) | .writer_lease.expired')
[ "$LEASE_HOLDER" = "$PANEL_ID" ] || die "writer lease holder is '$LEASE_HOLDER', want $PANEL_ID"
[ "${LEASE_EPOCH:-0}" -ge 1 ] || die "writer lease epoch is '$LEASE_EPOCH'"
[ "$LEASE_EXPIRED" = "false" ] || die "writer lease reports expired=$LEASE_EXPIRED"
ok "writer lease after the write: holder=$LEASE_HOLDER epoch=$LEASE_EPOCH expired=$LEASE_EXPIRED"

# ---------------------------------------------------------------------------
printf '\n== 10. no fallback: rogue client identity ==\n'
snapshot_logs
mapfile -t ROGUE_ENV < <(mtls_env_rogue_client)
start_panel "${ROGUE_ENV[@]}"
ROGUE_PANEL_CODE=$(curl -sS -o "$TMP/rogue-panel.json" -w '%{http_code}' --max-time 30 \
	-b "$JAR" -c "$JAR" "$BASE_URL/api/v1/files?path=%2Fopt%2Fsaopanel%2Fdata" || true)
[ "$ROGUE_PANEL_CODE" = "503" ] ||
	die "a panel with a rogue client cert answered $ROGUE_PANEL_CODE, want 503"
ROGUE_ERR=$(jq -r '.error.code // empty' "$TMP/rogue-panel.json")
[ "$ROGUE_ERR" = "agent_api_unavailable" ] || die "rogue-client error is '$ROGUE_ERR'"
# The boot log was captured at start time; take it again now that the failed
# call (panel side and agent side) has been written.
snapshot_logs
grep -q 'agent mtls request failed' "$TMP/logs/boot3.log" ||
	die "the panel did not log the mTLS handshake failure"
grep -q 'certificate required' "$TMP/logs/boot3.log" ||
	die "the panel's mTLS failure is not a client-auth refusal"
grep -q 'TLS handshake error' "$TMP/logs/boot3.log" ||
	die "the agent did not record the TLS handshake error"
AGENT_REQUESTS=$(boot_log_count 3 'agent api.*path=/v1')
[ "$AGENT_REQUESTS" = "0" ] || die "the agent served $AGENT_REQUESTS request(s) despite the failed handshake"
ok "rogue client identity: panel answers 503 $ROGUE_ERR, agent logs a TLS handshake error and serves zero requests"
FAILED_LINE=$(grep 'agent mtls request failed' "$TMP/logs/boot3.log" | tail -1)
ok "panel log: $FAILED_LINE (the failed TLS reached the agent's port, so there was no fallback)"

# ---------------------------------------------------------------------------
printf '\n== 11. no fallback: panel with no nodes.mtls identity ==\n'
snapshot_logs
start_panel
NOCERT_PANEL_CODE=$(curl -sS -o "$TMP/nocert-panel.json" -w '%{http_code}' --max-time 30 \
	-b "$JAR" -c "$JAR" "$BASE_URL/api/v1/files?path=%2Fopt%2Fsaopanel%2Fdata" || true)
[ "$NOCERT_PANEL_CODE" = "503" ] ||
	die "a panel without a client identity answered $NOCERT_PANEL_CODE, want 503"
NOCERT_ERR=$(jq -r '.error.code // empty' "$TMP/nocert-panel.json")
[ "$NOCERT_ERR" = "agent_api_unavailable" ] || die "no-client error is '$NOCERT_ERR'"
snapshot_logs
grep -q 'node mTLS not configured' "$TMP/logs/boot4.log" ||
	die "the panel did not report that nodes.mtls is unset"
[ "$(boot_log_count 4 'agent api.*path=/v1')" = "0" ] ||
	die "the agent served a request although the panel had no mTLS client identity"
[ "$(boot_log_count 4 'agent tunnel \(connected\|response\|stream\|started\)')" = "0" ] ||
	die "a tunnel data-plane line appeared while the mtls row was unreachable"
ok "no client identity: panel answers 503 $NOCERT_ERR, never calls the agent, and opens no tunnel"

# ---------------------------------------------------------------------------
printf '\n== 12. no InsecureSkipVerify: a server cert from another CA is refused ==\n'
snapshot_logs
docker stop "$PANEL" >/dev/null
docker run --rm -v "$VOL:/opt/saopanel" --entrypoint sh "$IMAGE" -c '
cp /opt/saopanel/etc/agent/pki/rogue-server.crt /opt/saopanel/etc/agent/pki/server.crt
cp /opt/saopanel/etc/agent/pki/rogue-server.key /opt/saopanel/etc/agent/pki/server.key
chmod 0600 /opt/saopanel/etc/agent/pki/server.key
' || die "cannot swap the agent's server certificate"
start_panel "${PROPER_ENV[@]}"
BAD_SERVER_CODE=$(curl -sS -o "$TMP/bad-server.json" -w '%{http_code}' --max-time 30 \
	-b "$JAR" -c "$JAR" "$BASE_URL/api/v1/files?path=%2Fopt%2Fsaopanel%2Fdata" || true)
[ "$BAD_SERVER_CODE" = "503" ] ||
	die "a panel with the real CA accepted a rogue server cert (HTTP $BAD_SERVER_CODE)"
[ "$(jq -r '.error.code // empty' "$TMP/bad-server.json")" = "agent_api_unavailable" ] ||
	die "bad-server error is not agent_api_unavailable"
snapshot_logs
grep -q 'certificate signed by unknown authority' "$TMP/logs/boot5.log" ||
	die "the panel's failure does not name the x509 verification error"
[ "$(boot_log_count 5 'agent api.*path=/v1')" = "0" ] ||
	die "the agent served a request to a client that rejected its certificate"
ok "server identity is verified against nodes.mtls.ca_file: 503 x509 unknown authority, zero agent requests"

# ---------------------------------------------------------------------------
printf '\n== 13. secret hygiene ==\n'
# The static local-admin token is the one wire credential in this shape; it must
# never be printed. The scan is count-only so the value stays out of the log.
docker exec "$PANEL" cat /opt/saopanel/etc/agent/api.token >"$TMP/token.secret" 2>/dev/null ||
	die "cannot read the agent api token for the hygiene scan"
KEY_MARKERS=$(tot_log 'PRIVATE KEY')
[ "$KEY_MARKERS" = "0" ] || die "$KEY_MARKERS private-key marker(s) found in the boot logs"
for key in server.key panel.key rogue.key; do
	body=$(grep -v -- '-----' "$TMP/pki/$key" | head -1 | cut -c1-40)
	[ -n "$body" ] || die "cannot read $key for the hygiene scan"
	if grep -q -F -h -- "$body" "$TMP"/logs/boot*.log; then
		die "private key material from $key appears in the boot logs"
	fi
done
if grep -q -F -h -- "$(cat "$TMP/token.secret")" "$TMP"/logs/boot*.log; then
	die "the agent api token appears in the boot logs"
fi
if grep -q -h 'Authorization: Bearer' "$TMP"/logs/boot*.log; then
	die "a Bearer header appears in the boot logs"
fi
KEY_MODE=$(docker run --rm -v "$VOL:/opt/saopanel" --entrypoint stat "$IMAGE" \
	-c '%a' /opt/saopanel/etc/agent/pki/server.key)
[ "$KEY_MODE" = "600" ] || die "the server key is mode $KEY_MODE, want 0600"
ok "no private key, client key or api token in any boot log; no Bearer header; server key stays 0600"

# ---------------------------------------------------------------------------
printf '\n== 14. cleanup and no residue ==\n'
snapshot_logs
docker system df >"$TMP/df.before-cleanup" 2>&1 || true
if [ "$KEEP" = "1" ]; then
	info "KEEP=1: resources kept; residue checks skipped"
else
	cleanup_accept
	if docker ps -a --format '{{.Names}}' | grep -qx "$PANEL"; then
		die "container $PANEL survived cleanup"
	fi
	if docker volume ls -q | grep -qx "$VOL"; then
		die "volume $VOL survived cleanup"
	fi
	if docker image inspect "$IMAGE" >/dev/null 2>&1; then
		die "image $IMAGE survived cleanup"
	fi
	ok "container, volume and image removed; build cache pruned"
	docker images --format '{{.Repository}}:{{.Tag}}' | sort >"$TMP/images.after"
	diff -u "$TMP/images.before" "$TMP/images.after" >/dev/null ||
		die "image list changed: $(diff -u "$TMP/images.before" "$TMP/images.after" | tail -5)"
	DOCKER_DF=$(docker system df --format '{{.Type}}={{.TotalCount}}')
	printf '%s\n' "$DOCKER_DF"
	printf '%s\n' "$DOCKER_DF" | grep -qx 'Containers=0' || die "docker system df still reports containers"
	printf '%s\n' "$DOCKER_DF" | grep -qx 'Local Volumes=0' || die "docker system df still reports volumes"
	ok "docker system df: no containers, no volumes, only the base images from the start of the run"
fi

printf '\nP8-6 mTLS E2E PASSED (boots=%s, node=%s, image=%s)\n' "$BOOTS" "$NODE_ID" "$IMAGE"
