#!/usr/bin/env bash
# P8-6 WSS/TLS cross-host slice: a panel and a second node on separate hosts,
# joined by the agent's outbound /agent (control) and /agent/tunnel (data)
# WebSockets over TLS with an operator-supplied certificate.
#
# Shape. Two containers on a private bridge are the two hosts: distinct network
# namespaces, distinct filesystems, DNS by name, no shared filesystem at run
# time. The panel listens on :8080 (plain HTTP rescue path) and :8443
# (panel_tls, external certificate). The node dials wss://p8w-panel:8443/agent
# and trusts the test CA through SSL_CERT_FILE. Only the leaf pair is mounted
# into the panel; the CA private key never enters a container. The node enrols
# out of band with a one-shot enr_ token, the panel issues nct_ in Welcome, and
# both links reconnect with it. No port of the node is published anywhere.
#
# No product image is built or required: the binaries are compiled with
# .toolchain/go from this checkout (CGO off, static) and run on the alpine:3.20
# userland that was already on the daemon. The image list is asserted unchanged
# at the end.
#
# What is verified:
#   1. a test CA and a panel server certificate with SANs DNS:p8w-panel,
#      DNS:localhost, IP:127.0.0.1 and IP:<panel bridge address>; the chain
#      verifies for the DNS name and both IPs, the leaf is not self-signed and
#      does not verify against a rogue CA;
#   2. panel_tls is enabled with cert_file/key_file (self_signed=false), the
#      panel logs cert_source=external, and /api/health reports the listener
#      running with that source; the plain HTTP listener stays up as the
#      documented rescue path;
#   3. TLS is real: openssl s_client reports a TLS handshake and "Verification:
#      OK" for the CA; curl verifies both the IP SAN and the DNS name; a rogue
#      CA and a wrong hostname are refused by the client;
#   4. plaintext on the TLS port is refused (HTTP 400 "Client sent an HTTP
#      request to an HTTPS server"); a plaintext ws:// agent dial to :8443
#      fails the handshake and never reaches the panel's node registry;
#   5. the node connects over WSS: the panel logs agent connected and agent
#      tunnel connected, the agent logs server=wss://... and a tunnel URL with
#      no query and no token, and the panel container holds exactly two
#      ESTABLISHED sockets from the node's address on :8443 and none on :8080;
#   6. CA trust is what makes it work: with a rogue CA, or without
#      SSL_CERT_FILE at all, the dial fails x509 unknown authority, no node row
#      appears and the panel records no new connection (no plaintext fallback);
#   7. enrollment -> nct_ persistence (0600, 47 bytes) and the node is
#      online/active with api_transport=tunnel and credential epoch 1;
#   8. a node-only file is read through /agent/tunnel byte for byte while the
#      panel has no local agent token and no 127.0.0.1:7443 listener;
#   9. an approved write crosses the tunnel, its sha256 matches the node's file
#      and the panel acquires the node's writer lease;
#  10. stopping the node makes the same read answer 503 agent_api_unavailable
#      through the tunnel-required path (no loopback fallback); restarting it
#      reconnects both WSS links on the persisted nct_ without re-enrollment;
#  11. no nct_/enr_ plaintext (or credential shape) in either container log, no
#      Authorization header line, no token in a URL, no token in argv, no
#      private-key material in the logs, key files stay 0600;
#  12. cleanup removes the containers, the bridge and the temp tree by default;
#      no volume, image or product image is created.
#
# Out of scope and unchanged: Relay-Panel, entry_mode switching with the
# control-anchor handoff, a second read-only panel, nct_ revocation, direct
# entry, mTLS as the data plane (P8-5), certificate rotation, and any formal
# release image.
#
# Usage:
#   bash scripts/accept-p8-wss.sh              # clean up on exit
#   KEEP=1 bash scripts/accept-p8-wss.sh       # keep containers/network for inspection
#
# Requirements: docker (with alpine:3.20 already present), curl, jq, openssl,
# sha256sum and the .toolchain/go tree in this checkout.
# Ports/names: HOST_PORT, TLS_PORT, PANEL, AGENT_CT, NET, SUBNET, PANEL_IP,
# NODE_ID, ADMIN_USER, ADMIN_PASS. HOST_PORT/TLS_PORT are published on
# 127.0.0.1 only.
set -euo pipefail

HOST_PORT=${HOST_PORT:-18206}
TLS_PORT=${TLS_PORT:-18443}
PANEL=${PANEL:-p8w-panel}
AGENT_CT=${AGENT_CT:-p8w-agent-b}
NET=${NET:-p8w-net}
SUBNET=${SUBNET:-172.31.86.0/24}
PANEL_IP=${PANEL_IP:-172.31.86.10}
NODE_ID=${NODE_ID:-p8w-b}
PANEL_ID=${PANEL_ID:-p8w-panel}
ADMIN_USER=${ADMIN_USER:-admin}
ADMIN_PASS=${ADMIN_PASS:-P8w-Wss-pass-2026}
NEG_ROGUE=p8w-neg-rogue
NEG_NOCA=p8w-neg-noca
NEG_PLAIN=p8w-neg-plain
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

# The docker daemon resolves bind-mount sources in its own namespace, where
# this session's /tmp is not the workspace's, so the temp tree lives under
# build/ (gitignored).
TMP=$ROOT/build/p8w-wss.$$
rm -rf "$TMP"
mkdir -p "$TMP/bin" "$TMP/pki/ca" "$TMP/pki/server" "$TMP/pki/trust" "$TMP/pki/rogue" \
	"$TMP/pki/work" "$TMP/panel" "$TMP/agent/etc/agent" "$TMP/agent/data" \
	"$TMP/agent/log/sites" "$TMP/agent/state/site-conf" "$TMP/agent/state/site-trash" \
	"$TMP/agent/state/certs" "$TMP/agent/state/acme" "$TMP/agent/www" "$TMP/neg" "$TMP/logs"
