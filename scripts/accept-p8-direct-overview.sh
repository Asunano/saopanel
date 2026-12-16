#!/usr/bin/env bash
# P8-6 direct-overview live E2E (host mode).
#
# GET /api/nodes/{id}/overview is the read-only bridge for a node whose browser
# entry is a secondary panel B: the master A has no agent credential for B, so
# its own roster says the node is offline. The route forwards A's current
# sp_session cookie to B's own GET /api/nodes and returns a small status/count
# view. It is not a panel-to-panel secret and it is not a write proxy: no
# Authorization, CSRF, approval or forwarding header crosses to B, and only a
# GET is ever sent.
#
# Shape. Host mode, one data root, two panel processes and B's own agent:
#
#   build/p8-direct-overview.<pid>/run/state/saopanel.db   <- the shared DB
#     |- saopanel (panel-a, 127.0.0.1:$PORT_A)  \
#     |- saopanel (panel-b, 127.0.0.1:$PORT_B)   > same root, same DB, same
#     |- saopanel-agent (B's own agent, separate data root, connects to B)
#
#   A's row for B's agent is entry_mode=direct, public_url=http://127.0.0.1:$PORT_B.
#
# A and B share one panel DB and auth key, so A's session cookie is accepted by
# B. The status values still differ: each panel's "online" verdict comes from
# its own in-memory control link. B's agent is connected to B only, so B
# reports the node online/counts.online=1 while A's own /api/nodes reports the
# same durable row offline/counts.online=0. The overview must return B's value,
# not A's.
#
# What is verified:
#   1. the current checkout is built into a private temp tree; no image, no git
#      add/commit, no production file changed by the run;
#   2. panel B opens the shared panel DB first and B's own agent registers the
#      node row; panel A starts on the same DB/auth key with a distinct
#      panel.id/port and sees the durable row (offline on A, online on B);
#   3. A's admin session authenticates on B (shared users/sessions), and A's
#      own roster says the direct node is offline;
#   4. A's node row is entry_mode=direct with public_url=http://127.0.0.1:PORT_B;
#      A /api/nodes/{id}/overview -> 200 with B's online status and counts,
#      health.source=secondary_panel, and B's request log grows by exactly one
#      GET /api/nodes;
#   5. the master response is the selected status view only: no public_url,
#      writer lease, snapshot or credential row, no session/CSRF echo, and
#      Cache-Control: no-store;
#   6. a recording secondary server proves the outbound request carries only
#      Cookie sp_session, Accept and User-Agent (no Authorization, CSRF,
#      Origin/Referer, forwarding or approval header, and no second cookie);
#   7. negative policy: entry_mode=relay (public_url cleared) -> 409
#      overview_requires_direct, before any outbound request;
#   8. negative isolation: a real second panel with its own DB/auth key answers
#      401 to A's forwarded session, and A maps it to 503
#      secondary_panel_auth_failed without logging A's browser out;
#   9. negative transport mapping: a 302 is not followed (502
#      secondary_panel_redirected, one recorder hit only) and a 6s secondary
#      answer hits the 5s client budget (504 secondary_panel_timeout);
#  10. no write proxy: POST/PUT/DELETE to the overview route answer 405, the
#      recorder/B see no extra request, and B's log has no write-method HTTP
#      request at all;
#  11. host mode creates no container, image, network or volume; the temp tree
#      and every process are removed on exit unless KEEP=1. `saopanel:formal-latest`
#      is never built or touched; when a usable Docker daemon is present the
#      script also checks that no resource with this run's prefix exists.
#
# Exit status: 0 only if every check passes. A green run is the expected result
# on this checkout for the shared-DB direct-overview contract.
#
# Usage:
#   bash scripts/accept-p8-direct-overview.sh          # clean up on exit
#   KEEP=1 bash scripts/accept-p8-direct-overview.sh   # keep temp for inspection
#
# Requirements: Linux (the script reads /proc/<pid>), bash, curl, jq, sqlite3
# and the .toolchain/go tree. There is no Python dependency: the tiny recorder
# is built with the checkout's Go toolchain. Ports are loopback-only and private
# to this run.
set -euo pipefail

PORT_A=${PORT_A:-18095}
PORT_B=${PORT_B:-18096}
SEP_B_PORT=${SEP_B_PORT:-18197}
REC_PORT=${REC_PORT:-18198}
AGENT_B_API_PORT=${AGENT_B_API_PORT:-17444}
ADMIN_USER=${ADMIN_USER:-admin}
ADMIN_PASS=${ADMIN_PASS:-P8t-Direct-Overview-2026}
KEEP=${KEEP:-0}
DOCKER_PREFIX=${DOCKER_PREFIX:-p8t-direct-overview}

