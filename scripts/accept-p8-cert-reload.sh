#!/usr/bin/env bash
# P8-6 certificate reload E2E: a real panel process and a real agent process,
# joined over the P8-5 direct mTLS data plane, rotating cert/key/client-CA on
# disk and reloading them with SIGHUP (plus the panel's next-call mtime path)
# without restarting either process.
#
# Shape (no Docker):
#
#   [ saopanel ] host process, root <tmp>/root, 127.0.0.1:<panel port>
#        |  logs to <tmp>/logs/panel-bootN.log
#        |  client identity: state/secrets/node-mtls/{panel.crt,panel.key,ca.crt}
#        v  https + client certificate (nodes.api_transport=mtls)
#   [ saopanel-agent ] host process, root <tmp>/root, 127.0.0.1:<agent port>
#        |  logs to <tmp>/logs/agent.log
#        |  server identity: etc/agent/pki/{server.crt,server.key}
#        |  client CA:       etc/agent/pki/client-ca.crt
#
# Both processes share one installation root exactly like the dev image's
# co-located panel+agent shape. That is what makes the agent API token and the
# panel approval key naturally available to both; nothing is copied between
# roots for the data plane.
#
# What is verified:
#   1. the panel+agent pair starts as separate host processes, enrolls the
#      agent, and the node row is switched to api_transport=mtls;
#   2. a panel read and a direct TLS call work with CA-A material; the agent
#      serves the CA-A server certificate and requires a client certificate;
#   3. the agent's server cert/key and client CA are replaced with CA-B and a
#      new CA-B panel client cert is minted; SIGHUP reloads the agent in place
#      (PID and /proc starttime unchanged), the new server cert is served, the
#      CA-B client identity is accepted, and the old CA-A client cert is
#      rejected at the handshake;
#   4. the panel's cert/key/CA are replaced with CA-B; the next panel call
#      notices the mtime change and works without a signal, and a later SIGHUP
#      forces the same read explicitly (both PID/starttime unchanged);
#   5. a mismatched agent cert/key replacement is rejected on SIGHUP, the
#      previous CA-B identity stays active, the listener stays TLS-only (a
#      plaintext request still gets 400, never an API body), and the process
#      survives; repairing the files and sending SIGHUP recovers;
#   6. a mismatched panel cert/key replacement is rejected on SIGHUP, the
#      panel fails closed (503 agent_api_unavailable) without reaching the
#      agent or falling back to plaintext, and the process survives; repairing
#      the files and sending SIGHUP recovers;
#   7. neither process restarted during any of it: same PID and same
#      /proc/<pid>/stat starttime before and after every reload;
#   8. no private key body, agent API token, node token or Bearer header
#      appears in either process log;
#   9. cleanup by default stops both process groups and removes the temp tree
#      (KEEP=1 keeps them for inspection). No Docker command is used.
#
# Usage:
#   bash scripts/accept-p8-cert-reload.sh
#   KEEP=1 bash scripts/accept-p8-cert-reload.sh
#   HOST_PORT=18130 AGENT_PORT=17443 bash scripts/accept-p8-cert-reload.sh
#
# Requirements: curl, jq, openssl, timeout, ss, sha256sum and the .toolchain/go
# tree in this checkout.
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
HOST_PORT=${HOST_PORT:-}
AGENT_PORT=${AGENT_PORT:-}
PANEL_ID=${PANEL_ID:-p8r-cert-reload-panel}
NODE_ID=${NODE_ID:-p8r-cert-reload-node}
ADMIN_USER=${ADMIN_USER:-admin}
ADMIN_PASS=${ADMIN_PASS:-P8r-Cert-Reload-pass-2026}
KEEP=${KEEP:-0}

GO=${GO:-"$ROOT/.toolchain/go/bin/go"}
export GOROOT=${GOROOT:-"$ROOT/.toolchain/go"}
export GOPATH=${GOPATH:-"$ROOT/.toolchain/gopath"}
export GOCACHE=${GOCACHE:-"$ROOT/.toolchain/gocache"}
export GOMODCACHE=${GOMODCACHE:-"$GOPATH/pkg/mod"}
export GOPROXY=${GOPROXY:-https://goproxy.cn,direct}
export PATH="$GOROOT/bin:$PATH"
export CGO_ENABLED=0

TMP=$ROOT/build/p8r-cert-reload.$$
case "$TMP" in
"$ROOT"/build/p8r-cert-reload.*) ;;
*) printf 'FAIL refusing to use temp path %s\n' "$TMP" >&2; exit 1 ;;
esac
rm -rf "$TMP"
mkdir -p "$TMP/bin" "$TMP/pki" "$TMP/logs"
ROOT_DIR=$TMP/root
mkdir -p "$ROOT_DIR/etc/agent/pki" "$ROOT_DIR/state/secrets/node-mtls" \
	"$ROOT_DIR/state/site-conf" "$ROOT_DIR/state/site-trash" "$ROOT_DIR/state/certs" \
	"$ROOT_DIR/state/acme" "$ROOT_DIR/data" "$ROOT_DIR/www" "$ROOT_DIR/log/sites"
chmod 0700 "$ROOT_DIR" "$ROOT_DIR/etc/agent"
umask 022

PANEL_PID=""
AGENT_PID=""
PANEL_BOOT=0
PANEL_LOG=""
AGENT_LOG=$TMP/logs/agent.log
PANEL_PID_BASE=""
PANEL_START_BASE=""
AGENT_PID_BASE=""
AGENT_START_BASE=""
JAR=$TMP/cookies.jar

ok() { printf 'PASS %s\n' "$*"; }
info() { printf 'INFO %s\n' "$*"; }
die() {
	printf 'FAIL %s\n' "$*" >&2
	exit 1
}

port_in_use() {
	ss -ltn "sport = :$1" 2>/dev/null | grep -q LISTEN
}

pick_port() { # start label -> sets PICKED_PORT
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

cleanup() {
	local status=$?
	trap - EXIT INT TERM
	if [ "$status" -ne 0 ]; then
		printf '\n== failure diagnostics ==\n' >&2
		for log in "$TMP"/logs/panel-boot*.log "$AGENT_LOG"; do
			[ -f "$log" ] || continue
			printf '\n-- %s (tail) --\n' "$log" >&2
			tail -40 "$log" >&2 || true
		done
	fi
	if [ "$KEEP" = "1" ]; then
		printf 'KEEP root=%s logs=%s panel_pid=%s agent_pid=%s\n' \
			"$ROOT_DIR" "$TMP/logs" "${PANEL_PID:-}" "${AGENT_PID:-}" >&2
		return "$status"
	fi
	stop_processes
	if [ -d "$TMP" ]; then
		case "$TMP" in
		"$ROOT"/build/p8r-cert-reload.*) rm -rf "$TMP" ;;
		*) printf 'FAIL refusing to remove unexpected temp path %s\n' "$TMP" >&2 ;;
		esac
	fi
	return "$status"
}
trap cleanup EXIT INT TERM