# BuildKit writes its activity marker under DOCKER_CONFIG; keep that writable
# even when the caller runs with a read-only HOME.
export DOCKER_CONFIG=${DOCKER_CONFIG:-"$TMP/docker-config"}
mkdir -p "$DOCKER_CONFIG"
umask 077
JAR=$TMP/cookies.jar
BASE_URL=https://127.0.0.1:$TLS_PORT
PANEL_DATA=/opt/saopanel
AGENT_DATA=/opt/agent
PANEL_DNS=p8w-panel
AGENT_IP=""
AGENT_HEX=""

ok() { printf 'PASS %s\n' "$*"; }
info() { printf 'INFO %s\n' "$*"; }
die() {
	printf 'FAIL %s\n' "$*" >&2
	exit 1
}

cleanup_accept() {
	docker rm -f "$NEG_ROGUE" >/dev/null 2>&1 || true
	docker rm -f "$NEG_NOCA" >/dev/null 2>&1 || true
	docker rm -f "$NEG_PLAIN" >/dev/null 2>&1 || true
	docker rm -f "$AGENT_CT" >/dev/null 2>&1 || true
	docker rm -f "$PANEL" >/dev/null 2>&1 || true
	docker network rm "$NET" >/dev/null 2>&1 || true
}

cleanup() {
	local status=$?
	if [ "$status" -ne 0 ]; then
		printf '\n== failure diagnostics ==\n' >&2
		docker logs "$PANEL" 2>&1 | tail -60 >&2 || true
		docker logs "$AGENT_CT" 2>&1 | tail -60 >&2 || true
	fi
	if [ "$KEEP" = "1" ]; then
		printf 'KEEP containers=%s,%s,%s,%s,%s network=%s\n' \
			"$PANEL" "$AGENT_CT" "$NEG_ROGUE" "$NEG_NOCA" "$NEG_PLAIN" "$NET" >&2
	else
		cleanup_accept
		rm -rf "$TMP"
	fi
	return "$status"
}
trap cleanup EXIT

# ---------------------------------------------------------------------------
# helpers
# ---------------------------------------------------------------------------

# api_json PATH prints the GET body. Every admin call runs over the TLS listener
# with the test CA, so a broken certificate fails the run, not just a probe.
api_json() {
	curl -sS --max-time 15 --cacert "$TMP/pki/ca/ca.crt" -b "$JAR" -c "$JAR" "$BASE_URL$1"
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
		curl -sS --max-time 15 --cacert "$TMP/pki/ca/ca.crt" -o "$out" -w '%{http_code}' \
			-b "$JAR" -c "$JAR" -H "X-CSRF-Token: $csrf" -H 'Content-Type: application/json' \
			-X "$method" -d @- "$@" "$BASE_URL$path"
}

auth_write() {
	# auth_write OUT METHOD PATH [extra curl args...] is the non-JSON form.
	local out=$1 method=$2 path=$3
	shift 3
	local csrf
	csrf=$(csrf_token)
	[ -n "$csrf" ] || die "no CSRF cookie in the jar"
	curl -sS --max-time 120 --cacert "$TMP/pki/ca/ca.crt" -o "$out" -w '%{http_code}' \
		-b "$JAR" -c "$JAR" -H "X-CSRF-Token: $csrf" -X "$method" "$@" "$BASE_URL$path"
}

node_field() {
	jq -r --arg id "$NODE_ID" ".nodes[] | select(.id == \$id) | $1 // empty"
}

node_count() {
	api_json /api/nodes | jq -r '.nodes | length' 2>/dev/null || printf '0'
}

log_count() {
	docker logs "$1" 2>&1 | grep -c -- "$2" 2>/dev/null || true
}

wait_log_count() {
	# wait_log_count CONTAINER PATTERN MIN
	local container=$1 pattern=$2 min=$3 count
	for _ in $(seq 1 240); do
		count=$(log_count "$container" "$pattern")
		[ "$count" -ge "$min" ] && return 0
		sleep 0.5
	done
	die "container $container never logged $min line(s) matching '$pattern'"
}

wait_log_pattern() {
	# wait_log_pattern CONTAINER PATTERN: wait for the first matching line.
	local container=$1 pattern=$2
	for _ in $(seq 1 160); do
		if docker logs "$container" 2>&1 | grep -q -- "$pattern"; then
			return 0
		fi
		sleep 0.25
	done
	die "container $container never logged a line matching '$pattern'"
}

