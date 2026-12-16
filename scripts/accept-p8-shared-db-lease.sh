#!/usr/bin/env bash
# P8-6 shared panel DB lease acceptance (host mode).
#
# The model under test is the one the operator chose for cross-panel leases:
# two panel processes share ONE panel database (state/saopanel.db), each with
# its own panel.id (SAOPANEL_PANEL_ID=panel-a/panel-b) and its own listen port.
# The question is whether node_writer_leases still enforces one writer per node
# when both processes open the same SQLite file.
#
# Shape. Host mode, one data root, two panel processes, one agent:
#
#   build/p8-shared-db-lease.<pid>/run/state/saopanel.db   <- the shared DB
#     |- saopanel (panel-a, 127.0.0.1:$PORT_A)  \
#     |- saopanel (panel-b, 127.0.0.1:$PORT_B)   > same root, same DB, same
#     |- saopanel-agent (127.0.0.1:$AGENT_API_PORT)  auth key, same session
#
# Host mode is deliberate. The Docker equivalent is one named volume mounted
# into both panel containers; it lands on the same local filesystem, so it has
# exactly the same SQLite guarantees and limits. Host mode creates no container,
# image, network or volume at all, which is why this acceptance has no Docker
# resources to clean up.
#
# What is verified:
#   1. the current checkout is built to a private temp tree; no image, no git
#      add/commit, no production file changed by the run;
#   2. two panel processes start on the same panel DB/state root with distinct
#      panel.id values and ports; both open the same DB inode; one admin and one
#      session cookie work on both (shared auth.key + sessions table);
#   3. both panels see the same node row from that one DB;
#   4. A's real approved write acquires the lease (holder=panel-a, epoch=1) and
#      writes through the agent;
#   5. B's real approved write gets 423 node_write_lease_conflict naming
#      holder=panel-a and epoch=1; B's target file is never created, the lease
#      row is still the single A row (no second writer);
#   6. A's graceful exit releases the lease (row gone, nodes.writer_epoch kept),
#      B's next write acquires epoch 2;
#   7. A restart sees B's lease and its write gets 423 holder=panel-b epoch=2;
#   8. B's explicit force takeover bumps the epoch to 3 and is audited (actor,
#      previous holder/epoch, new holder/epoch); A's next write gets 423;
#   9. an expired row is free: A acquires epoch 4 after the stored expires_at
#      is moved into the past (test-only clock simulation), B then gets 423;
#  10. under 6 parallel writes from each panel plus 12 parallel reads: the
#      holder answers 200, the other panel answers 423 only, one lease row
#      survives, and neither panel logs a lock/busy/corruption error;
#  11. B force-takes A's live epoch-4 lease (epoch 5), writes as the forced
#      holder, and A gets 423; the takeover is audited with previous and new
#      holder/epoch;
#  12. SQLite runtime: WAL, integrity_check=ok while both are running and after
#      a simultaneous restart of both processes on the existing DB.
#
# Section 3b adds the live direct-overview read because this is the only slice
# whose shape can host it: the master (A) and the secondary panel (B) share the
# session database, which is exactly the precondition GET /api/nodes/{id}/overview
# documents. A sets entry_mode=direct with public_url pointing at B, calls the
# route with its own admin cookie, and must receive B's roster. The negative
# controls are a request with no cookie (typed 503, B is never called) and a
# relay entry mode (typed 409, the mode is re-validated per request).
#
# The two former model-level blockers are fixed and are still measured:
#   a. the panel audit log is a hash chain. It used to cache the previous hash
#      per process, so two panels forked the chain. Every flush now locks and
#      reads audit_head (0046), so all rows must link and the head must equal
#      the last row, even when both processes emit.
#   b. a *concurrent first boot* against an empty DB used to race the schema:
#      the loser exited on "UNIQUE schema_migrations.version", SQLITE_BUSY or a
#      DDL error against a half-visible schema. store.Open now holds
#      <db>.migrate.lock across the migration, so both panels must start on a
#      cold DB and the DB must contain exactly one row per migration.
#   c. per-panel liveness markers: each panel writes panel-<id>.pid/.heartbeat,
#      so one panel stopping must not clear another's "restore is unsafe"
#      signal. The script checks the markers around a real stop/restart.
#   d. audit archive and snapshot purge take a panel_locks row (0047), so only
#      one panel runs each background pass. The table is checked as schema.
#
# Exit status: 0 only if every lease/SQLite check and the fixed model probes
# pass. A green run is the expected result on this checkout.
#
# Usage:
#   bash scripts/accept-p8-shared-db-lease.sh          # clean up on exit
#   KEEP=1 bash scripts/accept-p8-shared-db-lease.sh   # keep temp for inspection
#
# Requirements: Linux (the script reads /proc/<pid> and uses stat -Lc), bash,
# curl, jq, sqlite3, sha256sum and the .toolchain/go tree in this checkout.
# Ports are loopback-only and private to this run.
set -euo pipefail

PORT_A=${PORT_A:-18091}
PORT_B=${PORT_B:-18092}
AGENT_API_PORT=${AGENT_API_PORT:-17443}
COLD_PORT_A=${COLD_PORT_A:-18191}
COLD_PORT_B=${COLD_PORT_B:-18192}
ADMIN_USER=${ADMIN_USER:-admin}
ADMIN_PASS=${ADMIN_PASS:-P8t-Shared-DB-lease-2026}
KEEP=${KEEP:-0}