csrf_token() { awk '$6 == "saopanel_csrf" { v = $7 } END { print v }' "$JAR"; }

api_get() { # out path
	local out=$1 path=$2
	curl -sS --max-time 30 -b "$JAR" -c "$JAR" -o "$out" -w '%{http_code}' "$BASE_URL$path"
}

auth_json() { # out method path body
	local out=$1 method=$2 path=$3 body=$4 csrf
	csrf=$(csrf_token)
	[ -n "$csrf" ] || die "no CSRF cookie in the jar"
	printf '%s' "$body" |
		curl -sS --max-time 60 -o "$out" -w '%{http_code}' -b "$JAR" -c "$JAR" \
			-H "X-CSRF-Token: $csrf" -H 'Content-Type: application/json' \
			-X "$method" --data-binary @- "$BASE_URL$path"
}

urlencode() { jq -rn --arg v "$1" '$v|@uri'; }

wait_health() {
	for _ in $(seq 1 300); do
		curl -fsS --max-time 2 "$BASE_URL/healthz" >/dev/null 2>&1 && return 0
		kill -0 "$PANEL_PID" 2>/dev/null || die "panel exited before /healthz (see $PANEL_LOG)"
		sleep 0.2
	done
	die "panel did not become healthy at $BASE_URL/healthz"
}

wait_approval_key() {
	for _ in $(seq 1 100); do
		[ -s "$ROOT_DIR/etc/agent/panel_ed25519.pub" ] && return 0
		kill -0 "$PANEL_PID" 2>/dev/null || die "panel exited before publishing its approval key"
		sleep 0.1
	done
	die "panel did not publish $ROOT_DIR/etc/agent/panel_ed25519.pub"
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
	200) return 0 ;;
	202) die "login requires a second factor; this acceptance cannot continue" ;;
	*) cat "$TMP/login.json" >&2; die "login answered $code" ;;
	esac
}

start_panel() {
	PANEL_BOOT=$((PANEL_BOOT + 1))
	PANEL_LOG=$TMP/logs/panel-boot$PANEL_BOOT.log
	setsid "$TMP/bin/saopanel" -root "$ROOT_DIR" -config "$ROOT_DIR/etc/panel.yaml" \
		>"$PANEL_LOG" 2>&1 </dev/null &
	PANEL_PID=$!
	wait_health
	wait_approval_key
}

wait_node_online() {
	local code state
	for _ in $(seq 1 400); do
		code=$(api_get "$TMP/nodes.json" /api/nodes || true)
		if [ "$code" = "200" ]; then
			state=$(jq -r --arg id "$NODE_ID" \
				'.nodes[] | select(.id == $id) | .status' "$TMP/nodes.json" 2>/dev/null | head -1 || true)
			[ "$state" = "online" ] && return 0
		fi
		kill -0 "$PANEL_PID" 2>/dev/null || die "panel exited while waiting for node $NODE_ID"
		kill -0 "$AGENT_PID" 2>/dev/null || die "agent exited while waiting for node $NODE_ID"
		sleep 0.2
	done
	die "node $NODE_ID never reached status online (last '$state')"
}

node_field() { # jq expr
	jq -r --arg id "$NODE_ID" ".nodes[] | select(.id == \$id) | $1 // empty" "$TMP/nodes.json"
}

log_count() { # file pattern
	local count
	count=$(grep -cF -- "$2" "$1" 2>/dev/null || true)
	printf '%s' "${count:-0}"
}

wait_log_count() { # file pattern want label
	local file=$1 pattern=$2 want=$3 label=$4 count
	for _ in $(seq 1 300); do
		count=$(log_count "$file" "$pattern")
		[ "$count" -ge "$want" ] && return 0
		sleep 0.1
	done
	die "$label: never saw $want line(s) matching '$pattern' in $file"
}

wait_log_line() { # file pattern label
	wait_log_count "$1" "$2" 1 "$3"
}

proc_start() { # pid
	awk '{print $22}' "/proc/$1/stat" 2>/dev/null || true
}

assert_process_same() { # label pid start
	local label=$1 pid=$2 start=$3 now
	kill -0 "$pid" 2>/dev/null || die "$label process $pid exited"
	now=$(proc_start "$pid")
	[ "$now" = "$start" ] || die "$label was restarted: /proc/$pid starttime $start -> ${now:-gone}"
}

pid_baseline() {
	PANEL_PID_BASE=$PANEL_PID
	PANEL_START_BASE=$(proc_start "$PANEL_PID")
	AGENT_PID_BASE=$AGENT_PID
	AGENT_START_BASE=$(proc_start "$AGENT_PID")
	[ -n "$PANEL_START_BASE" ] && [ -n "$AGENT_START_BASE" ] ||
		die "cannot read /proc starttime for the panel or agent"
}

assert_baseline() {
	assert_process_same panel "$PANEL_PID_BASE" "$PANEL_START_BASE"
	assert_process_same agent "$AGENT_PID_BASE" "$AGENT_START_BASE"
	[ "$PANEL_PID" = "$PANEL_PID_BASE" ] || die "panel pid changed $PANEL_PID_BASE -> $PANEL_PID"
	[ "$AGENT_PID" = "$AGENT_PID_BASE" ] || die "agent pid changed $AGENT_PID_BASE -> $AGENT_PID"
}

install_agent_a() {
	install -m 0600 "$TMP/pki/server-a.key" "$ROOT_DIR/etc/agent/pki/server.key"
	install -m 0644 "$TMP/pki/server-a.crt" "$ROOT_DIR/etc/agent/pki/server.crt"
	install -m 0644 "$TMP/pki/ca-a.crt" "$ROOT_DIR/etc/agent/pki/client-ca.crt"
	touch "$ROOT_DIR/etc/agent/pki/server.key" "$ROOT_DIR/etc/agent/pki/server.crt" \
		"$ROOT_DIR/etc/agent/pki/client-ca.crt"
}