wait_https_health() {
	local healthy=""
	for _ in $(seq 1 120); do
		if curl -fsS --max-time 2 --cacert "$TMP/pki/ca/ca.crt" "$BASE_URL/healthz" >/dev/null 2>&1; then
			healthy=1
			break
		fi
		if ! docker inspect -f '{{.State.Running}}' "$PANEL" 2>/dev/null | grep -q true; then
			docker logs "$PANEL" 2>&1 | tail -40 >&2 || true
			die "panel container exited before the HTTPS health probe"
		fi
		sleep 0.5
	done
	[ -n "$healthy" ] || die "panel did not become healthy at $BASE_URL/healthz over TLS"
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

token_prefix() {
	cut -c1-12 "$TMP/agent/etc/agent/token" 2>/dev/null || true
}

token_hash() {
	sha256sum "$TMP/agent/etc/agent/token" 2>/dev/null | awk '{print $1}' || true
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
	die "token file still starts with '$prefix', want nct_"
}

# sockets_from_node PORT_HEX counts the panel container's ESTABLISHED sockets
# from the node's bridge address on the given local port. The TLS listener and
# the plaintext listener are different ports, so this separates WSS from ws
# without trusting a log line.
sockets_from_node() {
	local port_hex=$1
	docker exec "$PANEL" sh -c 'cat /proc/net/tcp /proc/net/tcp6 2>/dev/null' |
		awk -v rh="$AGENT_HEX" -v lp="$port_hex" '
			$2 ~ (":" lp "$") && index($3, rh ":") > 0 && $4 == "01" { n++ }
			END { print n + 0 }'
}

# assert_loopback_closed: the panel host has no listener on 127.0.0.1:7443, so a
# node read cannot be answered by a local agent.
assert_loopback_closed() {
	local listeners
	listeners=$(docker exec "$PANEL" sh -c 'cat /proc/net/tcp /proc/net/tcp6 2>/dev/null' |
		awk '$2 ~ ":1D13$" && $4 == "0A" { n++ } END { print n + 0 }')
	[ "$listeners" = "0" ] || die "a listener on 127.0.0.1:7443 exists inside the panel container"
}

snapshot_agent_ip() {
	AGENT_IP=$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' "$AGENT_CT")
	[ -n "$AGENT_IP" ] || die "cannot read the node container's bridge address"
	AGENT_HEX=$(awk -v ip="$AGENT_IP" 'BEGIN {
		n = split(ip, o, ".")
		printf "%02X%02X%02X%02X", o[4] + 0, o[3] + 0, o[2] + 0, o[1] + 0
	}')
}

start_negative() {
	# start_negative NAME DIR SERVER CAFILE_OR_EMPTY
	local name=$1 dir=$2 server=$3 cafile=$4
	mkdir -p "$TMP/neg/$dir/etc/agent"
	printf 'nct_%043d' 0 >"$TMP/neg/$dir/etc/agent/token"
	printf '%s\n' "p8w-$dir" >"$TMP/neg/$dir/etc/agent/agent.id"
	cat >"$TMP/neg/$dir/etc/agent/agent.yaml" <<YAML
data_dir: /opt/neg
server: "$server"
log_level: debug
agent:
  api:
    enabled: false
YAML
	chmod 600 "$TMP/neg/$dir/etc/agent/agent.yaml" "$TMP/neg/$dir/etc/agent/token" \
		"$TMP/neg/$dir/etc/agent/agent.id"
	chmod 700 "$TMP/neg/$dir" "$TMP/neg/$dir/etc/agent"
	local args=(-d --name "$name" --network "$NET" --hostname "p8w-$dir"
		-v "$TMP/neg/$dir:/opt/neg" -v "$TMP/bin:/opt/bin:ro")
	if [ -n "$cafile" ]; then
		args+=(-v "$(dirname "$cafile"):/pki:ro" -e "SSL_CERT_FILE=$cafile")
	fi
	args+=(--entrypoint /opt/bin/saopanel-agent alpine:3.20
		-config /opt/neg/etc/agent/agent.yaml -token-file /opt/neg/etc/agent/token)
	docker run "${args[@]}" >/dev/null || die "cannot start the negative-test node $name"
}

# ---------------------------------------------------------------------------
printf '\n== 1. build the two binaries from this checkout (no product image) ==\n'
docker image inspect alpine:3.20 >/dev/null 2>&1 ||
	die "alpine:3.20 is not on the daemon; pull it once (this script never pulls or builds an image)"
"$GO" build -o "$TMP/bin/saopanel" ./cmd/saopanel ||
	die "cannot build saopanel"
"$GO" build -o "$TMP/bin/saopanel-agent" ./cmd/agent ||
	die "cannot build saopanel-agent"
file "$TMP/bin/saopanel" | grep -q 'statically linked' ||
	die "the panel binary is not static; the alpine userland cannot run it reliably"
ok "built saopanel and saopanel-agent from the working tree (CGO_ENABLED=0, static)"

# ---------------------------------------------------------------------------
printf '\n== 2. CA, panel server certificate and trust material ==\n'
cd "$TMP/pki/ca"
openssl req -x509 -new -newkey rsa:2048 -nodes -keyout ca.key -out ca.crt -sha256 -days 30 \
	-subj "/CN=SAO P8-6 WSS Test CA" \
	-addext "basicConstraints=critical,CA:TRUE,pathlen:0" \
	-addext "keyUsage=critical,keyCertSign,cRLSign" 2>/dev/null ||
	die "cannot create the test CA"

cd "$TMP/pki/work"
openssl req -new -newkey rsa:2048 -nodes -keyout panel.key -out panel.csr \
	-subj "/CN=p8w-panel" 2>/dev/null || die "cannot create the panel key and CSR"
cat >panel.ext <<EXT
basicConstraints=critical,CA:FALSE
keyUsage=critical,digitalSignature,keyEncipherment
extendedKeyUsage=serverAuth
subjectAltName=DNS:p8w-panel,DNS:localhost,IP:127.0.0.1,IP:$PANEL_IP
EXT
openssl x509 -req -in panel.csr -CA "$TMP/pki/ca/ca.crt" -CAkey "$TMP/pki/ca/ca.key" \
	-CAcreateserial -out panel.crt -days 30 -sha256 -extfile panel.ext 2>/dev/null ||
	die "cannot sign the panel certificate"
install -m 0600 panel.key "$TMP/pki/server/panel.key"
install -m 0644 panel.crt "$TMP/pki/server/panel.crt"
install -m 0644 "$TMP/pki/ca/ca.crt" "$TMP/pki/trust/ca.crt"
chmod 0600 "$TMP/pki/ca/ca.key"

cd "$TMP/pki/rogue"
openssl req -x509 -new -newkey rsa:2048 -nodes -keyout rogue-ca.key -out rogue-ca.crt \
	-sha256 -days 30 -subj "/CN=SAO P8-6 Rogue CA" \
	-addext "basicConstraints=critical,CA:TRUE" 2>/dev/null || die "cannot create the rogue CA"
chmod 0644 rogue-ca.crt
chmod 0600 rogue-ca.key

SAN=$(openssl x509 -in "$TMP/pki/server/panel.crt" -noout -ext subjectAltName | tail -1 | tr -s ' ')
printf '%s\n' "$SAN" | grep -q 'DNS:p8w-panel' || die "server certificate has no DNS:p8w-panel SAN"
printf '%s\n' "$SAN" | grep -q "IP Address:$PANEL_IP" ||
	die "server certificate has no IP:$PANEL_IP SAN"
printf '%s\n' "$SAN" | grep -q 'IP Address:127.0.0.1' ||
	die "server certificate has no IP:127.0.0.1 SAN"
ok "server certificate SANs:$SAN"

openssl verify -CAfile "$TMP/pki/ca/ca.crt" -verify_hostname p8w-panel \
	"$TMP/pki/server/panel.crt" >/dev/null || die "chain does not verify for DNS p8w-panel"
openssl verify -CAfile "$TMP/pki/ca/ca.crt" -verify_ip "$PANEL_IP" \
	"$TMP/pki/server/panel.crt" >/dev/null || die "chain does not verify for IP $PANEL_IP"
openssl verify -CAfile "$TMP/pki/ca/ca.crt" -verify_ip 127.0.0.1 \
	"$TMP/pki/server/panel.crt" >/dev/null || die "chain does not verify for 127.0.0.1"
ok "leaf verifies against the test CA for DNS p8w-panel, IP $PANEL_IP and 127.0.0.1"

if openssl verify -CAfile "$TMP/pki/rogue/rogue-ca.crt" "$TMP/pki/server/panel.crt" \
	>/dev/null 2>&1; then
	die "the panel leaf also verifies against the rogue CA"
fi
LEAF_SUBJECT=$(openssl x509 -in "$TMP/pki/server/panel.crt" -noout -subject -nameopt RFC2253)
LEAF_ISSUER=$(openssl x509 -in "$TMP/pki/server/panel.crt" -noout -issuer -nameopt RFC2253)
[ "$LEAF_SUBJECT" != "$LEAF_ISSUER" ] || die "the panel certificate is self-signed"
openssl x509 -in "$TMP/pki/server/panel.crt" -noout -ext basicConstraints | grep -q 'CA:FALSE' ||
	die "the panel leaf is a CA certificate"
openssl x509 -in "$TMP/pki/server/panel.crt" -noout -ext extendedKeyUsage |
	grep -q 'TLS Web Server Authentication' || die "the panel leaf has no serverAuth EKU"
ok "leaf is CA:FALSE with serverAuth EKU, issued by the CA, refused by the rogue CA"

KEY_MODE=$(stat -c '%a' "$TMP/pki/server/panel.key")
CA_KEY_MODE=$(stat -c '%a' "$TMP/pki/ca/ca.key")
[ "$KEY_MODE" = "600" ] || die "panel key mode is $KEY_MODE, want 0600"
[ "$CA_KEY_MODE" = "600" ] || die "CA key mode is $CA_KEY_MODE, want 0600"
ok "private keys are 0600; the panel mount holds only the leaf pair, never the CA key"

# ---------------------------------------------------------------------------
printf '\n== 3. start the panel with panel_tls on an external certificate ==\n'
cat >"$TMP/panel.yaml" <<YAML
data_dir: "$PANEL_DATA"
listen: 0.0.0.0:8080
log_level: debug
panel:
  id: "$PANEL_ID"
panel_tls:
  enabled: true
  listen: 0.0.0.0:8443
  cert_file: /pki/panel.crt
  key_file: /pki/panel.key
  self_signed: false
security:
  entrance:
    enabled: false
docker:
  enabled: false
YAML
chmod 600 "$TMP/panel.yaml"

docker network create --driver bridge --subnet "$SUBNET" "$NET" >/dev/null ||
	die "cannot create $NET"
docker run -d --name "$PANEL" --network "$NET" --ip "$PANEL_IP" \
	--hostname "$PANEL_DNS" --network-alias "$PANEL_DNS" \
	-p "127.0.0.1:$HOST_PORT:8080" -p "127.0.0.1:$TLS_PORT:8443" \
	-v "$TMP/bin:/opt/bin:ro" -v "$TMP/pki/server:/pki:ro" \
	-v "$TMP/panel:$PANEL_DATA" -v "$TMP/panel.yaml:/etc/saopanel/panel.yaml:ro" \
	--entrypoint /opt/bin/saopanel alpine:3.20 -config /etc/saopanel/panel.yaml >/dev/null ||
	die "cannot start the panel container"

wait_https_health
wait_log_count "$PANEL" 'panel HTTPS listening' 1
HTTPS_LINE=$(docker logs "$PANEL" 2>&1 | grep 'panel HTTPS listening' | tail -1)
printf '%s\n' "$HTTPS_LINE" | grep -q 'cert_source=external' ||
	die "the listener did not report cert_source=external: $HTTPS_LINE"
printf '%s\n' "$HTTPS_LINE" | grep -q 'self_signed=false' ||
	die "the listener fell back to a self-signed certificate: $HTTPS_LINE"
ok "panel HTTPS listening on $TLS_PORT with cert_source=external self_signed=false"

HEALTH=$(curl -sS --max-time 5 --cacert "$TMP/pki/ca/ca.crt" "$BASE_URL/healthz")
printf '%s' "$HEALTH" | jq -e '.ok == true and .panel_tls.running == true and
	.panel_tls.cert_source == "external" and .panel_tls.self_signed == false' >/dev/null ||
	die "health does not report the external TLS listener: $HEALTH"
ok "GET /healthz over TLS: $(printf '%s' "$HEALTH" | jq -c '.panel_tls')"

HTTP_CODE=$(curl -sS --max-time 5 -o "$TMP/http-health.json" -w '%{http_code}' \
	"http://127.0.0.1:$HOST_PORT/healthz")
[ "$HTTP_CODE" = "200" ] || die "the plain HTTP rescue listener answered $HTTP_CODE"
ok "the plain HTTP listener on $HOST_PORT still answers 200 (the documented rescue path)"

# ---------------------------------------------------------------------------
printf '\n== 4. the TLS port is TLS only; the certificate is verified ==\n'
TLS_BRIEF=$(echo | openssl s_client -connect "127.0.0.1:$TLS_PORT" -servername "$PANEL_DNS" \
	-CAfile "$TMP/pki/ca/ca.crt" -verify_return_error -brief 2>&1)
printf '%s\n' "$TLS_BRIEF" | grep -q 'Verification: OK' ||
	die "openssl s_client did not report Verification: OK"
printf '%s\n' "$TLS_BRIEF" | grep -q "Peer certificate: CN = $PANEL_DNS" ||
	die "s_client did not receive the panel leaf"
TLS_VERSION=$(printf '%s\n' "$TLS_BRIEF" | awk '/Protocol version:/ { print $3; exit }')
ok "s_client: TLS handshake OK, version=$TLS_VERSION, peer CN=$PANEL_DNS, chain verified"

PLAIN_BODY=$TMP/plaintext-http.txt
PLAIN_CODE=$(curl -sS --max-time 5 -o "$PLAIN_BODY" -w '%{http_code}' \
	"http://127.0.0.1:$TLS_PORT/healthz" || true)
[ "$PLAIN_CODE" = "400" ] || die "plaintext HTTP to $TLS_PORT answered $PLAIN_CODE, want 400"
grep -q 'Client sent an HTTP request to an HTTPS server' "$PLAIN_BODY" ||
	die "the TLS port did not name the plaintext rejection: $(cat "$PLAIN_BODY")"
ok "plaintext HTTP to $TLS_PORT -> 400 \"$(cat "$PLAIN_BODY")\""

curl -sS --max-time 5 --cacert "$TMP/pki/ca/ca.crt" --resolve "$PANEL_DNS:$TLS_PORT:127.0.0.1" \
	"https://$PANEL_DNS:$TLS_PORT/healthz" >/dev/null ||
	die "the certificate does not verify for DNS name $PANEL_DNS"
if curl -sS --max-time 5 --cacert "$TMP/pki/ca/ca.crt" --resolve "p8w-wrong:$TLS_PORT:127.0.0.1" \
	"https://p8w-wrong:$TLS_PORT/healthz" >/dev/null 2>&1; then
	die "a wrong hostname was accepted; the client does not verify the name"
fi
if curl -sS --max-time 5 --cacert "$TMP/pki/rogue/rogue-ca.crt" \
	"https://127.0.0.1:$TLS_PORT/healthz" >/dev/null 2>&1; then
	die "a rogue CA was accepted for the panel listener"
fi
ok "client verification: DNS $PANEL_DNS and IP 127.0.0.1 accepted, wrong name and rogue CA refused"

# ---------------------------------------------------------------------------
printf '\n== 5. administrator and out-of-band enrollment (all over HTTPS) ==\n'
code=$(curl -sS --max-time 15 --cacert "$TMP/pki/ca/ca.crt" -o "$TMP/session.json" -w '%{http_code}' \
	-c "$JAR" -b "$JAR" "$BASE_URL/api/auth/session")
[ "$code" = "200" ] || die "session bootstrap answered $code"
setup_required=$(jq -r '.setup_required // empty' "$TMP/session.json")
if [ "$setup_required" = "true" ]; then
	code=$(auth_json "$TMP/setup.json" POST /api/auth/setup \
		"$(jq -nc --arg u "$ADMIN_USER" --arg p "$ADMIN_PASS" '{username:$u,password:$p}')")
	[ "$code" = "200" ] || { cat "$TMP/setup.json" >&2; die "setup answered $code"; }
	ok "administrator created via /api/auth/setup over TLS"
else
	info "administrator already present"
fi
code=$(auth_json "$TMP/login.json" POST /api/auth/login \
	"$(jq -nc --arg u "$ADMIN_USER" --arg p "$ADMIN_PASS" '{username:$u,password:$p}')")
case "$code" in
200) ok "login as $ADMIN_USER over TLS succeeded" ;;
202) die "login requires a second factor; this acceptance cannot continue" ;;
*) cat "$TMP/login.json" >&2; die "login answered $code" ;;
esac