ROOT=$(cd "$(dirname "$0")/.." && pwd)
GO=${GO:-"$ROOT/.toolchain/go/bin/go"}
export GOROOT=${GOROOT:-"$ROOT/.toolchain/go"}
export GOPATH=${GOPATH:-"$ROOT/.toolchain/gopath"}
export GOCACHE=${GOCACHE:-"$ROOT/.toolchain/gocache"}
export GOMODCACHE=${GOMODCACHE:-"$GOPATH/pkg/mod"}
export GOPROXY=${GOPROXY:-https://goproxy.cn,direct}
export PATH="$GOROOT/bin:$PATH"
export CGO_ENABLED=0

BUILD=$ROOT/build/p8-direct-overview.$$
RUN=$BUILD/run
AGENT_B_ROOT=$BUILD/agent-b
SEP=$BUILD/separate-b
BIN=$BUILD/bin
DB=$RUN/state/saopanel.db
LOG_A=$BUILD/panel-a.log
LOG_B=$BUILD/panel-b.log
LOG_AGENT=$BUILD/agent-b.log
LOG_SEP=$BUILD/separate-b.log
LOG_REC=$BUILD/recorder.log
JAR_A=$BUILD/jar.a
JAR_EMPTY=$BUILD/jar.empty
BODY=$BUILD/last-body.json
HEADERS=$BUILD/last-headers.txt
REC_LOG=$BUILD/recorder-requests.log
BASE_A=http://127.0.0.1:$PORT_A
BASE_B=http://127.0.0.1:$PORT_B
BASE_SEP=http://127.0.0.1:$SEP_B_PORT
BASE_REC=http://127.0.0.1:$REC_PORT
CODE=""
NODE=""

rm -rf "$BUILD"
mkdir -p "$BIN" "$RUN/data" "$RUN/etc/agent" \
	"$AGENT_B_ROOT/etc/agent" "$SEP/data" "$SEP/etc" "$BUILD/recorder"
umask 022

PIDS=()

ok() { printf 'PASS %s\n' "$*"; }
info() { printf 'INFO %s\n' "$*"; }
skip() { printf 'SKIP %s\n' "$*"; }
fail() {
	printf 'FAIL %s\n' "$*" >&2
	exit 1
}

# pid_is_ours guards against PID reuse: cleanup must never signal a process
# that merely inherited a pid we once started (the temp binary path is unique
# to this run).
pid_is_ours() {
	local pid=$1 cmd
	[ -r "/proc/$pid/cmdline" ] || return 1
	cmd=$(tr '\0' ' ' <"/proc/$pid/cmdline" 2>/dev/null || true)
	case "$cmd" in *"$BIN/"*) return 0 ;; *) return 1 ;; esac
}

pid_alive() {
	local pid=$1 state
	[ -r "/proc/$pid/stat" ] || return 1
	state=$(awk '{print $3}' "/proc/$pid/stat" 2>/dev/null || true)
	[ -n "$state" ] && [ "$state" != "Z" ]
}

stop_pid() {
	local pid=$1 name=${2:-process}
	if ! pid_alive "$pid"; then
		wait "$pid" 2>/dev/null || true
		return 0
	fi
	pid_is_ours "$pid" || return 0
	kill -TERM "$pid" 2>/dev/null || true
	for _ in $(seq 1 100); do
		if ! pid_alive "$pid"; then
			wait "$pid" 2>/dev/null || true
			return 0
		fi
		sleep 0.1
	done
	kill -KILL "$pid" 2>/dev/null || true
	wait "$pid" 2>/dev/null || true
	info "$name did not exit on SIGTERM; killed"
}

cleanup() {
	local status=$?
	trap - EXIT INT TERM
	local pid
	for pid in ${PIDS[@]+"${PIDS[@]}"}; do
		stop_pid "$pid"
	done
	if [ "$status" -ne 0 ] && [ "$KEEP" != "1" ]; then
		printf '\n== failure diagnostics ==\n' >&2
		for log in "$LOG_A" "$LOG_B" "$LOG_AGENT" "$LOG_SEP" "$LOG_REC"; do
			[ -f "$log" ] || continue
			printf -- '-- %s --\n' "${log#$ROOT/}" >&2
			tail -20 "$log" >&2 || true
		done
	fi
	if [ "$KEEP" = "1" ]; then
		info "kept temp tree $BUILD"
	else
		rm -rf "$BUILD"
	fi
}
trap cleanup EXIT INT TERM

http() {
	# http METHOD URL JAR [curl args...] -> CODE, body in $BODY, headers in $HEADERS
	local method=$1 url=$2 jar=$3
	shift 3
	: >"$BODY"
	: >"$HEADERS"
	CODE=$(curl -sS --max-time 30 -c "$jar" -b "$jar" -D "$HEADERS" -X "$method" "$url" \
		-o "$BODY" -w '%{http_code}' "$@") ||
		fail "request failed: $method $url"
}
expect_code() {
	[ "$CODE" = "$1" ] || fail "$2: HTTP $CODE (want $1): $(head -c 500 "$BODY" 2>/dev/null || true)"
}
jqb() { jq -r "$1" "$BODY"; }
csrf() { awk '$6 == "saopanel_csrf" { print $7 }' "$1" 2>/dev/null | head -1; }
session_value() { awk '$6 == "sp_session" { print $7 }' "$1" 2>/dev/null | head -1; }

wait_log() {
	local file=$1 pattern=$2 label=$3 limit=${4:-20} i
	for i in $(seq 1 $((limit * 4))); do
		grep -q -- "$pattern" "$file" 2>/dev/null && return 0
		sleep 0.25
	done
	fail "$label: '$pattern' never appeared in $file"
}