install_agent_b() {
	install -m 0600 "$TMP/pki/server-b.key" "$ROOT_DIR/etc/agent/pki/server.key"
	install -m 0644 "$TMP/pki/server-b.crt" "$ROOT_DIR/etc/agent/pki/server.crt"
	install -m 0644 "$TMP/pki/ca-b.crt" "$ROOT_DIR/etc/agent/pki/client-ca.crt"
	touch "$ROOT_DIR/etc/agent/pki/server.key" "$ROOT_DIR/etc/agent/pki/server.crt" \
		"$ROOT_DIR/etc/agent/pki/client-ca.crt"
}

install_agent_bad() {
	install -m 0644 "$TMP/pki/server-b.crt" "$ROOT_DIR/etc/agent/pki/server.crt"
	install -m 0600 "$TMP/pki/panel-a.key" "$ROOT_DIR/etc/agent/pki/server.key"
	touch "$ROOT_DIR/etc/agent/pki/server.crt" "$ROOT_DIR/etc/agent/pki/server.key"
}

install_panel_a() {
	install -m 0600 "$TMP/pki/panel-a.key" "$ROOT_DIR/state/secrets/node-mtls/panel.key"
	install -m 0644 "$TMP/pki/panel-a.crt" "$ROOT_DIR/state/secrets/node-mtls/panel.crt"
	install -m 0644 "$TMP/pki/ca-a.crt" "$ROOT_DIR/state/secrets/node-mtls/ca.crt"
	touch "$ROOT_DIR/state/secrets/node-mtls/panel.key" \
		"$ROOT_DIR/state/secrets/node-mtls/panel.crt" "$ROOT_DIR/state/secrets/node-mtls/ca.crt"
}

install_panel_b() {
	install -m 0600 "$TMP/pki/panel-b.key" "$ROOT_DIR/state/secrets/node-mtls/panel.key"
	install -m 0644 "$TMP/pki/panel-b.crt" "$ROOT_DIR/state/secrets/node-mtls/panel.crt"
	install -m 0644 "$TMP/pki/ca-b.crt" "$ROOT_DIR/state/secrets/node-mtls/ca.crt"
	touch "$ROOT_DIR/state/secrets/node-mtls/panel.key" \
		"$ROOT_DIR/state/secrets/node-mtls/panel.crt" "$ROOT_DIR/state/secrets/node-mtls/ca.crt"
}

install_panel_bad() {
	install -m 0644 "$TMP/pki/panel-b.crt" "$ROOT_DIR/state/secrets/node-mtls/panel.crt"
	install -m 0600 "$TMP/pki/panel-a.key" "$ROOT_DIR/state/secrets/node-mtls/panel.key"
	touch "$ROOT_DIR/state/secrets/node-mtls/panel.crt" \
		"$ROOT_DIR/state/secrets/node-mtls/panel.key"
}

fp_file() { # crt
	openssl x509 -in "$1" -noout -fingerprint -sha256 2>/dev/null | sed 's/^.*=//'
}

served_fp() { # client crt, client key, CA file
	local crt=$1 key=$2 ca=$3 out
	out=$(timeout 10 openssl s_client -connect "127.0.0.1:$AGENT_PORT" \
		-servername localhost -cert "$crt" -key "$key" -CAfile "$ca" \
		-showcerts </dev/null 2>/dev/null || true)
	printf '%s\n' "$out" | openssl x509 -noout -fingerprint -sha256 2>/dev/null |
		tail -1 | sed 's/^.*=//'
}

panel_read() { # out
	local out=$1 code
	code=$(api_get "$out" "/api/v1/files?path=$(urlencode "$ROOT_DIR/data")")
	printf '%s' "$code"
}

panel_content() { # out
	local out=$1 code
	code=$(api_get "$out" "/api/v1/files/content?path=$(urlencode "$ROOT_DIR/data/reload-marker.txt")")
	printf '%s' "$code"
}

agent_request_count() {
	log_count "$AGENT_LOG" 'path=/v1/'
}