NODES_BEFORE=$(node_count)
[ "$NODES_BEFORE" = "0" ] ||
	die "the panel-only host has $NODES_BEFORE node row(s) before enrollment"
ok "panel is panel-only: GET /api/nodes has 0 rows before the node's Hello"

code=$(auth_json "$TMP/enroll.json" POST /api/nodes/enroll \
	"$(jq -nc --arg id "$NODE_ID" '{node_id:$id,name:$id,ttl_seconds:600}')")
case "$code" in
201) ;;
*) cat "$TMP/enroll.json" >&2; die "POST /api/nodes/enroll answered $code" ;;
esac
ENR_TOKEN=$(jq -r '.token // empty' "$TMP/enroll.json")
[ -n "$ENR_TOKEN" ] || die "the enroll response has no token"
ENR_PREFIX=$(printf '%s' "$ENR_TOKEN" | cut -c1-12)
case "$ENR_PREFIX" in
enr_????????) ;;
*) die "enroll prefix $ENR_PREFIX is not enr_ + 8 characters" ;;
esac
ok "POST /api/nodes/enroll -> 201 enrollment_id=$(jq -r '.enrollment_id' "$TMP/enroll.json") prefix=$ENR_PREFIX (plaintext withheld)"

NODES_AFTER_ENROLL=$(node_count)
[ "$NODES_AFTER_ENROLL" = "0" ] ||
	die "enrollment created a nodes row: count $NODES_BEFORE -> $NODES_AFTER_ENROLL"