wait_health() {
	local base=$1 pid=$2 label=$3 log=$4 c=000 i
	for i in $(seq 1 160); do
		c=$(curl -s -m 2 -o /dev/null -w '%{http_code}' "$base/healthz" || true)
		[ "$c" = 200 ] && return 0
		pid_alive "$pid" || fail "$label exited during startup; log tail: $(tail -5 "$log" 2>/dev/null | tr '\n' ' ')"
		sleep 0.25
	done
	fail "$label never became healthy at $base/healthz (last $c)"
}

start_panel() {
	# start_panel PANEL_ID PORT LOG ROOT -> PANEL_PID
	local id=$1 port=$2 log=$3 root=$4
	SAOPANEL_ENTRANCE=off SAOPANEL_PANEL_ID="$id" "$BIN/saopanel" \
		-root "$root" -config "$root/etc/panel.yaml" -listen "127.0.0.1:$port" \
		>>"$log" 2>&1 &
	PANEL_PID=$!
	PIDS+=("$PANEL_PID")
}

setup_admin() {
	local base=$1 jar=$2 label=$3 setup csrfv
	rm -f "$jar"
	http GET "$base/api/auth/session" "$jar"
	expect_code 200 "$label session bootstrap"
	setup=$(jqb '.setup_required // false')
	if [ "$setup" = "true" ]; then
		csrfv=$(csrf "$jar")
		[ -n "$csrfv" ] || fail "$label has no CSRF cookie before setup"
		http POST "$base/api/auth/setup" "$jar" \
			-H "X-CSRF-Token: $csrfv" -H 'Content-Type: application/json' \
			-d "{\"username\":\"$ADMIN_USER\",\"password\":\"$ADMIN_PASS\"}"
		expect_code 200 "$label administrator setup"
		info "$label administrator created on the shared panel DB"
	fi
	csrfv=$(csrf "$jar")
	[ -n "$csrfv" ] || fail "$label has no CSRF cookie before login"
	http POST "$base/api/auth/login" "$jar" \
		-H "X-CSRF-Token: $csrfv" -H 'Content-Type: application/json' \
		-d "{\"username\":\"$ADMIN_USER\",\"password\":\"$ADMIN_PASS\"}"
	expect_code 200 "$label login"
	http GET "$base/api/auth/session" "$jar"
	expect_code 200 "$label authenticated session"
	[ "$(jqb '.authenticated')" = "true" ] || fail "$label session is not authenticated after login"
}

set_direct() {
	# set_direct PUBLIC_URL LABEL
	local url=$1 label=$2 payload
	payload=$(jq -cn --arg u "$url" '{mode:"direct",public_url:$u}')
	http PUT "$BASE_A/api/nodes/$NODE/entry-mode" "$JAR_A" \
		-H "X-CSRF-Token: $(csrf "$JAR_A")" -H 'Content-Type: application/json' \
		-d "$payload"
	expect_code 200 "$label"
	[ "$(jqb '.node.entry_mode')" = "direct" ] || fail "$label: entry_mode is '$(jqb '.node.entry_mode')'"
	[ "$(jqb '.node.public_url')" = "$url" ] || fail "$label: public_url is '$(jqb '.node.public_url')', want $url"
}

set_relay_agent() {
	local payload
	payload=$(jq -cn '{mode:"relay"}')
	http PUT "$BASE_A/api/nodes/$NODE/entry-mode" "$JAR_A" \
		-H "X-CSRF-Token: $(csrf "$JAR_A")" -H 'Content-Type: application/json' \
		-d "$payload"
	expect_code 200 "set relay (Relay-Agent)"
	[ "$(jqb '.node.entry_mode')" = "relay" ] || fail "entry_mode is '$(jqb '.node.entry_mode')' after relay save"
	[ "$(jqb '.node.public_url')" = "" ] || fail "relay save did not clear public_url"
}

overview() {
	http GET "$BASE_A/api/nodes/$NODE/overview" "$JAR_A"
}
expect_overview_error() {
	# expect_overview_error STATUS CODE LABEL
	local want_status=$1 want_code=$2 label=$3
	overview
	expect_code "$want_status" "$label"
	[ "$(jqb '.error.code // empty')" = "$want_code" ] ||
		fail "$label: error code is '$(jqb '.error.code // empty')', want $want_code"
	ok "$label -> $want_status $want_code"
}

node_field() {
	# node_field BASE JAR JQ_EXPR
	local base=$1 jar=$2 expr=$3
	http GET "$base/api/nodes" "$jar"
	expect_code 200 "node list"
	jq -r --arg id "$NODE" ".nodes[] | select(.id == \$id) | $expr" "$BODY" 2>/dev/null | head -1
}

b_http_hits() { grep -c 'msg=http .*path=/api/nodes ' "$LOG_B" 2>/dev/null || true; }
rec_hits() { grep -c '^REQ ' "$REC_LOG" 2>/dev/null || true; }
rec_last_block() {
	awk '/^REQ /{buf=""} {buf=buf $0 "\n"} END{printf "%s", buf}' "$REC_LOG" 2>/dev/null
}