scan_secrets() {
	local logfiles=("$TMP"/logs/panel-boot*.log "$AGENT_LOG")
	local key body token node_token
	if grep -qF -- 'PRIVATE KEY' "${logfiles[@]}"; then
		die "a private-key marker appears in the process logs"
	fi
	for key in "$TMP"/pki/*.key; do
		body=$(grep -v -- '-----' "$key" | head -1 | cut -c1-40)
		[ -n "$body" ] || die "cannot read key body from $key for the secret scan"
		if grep -qF -h -- "$body" "${logfiles[@]}"; then
			die "private key material from $(basename "$key") appears in the process logs"
		fi
	done
	if [ -s "$ROOT_DIR/etc/agent/api.token" ]; then
		token=$(cat "$ROOT_DIR/etc/agent/api.token")
		if grep -qF -h -- "$token" "${logfiles[@]}"; then
			die "the agent API token appears in the process logs"
		fi
	fi
	if [ -s "$ROOT_DIR/etc/agent/token" ]; then
		node_token=$(cat "$ROOT_DIR/etc/agent/token")
		if grep -qF -h -- "$node_token" "${logfiles[@]}"; then
			die "the node token appears in the process logs"
		fi
	fi
	if grep -qF -h 'Authorization: Bearer' "${logfiles[@]}"; then
		die "a Bearer authorization header appears in the process logs"
	fi
	ok "no private key, agent API token, node token or Bearer header in any process log"
}

# ---------------------------------------------------------------------------
printf '== 0. toolchain and free ports ==\n'
for tool in curl jq openssl timeout ss sha256sum; do
	command -v "$tool" >/dev/null 2>&1 || die "missing required tool: $tool"
done
[ -x "$GO" ] || die "Go toolchain not found at $GO (see the header env)"
if [ -n "$HOST_PORT" ]; then
	port_in_use "$HOST_PORT" && die "HOST_PORT=$HOST_PORT is already in use"
else
	pick_port 18130 panel
	HOST_PORT=$PICKED_PORT
fi
if [ -n "$AGENT_PORT" ]; then
	port_in_use "$AGENT_PORT" && die "AGENT_PORT=$AGENT_PORT is already in use"
else
	pick_port 17443 agent
	AGENT_PORT=$PICKED_PORT
fi
BASE_URL=http://127.0.0.1:$HOST_PORT
AGENT_URL=https://127.0.0.1:$AGENT_PORT
ok "toolchain $("$GO" version | awk '{print $3}'); ports panel=$HOST_PORT agent=$AGENT_PORT; no Docker"

# ---------------------------------------------------------------------------
printf '\n== 1. build the current checkout and generate CA-A / CA-B identities ==\n'
(
	cd "$ROOT"
	"$GO" build -trimpath -buildvcs=false -ldflags '-s -w' -o "$TMP/bin/saopanel" ./cmd/saopanel
	"$GO" build -trimpath -buildvcs=false -ldflags '-s -w' -o "$TMP/bin/saopanel-agent" ./cmd/agent
) || die "go build failed"
ok "built saopanel and saopanel-agent from the current checkout"

make_ca() { # key crt CN
	openssl genrsa -out "$1" 2048 2>/dev/null
	openssl req -x509 -new -key "$1" -sha256 -days 3 -subj "/CN=$3" -out "$2" \
		-addext "basicConstraints=critical,CA:TRUE" \
		-addext "keyUsage=critical,keyCertSign,cRLSign" 2>/dev/null
}

make_server() { # key crt csr CA CAKEY CN
	openssl genrsa -out "$1" 2048 2>/dev/null
	openssl req -new -key "$1" -subj "/CN=$6" -out "$3" 2>/dev/null
	openssl x509 -req -in "$3" -CA "$4" -CAkey "$5" -CAcreateserial -days 3 -sha256 \
		-extfile <(printf 'subjectAltName=IP:127.0.0.1,DNS:localhost\nkeyUsage=critical,digitalSignature,keyEncipherment\nextendedKeyUsage=serverAuth\n') \
		-out "$2" 2>/dev/null
}

make_client() { # key crt csr CA CAKEY CN
	openssl genrsa -out "$1" 2048 2>/dev/null
	openssl req -new -key "$1" -subj "/CN=$6" -out "$3" 2>/dev/null
	openssl x509 -req -in "$3" -CA "$4" -CAkey "$5" -CAcreateserial -days 3 -sha256 \
		-extfile <(printf 'keyUsage=critical,digitalSignature,keyEncipherment\nextendedKeyUsage=clientAuth\n') \
		-out "$2" 2>/dev/null
}

make_ca "$TMP/pki/ca-a.key" "$TMP/pki/ca-a.crt" "p8r-cert-reload-ca-a"
make_server "$TMP/pki/server-a.key" "$TMP/pki/server-a.crt" "$TMP/pki/server-a.csr" \
	"$TMP/pki/ca-a.crt" "$TMP/pki/ca-a.key" "p8r-agent-a"
make_client "$TMP/pki/panel-a.key" "$TMP/pki/panel-a.crt" "$TMP/pki/panel-a.csr" \
	"$TMP/pki/ca-a.crt" "$TMP/pki/ca-a.key" "p8r-panel-client-a"

make_ca "$TMP/pki/ca-b.key" "$TMP/pki/ca-b.crt" "p8r-cert-reload-ca-b"
make_server "$TMP/pki/server-b.key" "$TMP/pki/server-b.crt" "$TMP/pki/server-b.csr" \
	"$TMP/pki/ca-b.crt" "$TMP/pki/ca-b.key" "p8r-agent-b"
make_client "$TMP/pki/panel-b.key" "$TMP/pki/panel-b.crt" "$TMP/pki/panel-b.csr" \
	"$TMP/pki/ca-b.crt" "$TMP/pki/ca-b.key" "p8r-panel-client-b"

openssl verify -CAfile "$TMP/pki/ca-a.crt" "$TMP/pki/server-a.crt" >/dev/null ||
	die "server A does not chain to CA A"
openssl verify -CAfile "$TMP/pki/ca-a.crt" "$TMP/pki/panel-a.crt" >/dev/null ||
	die "panel client A does not chain to CA A"
openssl verify -CAfile "$TMP/pki/ca-b.crt" "$TMP/pki/server-b.crt" >/dev/null ||
	die "server B does not chain to CA B"
openssl verify -CAfile "$TMP/pki/ca-b.crt" "$TMP/pki/panel-b.crt" >/dev/null ||
	die "panel client B does not chain to CA B"
if openssl verify -CAfile "$TMP/pki/ca-b.crt" "$TMP/pki/panel-a.crt" >/dev/null 2>&1; then
	die "panel client A verifies against CA B; the old-identity negative would be meaningless"
fi
SAN=$(openssl x509 -in "$TMP/pki/server-b.crt" -noout -ext subjectAltName)
printf '%s\n' "$SAN" | grep -q 'IP Address:127.0.0.1' || die "server B has no IP 127.0.0.1 SAN"
printf '%s\n' "$SAN" | grep -q 'DNS:localhost' || die "server B has no DNS localhost SAN"
ok "CA-A, CA-B, two server certs (SAN 127.0.0.1/localhost) and two panel client certs generated"
ok "A and B chains verify independently; panel client A does not chain to CA B"

# ---------------------------------------------------------------------------
printf '\n== 2. install CA-A material and start the panel + agent host processes ==\n'
install_agent_a
install_panel_a
printf 'p8r-cert-reload-marker-%s\n' "$RANDOM$RANDOM" >"$ROOT_DIR/data/reload-marker.txt"
MARKER=$(cat "$ROOT_DIR/data/reload-marker.txt")

cat >"$ROOT_DIR/etc/panel.yaml" <<EOF
data_dir: "$ROOT_DIR"
listen: "127.0.0.1:$HOST_PORT"
log_level: debug
panel:
  id: "$PANEL_ID"
security:
  entrance:
    enabled: false
nodes:
  mtls:
    cert_file: "$ROOT_DIR/state/secrets/node-mtls/panel.crt"
    key_file: "$ROOT_DIR/state/secrets/node-mtls/panel.key"
    ca_file: "$ROOT_DIR/state/secrets/node-mtls/ca.crt"
EOF
cat >"$ROOT_DIR/etc/agent/agent.yaml" <<EOF
data_dir: "$ROOT_DIR"
server: "ws://127.0.0.1:$HOST_PORT/agent"
log_level: debug
agent:
  api:
    enabled: true
    transport: mtls
    listen: "127.0.0.1:$AGENT_PORT"
    advertise: "127.0.0.1:$AGENT_PORT"
    cert_file: "$ROOT_DIR/etc/agent/pki/server.crt"
    key_file: "$ROOT_DIR/etc/agent/pki/server.key"
    client_ca_file: "$ROOT_DIR/etc/agent/pki/client-ca.crt"
site:
  site_conf_dir: "$ROOT_DIR/state/site-conf"
  web_root: "$ROOT_DIR/www"
  log_dir: "$ROOT_DIR/log/sites"
  site_trash_dir: "$ROOT_DIR/state/site-trash"
  cert_dir: "$ROOT_DIR/state/certs"
  acme_root: "$ROOT_DIR/state/acme"
EOF
chmod 0600 "$ROOT_DIR/etc/panel.yaml" "$ROOT_DIR/etc/agent/agent.yaml"
ok "root layout, panel.yaml, agent.yaml and CA-A runtime files installed"

start_panel
login
ok "panel healthy at $BASE_URL/healthz (pid $PANEL_PID, boot $PANEL_BOOT)"
CODE=$(api_get "$TMP/nodes.json" /api/nodes)
[ "$CODE" = "200" ] || die "GET /api/nodes answered $CODE"
[ "$(jq -r '.count // 0' "$TMP/nodes.json")" = "0" ] ||
	die "the fresh panel already has nodes; this acceptance expects an empty hub"

ENROLL_BODY=$(jq -nc --arg id "$NODE_ID" '{node_id:$id,name:$id,ttl_seconds:600}')
ENROLL_CODE=$(auth_json "$TMP/enroll.json" POST /api/nodes/enroll "$ENROLL_BODY")
[ "$ENROLL_CODE" = "201" ] || { cat "$TMP/enroll.json" >&2; die "enroll answered $ENROLL_CODE"; }
ENR_TOKEN=$(jq -r '.token // empty' "$TMP/enroll.json")
ENROLLMENT_ID=$(jq -r '.enrollment_id // empty' "$TMP/enroll.json")
[ -n "$ENR_TOKEN" ] && [ -n "$ENROLLMENT_ID" ] || die "enroll response is missing token/enrollment_id"
case "$ENR_TOKEN" in
enr_????????*) ;;
*) die "enrollment token is not enr_ + 8 characters" ;;
esac
printf '%s\n' "$NODE_ID" >"$ROOT_DIR/etc/agent/agent.id"
printf '%s' "$ENR_TOKEN" >"$ROOT_DIR/etc/agent/token"
chmod 0600 "$ROOT_DIR/etc/agent/agent.id" "$ROOT_DIR/etc/agent/token"
ok "POST /api/nodes/enroll -> 201 enrollment_id=$ENROLLMENT_ID node=$NODE_ID token=${ENR_TOKEN:0:4}… (plaintext withheld)"

setsid "$TMP/bin/saopanel-agent" -config "$ROOT_DIR/etc/agent/agent.yaml" \
	-token-file "$ROOT_DIR/etc/agent/token" >"$AGENT_LOG" 2>&1 </dev/null &
AGENT_PID=$!
wait_log_line "$AGENT_LOG" "agent HTTP API listening" "agent listener"
wait_log_line "$AGENT_LOG" "transport=mtls" "agent mTLS transport"
wait_log_line "$AGENT_LOG" "agent tunnel disabled" "agent tunnel disabled"
[ "$(readlink "/proc/$PANEL_PID/ns/pid")" = "$(readlink "/proc/$$/ns/pid")" ] ||
	die "the panel is not a host process (PID namespace differs)"
[ "$(readlink "/proc/$AGENT_PID/ns/pid")" = "$(readlink "/proc/$$/ns/pid")" ] ||
	die "the agent is not a host process (PID namespace differs)"
PANEL_CMD=$(tr '\0' ' ' <"/proc/$PANEL_PID/cmdline")
AGENT_CMD=$(tr '\0' ' ' <"/proc/$AGENT_PID/cmdline")
case "$PANEL_CMD" in *p8r-cert-reload.*/bin/saopanel*) ;; *) die "unexpected panel cmdline: $PANEL_CMD" ;; esac
case "$AGENT_CMD" in *p8r-cert-reload.*/bin/saopanel-agent*) ;; *) die "unexpected agent cmdline: $AGENT_CMD" ;; esac
AGENT_LISTEN_LINE=$(grep -F 'agent HTTP API listening' "$AGENT_LOG" | tail -1)
ok "panel pid $PANEL_PID and agent pid $AGENT_PID are host processes in this PID namespace"
ok "agent listens with mTLS: $AGENT_LISTEN_LINE"
grep -qF 'reason="agent.api.transport=mtls"' "$AGENT_LOG" ||
	die "the agent did not disable the tunnel for transport mtls"