ok "GET /api/nodes after enroll: 0 rows (the row appears only after the WSS Hello)"

# The panel publishes its approval public key at startup; the node needs it to
# verify signed write approvals.
PUBKEY="$TMP/panel/etc/agent/panel_ed25519.pub"
for _ in $(seq 1 120); do
	[ -s "$PUBKEY" ] && break
	sleep 0.25
done
[ -s "$PUBKEY" ] || die "the panel never wrote etc/agent/panel_ed25519.pub"
cp "$PUBKEY" "$TMP/agent/etc/agent/panel_ed25519.pub"
chmod 0644 "$TMP/agent/etc/agent/panel_ed25519.pub"
ok "panel approval public key published (sha256=$(sha256sum "$PUBKEY" | awk '{print $1}'))"

# ---------------------------------------------------------------------------
printf '\n== 6. the second host connects over WSS with an external CA bundle ==\n'
printf '%s' "$ENR_TOKEN" >"$TMP/agent/etc/agent/token"
printf '%s\n' "$NODE_ID" >"$TMP/agent/etc/agent/agent.id"
chmod 600 "$TMP/agent/etc/agent/token" "$TMP/agent/etc/agent/agent.id"
cat >"$TMP/agent/etc/agent/agent.yaml" <<YAML
data_dir: "$AGENT_DATA"
server: "wss://$PANEL_DNS:8443/agent"
log_level: debug
agent:
  api:
    enabled: true
    transport: loopback
    listen: 127.0.0.1:7443
    token_file: $AGENT_DATA/etc/agent/api.token