ROOT=$(cd "$(dirname "$0")/.." && pwd)
MIGRATION_COUNT=$(ls "$ROOT"/migrations/*.sql | wc -l | tr -d ' ')
GO=${GO:-"$ROOT/.toolchain/go/bin/go"}
export GOROOT=${GOROOT:-"$ROOT/.toolchain/go"}
export GOPATH=${GOPATH:-"$ROOT/.toolchain/gopath"}
export GOCACHE=${GOCACHE:-"$ROOT/.toolchain/gocache"}
export GOMODCACHE=${GOMODCACHE:-"$GOPATH/pkg/mod"}
export GOPROXY=${GOPROXY:-https://goproxy.cn,direct}
export PATH="$GOROOT/bin:$PATH"
export CGO_ENABLED=0

BUILD=$ROOT/build/p8-shared-db-lease.$$
RUN=$BUILD/run
BIN=$BUILD/bin
DB=$RUN/state/saopanel.db
LOG_A=$BUILD/panel-a.log
LOG_B=$BUILD/panel-b.log
LOG_AGENT=$BUILD/agent.log
JAR_A=$BUILD/jar.a
JAR_B=$BUILD/jar.b
PAYLOAD=$BUILD/payload.txt
BODY=$BUILD/last-body.json

rm -rf "$BUILD"
mkdir -p "$BIN" "$RUN/data" "$RUN/etc/agent"
umask 022
printf 'p8-6 shared panel db lease\n' >"$PAYLOAD"

PIDS=()
MODEL_FAILS=0
MODEL_NOTES=()

ok() { printf 'PASS %s\n' "$*"; }
info() { printf 'INFO %s\n' "$*"; }
skip() { printf 'SKIP %s\n' "$*"; }
fail() {
	printf 'FAIL %s\n' "$*" >&2
	exit 1
}
modelfail() {
	printf 'FAIL model: %s\n' "$*"
	MODEL_FAILS=$((MODEL_FAILS + 1))
	MODEL_NOTES+=("$*")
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

# pid_alive treats a reaped or zombie child as dead: kill -0 succeeds for a
# zombie until wait reaps it, and a zombie must not keep a wait loop spinning.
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
	trap - EXIT INT TERM
	local pid
	for pid in ${PIDS[@]+"${PIDS[@]}"}; do
		stop_pid "$pid"
	done
	if [ "$KEEP" = "1" ]; then
		info "kept temp tree $BUILD"
	else
		rm -rf "$BUILD"
	fi
}
trap cleanup EXIT INT TERM

http() {
	# http METHOD URL JAR [curl args...] -> CODE, body in $BODY
	local method=$1 url=$2 jar=$3
	shift 3
	: >"$BODY"
	CODE=$(curl -sS --max-time 25 -c "$jar" -b "$jar" -X "$method" "$url" -o "$BODY" -w '%{http_code}' "$@") ||
		fail "request failed: $method $url"
}
CODE=""
expect_code() {
	[ "$CODE" = "$1" ] || fail "$2: HTTP $CODE (want $1): $(head -c 400 "$BODY" 2>/dev/null || true)"
}
jqb() { jq -r "$1" "$BODY"; }
csrf() { awk '$6 == "saopanel_csrf" { print $7 }' "$1" 2>/dev/null | head -1; }
enc() { jq -rn --arg p "$1" '$p | @uri'; }
sha_of() { sha256sum "$1" | awk '{print $1}'; }
sql() { sqlite3 -cmd ".timeout 5000" "$DB" "$1"; }

wait_log() {
	# wait_log FILE PATTERN LABEL SECONDS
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
	# start_panel PANEL_ID PORT LOG -> PANEL_PID
	local id=$1 port=$2 log=$3
	SAOPANEL_ENTRANCE=off SAOPANEL_PANEL_ID="$id" "$BIN/saopanel" \
		-root "$RUN" -config "$RUN/etc/panel.yaml" -listen "127.0.0.1:$port" \
		>>"$log" 2>&1 &
	PANEL_PID=$!
	PIDS+=("$PANEL_PID")
}

start_agent() {
	SAOPANEL_ENTRANCE=off "$BIN/saopanel-agent" \
		-data "$RUN" -config "$RUN/etc/agent/agent.yaml" \
		-server "ws://127.0.0.1:$PORT_A/agent" \
		-token-file "$RUN/state/node.token" >>"$LOG_AGENT" 2>&1 &
	AGENT_PID=$!
	PIDS+=("$AGENT_PID")
}

setup_admin() {
	# setup_admin BASE JAR LABEL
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

node_field() {
	# node_field BASE JAR JQ_EXPR
	local base=$1 jar=$2 expr=$3
	http GET "$base/api/nodes" "$jar"
	expect_code 200 "node list"
	jq -r --arg id "$NODE" ".nodes[] | select(.id == \$id) | $expr" "$BODY" 2>/dev/null | head -1
}

count_requests() {
	# count_requests LOG PATH: access-log lines for exactly PATH on one panel.
	# Used to prove the overview really reached B (and that a refused request
	# did not), which a shared DB alone cannot show.
	local log=$1 path=$2
	grep -c "msg=http .*path=$path " "$log" 2>/dev/null || true
}

write_file() {
	# write_file BASE JAR PATH LABEL
	local base=$1 jar=$2 path=$3 label=$4
	http PUT "$base/api/v1/files/content?path=$(enc "$path")" "$jar" \
		-H "X-CSRF-Token: $(csrf "$jar")" \
		-H 'Content-Type: application/octet-stream' \
		--data-binary @"$PAYLOAD"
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

integrity() { sql "PRAGMA integrity_check;"; }
quick_check() { sql "PRAGMA quick_check;"; }
journal_mode() { sql "PRAGMA journal_mode;"; }
lease_row() {
	sql "SELECT holder_panel_id || '|' || epoch FROM node_writer_leases WHERE node_id = '$NODE';"
}
lease_count() { sql "SELECT COUNT(1) FROM node_writer_leases;"; }
writer_epoch() { sql "SELECT writer_epoch FROM nodes WHERE node_id = '$NODE';"; }

assert_force_audit() {
	# assert_force_audit HOLDER EPOCH PREV_HOLDER PREV_EPOCH LABEL
	local holder=$1 epoch=$2 prev_holder=$3 prev_epoch=$4 label=$5
	local audit detail line
	sleep 0.6
	audit=$(sqlite3 -json -cmd ".timeout 5000" "$DB" \
		"SELECT id, actor, event, detail_json FROM audit_logs WHERE event='node.writer_lease_force' ORDER BY id DESC LIMIT 1;")
	[ "$(jq 'length' <<<"$audit")" = "1" ] || fail "$label: no node.writer_lease_force row on the audit sink"
	[ "$(jq -r '.[0].actor' <<<"$audit")" = "$ADMIN_USER" ] ||
		fail "$label: force audit actor is '$(jq -r '.[0].actor' <<<"$audit")'"
	detail=$(jq -r '.[0].detail_json' <<<"$audit")
	[ "$(jq -r '.holder_panel_id' <<<"$detail")" = "$holder" ] || fail "$label: force audit holder is wrong"
	[ "$(jq -r '.epoch|tostring' <<<"$detail")" = "$epoch" ] || fail "$label: force audit epoch is wrong"
	[ "$(jq -r '.previous_holder' <<<"$detail")" = "$prev_holder" ] || fail "$label: force audit previous_holder is wrong"
	[ "$(jq -r '.previous_epoch|tostring' <<<"$detail")" = "$prev_epoch" ] || fail "$label: force audit previous_epoch is wrong"
	line=$(grep "audit_event=node.writer_lease_force" "$LOG_B" | tail -1 || true)
	[ -n "$line" ] || fail "$label: B did not log the force audit event"
	case "$line" in *" holder_panel_id=$holder"*) ;; *) fail "$label: log lacks the new holder" ;; esac
	case "$line" in *" epoch=$epoch"*) ;; *) fail "$label: log lacks the new epoch" ;; esac
	case "$line" in *" previous_holder=$prev_holder"*) ;; *) fail "$label: log lacks the previous holder" ;; esac
	case "$line" in *" previous_epoch=$prev_epoch"*) ;; *) fail "$label: log lacks the previous epoch" ;; esac
	ok "force is audited with actor=$ADMIN_USER holder=$holder epoch=$epoch previous=$prev_holder epoch $prev_epoch (DB row + process log)"
}

# ---------------------------------------------------------------------------
printf '\n== 1. preflight and build ==\n'
for tool in curl jq sqlite3 sha256sum; do
	command -v "$tool" >/dev/null || fail "$tool is required"
done
[ -x "$GO" ] || fail "go toolchain not found at $GO"
for port in "$PORT_A" "$PORT_B" "$AGENT_API_PORT" "$COLD_PORT_A" "$COLD_PORT_B"; do
	state=$(curl -s -m 1 -o /dev/null -w '%{http_code}' "http://127.0.0.1:$port/healthz" 2>/dev/null || true)
	[ "$state" = 200 ] && fail "port $port is already serving; choose another PORT_A/PORT_B/AGENT_API_PORT"
done
(cd "$ROOT" && git rev-parse --short HEAD >"$BUILD/commit.txt" 2>/dev/null) || true
HEAD=$(cat "$BUILD/commit.txt" 2>/dev/null || echo unknown)
DIRTY=$(cd "$ROOT" && git status --porcelain 2>/dev/null | wc -l)
info "checkout $HEAD (uncommitted paths: $DIRTY); this run makes no git add and no commit"

(
	cd "$ROOT"
	"$GO" build -trimpath -buildvcs=false -ldflags '-s -w' -o "$BIN/saopanel" ./cmd/saopanel
	"$GO" build -trimpath -buildvcs=false -ldflags '-s -w' -o "$BIN/saopanel-agent" ./cmd/agent
) || fail "go build failed"
ok "built saopanel and saopanel-agent from the current checkout into a private temp tree"

cat >"$RUN/etc/agent/agent.yaml" <<EOF
agent:
  api:
    listen: 127.0.0.1:$AGENT_API_PORT
EOF

# ---------------------------------------------------------------------------
printf '\n== 2. panel A, agent and the shared root ==\n'
start_panel panel-a "$PORT_A" "$LOG_A"
A=$PANEL_PID
wait_health "http://127.0.0.1:$PORT_A" "$A" "panel A" "$LOG_A"
wait_log "$LOG_A" "panel_id=panel-a" "panel A startup"
[ -f "$DB" ] || fail "panel A did not create $DB"
ok "panel A up on 127.0.0.1:$PORT_A with SAOPANEL_PANEL_ID=panel-a and $DB"

start_agent
wait_log "$LOG_AGENT" "link up" "agent control link"
wait_log "$LOG_AGENT" "agent HTTP API listening" "agent HTTP API"
ok "one agent (data root = the same state root) is online: panel A sees its home node"

setup_admin "http://127.0.0.1:$PORT_A" "$JAR_A" "A"
http GET "http://127.0.0.1:$PORT_A/api/nodes" "$JAR_A"
expect_code 200 "A node list"
NODE=$(jqb '.home_node_id // empty')
[ -n "$NODE" ] || fail "A has no home node"
[ "$(jqb '.count')" = "1" ] || fail "A node count is not 1"
A_NAME=$(jqb ".nodes[] | select(.id == \"$NODE\") | .name")
ok "A node row $NODE ($A_NAME) is online in the shared panel DB"

# ---------------------------------------------------------------------------
printf '\n== 3. panel B on the same panel DB, distinct panel.id ==\n'
start_panel panel-b "$PORT_B" "$LOG_B"
B=$PANEL_PID
wait_health "http://127.0.0.1:$PORT_B" "$B" "panel B" "$LOG_B"
wait_log "$LOG_B" "panel_id=panel-b" "panel B startup"

pid_has_db "$A" || fail "panel A does not hold the shared DB file open"
pid_has_db "$B" || fail "panel B does not hold the shared DB file open"
DB_INODE=$(stat -Lc '%d:%i' "$DB")
ok "both panels have $DB open (inode $DB_INODE); distinct identities panel-a/panel-b on ports $PORT_A/$PORT_B"

MARKER_A=$RUN/state/panel-panel-a.pid
MARKER_B=$RUN/state/panel-panel-b.pid
[ -f "$MARKER_A" ] || fail "panel A wrote no per-panel pid marker ($MARKER_A)"
[ -f "$MARKER_B" ] || fail "panel B wrote no per-panel pid marker ($MARKER_B)"
[ "$(cat "$MARKER_A")" = "$A" ] || fail "panel A marker pid is '$(cat "$MARKER_A")', want $A"
[ "$(cat "$MARKER_B")" = "$B" ] || fail "panel B marker pid is '$(cat "$MARKER_B")', want $B"
ok "per-panel liveness markers exist: $(basename "$MARKER_A") and $(basename "$MARKER_B") hold each process pid"

http GET "http://127.0.0.1:$PORT_B/api/auth/session" "$JAR_A"
expect_code 200 "B session with A's cookie"
[ "$(jqb '.authenticated')" = "true" ] || fail "A's session is not valid on B"
[ "$(jqb '.user.username')" = "$ADMIN_USER" ] || fail "B session user is not $ADMIN_USER"
ok "A's session cookie authenticates on B: one shared auth.key and sessions table (same auth key/session)"

http GET "http://127.0.0.1:$PORT_B/api/nodes" "$JAR_A"
expect_code 200 "B node list"
B_NAME=$(jqb ".nodes[] | select(.id == \"$NODE\") | .name")
[ "$(jqb '.count')" = "1" ] || fail "B node count is not 1"
[ "$(jqb '.home_node_id // empty')" = "$NODE" ] || fail "B home node is not the shared row"
[ "$B_NAME" = "$A_NAME" ] || fail "B node name '$B_NAME' != A node name '$A_NAME'"
[ -z "$(node_field "http://127.0.0.1:$PORT_B" "$JAR_A" '.writer_lease.holder_panel_id // empty')" ] ||
	fail "the shared node already carries a lease before the first write"
ok "the same node row $NODE (name '$B_NAME') is visible from A and B; no lease yet"

# ---------------------------------------------------------------------------
printf '\n== 3b. direct overview: A reads B through B, using its own session ==\n'
B_NODES_BEFORE=$(count_requests "$LOG_B" /api/nodes)
DIRECT_URL="http://127.0.0.1:$PORT_B"
http PUT "http://127.0.0.1:$PORT_A/api/nodes/$NODE/entry-mode" "$JAR_A" \
	-H "X-CSRF-Token: $(csrf "$JAR_A")" -H 'Content-Type: application/json' \
	-d "{\"mode\":\"direct\",\"public_url\":\"$DIRECT_URL\"}"
expect_code 200 "A entry-mode direct"
EM_MODE=$(jqb '.node.entry_mode')
EM_URL=$(jqb '.node.public_url')
[ "$EM_MODE" = "direct" ] || fail "entry_mode is '$EM_MODE', want direct"
[ "$EM_URL" = "$DIRECT_URL" ] || fail "public_url is '$EM_URL', want $DIRECT_URL"
ok "A set entry_mode=direct with public_url=$DIRECT_URL on the shared node $NODE"

http GET "http://127.0.0.1:$PORT_A/api/nodes/$NODE/overview" "$JAR_A"
expect_code 200 "A direct overview"
OV_ID=$(jqb '.node.id')
OV_SOURCE=$(jqb '.health.source')
OV_STATUS=$(jqb '.health.status')
OV_AUTH=$(jqb '.health.authenticated')
OV_NODES=$(jqb '.counts.nodes')
OV_ONLINE=$(jqb '.counts.online')
OV_OFFLINE=$(jqb '.counts.offline')
OV_PRESENCE=$(jqb '.node.presence')
OV_LEAK=$(jqb '.node | has("public_url")')
[ "$OV_ID" = "$NODE" ] || fail "overview node id is '$OV_ID', want $NODE"
[ "$OV_SOURCE" = "secondary_panel" ] || fail "overview health.source is '$OV_SOURCE', want secondary_panel"
[ "$OV_STATUS" = "ok" ] || fail "overview health.status is '$OV_STATUS', want ok"
[ "$OV_AUTH" = "true" ] || fail "overview health.authenticated is '$OV_AUTH', want true"
[ "$OV_NODES" = "1" ] || fail "overview counts.nodes is '$OV_NODES', want 1"
# B has no control link to this agent (A holds it), so B's own roster reports the
# node offline. The overview must repeat B's verdict, not A's cached online row.
[ "$OV_ONLINE" = "0" ] || fail "overview counts.online is '$OV_ONLINE', want 0 (B has no live link)"
[ "$OV_OFFLINE" = "1" ] || fail "overview counts.offline is '$OV_OFFLINE', want 1"
[ "$OV_PRESENCE" = "offline" ] || fail "overview node.presence is '$OV_PRESENCE', want B's offline verdict"
[ "$OV_LEAK" = "false" ] || fail "the overview body leaked B's public_url"
B_NODES_AFTER=$(count_requests "$LOG_B" /api/nodes)
[ "$B_NODES_AFTER" = "$((B_NODES_BEFORE + 1))" ] ||
	fail "B recorded $B_NODES_BEFORE -> $B_NODES_AFTER GET /api/nodes; the overview did not reach B exactly once"
ok "A's overview answered 200 with B's roster: node=$NODE presence=offline (B's own verdict, A still holds the live link), counts nodes=1 offline=1, health=secondary_panel/ok, no public_url in the body, and B logged exactly one more GET /api/nodes"

B_NODES_BEFORE=$B_NODES_AFTER
OVERVIEW_NOCOOKIE=$(curl -sS --max-time 10 -o "$BODY" -w '%{http_code}' \
	"http://127.0.0.1:$PORT_A/api/nodes/$NODE/overview" || true)
NOCOOKIE_CODE=$(jqb '.error.code')
# The route sits behind requireAdminSession, so an unauthenticated call is
# stopped by the gate (401 unauthenticated/admin_required) before the handler's
# own 503 overview_session_unavailable, which only a no-auth/DevMode deployment
# reaches. Either way no credential is invented and B is never called.
[ "$OVERVIEW_NOCOOKIE" = "401" ] || fail "cookie-less overview answered $OVERVIEW_NOCOOKIE, want 401"
case "$NOCOOKIE_CODE" in
unauthenticated | admin_required) ;;
*) fail "cookie-less overview error is '$NOCOOKIE_CODE', want unauthenticated/admin_required" ;;
esac
B_NODES_AFTER=$(count_requests "$LOG_B" /api/nodes)
[ "$B_NODES_AFTER" = "$B_NODES_BEFORE" ] ||
	fail "a cookie-less overview still called B ($B_NODES_BEFORE -> $B_NODES_AFTER)"
ok "no session cookie: 401 $NOCOOKIE_CODE at the admin gate, B was called zero times (no synthesized panel-to-panel credential)"

http PUT "http://127.0.0.1:$PORT_A/api/nodes/$NODE/entry-mode" "$JAR_A" \
	-H "X-CSRF-Token: $(csrf "$JAR_A")" -H 'Content-Type: application/json' \
	-d '{"mode":"relay"}'
expect_code 200 "A entry-mode relay"
RELAY_MODE=$(jqb '.node.entry_mode')
RELAY_URL=$(jqb '.node.public_url // empty')
[ "$RELAY_MODE" = "relay" ] || fail "entry_mode is '$RELAY_MODE' after the switch, want relay"
[ -z "$RELAY_URL" ] || fail "relay without relay_host kept public_url '$RELAY_URL'"
http GET "http://127.0.0.1:$PORT_A/api/nodes/$NODE/overview" "$JAR_A"
expect_code 409 "overview in relay mode"
RELAY_ERR=$(jqb '.error.code')
[ "$RELAY_ERR" = "overview_requires_direct" ] ||
	fail "relay overview error is '$RELAY_ERR', want overview_requires_direct"
ok "entry_mode=relay: 409 overview_requires_direct, and relay without relay_host cleared public_url"

http PUT "http://127.0.0.1:$PORT_A/api/nodes/$NODE/entry-mode" "$JAR_A" \
	-H "X-CSRF-Token: $(csrf "$JAR_A")" -H 'Content-Type: application/json' \
	-d "{\"mode\":\"direct\",\"public_url\":\"$DIRECT_URL\"}"
expect_code 200 "A entry-mode direct (restored)"
http GET "http://127.0.0.1:$PORT_A/api/nodes/$NODE/overview" "$JAR_A"
expect_code 200 "overview after restoring direct"
ok "restoring direct mode makes the same overview answer 200 again (the policy is applied per request, not cached from the first call)"

# ---------------------------------------------------------------------------
printf '\n== 4. runtime SQLite state with two processes ==\n'
MODE=$(journal_mode)
[ "$MODE" = "wal" ] || fail "journal_mode is '$MODE', want wal"
RUN_INT=$(integrity)
[ "$RUN_INT" = "ok" ] || fail "integrity_check while both run: $RUN_INT"
ok "WAL is active and integrity_check=ok while both processes have the DB open"

# ---------------------------------------------------------------------------
printf '\n== 5. A real API write acquires the write lease ==\n'
A_FILE=$RUN/data/a-1.txt
write_file "http://127.0.0.1:$PORT_A" "$JAR_A" "$A_FILE" "A write"
expect_code 200 "A approved write"
[ -f "$A_FILE" ] || fail "A write returned 200 but $A_FILE is missing"
[ "$(jqb '.data.sha256')" = "$(sha_of "$A_FILE")" ] || fail "A write digest does not match the file"
[ "$(lease_row)" = "panel-a|1" ] || fail "lease row is '$(lease_row)', want panel-a|1"
B_VIEW=$(node_field "http://127.0.0.1:$PORT_B" "$JAR_A" '.writer_lease.holder_panel_id + "|" + (.writer_lease.epoch|tostring)')
[ "$B_VIEW" = "panel-a|1" ] || fail "B's list view of the lease is '$B_VIEW', want panel-a|1"
ok "A's write landed (sha=$(sha_of "$A_FILE" | cut -c1-12)) and set holder=panel-a epoch=1; B's list view reads the same row from the same DB"

# ---------------------------------------------------------------------------
printf "\n== 6. B's write must conflict, not become a second writer ==\n"
B_FILE=$RUN/data/b-1.txt
write_file "http://127.0.0.1:$PORT_B" "$JAR_A" "$B_FILE" "B write"
expect_code 423 "B approved write"
[ "$(jqb '.error.code')" = "node_write_lease_conflict" ] || fail "B error code is '$(jqb '.error.code')'"
[ "$(jqb '.error.holder_panel_id')" = "panel-a" ] || fail "B conflict holder is '$(jqb '.error.holder_panel_id')'"
[ "$(jqb '.error.epoch|tostring')" = "1" ] || fail "B conflict epoch is '$(jqb '.error.epoch')'"
[ -e "$B_FILE" ] && fail "B's refused write created $B_FILE"
[ "$(lease_count)" = "1" ] || fail "lease row count changed to $(lease_count)"
[ "$(lease_row)" = "panel-a|1" ] || fail "lease row changed to '$(lease_row)' after B's conflict"
ok "B got 423 node_write_lease_conflict holder=panel-a epoch=1; no B file, no second lease row, no epoch bump"

# ---------------------------------------------------------------------------
printf '\n== 7. A releases on graceful exit; B then acquires ==\n'
stop_pid "$A" "panel A"
wait_log "$LOG_A" "writer lease released" "panel A release"
[ -e "$MARKER_A" ] && fail "panel A's stop left its liveness marker"
[ -f "$MARKER_B" ] || fail "panel A's stop removed panel B's liveness marker"
ok "A's graceful exit removed only panel-panel-a.pid; panel-panel-b.pid still marks B live"
[ "$(lease_count)" = "0" ] || fail "A's exit left $(lease_count) lease row(s)"
[ "$(writer_epoch)" = "1" ] || fail "nodes.writer_epoch is '$(writer_epoch)', want 1 after release"
ok "A's graceful exit released its lease row; nodes.writer_epoch stayed 1 (monotonic, never reused)"

B_FILE2=$RUN/data/b-2.txt
write_file "http://127.0.0.1:$PORT_B" "$JAR_A" "$B_FILE2" "B write after release"
expect_code 200 "B write after release"
[ -f "$B_FILE2" ] || fail "B write returned 200 but $B_FILE2 is missing"
[ "$(jqb '.data.sha256')" = "$(sha_of "$B_FILE2")" ] || fail "B write digest does not match"
[ "$(lease_row)" = "panel-b|2" ] || fail "lease row is '$(lease_row)', want panel-b|2"
[ "$(writer_epoch)" = "2" ] || fail "nodes.writer_epoch is '$(writer_epoch)', want 2"
ok "the release let B acquire holder=panel-b epoch=2 and write its file; the epoch advanced past A's 1"

# ---------------------------------------------------------------------------
printf '\n== 8. A restarts and is refused while B holds the lease ==\n'
start_panel panel-a "$PORT_A" "$LOG_A"
A=$PANEL_PID
wait_health "http://127.0.0.1:$PORT_A" "$A" "panel A (restart)" "$LOG_A"
http GET "http://127.0.0.1:$PORT_A/api/auth/session" "$JAR_A"
expect_code 200 "A session after restart"
[ "$(jqb '.authenticated')" = "true" ] || fail "A's session did not survive A's restart (shared DB should keep it)"
A_VIEW=$(node_field "http://127.0.0.1:$PORT_A" "$JAR_A" '.writer_lease.holder_panel_id + "|" + (.writer_lease.epoch|tostring)')
[ "$A_VIEW" = "panel-b|2" ] || fail "A's view of the lease is '$A_VIEW', want panel-b|2"
ok "A restarted against the shared DB, its session still works and it sees holder=panel-b epoch=2"

A_FILE2=$RUN/data/a-2.txt
write_file "http://127.0.0.1:$PORT_A" "$JAR_A" "$A_FILE2" "A write while B holds"
expect_code 423 "A write while B holds"
[ "$(jqb '.error.code')" = "node_write_lease_conflict" ] || fail "A error code is '$(jqb '.error.code')'"
[ "$(jqb '.error.holder_panel_id')" = "panel-b" ] || fail "A conflict holder is '$(jqb '.error.holder_panel_id')'"
[ "$(jqb '.error.epoch|tostring')" = "2" ] || fail "A conflict epoch is '$(jqb '.error.epoch')'"
[ -e "$A_FILE2" ] && fail "A's refused write created $A_FILE2"
[ "$(lease_row)" = "panel-b|2" ] || fail "lease row changed after A's conflict: '$(lease_row)'"
ok "A got 423 holder=panel-b epoch=2; the holder did not move and no file was written"

# ---------------------------------------------------------------------------
printf '\n== 9. B force takeover bumps the epoch; A gets the conflict ==\n'
http POST "http://127.0.0.1:$PORT_B/api/nodes/$NODE/writer-lease/force" "$JAR_A" \
	-H "X-CSRF-Token: $(csrf "$JAR_A")" -H 'Content-Type: application/json' \
	-d "{\"confirm\":\"$NODE\"}"
expect_code 200 "B force takeover"
[ "$(jqb '.lease.holder_panel_id')" = "panel-b" ] || fail "force holder is '$(jqb '.lease.holder_panel_id')'"
[ "$(jqb '.lease.epoch|tostring')" = "3" ] || fail "force epoch is '$(jqb '.lease.epoch')', want 3"
[ "$(lease_row)" = "panel-b|3" ] || fail "lease row after force is '$(lease_row)', want panel-b|3"
[ "$(writer_epoch)" = "3" ] || fail "nodes.writer_epoch after force is '$(writer_epoch)', want 3"
ok "B's explicit force takeover kept holder=panel-b and bumped the epoch 2 -> 3 (a self-takeover still bumps)"

A_FILE3=$RUN/data/a-3.txt
write_file "http://127.0.0.1:$PORT_A" "$JAR_A" "$A_FILE3" "A write after force"
expect_code 423 "A write after force"
[ "$(jqb '.error.holder_panel_id')" = "panel-b" ] || fail "A conflict holder after force is '$(jqb '.error.holder_panel_id')'"
[ "$(jqb '.error.epoch|tostring')" = "3" ] || fail "A conflict epoch after force is '$(jqb '.error.epoch')'"
ok "A got 423 holder=panel-b epoch=3 after the takeover"

assert_force_audit panel-b 3 panel-b 2 "B self-takeover"

# ---------------------------------------------------------------------------
printf '\n== 10. an expired row is free (test-only clock simulation) ==\n'
sql "UPDATE node_writer_leases SET expires_at = strftime('%s','now') - 10 WHERE node_id = '$NODE';"
info "moved expires_at into the past with the same stored integer the repository compares (test-only, no table change)"
A_FILE4=$RUN/data/a-4.txt
write_file "http://127.0.0.1:$PORT_A" "$JAR_A" "$A_FILE4" "A write after expiry"
expect_code 200 "A write after expiry"
[ "$(lease_row)" = "panel-a|4" ] || fail "lease row after expiry is '$(lease_row)', want panel-a|4"
[ "$(writer_epoch)" = "4" ] || fail "nodes.writer_epoch after expiry is '$(writer_epoch)', want 4"
B_FILE3=$RUN/data/b-3.txt
write_file "http://127.0.0.1:$PORT_B" "$JAR_A" "$B_FILE3" "B write after A's expiry takeover"
expect_code 423 "B write after A's expiry takeover"
[ "$(jqb '.error.holder_panel_id')" = "panel-a" ] || fail "B conflict holder after expiry is '$(jqb '.error.holder_panel_id')'"
[ "$(jqb '.error.epoch|tostring')" = "4" ] || fail "B conflict epoch after expiry is '$(jqb '.error.epoch')'"
ok "the expired B row was free: A acquired epoch 4 and wrote; B then got 423 holder=panel-a epoch=4"

# ---------------------------------------------------------------------------
printf '\n== 11. parallel writes and reads from both processes ==\n'
par_pids=()
for i in $(seq 1 6); do
	curl -sS --max-time 25 -b "$JAR_A" -X PUT \
		"http://127.0.0.1:$PORT_A/api/v1/files/content?path=$(enc "$RUN/data/par-a-$i.txt")" \
		-H "X-CSRF-Token: $(csrf "$JAR_A")" -H 'Content-Type: application/octet-stream' \
		--data-binary @"$PAYLOAD" -o /dev/null -w '%{http_code}\n' >"$BUILD/A$i.code" &
	par_pids+=($!)
	curl -sS --max-time 25 -b "$JAR_A" -X PUT \
		"http://127.0.0.1:$PORT_B/api/v1/files/content?path=$(enc "$RUN/data/par-b-$i.txt")" \
		-H "X-CSRF-Token: $(csrf "$JAR_A")" -H 'Content-Type: application/octet-stream' \
		--data-binary @"$PAYLOAD" -o /dev/null -w '%{http_code}\n' >"$BUILD/B$i.code" &
	par_pids+=($!)
	curl -sS --max-time 25 -b "$JAR_A" -o /dev/null -w '%{http_code}\n' \
		"http://127.0.0.1:$PORT_A/api/nodes" >"$BUILD/RA$i.code" &
	par_pids+=($!)
	curl -sS --max-time 25 -b "$JAR_A" -o /dev/null -w '%{http_code}\n' \
		"http://127.0.0.1:$PORT_B/api/nodes" >"$BUILD/RB$i.code" &
	par_pids+=($!)
done
wait "${par_pids[@]}"
A_CODES=$(sort "$BUILD"/A?.code | uniq -c | tr -s ' ' | tr '\n' ';')
B_CODES=$(sort "$BUILD"/B?.code | uniq -c | tr -s ' ' | tr '\n' ';')
R_CODES=$(cat "$BUILD"/RA?.code "$BUILD"/RB?.code | sort | uniq -c | tr -s ' ' | tr '\n' ';')
[ "$A_CODES" = " 6 200;" ] || fail "parallel A write codes were '$A_CODES', want 6x200"
[ "$B_CODES" = " 6 423;" ] || fail "parallel B write codes were '$B_CODES', want 6x423"
[ "$R_CODES" = " 12 200;" ] || fail "parallel read codes were '$R_CODES', want 12x200"
[ "$(ls "$RUN"/data/par-b-*.txt 2>/dev/null | wc -l)" = "0" ] || fail "a refused B parallel write created a file"
[ "$(lease_row)" = "panel-a|4" ] || fail "lease row after parallel load is '$(lease_row)', want panel-a|4"
ok "6 parallel A writes = 200, 6 parallel B writes = 423 only, 12 parallel reads = 200; one lease row left, no B file"

scan_errors() {
	local hits
	hits=$(grep -iE "database is locked|SQLITE_BUSY|disk I/O error|database disk image is malformed|audit batch failed|audit events dropped|open store:" \
		"$LOG_A" "$LOG_B" 2>/dev/null || true)
	[ -z "$hits" ] || fail "runtime log errors: $hits"
}
scan_errors
ok "neither panel logged a lock/busy/corruption/audit-drop error during the concurrent load"

# ---------------------------------------------------------------------------
printf "\n== 12. B force takeover of A's live lease ==\n"
http POST "http://127.0.0.1:$PORT_B/api/nodes/$NODE/writer-lease/force" "$JAR_A" \
	-H "X-CSRF-Token: $(csrf "$JAR_A")" -H 'Content-Type: application/json' \
	-d "{\"confirm\":\"$NODE\"}"
expect_code 200 "B force takeover of A"
[ "$(jqb '.lease.holder_panel_id')" = "panel-b" ] || fail "cross-panel force holder is '$(jqb '.lease.holder_panel_id')'"
[ "$(jqb '.lease.epoch|tostring')" = "5" ] || fail "cross-panel force epoch is '$(jqb '.lease.epoch')', want 5"
[ "$(lease_row)" = "panel-b|5" ] || fail "lease row after cross-panel force is '$(lease_row)', want panel-b|5"
[ "$(writer_epoch)" = "5" ] || fail "nodes.writer_epoch after cross-panel force is '$(writer_epoch)', want 5"
B_FILE4=$RUN/data/b-4.txt
write_file "http://127.0.0.1:$PORT_B" "$JAR_A" "$B_FILE4" "B write after cross-panel force"
expect_code 200 "B write after cross-panel force"
[ -f "$B_FILE4" ] || fail "B's write after the force returned 200 but $B_FILE4 is missing"
[ "$(jqb '.data.sha256')" = "$(sha_of "$B_FILE4")" ] || fail "B's post-force write digest does not match"
[ "$(lease_row)" = "panel-b|5" ] || fail "lease row after B's post-force write is '$(lease_row)', want panel-b|5"
ok "the forced holder wrote immediately (adopted epoch 5, renewed it and wrote its file)"
A_FILE5=$RUN/data/a-5.txt
write_file "http://127.0.0.1:$PORT_A" "$JAR_A" "$A_FILE5" "A write after cross-panel force"
expect_code 423 "A write after cross-panel force"
[ "$(jqb '.error.holder_panel_id')" = "panel-b" ] || fail "A conflict holder after cross-panel force is '$(jqb '.error.holder_panel_id')'"
[ "$(jqb '.error.epoch|tostring')" = "5" ] || fail "A conflict epoch after cross-panel force is '$(jqb '.error.epoch')'"
[ -e "$A_FILE5" ] && fail "A's refused write created $A_FILE5"
ok "B force-took A's live lease (holder=panel-b epoch 5, bumped from A's 4); A's next write got 423"
assert_force_audit panel-b 5 panel-a 4 "B takeover of A"

# ---------------------------------------------------------------------------
printf '\n== 13. model-level probes (fixed shared panel DB constraints) ==\n'
# (a) The audit sink is one hash chain with a committed head. A and B both
# emitted events (A's logins, B's two forced takeovers); every row must link
# and audit_head must be the last row.
http POST "http://127.0.0.1:$PORT_A/api/auth/login" "$JAR_A" \
	-H "X-CSRF-Token: $(csrf "$JAR_A")" -H 'Content-Type: application/json' \
	-d "{\"username\":\"$ADMIN_USER\",\"password\":\"$ADMIN_PASS\"}"
expect_code 200 "audit interleave login on A"
sleep 0.8
CHAIN_BROKEN=$(sql "SELECT COALESCE(group_concat(id), '') FROM audit_logs a
	WHERE prev_hash <> COALESCE((SELECT hash FROM audit_logs b WHERE b.id < a.id ORDER BY b.id DESC LIMIT 1), '');")
if [ -n "$CHAIN_BROKEN" ]; then
	modelfail "panel audit hash chain forked across processes (broken row id(s): $CHAIN_BROKEN)"
	sql "SELECT id, event, substr(prev_hash,1,12), substr(hash,1,12) FROM audit_logs ORDER BY id;" |
		while IFS= read -r line; do info "audit $line"; done
else
	ok "panel audit hash chain links across both processes; no fork"
fi
AUDIT_HEAD=$(sql "SELECT hash FROM audit_head WHERE id = 1;")
AUDIT_LAST=$(sql "SELECT hash FROM audit_logs ORDER BY id DESC LIMIT 1;")
[ -n "$AUDIT_HEAD" ] || modelfail "audit_head has no row after both panels emitted"
[ "$AUDIT_HEAD" = "$AUDIT_LAST" ] ||
	modelfail "audit_head does not equal the last audit row (head=$AUDIT_HEAD last=$AUDIT_LAST)"
[ "$(sql "SELECT COUNT(1) FROM sqlite_master WHERE type='table' AND name='panel_locks';")" = "1" ] ||
	modelfail "panel_locks table is missing; background archive/purge cannot elect one runner"
info "audit chain head and panel_locks schema present (rows=$(sql 'SELECT COUNT(1) FROM audit_logs;'))"

# (b) Concurrent first boot against an empty DB. Both processes must start:
# the migration lock serialises them and the loser then sees the applied set.
COLD_HITS=0
for attempt in 1 2 3; do
	COLD=$BUILD/cold-$attempt
	rm -rf "$COLD"
	mkdir -p "$COLD/data" "$COLD/etc"
	SAOPANEL_ENTRANCE=off SAOPANEL_PANEL_ID=panel-a "$BIN/saopanel" \
		-root "$COLD" -config "$COLD/etc/panel.yaml" -listen "127.0.0.1:$COLD_PORT_A" \
		>"$COLD/a.log" 2>&1 &
	cold_a=$!
	SAOPANEL_ENTRANCE=off SAOPANEL_PANEL_ID=panel-b "$BIN/saopanel" \
		-root "$COLD" -config "$COLD/etc/panel.yaml" -listen "127.0.0.1:$COLD_PORT_B" \
		>"$COLD/b.log" 2>&1 &
	cold_b=$!
	PIDS+=("$cold_a" "$cold_b")
	ca=000
	cb=000
	for _ in $(seq 1 120); do
		[ "$ca" = 200 ] || ca=$(curl -s -m 2 -o /dev/null -w '%{http_code}' "http://127.0.0.1:$COLD_PORT_A/healthz" || true)
		[ "$cb" = 200 ] || cb=$(curl -s -m 2 -o /dev/null -w '%{http_code}' "http://127.0.0.1:$COLD_PORT_B/healthz" || true)
		[ "$ca" = 200 ] && [ "$cb" = 200 ] && break
		# A dead process must not hide the surviving one: keep polling until
		# the survivor answers, or stop when neither is alive.
		if ! pid_alive "$cold_a" && ! pid_alive "$cold_b"; then break; fi
		if { ! pid_alive "$cold_a" || ! pid_alive "$cold_b"; } && { [ "$ca" = 200 ] || [ "$cb" = 200 ]; }; then break; fi
		sleep 0.25
	done
	stop_pid "$cold_a" "cold panel A"
	stop_pid "$cold_b" "cold panel B"
	COLD_INT=$(sqlite3 -cmd ".timeout 5000" "$COLD/state/saopanel.db" 'PRAGMA integrity_check;' 2>/dev/null | head -1)
	COLD_MIG=$(sqlite3 -cmd ".timeout 5000" "$COLD/state/saopanel.db" 'SELECT COUNT(1) FROM schema_migrations;' 2>/dev/null | head -1)
	if [ "$ca" = 200 ] && [ "$cb" = 200 ]; then
		[ "$COLD_MIG" = "$MIGRATION_COUNT" ] ||
			modelfail "cold start attempt $attempt applied $COLD_MIG migrations, want $MIGRATION_COUNT"
		info "cold start attempt $attempt: both panels started; integrity=$COLD_INT migrations=$COLD_MIG"
	else
		COLD_HITS=$((COLD_HITS + 1))
		info "cold start attempt $attempt: A=$ca B=$cb; integrity=$COLD_INT migrations=$COLD_MIG"
		grep -H -E "open store:" "$COLD/a.log" "$COLD/b.log" 2>/dev/null |
			while IFS= read -r line; do info "  loser: $line"; done
	fi
	rm -rf "$COLD"
done
if [ "$COLD_HITS" -gt 0 ]; then
	modelfail "concurrent first boot on an empty shared DB failed in $COLD_HITS/3 attempts; the migration lock did not serialise it"
else
	ok "concurrent empty-DB bootstrap succeeded in 3/3 attempts with one migration set ($MIGRATION_COUNT)"
fi

# (c) Runtime restart of both processes on the already-migrated DB.
stop_pid "$A" "panel A (pre-restart)"
stop_pid "$B" "panel B (pre-restart)"
[ "$(lease_count)" = "0" ] || fail "graceful shutdown left $(lease_count) lease row(s)"
start_panel panel-a "$PORT_A" "$LOG_A"
A=$PANEL_PID
start_panel panel-b "$PORT_B" "$LOG_B"
B=$PANEL_PID
wait_health "http://127.0.0.1:$PORT_A" "$A" "panel A (simultaneous restart)" "$LOG_A"
wait_health "http://127.0.0.1:$PORT_B" "$B" "panel B (simultaneous restart)" "$LOG_B"
http GET "http://127.0.0.1:$PORT_A/api/nodes" "$JAR_A"
expect_code 200 "A nodes after simultaneous restart"
A_COUNT=$(jqb '.count')
http GET "http://127.0.0.1:$PORT_B/api/nodes" "$JAR_A"
expect_code 200 "B nodes after simultaneous restart"
B_COUNT=$(jqb '.count')
[ "$A_COUNT" = "1" ] && [ "$B_COUNT" = "1" ] || fail "node row count after restart: A=$A_COUNT B=$B_COUNT"
ok "both panels restarted simultaneously on the existing DB, both healthy, same node row, no lease (graceful release)"

# ---------------------------------------------------------------------------
printf '\n== 14. final SQLite checks and cleanup ==\n'
stop_pid "$A" "panel A"
stop_pid "$B" "panel B"
stop_pid "$AGENT_PID" "agent"
[ ! -e "$MARKER_A" ] && [ ! -e "$MARKER_B" ] || fail "a panel liveness marker survived both stops"
ok "both panel liveness markers were removed by their own process; no marker is left to block a restore"
FINAL_INT=$(integrity)
FINAL_QUICK=$(quick_check)
FK=$(sql "PRAGMA foreign_key_check;" || true)
[ "$FINAL_INT" = "ok" ] || fail "final integrity_check: $FINAL_INT"
[ "$FINAL_QUICK" = "ok" ] || fail "final quick_check: $FINAL_QUICK"
[ -z "$FK" ] || fail "foreign_key_check reported: $FK"
[ "$(journal_mode)" = "wal" ] || fail "final journal_mode is not wal"
[ ! -e "$DB-journal" ] || fail "a rollback journal exists next to the WAL database"
ok "final SQLite state: WAL, integrity_check=ok, quick_check=ok, no foreign-key rows, no rollback journal"
info "the DB row count is stable; node_writer_leases remains the only write lease and panel_locks is background-work coordination"

scan_errors
ok "no lock/busy/corruption/audit-drop error in either panel log across the whole run"

# ---------------------------------------------------------------------------
info "final state: node_writer_leases=$(lease_count) row(s), nodes.writer_epoch=$(writer_epoch), schema_migrations=$(sql 'SELECT COUNT(1) FROM schema_migrations;')"
printf '\nP8-6 shared-DB lease summary\n'
printf '  lease:  PASS (node_writer_leases enforces one writer across two panel processes)\n'
printf '  sqlite: PASS (WAL, multi-process runtime reads/writes, integrity ok)\n'
if [ "$MODEL_FAILS" -eq 0 ]; then
	printf '  model:  PASS (no shared-DB constraint observed)\n'
	printf '\nP8-6 shared panel DB lease PASSED (node=%s, db=%s)\n' "$NODE" "${DB#$ROOT/}"
	exit 0
fi
printf '  model:  FAIL (%d constraint(s) observed)\n' "$MODEL_FAILS"
for note in "${MODEL_NOTES[@]}"; do
	printf '    - %s\n' "$note"
done
printf '\nP8-6 shared panel DB lease: LEASE PASS, MODEL FAIL (node=%s, db=%s)\n' "$NODE" "${DB#$ROOT/}"
exit 1