ok "no tunnel client: agent.api.transport=mtls"

for _ in $(seq 1 200); do
	[ -s "$ROOT_DIR/etc/agent/api.token" ] && break
	sleep 0.05
done
[ -s "$ROOT_DIR/etc/agent/api.token" ] || die "the agent did not create its API token file"
API_TOKEN_MODE=$(stat -c '%a' "$ROOT_DIR/etc/agent/api.token")
case "$API_TOKEN_MODE" in
640 | 600 | 440) ;;
*) die "agent API token mode is $API_TOKEN_MODE, want 0640/0600" ;;
esac
ok "agent API token is a regular file with mode $API_TOKEN_MODE (content withheld)"

wait_node_online
NODE_STATUS=$(node_field '.status')
NODE_TRANSPORT_BEFORE=$(node_field '.api_transport')
HAS_AGENT_API=$(node_field '.has_agent_api')
[ "$NODE_STATUS" = "online" ] || die "node $NODE_ID status is '$NODE_STATUS', want online"
[ "$NODE_TRANSPORT_BEFORE" = "loopback" ] ||
	die "node api_transport before the switch is '$NODE_TRANSPORT_BEFORE', want loopback"
[ "$HAS_AGENT_API" = "true" ] ||
	die "node $NODE_ID has no agent API address after Hello (has_agent_api=$HAS_AGENT_API)"
ok "node $NODE_ID online with api_transport=$NODE_TRANSPORT_BEFORE and a Hello API address (has_agent_api=true)"

# ---------------------------------------------------------------------------
printf '\n== 3. switch to nodes.api_transport=mtls and restart the panel once ===\n'
stop_group "$PANEL_PID"
PANEL_PID=""
mkdir -p "$TMP/helper"
cat >"$TMP/helper/main.go" <<'HELPER'
// p8r-nodeset is generated by scripts/accept-p8-cert-reload.sh under build/
// (gitignored) and never shipped. P8-5 has no admin HTTP setter for
// nodes.api_transport, so the acceptance stops the panel and writes the row
// through the same store and nodehub validation the panel uses.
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
		fail("usage: p8r-nodeset -db <path> -node <id> -transport <loopback|tunnel|mtls>")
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
	fmt.Fprintln(os.Stderr, "p8r-nodeset:", msg)
	os.Exit(1)
}
HELPER
(
	cd "$ROOT"
	"$GO" build -trimpath -buildvcs=false -ldflags '-s -w' -o "$TMP/bin/p8r-nodeset" \
		"./build/p8r-cert-reload.$$/helper"
) || die "go build of the generated p8r-nodeset helper failed"
SET_OUT=$("$TMP/bin/p8r-nodeset" -db "$ROOT_DIR/state/saopanel.db" -node "$NODE_ID" -transport mtls) ||
	die "p8r-nodeset failed to set api_transport=mtls"