pid_has_db() {
	local pid=$1 fd target
	[ -d "/proc/$pid/fd" ] || return 1
	for fd in /proc/"$pid"/fd/*; do
		target=$(readlink "$fd" 2>/dev/null || true)
		[ "$target" = "$DB" ] && return 0
	done
	return 1
}

docker_footprint() {
	# Print any Docker resource this run could have created. Host mode never
	# calls docker; the check is a guard against a stale same-prefix resource
	# from an earlier interrupted run. A missing CLI/daemon is not a failure.
	command -v docker >/dev/null 2>&1 || { printf 'docker-unavailable'; return 0; }
	docker info >/dev/null 2>&1 || { printf 'docker-unavailable'; return 0; }
	{
		docker ps -a --filter "name=$DOCKER_PREFIX" --format 'container:{{.Names}}'
		docker network ls --filter "name=$DOCKER_PREFIX" --format 'network:{{.Name}}'
		docker volume ls --filter "name=$DOCKER_PREFIX" --format 'volume:{{.Name}}'
		docker images --format '{{.Repository}}:{{.Tag}}' | grep "^$DOCKER_PREFIX" || true
	} | sort
}
formal_image_id() {
	command -v docker >/dev/null 2>&1 || { printf 'docker-unavailable'; return 0; }
	docker info >/dev/null 2>&1 || { printf 'docker-unavailable'; return 0; }
	local id
	id=$(docker image inspect -f '{{.Id}}' saopanel:formal-latest 2>/dev/null) || id=""
	[ -n "$id" ] || id="absent"
	printf '%s' "$id"
}

# ---------------------------------------------------------------------------
printf '\n== 1. preflight and build ==\n'
for tool in curl jq sqlite3; do
	command -v "$tool" >/dev/null || fail "$tool is required"
done
[ -x "$GO" ] || fail "go toolchain not found at $GO"
for port in "$PORT_A" "$PORT_B" "$SEP_B_PORT" "$REC_PORT" "$AGENT_B_API_PORT"; do
	if curl -s -m 1 -o /dev/null "http://127.0.0.1:$port/healthz" 2>/dev/null; then
		fail "port $port is already serving; choose another PORT_A/PORT_B/SEP_B_PORT/REC_PORT/AGENT_B_API_PORT"
	fi
done
DOCKER_BEFORE=$(docker_footprint)
FORMAL_BEFORE=$(formal_image_id)
if [ "$DOCKER_BEFORE" = "docker-unavailable" ]; then
	skip "docker CLI/daemon unavailable; host mode creates no Docker resources"
fi
(cd "$ROOT" && git rev-parse --short HEAD >"$BUILD/commit.txt" 2>/dev/null) || true
HEAD=$(cat "$BUILD/commit.txt" 2>/dev/null || echo unknown)
DIRTY=$(cd "$ROOT" && git status --porcelain 2>/dev/null | wc -l)
info "checkout $HEAD (uncommitted paths: $DIRTY); this run makes no git add and no commit"
info "formal image before: $FORMAL_BEFORE (this run never builds or pulls it)"

(
	cd "$ROOT"
	"$GO" build -trimpath -buildvcs=false -ldflags '-s -w' -o "$BIN/saopanel" ./cmd/saopanel
	"$GO" build -trimpath -buildvcs=false -ldflags '-s -w' -o "$BIN/saopanel-agent" ./cmd/agent
) || fail "go build failed"
ok "built saopanel and saopanel-agent from the current checkout into a private temp tree"

cat >"$BUILD/recorder/main.go" <<'GO'
// Recorder is a local stand-in for a secondary panel. It records the exact
// request the master sends and answers with one selected node. It is built in
// the acceptance temp tree only; it is not part of the product.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

func main() {
	listen := flag.String("listen", "127.0.0.1:0", "listen address")
	logPath := flag.String("log", "", "request log path")
	nodeID := flag.String("node", "", "node id to report")
	flag.Parse()
	if *logPath == "" || *nodeID == "" {
		log.Fatal("recorder: -log and -node are required")
	}
	f, err := os.OpenFile(*logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	var mu sync.Mutex

	payload := func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"nodes": []map[string]any{{
				"id": *nodeID, "name": "recorder-node", "hostname": "recorder",
				"status": "online", "presence": "online", "lifecycle": "active", "home": true,
			}},
			"offline_after_sec": 10,
			"home_node_id":       *nodeID,
		})
	}

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ready" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		var b strings.Builder
		fmt.Fprintf(&b, "REQ %s %s\n", r.Method, r.URL.RequestURI())
		keys := make([]string, 0, len(r.Header))
		for k := range r.Header {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			for _, v := range r.Header.Values(k) {
				fmt.Fprintf(&b, "H %s: %s\n", k, v)
			}
		}
		mu.Lock()
		_, _ = f.WriteString(b.String())
		mu.Unlock()

		switch {
		case strings.HasPrefix(r.URL.Path, "/record/"):
			payload(w)
		case strings.HasPrefix(r.URL.Path, "/redirect/"):
			w.Header().Set("Location", "/record/api/nodes")
			w.WriteHeader(http.StatusFound)
		case strings.HasPrefix(r.URL.Path, "/slow/"):
			time.Sleep(6 * time.Second)
			payload(w)
		case strings.HasPrefix(r.URL.Path, "/html/"):
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte("<html>not a panel</html>"))
		case strings.HasPrefix(r.URL.Path, "/error/"):
			http.Error(w, "recorder error", http.StatusInternalServerError)
		default:
			http.NotFound(w, r)
		}
	})
	log.Fatal(http.ListenAndServe(*listen, handler))
}
GO
(
	cd "$BUILD/recorder"
	"$GO" build -trimpath -buildvcs=false -ldflags '-s -w' -o "$BIN/recorder" .
) || fail "recorder build failed"
ok "built the local request recorder (temp-only helper) with the checkout toolchain"

cat >"$AGENT_B_ROOT/etc/agent/agent.yaml" <<EOF
agent:
  api:
    listen: 127.0.0.1:$AGENT_B_API_PORT
EOF

# ---------------------------------------------------------------------------
printf '\n== 2. panel B on the shared root; B owns the agent and the node row ==\n'
start_panel panel-b "$PORT_B" "$LOG_B" "$RUN"
B=$PANEL_PID
wait_health "$BASE_B" "$B" "panel B" "$LOG_B"
wait_log "$LOG_B" "panel_id=panel-b" "panel B startup"
[ -f "$DB" ] || fail "panel B did not create $DB"
[ -f "$RUN/state/node.token" ] || fail "panel B did not create the shared panel node token"
ok "panel B up on 127.0.0.1:$PORT_B with SAOPANEL_PANEL_ID=panel-b and the shared $DB"

cp "$RUN/state/node.token" "$BUILD/agent-b.token"
chmod 600 "$BUILD/agent-b.token"
SAOPANEL_ENTRANCE=off "$BIN/saopanel-agent" \
	-data "$AGENT_B_ROOT" -config "$AGENT_B_ROOT/etc/agent/agent.yaml" \
	-server "ws://127.0.0.1:$PORT_B/agent" \
	-token-file "$BUILD/agent-b.token" >>"$LOG_AGENT" 2>&1 &
AGENT_B=$!
PIDS+=("$AGENT_B")
wait_log "$LOG_AGENT" "link up" "agent B control link"
wait_log "$LOG_AGENT" "agent HTTP API listening" "agent B HTTP API"
wait_log "$LOG_B" "agent connected" "panel B agent attach"
for _ in $(seq 1 100); do
	NODE=$(sqlite3 -cmd ".timeout 5000" "$DB" "SELECT node_id FROM nodes LIMIT 1;" 2>/dev/null || true)
	[ -n "$NODE" ] && break
	sleep 0.2
done
[ -n "$NODE" ] || fail "agent B did not persist a node row in the shared DB"
NODE_LIFECYCLE=$(sqlite3 -cmd ".timeout 5000" "$DB" "SELECT status FROM nodes WHERE node_id = '$NODE';")
[ "$NODE_LIFECYCLE" = "active" ] || fail "node $NODE lifecycle is '$NODE_LIFECYCLE', want active"
ok "B's own agent (separate data root) registered node $NODE in the shared DB; row lifecycle=active"

# ---------------------------------------------------------------------------
printf '\n== 3. panel A on the same DB/auth key, distinct identity and port ==\n'
start_panel panel-a "$PORT_A" "$LOG_A" "$RUN"
A=$PANEL_PID
wait_health "$BASE_A" "$A" "panel A" "$LOG_A"
wait_log "$LOG_A" "panel_id=panel-a" "panel A startup"
pid_has_db "$A" || fail "panel A does not hold the shared DB file open"
pid_has_db "$B" || fail "panel B does not hold the shared DB file open"
DB_INODE=$(stat -Lc '%d:%i' "$DB")
ok "both panels hold the shared DB $DB open (inode $DB_INODE); identities panel-a/panel-b on ports $PORT_A/$PORT_B"

setup_admin "$BASE_A" "$JAR_A" "A"
SESSION=$(session_value "$JAR_A")
[ -n "$SESSION" ] || fail "A's session cookie is empty"
http GET "$BASE_B/api/auth/session" "$JAR_A"
expect_code 200 "B session with A's cookie"
[ "$(jqb '.authenticated')" = "true" ] || fail "A's session is not valid on B"
[ "$(jqb '.user.username')" = "$ADMIN_USER" ] || fail "B session user is not $ADMIN_USER"
ok "A's session cookie authenticates on B: one shared auth.key and sessions table"

rm -f "$JAR_EMPTY"
ANON_HITS_BEFORE=$(b_http_hits)
http GET "$BASE_A/api/nodes/$NODE/overview" "$JAR_EMPTY"
expect_code 401 "anonymous overview"
[ "$(b_http_hits)" = "$ANON_HITS_BEFORE" ] || fail "the anonymous overview still called B"
ok "anonymous overview -> 401 before any outbound call (the route requires an admin session)"

http GET "$BASE_B/api/nodes" "$JAR_A"
expect_code 200 "B node list"
B_COUNT=$(jqb '.count')
B_HOME=$(jqb '.home_node_id // empty')
B_STATUS=$(jq -r --arg id "$NODE" '.nodes[] | select(.id == $id) | .status' "$BODY")
B_ONLINE_COUNT=$(jq '[.nodes[] | select(.status == "online")] | length' "$BODY")
[ "$B_COUNT" = "1" ] || fail "B node count is $B_COUNT, want 1"
[ "$B_HOME" = "$NODE" ] || fail "B home node is '$B_HOME', want $NODE"
[ "$B_STATUS" = "online" ] || fail "B's view of $NODE is '$B_STATUS', want online"
[ "$B_ONLINE_COUNT" = "1" ] || fail "B online count is $B_ONLINE_COUNT, want 1"
ok "B reports its own node $NODE online (count=1, online=1, home=$NODE)"

http GET "$BASE_A/api/nodes" "$JAR_A"
expect_code 200 "A node list"
A_COUNT=$(jqb '.count')
A_HOME=$(jqb '.home_node_id // empty')
A_LOCAL_STATUS=$(jq -r --arg id "$NODE" '.nodes[] | select(.id == $id) | .status' "$BODY")
A_LOCAL_ONLINE=$(jq '[.nodes[] | select(.status == "online")] | length' "$BODY")
[ "$A_COUNT" = "1" ] || fail "A node count is $A_COUNT, want 1"
[ "$A_HOME" = "$NODE" ] || fail "A home node is '$A_HOME', want $NODE"
[ "$A_LOCAL_STATUS" = "offline" ] || fail "A's own roster says $NODE '$A_LOCAL_STATUS', want offline (B's agent is not on A)"
[ "$A_LOCAL_ONLINE" = "0" ] || fail "A online count is $A_LOCAL_ONLINE, want 0"
ok "A's own roster reports the durable node $NODE offline (count=1, online=0): the overview must not return this value"

# ---------------------------------------------------------------------------
printf '\n== 4. recording secondary server for the request boundary ==\n'
"$BIN/recorder" -listen "127.0.0.1:$REC_PORT" -log "$REC_LOG" -node "$NODE" \
	>>"$LOG_REC" 2>&1 &
REC_PID=$!
PIDS+=("$REC_PID")
for _ in $(seq 1 100); do
	c=$(curl -s -m 1 -o /dev/null -w '%{http_code}' "$BASE_REC/ready" || true)
	[ "$c" = 204 ] && break
	pid_alive "$REC_PID" || fail "recorder exited; log: $(tail -5 "$LOG_REC" 2>/dev/null | tr '\n' ' ')"
	sleep 0.1
done
[ "$c" = 204 ] || fail "recorder never became ready"
ok "local recorder ready on 127.0.0.1:$REC_PORT (GET /ready; every other request is logged with its headers)"

# ---------------------------------------------------------------------------
printf '\n== 5. A node B is direct -> 200 with B status/counts ==\n'
set_direct "$BASE_B" "A node $NODE direct -> $BASE_B"
[ "$(node_field "$BASE_A" "$JAR_A" '.entry_mode')" = "direct" ] || fail "A's row is not direct"
B_HITS_BEFORE=$(b_http_hits)
overview
expect_code 200 "A direct overview"
[ "$(jqb '.node.id')" = "$NODE" ] || fail "overview node id is '$(jqb '.node.id')', want $NODE"
[ "$(jqb '.node.status')" = "online" ] || fail "overview status is '$(jqb '.node.status')', want online"
[ "$(jqb '.node.presence')" = "online" ] || fail "overview presence is '$(jqb '.node.presence')', want online"
[ "$(jqb '.health.source')" = "secondary_panel" ] || fail "overview source is not secondary_panel"
[ "$(jqb '.health.reachable')" = "true" ] || fail "overview health.reachable is not true"
[ "$(jqb '.health.authenticated')" = "true" ] || fail "overview health.authenticated is not true"
[ "$(jqb '.health.status')" = "ok" ] || fail "overview health.status is not ok"
[ "$(jqb '.health.home_node_id')" = "$NODE" ] || fail "overview health.home_node_id is not $NODE"
OVERVIEW_ONLINE=$(jqb '.counts.online')
OVERVIEW_COUNT=$(jqb '.counts.nodes')
[ "$OVERVIEW_COUNT" = "1" ] || fail "overview counts.nodes is $OVERVIEW_COUNT, want 1"
[ "$OVERVIEW_ONLINE" = "1" ] || fail "overview counts.online is $OVERVIEW_ONLINE, want 1 (B's view, not A's 0)"
[ "$(jqb '.counts.offline')" = "0" ] || fail "overview counts.offline is not 0"
B_HITS_AFTER=$(b_http_hits)
[ "$((B_HITS_AFTER - B_HITS_BEFORE))" = "1" ] ||
	fail "B's /api/nodes log grew by $((B_HITS_AFTER - B_HITS_BEFORE)), want exactly 1"
grep -qi '^Cache-Control: no-store' "$HEADERS" || fail "overview response is missing Cache-Control: no-store"
cp "$BODY" "$BUILD/overview-success.json"
cp "$HEADERS" "$BUILD/overview-success.headers.txt"
info "overview: node=$NODE status=$(jqb '.node.status') source=$(jqb '.health.source') counts=$(jq -c '.counts' "$BODY")"
ok "A overview of $NODE -> 200 with B's status online and counts online=1 (A's own roster: offline/0); B's log grew by exactly one GET /api/nodes"

BODY_TEXT=$(cat "$BODY")
for secret in "$SESSION" "$(csrf "$JAR_A")"; do
	case "$BODY_TEXT" in
	*"$secret"*) fail "overview body echoed a master secret" ;;
	esac
done
case "$BODY_TEXT" in
*public_url* | *writer_lease* | *"snapshot"* | *credential*)
	fail "overview body exposed a field outside the selected status view: $BODY_TEXT"
	;;
esac
[ -z "$(grep -i '^Set-Cookie:' "$HEADERS" || true)" ] || fail "overview relayed a Set-Cookie from B"
ok "overview body is the selected view only: no session/CSRF echo, no public_url/lease/snapshot/credential, no B Set-Cookie"

# ---------------------------------------------------------------------------
printf '\n== 6. outbound request carries only the session cookie ==\n'
set_direct "$BASE_REC/record" "A node direct -> recorder /record"
REC_BEFORE=$(rec_hits)
overview
expect_code 200 "recorder overview"
[ "$(jqb '.node.status')" = "online" ] || fail "recorder overview status is not online"
[ "$(( $(rec_hits) - REC_BEFORE ))" = "1" ] || fail "recorder saw $(($(rec_hits) - REC_BEFORE)) requests, want 1"
BLOCK=$(rec_last_block)
{
	grep -Fxq "REQ GET /record/api/nodes" <<<"$BLOCK" || fail "recorder request line is not 'GET /record/api/nodes'"
	grep -Fxq "H Accept: application/json" <<<"$BLOCK" || fail "outbound request has no Accept: application/json"
	grep -Fxq "H User-Agent: saopanel-direct-overview/1" <<<"$BLOCK" || fail "outbound request has the wrong User-Agent"
	grep -Fxq "H Cookie: sp_session=$SESSION" <<<"$BLOCK" || fail "outbound Cookie is not exactly sp_session=<A's session>"
}
if grep -q 'saopanel_csrf' <<<"$BLOCK"; then
	fail "A's CSRF cookie leaked to the secondary panel"
fi
if grep -Eq '^H (Authorization|X-CSRF-Token|Origin|Referer|Forwarded|X-Forwarded-For|X-Forwarded-Host|X-Real-Ip|X-Approval)' <<<"$BLOCK"; then
	fail "a credential/forwarding header leaked to the secondary panel: $BLOCK"
fi
if grep -Eq '^H Cookie: .*;' <<<"$BLOCK"; then
	fail "more than one cookie crossed to the secondary panel: $BLOCK"
fi
info "outbound header names: $(grep '^H ' <<<"$BLOCK" | sed 's/^H //; s/:.*//' | paste -sd, -)"
ok "outbound request is GET /record/api/nodes with only Cookie sp_session=<A session>, Accept and User-Agent (no Authorization/CSRF/Origin/Referer/forwarded/approval header, no second cookie)"

# ---------------------------------------------------------------------------
printf '\n== 7. no write proxy on the overview route ==\n'
REC_BEFORE=$(rec_hits)
B_HITS_BEFORE=$(b_http_hits)
for method in POST PUT DELETE; do
	http "$method" "$BASE_A/api/nodes/$NODE/overview" "$JAR_A" \
		-H "X-CSRF-Token: $(csrf "$JAR_A")"
	expect_code 405 "$method overview"
done
[ "$(rec_hits)" = "$REC_BEFORE" ] || fail "the recorder saw a request from a non-GET overview call"
[ "$(b_http_hits)" = "$B_HITS_BEFORE" ] || fail "B saw a request from a non-GET overview call"
if grep -Eq 'method=(POST|PUT|PATCH|DELETE) ' "$LOG_B"; then
	fail "B's access log contains a write-method request: $(grep -E 'method=(POST|PUT|PATCH|DELETE) ' "$LOG_B" | tail -1)"
fi
ok "POST/PUT/DELETE to /api/nodes/{id}/overview -> 405; neither B nor the recorder saw a request, and B logged no write-method HTTP call"

# ---------------------------------------------------------------------------
printf '\n== 8. negative policy: not direct / no URL -> 409, no outbound call ==\n'
set_relay_agent
B_HITS_BEFORE=$(b_http_hits)
expect_overview_error 409 overview_requires_direct "relay node overview"
[ "$(b_http_hits)" = "$B_HITS_BEFORE" ] || fail "the not-direct refusal still called B"
ok "relay (public_url cleared) is refused before the transport; B saw no request"
set_direct "$BASE_B" "restore direct -> B"

# ---------------------------------------------------------------------------
printf '\n== 9. negative isolation: separate DB -> B 401 -> master 503 ==\n'
start_panel panel-b2 "$SEP_B_PORT" "$LOG_SEP" "$SEP"
B2=$PANEL_PID
wait_health "$BASE_SEP" "$B2" "separate panel B2" "$LOG_SEP"
wait_log "$LOG_SEP" "panel_id=panel-b2" "separate panel startup"
rm -f "$JAR_EMPTY"
http GET "$BASE_SEP/api/nodes" "$JAR_EMPTY"
expect_code 401 "separate panel without a session"
[ "$(sqlite3 -cmd ".timeout 5000" "$SEP/state/saopanel.db" 'SELECT COUNT(1) FROM users;')" = "0" ] ||
	fail "the separate panel unexpectedly has a user row"
set_direct "$BASE_SEP" "A node direct -> separate-DB B2"
SEP_401_BEFORE=$(grep -c 'path=/api/nodes status=401' "$LOG_SEP" 2>/dev/null || true)
expect_overview_error 503 secondary_panel_auth_failed "separate-DB overview"
SEP_401_AFTER=$(grep -c 'path=/api/nodes status=401' "$LOG_SEP" 2>/dev/null || true)
[ "$((SEP_401_AFTER - SEP_401_BEFORE))" = "1" ] ||
	fail "separate B2 logged $((SEP_401_AFTER - SEP_401_BEFORE)) new 401(s), want 1"
http GET "$BASE_A/api/auth/session" "$JAR_A"
expect_code 200 "A session after B2 401"
[ "$(jqb '.authenticated')" = "true" ] || fail "B's 401 logged the master session out"
ok "separate DB/auth key: B2 answers 401 to A's cookie, A maps it to 503 secondary_panel_auth_failed, and A's own session stays authenticated"
set_direct "$BASE_B" "restore direct -> shared B"

# ---------------------------------------------------------------------------
printf '\n== 10. transport negatives: redirect not followed, timeout mapped ==\n'
set_direct "$BASE_REC/redirect" "A node direct -> recorder /redirect"
REC_BEFORE=$(rec_hits)
expect_overview_error 502 secondary_panel_redirected "redirect overview"
BLOCK=$(rec_last_block)
grep -Fxq "REQ GET /redirect/api/nodes" <<<"$BLOCK" || fail "redirect request line is wrong: $BLOCK"
if grep -q 'REQ GET /record/api/nodes' <<<"$BLOCK"; then
	fail "the master followed the redirect and moved the cookie to the Location URL"
fi
[ "$(( $(rec_hits) - REC_BEFORE ))" = "1" ] || fail "the redirect produced $(($(rec_hits) - REC_BEFORE)) requests, want 1"
ok "302 is refused, not followed: 502 secondary_panel_redirected; the recorder saw exactly one request"

set_direct "$BASE_REC/slow" "A node direct -> recorder /slow"
START=$(date +%s)
expect_overview_error 504 secondary_panel_timeout "timeout overview"
ELAPSED=$(( $(date +%s) - START ))
[ "$ELAPSED" -ge 4 ] || fail "timeout overview answered in ${ELAPSED}s; the 5s budget did not apply"
BLOCK=$(rec_last_block)
grep -Fxq "REQ GET /slow/api/nodes" <<<"$BLOCK" || fail "timeout request line is wrong: $BLOCK"
ok "a 6s secondary answer hit the 5s client budget: 504 secondary_panel_timeout after ${ELAPSED}s; the recorder saw exactly one request"
set_direct "$BASE_B" "restore direct -> shared B"

# ---------------------------------------------------------------------------
printf '\n== 11. final live overview after all restores ==\n'
B_HITS_BEFORE=$(b_http_hits)
overview
expect_code 200 "final A direct overview"
[ "$(jqb '.node.status')" = "online" ] || fail "final overview status is not online"
[ "$(jqb '.counts.online')" = "1" ] || fail "final overview online count is not 1"
[ "$(b_http_hits)" = "$((B_HITS_BEFORE + 1))" ] || fail "final overview did not hit B exactly once"
cp "$BODY" "$BUILD/overview-final.json"
http GET "$BASE_A/api/nodes" "$JAR_A"
expect_code 200 "A roster after the run"
[ "$(jq -r --arg id "$NODE" '.nodes[] | select(.id == $id) | .status' "$BODY")" = "offline" ] ||
	fail "A's own roster no longer differs from B's view"
ok "final overview still returns B's online/counts=1 while A's own roster still reports offline; the route is read-only and repeatable"

# ---------------------------------------------------------------------------
printf '\n== 12. cleanup and footprint ==\n'
stop_pid "$REC_PID" "recorder"
stop_pid "$B2" "separate panel B2"
stop_pid "$AGENT_B" "agent B"
stop_pid "$B" "panel B"
stop_pid "$A" "panel A"
DOCKER_AFTER=$(docker_footprint)
FORMAL_AFTER=$(formal_image_id)
if [ "$DOCKER_AFTER" = "docker-unavailable" ] || [ "$DOCKER_BEFORE" = "docker-unavailable" ]; then
	skip "Docker footprint not checked: docker CLI/daemon unavailable (host mode creates no resource)"
else
	[ "$DOCKER_AFTER" = "$DOCKER_BEFORE" ] ||
		fail "Docker footprint changed: before='$DOCKER_BEFORE' after='$DOCKER_AFTER'"
	ok "no Docker resource with prefix '$DOCKER_PREFIX' exists; the pre-run footprint is unchanged"
fi
if [ "$FORMAL_AFTER" = "docker-unavailable" ] || [ "$FORMAL_BEFORE" = "docker-unavailable" ]; then
	skip "saopanel:formal-latest not checked: docker CLI/daemon unavailable (this run never builds it)"
else
	[ "$FORMAL_AFTER" = "$FORMAL_BEFORE" ] ||
		fail "saopanel:formal-latest changed: before='$FORMAL_BEFORE' after='$FORMAL_AFTER'"
	ok "saopanel:formal-latest unchanged ($FORMAL_AFTER)"
fi
if [ "$KEEP" = "1" ]; then
	info "KEEP=1: temp tree kept at $BUILD"
else
	rm -rf "$BUILD"
	ok "temp tree $BUILD removed; no process or file from this run remains"
fi
trap - EXIT INT TERM

printf '\nP8-6 direct overview summary\n'
printf '  live overview: PASS (A session -> B /api/nodes -> B status/counts, not A roster)\n'
printf '  boundary:      PASS (only sp_session GET; no auth/CSRF/approval/forward leak; no write)\n'
printf '  negatives:     PASS (not direct 409, separate DB 503, redirect 502, timeout 504)\n'
printf '\nP8-6 direct overview E2E PASSED (node=%s, shared-db=%s)\n' "$NODE" "${DB#$ROOT/}"