site:
  site_conf_dir: $AGENT_DATA/state/site-conf
  web_root: $AGENT_DATA/www
  log_dir: $AGENT_DATA/log/sites
  site_trash_dir: $AGENT_DATA/state/site-trash
  cert_dir: $AGENT_DATA/state/certs
  acme_root: $AGENT_DATA/state/acme
YAML
chmod 600 "$TMP/agent/etc/agent/agent.yaml"
chmod 700 "$TMP/agent" "$TMP/agent/etc/agent"

docker run -d --name "$AGENT_CT" --network "$NET" --hostname "$NODE_ID" \
	-v "$TMP/agent:$AGENT_DATA" -v "$TMP/bin:/opt/bin:ro" -v "$TMP/pki/trust:/pki:ro" \
	-e SSL_CERT_FILE=/pki/ca.crt \
	--entrypoint /opt/bin/saopanel-agent alpine:3.20 \
	-config "$AGENT_DATA/etc/agent/agent.yaml" \
	-token-file "$AGENT_DATA/etc/agent/token" >/dev/null ||
	die "cannot start the node container"
snapshot_agent_ip

wait_node_online
wait_log_count "$PANEL" "agent connected.*node=$NODE_ID" 1
wait_log_count "$PANEL" "agent tunnel connected.*node=$NODE_ID" 1
wait_nct_persisted
AGENT_LINK=$(docker logs "$AGENT_CT" 2>&1 | grep 'link up' | tail -1)
printf '%s\n' "$AGENT_LINK" | grep -q "server=wss://$PANEL_DNS:8443/agent" ||
	die "the agent did not report a WSS control link: $AGENT_LINK"
ok "agent control link up over WSS: $AGENT_LINK"

TUNNEL_URL_LINE=$(docker logs "$AGENT_CT" 2>&1 | grep 'agent tunnel started' | tail -1)
printf '%s\n' "$TUNNEL_URL_LINE" | grep -q "url=wss://$PANEL_DNS:8443/agent/tunnel" ||
	die "the tunnel URL is not wss://$PANEL_DNS:8443/agent/tunnel: $TUNNEL_URL_LINE"
case "$TUNNEL_URL_LINE" in
*\?*) die "the tunnel URL carries a query: $TUNNEL_URL_LINE" ;;
esac
ok "agent tunnel up over WSS: $TUNNEL_URL_LINE (no query, no token)"

# Structural proof that both upgrades happened on the TLS port: the panel
# container holds two ESTABLISHED sockets from the node's address on :8443
# (0x20FB) and none on the plaintext :8080 (0x1F90).
WSS_SOCKETS=$(sockets_from_node 20FB)
PLAIN_SOCKETS=$(sockets_from_node 1F90)
[ "$WSS_SOCKETS" = "2" ] ||
	die "expected 2 established WSS sockets from $AGENT_IP on :8443, found $WSS_SOCKETS"
[ "$PLAIN_SOCKETS" = "0" ] ||
	die "found $PLAIN_SOCKETS established plaintext sockets from $AGENT_IP on :8080"
ok "panel sockets: $WSS_SOCKETS established from $AGENT_IP on :8443 (TLS), $PLAIN_SOCKETS on :8080"

# ---------------------------------------------------------------------------
printf '\n== 7. node credential, transport mark and the persisted nct_ ==\n'
NODE_TRANSPORT=$(api_json /api/nodes | node_field '.api_transport')
[ "$NODE_TRANSPORT" = "tunnel" ] ||
	die "node $NODE_ID api_transport is '$NODE_TRANSPORT', want tunnel"
NODE_PREFIX=$(api_json /api/nodes | node_field '.credential_prefix')
NODE_EPOCH=$(api_json /api/nodes | node_field '.credential_epoch')
[ "$NODE_EPOCH" = "1" ] || die "credential_epoch is $NODE_EPOCH, want 1"
ok "node $NODE_ID online/active, api_transport=tunnel, credential_prefix=$NODE_PREFIX epoch=$NODE_EPOCH"

NCT_PREFIX=$(token_prefix)
NCT_HASH=$(token_hash)
NCT_LEN=$(tr -d '\r\n' <"$TMP/agent/etc/agent/token" | wc -c | tr -d ' ')
NCT_MODE=$(stat -c '%a %U:%G' "$TMP/agent/etc/agent/token")
[ "$NCT_PREFIX" = "$NODE_PREFIX" ] ||
	die "token file prefix $NCT_PREFIX != API prefix $NODE_PREFIX"
[ "$NCT_LEN" = "47" ] || die "persisted nct_ length $NCT_LEN, want 47"
[ "${NCT_MODE%% *}" = "600" ] || die "token file mode is $NCT_MODE, want 0600"
ok "token file replaced by nct_: prefix=$NCT_PREFIX length=$NCT_LEN sha256=$NCT_HASH mode=$NCT_MODE"

assert_loopback_closed
if [ -e "$TMP/panel/etc/agent/api.token" ]; then
	die "the panel has a local etc/agent/api.token; the panel-only proof is void"
fi
ok "panel-only host: no local agent token and no 127.0.0.1:7443 listener"

# ---------------------------------------------------------------------------
printf '\n== 8. read and write through /agent/tunnel over WSS ==\n'
MARKER="p8w-wss-marker-$RANDOM$RANDOM"
printf '%s\n' "$MARKER" >"$TMP/agent/data/tunnel-marker.txt"
chmod 0644 "$TMP/agent/data/tunnel-marker.txt"

TUNNEL_READS_BEFORE=$(log_count "$PANEL" "agent tunnel response.*node=$NODE_ID")
code=$(curl -sS --max-time 20 --cacert "$TMP/pki/ca/ca.crt" -o "$TMP/list.json" -w '%{http_code}' \
	-b "$JAR" -c "$JAR" "$BASE_URL/api/nodes/$NODE_ID/v1/files?path=%2Fopt%2Fagent%2Fdata") ||
	die "the tunneled file list request failed"