SET_TRANSPORT=$(printf '%s' "$SET_OUT" | jq -r '.api_transport')
SET_ADDR=$(printf '%s' "$SET_OUT" | jq -r '.api_addr')
[ "$SET_TRANSPORT" = "mtls" ] || die "helper read back api_transport='$SET_TRANSPORT'"
[ "$SET_ADDR" = "$AGENT_URL" ] || die "helper read back api_addr='$SET_ADDR', want $AGENT_URL"
ok "node $NODE_ID row now has api_transport=mtls and api_addr=$SET_ADDR (panel stopped)"

start_panel
login
wait_node_online
NODE_TRANSPORT=$(node_field '.api_transport')
[ "$NODE_TRANSPORT" = "mtls" ] ||
	die "node api_transport after the restart is '$NODE_TRANSPORT', want mtls"
grep -qF 'node mTLS client configured' "$PANEL_LOG" ||
	die "the panel did not load its nodes.mtls client configuration"
ok "panel boot $PANEL_BOOT reads api_transport=mtls; node mTLS client configured"

# ---------------------------------------------------------------------------
printf '\n== 4. initial CA-A mTLS read and wire probes ==\n'
CODE=$(panel_read "$TMP/files-a.json")
[ "$CODE" = "200" ] || { cat "$TMP/files-a.json" >&2; die "GET /api/v1/files over mTLS answered $CODE"; }
jq -e '.data.items[] | select(.name == "reload-marker.txt")' "$TMP/files-a.json" >/dev/null ||
	die "the mTLS file list does not include the marker"
CODE=$(panel_content "$TMP/marker-a.out")
[ "$CODE" = "200" ] || die "GET /api/v1/files/content over mTLS answered $CODE"
[ "$(cat "$TMP/marker-a.out")" = "$MARKER" ] || die "the mTLS content read did not return the marker"
wait_log_line "$PANEL_LOG" "agent mtls response" "panel mTLS response log"
ok "panel read and content over mTLS with CA-A: HTTP 200, marker matches"

PLAIN_CODE=$(curl -sS -o "$TMP/plain.body" -w '%{http_code}' --max-time 5 \
	"http://127.0.0.1:$AGENT_PORT/v1/files" 2>"$TMP/plain.err" || true)
[ "$PLAIN_CODE" != "200" ] || die "plaintext HTTP to the agent answered 200"
grep -qF 'Client sent an HTTP request to an HTTPS server' "$TMP/plain.body" ||
	die "plaintext request was not refused by the TLS listener: $(cat "$TMP/plain.body")"
if grep -q '"ok":true' "$TMP/plain.body"; then
	die "the mTLS listener served an API body to a plaintext request"
fi
ok "plaintext HTTP is refused with 400 and no API body"

NOCERT_CODE=$(curl -sS -o /dev/null -w '%{http_code}' --max-time 5 --cacert "$TMP/pki/ca-a.crt" \
	"$AGENT_URL/v1/files" 2>"$TMP/nocert.err" || true)
[ -z "$NOCERT_CODE" ] || [ "$NOCERT_CODE" = "000" ] ||
	die "a client without a certificate got HTTP $NOCERT_CODE"
grep -qi 'certificate required' "$TMP/nocert.err" ||
	die "no-certificate error is not a TLS client-auth refusal: $(cat "$TMP/nocert.err")"
ok "no client certificate fails the handshake: $(tail -1 "$TMP/nocert.err")"

DIRECT_A_CODE=$(curl -sS -o "$TMP/direct-a.json" -w '%{http_code}' --max-time 5 \
	--cacert "$TMP/pki/ca-a.crt" --cert "$TMP/pki/panel-a.crt" --key "$TMP/pki/panel-a.key" \
	"$AGENT_URL/v1/files" || true)
[ "$DIRECT_A_CODE" = "401" ] ||
	die "panel client A did not complete TLS (HTTP $DIRECT_A_CODE): $(cat "$TMP/direct-a.json" 2>/dev/null)"
[ "$(jq -r '.error.code // empty' "$TMP/direct-a.json")" = "unauthenticated" ] ||
	die "panel client A reached the API but not the bearer gate: $(cat "$TMP/direct-a.json")"
FP_A=$(fp_file "$TMP/pki/server-a.crt")
SERVED_A=$(served_fp "$TMP/pki/panel-a.crt" "$TMP/pki/panel-a.key" "$TMP/pki/ca-a.crt")
[ -n "$SERVED_A" ] && [ "$SERVED_A" = "$FP_A" ] ||
	die "the agent serves a different server certificate than CA-A server.crt (served=${SERVED_A:-none})"
ok "agent serves CA-A server cert sha256=${FP_A:0:16}…; panel client A reaches the bearer gate (401 unauthenticated)"
ok "CA-A mTLS is real: server identity verified, client certificate required, bearer gate separate"

# ---------------------------------------------------------------------------
printf '\n== 5. rotate the agent to CA-B (new server cert + client CA) and SIGHUP ===\n'
pid_baseline
ok "baseline pids: panel=$PANEL_PID_BASE agent=$AGENT_PID_BASE (starttime recorded)"

install_agent_b
AGENT_RELOAD_OK_BASE=$(log_count "$AGENT_LOG" 'agent API TLS material reloaded on SIGHUP')
kill -HUP "$AGENT_PID"
wait_log_count "$AGENT_LOG" 'agent API TLS material reloaded on SIGHUP' \
	$((AGENT_RELOAD_OK_BASE + 1)) "agent SIGHUP reload"
assert_baseline
ok "agent SIGHUP reloaded CA-B server cert/client CA in place (no restart)"

FP_B=$(fp_file "$TMP/pki/server-b.crt")
SERVED_B=$(served_fp "$TMP/pki/panel-b.crt" "$TMP/pki/panel-b.key" "$TMP/pki/ca-b.crt")
[ -n "$SERVED_B" ] && [ "$SERVED_B" = "$FP_B" ] ||
	die "the agent does not serve the CA-B server certificate after reload (served=${SERVED_B:-none})"
ok "agent now serves CA-B server cert sha256=${FP_B:0:16}…"

OLD_CODE=$(curl -sS -o /dev/null -w '%{http_code}' --max-time 5 \
	--cacert "$TMP/pki/ca-b.crt" --cert "$TMP/pki/panel-a.crt" --key "$TMP/pki/panel-a.key" \
	"$AGENT_URL/v1/files" 2>"$TMP/old-client.err" || true)
[ -z "$OLD_CODE" ] || [ "$OLD_CODE" = "000" ] ||
	die "the old CA-A client certificate still got HTTP $OLD_CODE"
grep -Eqi 'unknown ca|certificate required|bad certificate|handshake|ssl|tls' "$TMP/old-client.err" ||
	die "old client rejection is not a TLS failure: $(cat "$TMP/old-client.err")"
ok "old CA-A client certificate is rejected at the handshake: $(tail -1 "$TMP/old-client.err")"

NEW_CODE=$(curl -sS -o "$TMP/direct-b.json" -w '%{http_code}' --max-time 5 \
	--cacert "$TMP/pki/ca-b.crt" --cert "$TMP/pki/panel-b.crt" --key "$TMP/pki/panel-b.key" \
	"$AGENT_URL/v1/files" || true)
[ "$NEW_CODE" = "401" ] || die "new CA-B client certificate did not complete TLS (HTTP $NEW_CODE)"
ok "new CA-B client certificate completes TLS and reaches the bearer gate (401)"

# The panel still has CA-A material, so its old identity must now fail. The
# successful section-4 calls left an idle keep-alive connection; SIGHUP with
# the unchanged CA-A files reloads the same identity and closes those idle
# connections, forcing the next call through a fresh handshake. That is the
# same process that worked in section 4, not a restarted one.
PANEL_RELOAD_A_BASE=$(log_count "$PANEL_LOG" 'panel mTLS client certificate reloaded on SIGHUP')
kill -HUP "$PANEL_PID"
wait_log_count "$PANEL_LOG" 'panel mTLS client certificate reloaded on SIGHUP' \
	$((PANEL_RELOAD_A_BASE + 1)) "panel CA-A SIGHUP reload"
assert_baseline
CODE=$(panel_read "$TMP/panel-old-a.json")
[ "$CODE" = "503" ] || die "panel with the old CA-A identity answered $CODE, want 503"
[ "$(jq -r '.error.code // empty' "$TMP/panel-old-a.json")" = "agent_api_unavailable" ] ||
	die "panel old-identity error is not agent_api_unavailable: $(cat "$TMP/panel-old-a.json")"
wait_log_line "$PANEL_LOG" 'agent mtls request failed' "panel old-identity TLS failure"
assert_baseline
ok "the running panel's old CA-A client identity fails closed (503 agent_api_unavailable) without a restart"

# ---------------------------------------------------------------------------
printf '\n== 6. rotate the panel to CA-B and let the next call reload (mtime path) ===\n'
PANEL_MTLS_BASE=$(log_count "$PANEL_LOG" 'agent mtls response')
install_panel_b
CODE=$(panel_read "$TMP/files-b.json")
[ "$CODE" = "200" ] || { cat "$TMP/files-b.json" >&2; die "panel read after CA-B replacement answered $CODE"; }
jq -e '.data.items[] | select(.name == "reload-marker.txt")' "$TMP/files-b.json" >/dev/null ||
	die "the CA-B mTLS list does not include the marker"
CODE=$(panel_content "$TMP/marker-b.out")
[ "$CODE" = "200" ] || die "CA-B content read answered $CODE"
[ "$(cat "$TMP/marker-b.out")" = "$MARKER" ] || die "CA-B content read did not return the marker"
wait_log_count "$PANEL_LOG" 'agent mtls response' $((PANEL_MTLS_BASE + 2)) "CA-B panel read"
assert_baseline
ok "panel files replaced with CA-B; the next call reloaded on mtime and answered 200 (no SIGHUP, no restart)"

# ---------------------------------------------------------------------------
printf '\n== 7. mismatched agent cert/key: SIGHUP must keep the previous identity ===\n'
AGENT_BAD_BASE=$(log_count "$AGENT_LOG" 'agent API TLS reload failed')
AGENT_RELOAD_OK_BASE=$(log_count "$AGENT_LOG" 'agent API TLS material reloaded on SIGHUP')
install_agent_bad
kill -HUP "$AGENT_PID"
wait_log_count "$AGENT_LOG" 'agent API TLS reload failed; previous certificate remains active' \
	$((AGENT_BAD_BASE + 1)) "agent bad reload"
assert_baseline
ok "agent rejected the mismatched cert/key on SIGHUP and kept the previous CA-B identity"
AGENT_BAD_LINE=$(grep -F 'agent API TLS reload failed; previous certificate remains active' "$AGENT_LOG" | tail -1)
ok "agent log: $AGENT_BAD_LINE"

SERVED_BAD=$(served_fp "$TMP/pki/panel-b.crt" "$TMP/pki/panel-b.key" "$TMP/pki/ca-b.crt")
[ -n "$SERVED_BAD" ] && [ "$SERVED_BAD" = "$FP_B" ] ||
	die "after the bad reload the agent no longer serves the previous CA-B cert (served=${SERVED_BAD:-none})"
CODE=$(panel_read "$TMP/files-after-agent-bad.json")
[ "$CODE" = "200" ] || die "panel read after the agent's bad reload answered $CODE, want 200 (previous identity kept)"
ok "new handshakes and the panel still use the previous CA-B identity (200)"

PLAIN_CODE=$(curl -sS -o "$TMP/plain-bad.body" -w '%{http_code}' --max-time 5 \
	"http://127.0.0.1:$AGENT_PORT/v1/files" 2>"$TMP/plain-bad.err" || true)
[ "$PLAIN_CODE" != "200" ] || die "plaintext HTTP answered 200 during the agent's bad reload state"
grep -qF 'Client sent an HTTP request to an HTTPS server' "$TMP/plain-bad.body" ||
	die "the listener stopped refusing plaintext during the bad reload state"
ok "the bad reload left the listener TLS-only (plaintext still 400, no API body)"

install_agent_b
kill -HUP "$AGENT_PID"
wait_log_count "$AGENT_LOG" 'agent API TLS material reloaded on SIGHUP' \
	$((AGENT_RELOAD_OK_BASE + 1)) "agent repaired reload"
assert_baseline
CODE=$(panel_read "$TMP/files-agent-repaired.json")
[ "$CODE" = "200" ] || die "panel read after repairing the agent's files answered $CODE"
ok "agent files repaired; SIGHUP reloaded CA-B again and the panel read answered 200"