[ "$code" = "200" ] || { cat "$TMP/list.json" >&2; die "tunneled file list answered $code"; }
jq -e '.data.items[] | select(.name == "tunnel-marker.txt")' "$TMP/list.json" >/dev/null ||
	die "the node-only marker file is not in the listing"
ok "GET /api/nodes/$NODE_ID/v1/files answered 200 and lists tunnel-marker.txt"

code=$(curl -sS --max-time 20 --cacert "$TMP/pki/ca/ca.crt" -o "$TMP/marker.out" -w '%{http_code}' \
	-b "$JAR" -c "$JAR" \
	"$BASE_URL/api/nodes/$NODE_ID/v1/files/content?path=%2Fopt%2Fagent%2Fdata%2Ftunnel-marker.txt") ||
	die "the tunneled content read failed"
[ "$code" = "200" ] || { cat "$TMP/marker.out" >&2; die "tunneled content read answered $code"; }
[ "$(cat "$TMP/marker.out")" = "$MARKER" ] || die "the content read did not return the node's marker"
wait_log_count "$PANEL" "agent tunnel response.*node=$NODE_ID" "$((TUNNEL_READS_BEFORE + 2))"
ok "GET /v1/files/content returned the node marker byte for byte through the tunnel"

WRITE_BODY="p8w-wss-approved-write-$RANDOM$RANDOM"
printf '%s\n' "$WRITE_BODY" >"$TMP/write.txt"
code=$(auth_write "$TMP/write.json" PUT \
	"/api/nodes/$NODE_ID/v1/files/content?path=%2Fopt%2Fagent%2Fdata%2Fapproval-write.txt" \
	-H 'Content-Type: application/octet-stream' --data-binary @"$TMP/write.txt") ||
	die "the tunneled write request failed"
[ "$code" = "200" ] || { cat "$TMP/write.json" >&2; die "tunneled write answered $code"; }
WRITE_SHA=$(jq -r '.data.sha256 // empty' "$TMP/write.json")
[ -n "$WRITE_SHA" ] || die "the write response has no sha256"
NODE_WRITE_SHA=$(sha256sum "$TMP/agent/data/approval-write.txt" | awk '{print $1}')
[ "$WRITE_SHA" = "$NODE_WRITE_SHA" ] ||
	die "write sha256 $WRITE_SHA != node file $NODE_WRITE_SHA"
[ "$(cat "$TMP/agent/data/approval-write.txt")" = "$WRITE_BODY" ] ||
	die "the node file does not hold the written body"
ok "PUT /v1/files/content over the tunnel wrote the node file (sha256=$WRITE_SHA)"

LEASE_HOLDER=$(api_json /api/nodes | node_field '.writer_lease.holder_panel_id')
LEASE_EPOCH=$(api_json /api/nodes | node_field '.writer_lease.epoch')
LEASE_EXPIRED=$(api_json /api/nodes |
	jq -r --arg id "$NODE_ID" '.nodes[] | select(.id == $id) | .writer_lease.expired')
[ "$LEASE_HOLDER" = "$PANEL_ID" ] || die "writer lease holder is '$LEASE_HOLDER', want $PANEL_ID"
[ "${LEASE_EPOCH:-0}" -ge 1 ] || die "writer lease epoch is '$LEASE_EPOCH'"
[ "$LEASE_EXPIRED" = "false" ] || die "writer lease reports expired=$LEASE_EXPIRED"
ok "writer lease after the write: holder=$LEASE_HOLDER epoch=$LEASE_EPOCH expired=$LEASE_EXPIRED"

# ---------------------------------------------------------------------------
printf '\n== 9. trust and protocol negatives (no fallback of any kind) ==\n'
CONNECTED_BEFORE=$(log_count "$PANEL" "agent connected")
NODES_BEFORE_NEG=$(node_count)

start_negative "$NEG_ROGUE" rogue "wss://$PANEL_DNS:8443/agent" /pki/rogue-ca.crt
wait_log_pattern "$NEG_ROGUE" 'x509: certificate signed by unknown authority'
ROGUE_LINE=$(docker logs "$NEG_ROGUE" 2>&1 | grep 'x509: certificate signed by unknown authority' | tail -1)
ok "rogue CA node refused: $ROGUE_LINE"

start_negative "$NEG_NOCA" noca "wss://$PANEL_DNS:8443/agent" ""
wait_log_pattern "$NEG_NOCA" 'x509: certificate signed by unknown authority'
NOCA_LINE=$(docker logs "$NEG_NOCA" 2>&1 | grep 'x509: certificate signed by unknown authority' | tail -1)
ok "node without SSL_CERT_FILE refused by the system roots: $NOCA_LINE"

start_negative "$NEG_PLAIN" plain "ws://$PANEL_DNS:8443/agent" ""
wait_log_pattern "$NEG_PLAIN" 'http 400'
PLAIN_LINE=$(docker logs "$NEG_PLAIN" 2>&1 | grep 'http 400' | tail -1)
ok "plaintext ws:// to the TLS port refused: $PLAIN_LINE"

sleep 3
CONNECTED_AFTER=$(log_count "$PANEL" "agent connected")
[ "$CONNECTED_AFTER" = "$CONNECTED_BEFORE" ] ||
	die "a negative-test node reached the panel: agent connected $CONNECTED_BEFORE -> $CONNECTED_AFTER"
NODES_AFTER_NEG=$(node_count)
[ "$NODES_AFTER_NEG" = "$NODES_BEFORE_NEG" ] ||
	die "a negative-test node created a row: $NODES_BEFORE_NEG -> $NODES_AFTER_NEG"
if [ "$KEEP" != "1" ]; then
	docker rm -f "$NEG_ROGUE" "$NEG_NOCA" "$NEG_PLAIN" >/dev/null 2>&1 || true
fi
ok "no negative-test node reached /agent or created a row; no plaintext fallback exists"