# ---------------------------------------------------------------------------
printf '\n== 8. mismatched panel cert/key: SIGHUP must fail closed, then recover ===\n'
PANEL_BAD_BASE=$(log_count "$PANEL_LOG" 'panel mTLS client reload failed')
PANEL_RELOAD_OK_BASE=$(log_count "$PANEL_LOG" 'panel mTLS client certificate reloaded on SIGHUP')
install_panel_bad
kill -HUP "$PANEL_PID"
wait_log_count "$PANEL_LOG" 'panel mTLS client reload failed; mTLS calls fail closed until the files parse' \
	$((PANEL_BAD_BASE + 1)) "panel bad reload"
assert_baseline
ok "panel rejected the mismatched cert/key on SIGHUP and stayed up"
PANEL_BAD_LINE=$(grep -F 'panel mTLS client reload failed; mTLS calls fail closed until the files parse' "$PANEL_LOG" | tail -1)
ok "panel log: $PANEL_BAD_LINE"

AGENT_REQ_BEFORE=$(agent_request_count)
CODE=$(panel_read "$TMP/panel-bad.json")
[ "$CODE" = "503" ] || die "panel with a mismatched cert/key answered $CODE, want 503"
[ "$(jq -r '.error.code // empty' "$TMP/panel-bad.json")" = "agent_api_unavailable" ] ||
	die "panel bad-reload error is not agent_api_unavailable: $(cat "$TMP/panel-bad.json")"
sleep 0.5
AGENT_REQ_AFTER=$(agent_request_count)
[ "$AGENT_REQ_BEFORE" = "$AGENT_REQ_AFTER" ] ||
	die "the failed panel identity reached the agent ($AGENT_REQ_BEFORE -> $AGENT_REQ_AFTER request lines)"
assert_baseline
ok "panel fails closed while the files are mismatched: 503 agent_api_unavailable, zero agent requests"
HEALTH=$(curl -sS -o /dev/null -w '%{http_code}' --max-time 5 "$BASE_URL/healthz" || true)
[ "$HEALTH" = "200" ] || die "panel /healthz answered $HEALTH while its mTLS files were broken"
ok "panel HTTP surface stays healthy (/healthz 200); only the mTLS call failed"

install_panel_b
kill -HUP "$PANEL_PID"
wait_log_count "$PANEL_LOG" 'panel mTLS client certificate reloaded on SIGHUP' \
	$((PANEL_RELOAD_OK_BASE + 1)) "panel repaired reload"
assert_baseline
CODE=$(panel_read "$TMP/files-panel-repaired.json")
[ "$CODE" = "200" ] || die "panel read after repairing its files answered $CODE"
[ "$(cat "$TMP/files-panel-repaired.json" | jq -r '.data.items[] | select(.name == "reload-marker.txt") | .name')" = "reload-marker.txt" ] ||
	die "the repaired panel read did not return the marker"
ok "panel files repaired; SIGHUP reloaded CA-B and the panel read answered 200"

# ---------------------------------------------------------------------------
printf '\n== 9. final identity, no restart, secret hygiene ===\n'
assert_baseline
SERVED_FINAL=$(served_fp "$TMP/pki/panel-b.crt" "$TMP/pki/panel-b.key" "$TMP/pki/ca-b.crt")
[ "$SERVED_FINAL" = "$FP_B" ] || die "final served certificate is not CA-B (got ${SERVED_FINAL:-none})"
OLD_FINAL=$(curl -sS -o /dev/null -w '%{http_code}' --max-time 5 \
	--cacert "$TMP/pki/ca-b.crt" --cert "$TMP/pki/panel-a.crt" --key "$TMP/pki/panel-a.key" \
	"$AGENT_URL/v1/files" 2>"$TMP/old-final.err" || true)
[ -z "$OLD_FINAL" ] || [ "$OLD_FINAL" = "000" ] || die "old CA-A client cert still got HTTP $OLD_FINAL"
ok "final state: CA-B server cert served, CA-B panel identity works, CA-A client rejected"

[ "$AGENT_PID" = "$AGENT_PID_BASE" ] && [ "$PANEL_PID" = "$PANEL_PID_BASE" ] ||
	die "pid changed during the run (panel $PANEL_PID_BASE->$PANEL_PID agent $AGENT_PID_BASE->$AGENT_PID)"
ok "no restart across rotation/negative/repair: panel pid $PANEL_PID and agent pid $AGENT_PID unchanged"
ok "panel /proc starttime $PANEL_START_BASE and agent /proc starttime $AGENT_START_BASE unchanged"

if grep -qF 'http://127.0.0.1:'"$AGENT_PORT" "$PANEL_LOG"; then
	die "the panel log names the agent API over plain http"
fi
if grep -qE 'agent mtls (response|request).*addr=http://' "$PANEL_LOG"; then
	die "the panel made an mTLS call to an http:// address"
fi
[ "$(log_count "$AGENT_LOG" 'agent tunnel started')" = "0" ] || die "the agent started a tunnel"
ok "no panel-side agent call used plaintext http and no tunnel data plane was opened"

scan_secrets
SERVER_KEY_MODE=$(stat -c '%a' "$ROOT_DIR/etc/agent/pki/server.key")
PANEL_KEY_MODE=$(stat -c '%a' "$ROOT_DIR/state/secrets/node-mtls/panel.key")
[ "$SERVER_KEY_MODE" = "600" ] || die "agent server key mode is $SERVER_KEY_MODE, want 0600"
[ "$PANEL_KEY_MODE" = "600" ] || die "panel client key mode is $PANEL_KEY_MODE, want 0600"
ok "private key files remain mode 0600 (agent server key, panel client key)"

# ---------------------------------------------------------------------------
printf '\n== 10. cleanup ===\n'
if [ "$KEEP" = "1" ]; then
	info "KEEP=1: leaving root=$ROOT_DIR logs=$TMP/logs panel_pid=$PANEL_PID agent_pid=$AGENT_PID"
else
	stop_processes
	for _ in $(seq 1 100); do
		! port_in_use "$HOST_PORT" && ! port_in_use "$AGENT_PORT" && break
		sleep 0.1
	done
	port_in_use "$HOST_PORT" && die "panel port $HOST_PORT still listens after cleanup"
	port_in_use "$AGENT_PORT" && die "agent port $AGENT_PORT still listens after cleanup"
	rm -rf "$TMP"
	[ ! -e "$TMP" ] || die "temp tree $TMP survived cleanup"
	ok "both process groups stopped; panel and agent ports are free; temp tree removed"
fi

printf '\nP8-6 certificate reload E2E PASSED (panel_boots=%s, node=%s, panel_pid=%s, agent_pid=%s)\n' \
	"$PANEL_BOOT" "$NODE_ID" "$PANEL_PID_BASE" "$AGENT_PID_BASE"