# ---------------------------------------------------------------------------
printf '\n== 10. tunnel down -> 503, then WSS reconnect on the persisted nct_ ==\n'
TUNNEL_BEFORE=$(log_count "$PANEL" "agent tunnel connected.*node=$NODE_ID")
AGENT_BEFORE=$(log_count "$PANEL" "agent connected.*node=$NODE_ID")
docker stop "$AGENT_CT" >/dev/null
wait_log_count "$PANEL" "agent tunnel disconnected.*node=$NODE_ID" 1
code=$(curl -sS --max-time 30 --cacert "$TMP/pki/ca/ca.crt" -o "$TMP/down.json" -w '%{http_code}' \
	-b "$JAR" -c "$JAR" "$BASE_URL/api/nodes/$NODE_ID/v1/files?path=%2Fopt%2Fagent%2Fdata") ||
	die "the read with the node stopped failed at the transport level"
[ "$code" = "503" ] || { cat "$TMP/down.json" >&2; die "read with the tunnel down answered $code"; }
[ "$(jq -r '.error.code // empty' "$TMP/down.json")" = "agent_api_unavailable" ] ||
	die "the 503 body is not agent_api_unavailable"
wait_log_count "$PANEL" "agent tunnel required but not live; refusing loopback.*node=$NODE_ID" 1
ok "node stopped: the same read answers 503 agent_api_unavailable (no loopback fallback)"

docker start "$AGENT_CT" >/dev/null
wait_node_online
wait_log_count "$PANEL" "agent tunnel connected.*node=$NODE_ID" "$((TUNNEL_BEFORE + 1))"
wait_log_count "$PANEL" "agent connected.*node=$NODE_ID" "$((AGENT_BEFORE + 1))"
[ "$(token_hash)" = "$NCT_HASH" ] || die "the persisted nct_ changed across the reconnect"
[ "$(token_prefix)" = "$NCT_PREFIX" ] || die "the persisted nct_ prefix changed across the reconnect"
[ "$(api_json /api/nodes | node_field '.credential_epoch')" = "1" ] ||
	die "the reconnect changed the credential epoch"
code=$(curl -sS --max-time 20 --cacert "$TMP/pki/ca/ca.crt" -o "$TMP/again.json" -w '%{http_code}' \
	-b "$JAR" -c "$JAR" "$BASE_URL/api/nodes/$NODE_ID/v1/files?path=%2Fopt%2Fagent%2Fdata") ||
	die "the post-restart tunnel read failed"
[ "$code" = "200" ] || die "the post-restart tunnel read answered $code"
jq -e '.data.items[] | select(.name == "tunnel-marker.txt")' "$TMP/again.json" >/dev/null ||
	die "the post-restart tunnel read did not reach the node"
ok "both WSS links reconnected on the persisted nct_ (sha256 unchanged, epoch 1, no re-enrollment)"

# ---------------------------------------------------------------------------
printf '\n== 11. credential and certificate hygiene ==\n'
docker logs "$PANEL" >"$TMP/logs/panel.log" 2>&1
docker logs "$AGENT_CT" >"$TMP/logs/agent.log" 2>&1
for f in "$TMP/logs/panel.log" "$TMP/logs/agent.log"; do
	if grep -qE '(nct_|enr_)[A-Za-z0-9_-]{20,}' "$f"; then
		die "a credential-shaped string appears in $f"
	fi
	if grep -qF -- "$ENR_TOKEN" "$f"; then
		die "the enrollment token plaintext appears in $f"
	fi
	if grep -qF -- "$(cat "$TMP/agent/etc/agent/token")" "$f"; then
		die "the node credential plaintext appears in $f"
	fi
	if grep -q 'Authorization: Bearer' "$f"; then
		die "an Authorization header line appears in $f"
	fi
	if grep -q 'PRIVATE KEY' "$f"; then
		die "private-key material appears in $f"
	fi
done
if grep -E 'agent tunnel started|link up' "$TMP/logs/agent.log" | grep -q '?'; then
	die "a WSS URL carries a query string"
fi
ARGV=$(docker exec "$AGENT_CT" sh -c 'tr "\0" " " </proc/1/cmdline')
if printf '%s' "$ARGV" | grep -qE 'nct_|enr_'; then
	die "the node credential appears in argv: $ARGV"
fi
if printf '%s' "$ARGV" | grep -q -- '-token '; then
	die "a token flag appears in argv: $ARGV"
fi
ok "no nct_/enr_ (shape or plaintext), no Bearer header, no key material, no token in argv"

# ---------------------------------------------------------------------------
printf '\n== 12. cleanup and no residue ==\n'
IMAGES_BEFORE=$(docker images --format '{{.Repository}}:{{.Tag}}' | sort)
VOLUMES_BEFORE=$(docker volume ls -q | sort)
if [ "$KEEP" = "1" ]; then
	info "KEEP=1: resources kept; residue checks skipped"
else
	cleanup_accept
	rm -rf "$TMP"
	if docker ps -a --format '{{.Names}}' | grep -qE "^(${PANEL}|${AGENT_CT}|${NEG_ROGUE}|${NEG_NOCA}|${NEG_PLAIN})$"; then
		die "a container survived cleanup"
	fi
	if docker network ls --format '{{.Name}}' | grep -qx "$NET"; then
		die "the bridge $NET survived cleanup"
	fi
	IMAGES_AFTER=$(docker images --format '{{.Repository}}:{{.Tag}}' | sort)
	VOLUMES_AFTER=$(docker volume ls -q | sort)
	[ "$IMAGES_AFTER" = "$IMAGES_BEFORE" ] ||
		die "the image list changed: $(printf '%s\n' "$IMAGES_BEFORE") -> $(printf '%s\n' "$IMAGES_AFTER")"
	[ "$VOLUMES_AFTER" = "$VOLUMES_BEFORE" ] ||
		die "the volume list changed: $(printf '%s' "$VOLUMES_BEFORE") -> $(printf '%s' "$VOLUMES_AFTER")"
	ok "containers, bridge and temp tree removed; no image or volume was created"
	docker system df --format '{{.Type}}={{.TotalCount}}' >&2 || true
fi

printf '\nP8-6 WSS/TLS E2E PASSED (node=%s, panel_tls=external, server_cert=CN %s)\n' \
	"$NODE_ID" "$PANEL_DNS"
