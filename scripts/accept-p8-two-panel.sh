#!/usr/bin/env bash
# P8-6 two-panel E2E: panel A (master) and panel B (secondary) on one private
# Docker network, each with its own volume, panel identity and built-in agent.
# This is the Host-based Relay-Panel slice of P8-6: A proxies a browser request
# whose Host is relay-b.test to B's own origin (http://panel-b:8080), and the
# control-anchor / writer-lease rules run against a real second panel.
#
# Shape. Two containers on an --internal bridge network; no published ports and
# no host networking. A is the master with its own agent (home node A). B is a
# complete panel with its own volume, users, panel.id and built-in agent (home
# node B); it is not a read-only replica of A. A's node table gets a row for
# B's agent id, configured as the Relay-Panel:
#
#   entry_mode=relay, public_url=http://panel-b:8080, relay_host=relay-b.test
#
# The row is a deliberate import, not an enrollment: A never holds B's node
# credential and B's agent never connects to A. That is the topology the goal
# asks to document: when B owns B's agent, A's Relay-Panel entry is browser
# HTTP only and does not tunnel B's agent.
#
# What is verified:
#   1. the current checkout is built into a temporary image over the stale
#      dev-review base; the base image and the absent formal image are
#      untouched;
#   2. A and B boot on an internal network with distinct panel ids, volumes and
#      agent ids; each panel's home agent is online;
#   3. A gets a node row for B's agent id and accepts entry_mode=relay,
#      public_url=http://panel-b:8080, relay_host=relay-b.test;
#   4. a request to A with Host: relay-b.test returns B's SPA root byte for
#      byte, keeps B's /assets root paths and Set-Cookie attributes, and adds no
#      /relay/{id} prefix; B's session/nodes API through the relay is B's own;
#   5. an unknown Host is served by A's own routes, and B's request log does not
#      grow;
#   6. the retired /relay/{id} path is still a 404, not a proxy;
#   7. direct access to http://panel-b:8080 works without A;
#   8. A's approved write acquires A's writer lease; B's direct approved write
#      acquires B's lease in B's own database;
#   9. a foreign panel recorded on B's node makes A's control-anchor answer 423
#      with holder/epoch, A's explicit force takeover moves the lease to
#      panel-a with a new epoch, and the retried control-anchor persists
#      control_panel_id=panel-b and returns restart_required:true;
#  10. the desired panel survives an A restart; A does not restart or rebind
#      B's agent and still reports B offline/no agent session;
#  11. A has no B credential, no B tunnel and no B agent session; B's agent is
#      connected to B only, and A's BFF call for B answers 503 instead of
#      crossing the relay;
#  12. cleanup removes both panels, the client, network, volumes, image and
#      temp tree, leaving the pre-existing Docker resources unchanged.
#
# Limits that are reported rather than hidden:
#   - the two panels own independent SQLite databases. A writer lease is a row
#     in one panel's database, so a *live* cross-panel lease conflict between
#     two independent panels is not representable. The conflict/force cases use
#     nodehub.Registry.ForceWriterLease (the same call the force route uses) to
#     record panel-b as the foreign holder on B's node, then exercise A's real
#     HTTP control-anchor/force routes. The script prints INFO for the seeded
#     step and the evidence doc states the gap.
#   - A's node B row is an import of B's agent identity, not an enrollment:
#     B's agent is owned by B, and A never receives an nct_ for it.
#
# The temp tree lives under build/ (gitignored) rather than /tmp: the Docker
# daemon resolves bind-mount sources in its own namespace.
#
# Usage:
#   bash scripts/accept-p8-two-panel.sh            # clean up on exit
#   KEEP=1 bash scripts/accept-p8-two-panel.sh     # keep for inspection
#
# Requirements: docker, jq, sha256sum, tar and the .toolchain/go tree in this
# checkout. Names/ports are private to the network; nothing is published.
set -euo pipefail

NET=${NET:-p8t-two-net}
PANEL_A=${PANEL_A:-p8t-two-panel-a}
PANEL_B=${PANEL_B:-p8t-two-panel-b}
CLIENT=${CLIENT:-p8t-two-client}
VOL_A=${VOL_A:-p8t-two-panel-a-root}
VOL_B=${VOL_B:-p8t-two-panel-b-root}
IMAGE=${IMAGE:-saopanel:p8t-two-panel}
BASE_IMAGE=${BASE_IMAGE:-saopanel:dev-review}
FORMAL_IMAGE=${FORMAL_IMAGE:-saopanel:formal-latest}
PANEL_A_ID=${PANEL_A_ID:-panel-a}
PANEL_B_ID=${PANEL_B_ID:-panel-b}
ADMIN_USER=${ADMIN_USER:-admin}
ADMIN_PASS=${ADMIN_PASS:-P8t-Two-Panel-pass-2026}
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

TMP=$ROOT/build/p8t-two-panel.$$
rm -rf "$TMP"
mkdir -p "$TMP/build" "$TMP/helper" "$TMP/seed" "$TMP/logs" \
	"$TMP/jars" "$TMP/resp" "$TMP/bodies"
# BuildKit writes its activity marker under DOCKER_CONFIG; keep that writable
# even when the caller runs with a read-only HOME.
export DOCKER_CONFIG=${DOCKER_CONFIG:-"$TMP/docker-config"}
mkdir -p "$DOCKER_CONFIG"
umask 022
BASE_A=http://panel-a:8080
BASE_B=http://panel-b:8080
LABEL_A=$PANEL_A_ID
LABEL_B=$PANEL_B_ID
BOOTS_A=0
BOOTS_B=0
CODE=""

ok() { printf 'PASS %s\n' "$*"; }
info() { printf 'INFO %s\n' "$*"; }
skip() { printf 'SKIP %s\n' "$*"; }
die() {
	printf 'FAIL %s\n' "$*" >&2
	exit 1
}

cleanup_accept() {
	docker rm -f "$PANEL_A" "$PANEL_B" "$CLIENT" >/dev/null 2>&1 || true
	docker network rm "$NET" >/dev/null 2>&1 || true
	docker volume rm "$VOL_A" "$VOL_B" >/dev/null 2>&1 || true
	docker rmi "$IMAGE" >/dev/null 2>&1 || true
	# The temporary image's layers are the only thing this run adds to the
	# daemon-wide build cache; drop them again so the run leaves no footprint.
	docker builder prune -f >/dev/null 2>&1 || true
}

cleanup() {
	local status=$?
	if [ "$status" -ne 0 ]; then
		printf '\n== failure diagnostics ==\n' >&2
		docker logs "$PANEL_A" 2>&1 | tail -60 >&2 || true
		docker logs "$PANEL_B" 2>&1 | tail -60 >&2 || true
	fi
	if [ "$KEEP" = "1" ]; then
		printf 'KEEP containers=%s,%s,%s volumes=%s,%s network=%s image=%s tmp=%s\n' \
			"$PANEL_A" "$PANEL_B" "$CLIENT" "$VOL_A" "$VOL_B" "$NET" "$IMAGE" "$TMP" >&2
	else
		cleanup_accept
		rm -rf "$TMP"
	fi
	return "$status"
}
trap cleanup EXIT

# ---------------------------------------------------------------------------
# HTTP client helper. The private network is reachable only from a container,
# and the stale base image has no curl/jq, so every request runs through this
# static Go shim. It is a curl substitute: status on stdout, body/headers in
# files under /work (the mounted temp tree), and a tiny JSON cookie jar. The
# relay Host is an explicit -host and redirects are recorded, never followed,
# because the test needs to see the secondary panel's own Location.
client_source() {
	cat >"$TMP/helper/main.go" <<'HELPER'
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"
)

type headers []string

func (h *headers) String() string     { return strings.Join(*h, ",") }
func (h *headers) Set(v string) error { *h = append(*h, v); return nil }

func main() {
	rawURL := flag.String("url", "", "absolute http(s) URL")
	method := flag.String("method", "GET", "HTTP method")
	host := flag.String("host", "", "override the Host header")
	jarPath := flag.String("jar", "", "cookie jar file (JSON name->value)")
	outPath := flag.String("out", "", "write the response body here")
	hdrPath := flag.String("headers-out", "", "write the status line and response headers here")
	body := flag.String("body", "", "request body")
	bodyFile := flag.String("body-file", "", "request body from this file")
	timeout := flag.Duration("timeout", 20*time.Second, "request timeout")
	var hs headers
	flag.Var(&hs, "header", "extra request header 'Key: Value' (repeatable)")
	flag.Parse()
	if *rawURL == "" {
		fail("usage: p8http -url URL [-method M] [-host H] [-jar FILE] [-out FILE] [-headers-out FILE] [-body TEXT] [-body-file FILE] [-header 'K: V']")
	}

	jar := map[string]string{}
	if *jarPath != "" {
		if data, err := os.ReadFile(*jarPath); err == nil {
			if err := json.Unmarshal(data, &jar); err != nil {
				fail("parse cookie jar: " + err.Error())
			}
		} else if !os.IsNotExist(err) {
			fail("read cookie jar: " + err.Error())
		}
	}

	var rdr io.Reader
	if *bodyFile != "" {
		f, err := os.Open(*bodyFile)
		if err != nil {
			fail("open body file: " + err.Error())
		}
		defer f.Close()
		rdr = f
	} else if *body != "" {
		rdr = strings.NewReader(*body)
	}
	req, err := http.NewRequest(*method, *rawURL, rdr)
	if err != nil {
		fail("new request: " + err.Error())
	}
	if *host != "" {
		req.Host = *host
	}
	for _, h := range hs {
		i := strings.IndexByte(h, ':')
		if i <= 0 {
			fail("bad -header (want 'Key: Value'): " + h)
		}
		req.Header.Add(strings.TrimSpace(h[:i]), strings.TrimSpace(h[i+1:]))
	}
	if len(jar) > 0 {
		names := make([]string, 0, len(jar))
		for k := range jar {
			names = append(names, k)
		}
		sort.Strings(names)
		parts := make([]string, 0, len(names))
		for _, k := range names {
			parts = append(parts, k+"="+jar[k])
		}
		req.Header.Set("Cookie", strings.Join(parts, "; "))
	}

	client := &http.Client{
		Timeout:   *timeout,
		Transport: &http.Transport{Proxy: nil},
		// Record a redirect instead of following it: the relay must not rewrite
		// Location, so the test needs to see the 3xx itself.
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		fail("request: " + err.Error())
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		fail("read body: " + err.Error())
	}
	if *outPath != "" {
		if err := os.WriteFile(*outPath, data, 0o600); err != nil {
			fail("write body: " + err.Error())
		}
	}
	if *hdrPath != "" {
		var sb strings.Builder
		fmt.Fprintf(&sb, "status: %d\n", resp.StatusCode)
		keys := make([]string, 0, len(resp.Header))
		for k := range resp.Header {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			for _, v := range resp.Header.Values(k) {
				fmt.Fprintf(&sb, "%s: %s\n", k, v)
			}
		}
		if err := os.WriteFile(*hdrPath, []byte(sb.String()), 0o600); err != nil {
			fail("write headers: " + err.Error())
		}
	}
	if *jarPath != "" {
		for _, c := range resp.Cookies() {
			if c.MaxAge < 0 {
				delete(jar, c.Name)
				continue
			}
			jar[c.Name] = c.Value
		}
		data, err := json.Marshal(jar)
		if err != nil {
			fail("encode cookie jar: " + err.Error())
		}
		if err := os.WriteFile(*jarPath, data, 0o600); err != nil {
			fail("write cookie jar: " + err.Error())
		}
	}
	fmt.Println(resp.StatusCode)
}

func fail(msg string) {
	fmt.Fprintln(os.Stderr, "p8http:", msg)
	os.Exit(1)
}
HELPER
}

# The lease seed helper is generated under build/ and never shipped. It uses the
# same nodehub.Registry.ForceWriterLease call the admin force route uses, so the
# row is written by production validation rather than hand-written SQL. It is
# test-only and exists because two independent panels have independent
# databases: the evidence doc states that a live cross-panel lease conflict is
# not representable in this topology.
seed_source() {
	cat >"$TMP/seed/main.go" <<'SEED'
package main

import (
	"context"
	"encoding/json"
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
	holder := flag.String("holder", "", "panel id to record as the lease holder")
	ttl := flag.Duration("ttl", 90*time.Second, "lease ttl")
	flag.Parse()
	if *dbPath == "" || *nodeID == "" || *holder == "" {
		fail("usage: p8twoseed -db <path> -node <id> -holder <panel-id> [-ttl 90s]")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db, err := store.Open(ctx, *dbPath)
	if err != nil {
		fail("open panel database: " + err.Error())
	}
	defer db.Close()
	reg := nodehub.NewRegistry(nodehub.RegistryOptions{DB: db})
	lease, err := reg.ForceWriterLease(ctx, *nodeID, *holder, *ttl, "p8-two-panel-acceptance-seed")
	if err != nil {
		fail("seed writer lease: " + err.Error())
	}
	emit(map[string]any{
		"node_id":         lease.NodeID,
		"holder_panel_id": lease.HolderPanelID,
		"epoch":           lease.Epoch,
		"expires_at":      lease.ExpiresAt.UTC().Format(time.RFC3339),
	})
}

func emit(v any) {
	enc := json.NewEncoder(os.Stdout)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		fail("encode: " + err.Error())
	}
}

func fail(msg string) {
	fmt.Fprintln(os.Stderr, "p8twoseed:", msg)
	os.Exit(1)
}
SEED
}

chttp() { docker exec "$CLIENT" /work/build/p8http "$@"; }

# call NAME METHOD URL JAR [--host H] [--body B] [--body-file F] [--header 'K: V']
# Runs one request through the client helper. The jar and outputs live in the
# mounted temp tree; CODE is the response status.
call() {
	local name=$1 method=$2 url=$3 jar=$4
	shift 4
	local host="" body="" body_file=""
	local -a hdrs=() args=()
	while [ "$#" -gt 0 ]; do
		case "$1" in
		--host) host=$2; shift 2 ;;
		--body) body=$2; shift 2 ;;
		--body-file) body_file=$2; shift 2 ;;
		--header) hdrs+=(-header "$2"); shift 2 ;;
		*) die "call $name: unknown argument $1" ;;
		esac
	done
	args=(-url "$url" -method "$method" -jar "/work/jars/$jar.json" \
		-out "/work/resp/$name.body" -headers-out "/work/resp/$name.hdr")
	[ -n "$host" ] && args+=(-host "$host")
	[ -n "$body" ] && args+=(-body "$body")
	[ -n "$body_file" ] && args+=(-body-file "$body_file")
	args+=("${hdrs[@]}")
	if ! chttp "${args[@]}" >"$TMP/status.tmp" 2>"$TMP/status.err"; then
		if [ "${ALLOW_FAIL:-0}" = "1" ]; then
			CODE=000
			[ "${QUIET:-0}" = "1" ] || info "$name -> 000 ($method $url; connection failed)"
			return 0
		fi
		cat "$TMP/status.err" >&2
		die "request $name failed ($method $url)"
	fi
	CODE=$(cat "$TMP/status.tmp")
	[ "${QUIET:-0}" = "1" ] || info "$name -> $CODE ($method $url${host:+ Host: $host})"
}

csrf_of() {
	jq -r '.saopanel_csrf // empty' "$TMP/jars/$1.json" 2>/dev/null || true
}

body_of() { printf '%s' "$TMP/resp/$1.body"; }

expect_code() {
	# expect_code NAME WANT DESCRIPTION
	[ "$CODE" = "$2" ] || {
		printf 'body: %s\n' "$(cat "$(body_of "$1")" 2>/dev/null || true)" >&2
		die "$1 answered $CODE, want $2: $3"
	}
}

# ---------------------------------------------------------------------------
wait_health() {
	local base=$1
	QUIET=1
	ALLOW_FAIL=1
	for _ in $(seq 1 240); do
		call health GET "$base/healthz" health.probe
		if [ "$CODE" = "200" ]; then
			QUIET=0
			ALLOW_FAIL=0
			return 0
		fi
		if ! docker inspect -f '{{.State.Running}}' "$2" 2>/dev/null | grep -q true; then
			QUIET=0
			ALLOW_FAIL=0
			docker logs "$2" 2>&1 | tail -40 >&2 || true
			die "container $2 exited before /healthz"
		fi
		sleep 0.5
	done
	QUIET=0
	ALLOW_FAIL=0
	die "$2 never became healthy at $base/healthz"
}

ensure_admin() {
	# ensure_admin BASE JAR LABEL [HOST]
	local base=$1 jar=$2 label=$3 host=${4:-}
	rm -f "$TMP/jars/$jar.json"
	call "$label-session" GET "$base/api/auth/session" "$jar" --host "$host"
	expect_code "$label-session" 200 "session bootstrap"
	local setup
	setup=$(jq -r '.setup_required // false' "$(body_of "$label-session")")
	if [ "$setup" = "true" ]; then
		local csrf
		csrf=$(csrf_of "$jar")
		[ -n "$csrf" ] || die "$label: no CSRF cookie before setup"
		call "$label-setup" POST "$base/api/auth/setup" "$jar" --host "$host" \
			--header "X-CSRF-Token: $csrf" \
			--header 'Content-Type: application/json' \
			--body "{\"username\":\"$ADMIN_USER\",\"password\":\"$ADMIN_PASS\"}"
		expect_code "$label-setup" 200 "administrator setup"
		ok "$label administrator created via /api/auth/setup"
	fi
	local csrf
	csrf=$(csrf_of "$jar")
	[ -n "$csrf" ] || die "$label: no CSRF cookie before login"
	call "$label-login" POST "$base/api/auth/login" "$jar" --host "$host" \
		--header "X-CSRF-Token: $csrf" \
		--header 'Content-Type: application/json' \
		--body "{\"username\":\"$ADMIN_USER\",\"password\":\"$ADMIN_PASS\"}"
	case "$CODE" in
	200) info "$label login as $ADMIN_USER succeeded" ;;
	202) die "$label login requires a second factor; this acceptance cannot continue" ;;
	*) cat "$(body_of "$label-login")" >&2; die "$label login answered $CODE" ;;
	esac
	call "$label-session-auth" GET "$base/api/auth/session" "$jar" --host "$host"
	expect_code "$label-session-auth" 200 "authenticated session"
	jq -e '.authenticated == true' "$(body_of "$label-session-auth")" >/dev/null ||
		die "$label session is not authenticated after login"
}

home_id() {
	# home_id BASE JAR [HOST]
	# stdout is the id alone: the call's INFO line must not leak into $(...).
	local base=$1 jar=$2 host=${3:-}
	if [ -n "$host" ]; then
		QUIET=1 call "home-$jar" GET "$base/api/nodes" "$jar" --host "$host"
	else
		QUIET=1 call "home-$jar" GET "$base/api/nodes" "$jar"
	fi
	QUIET=0
	expect_code "home-$jar" 200 "node list"
	jq -r '.home_node_id // empty' "$(body_of "home-$jar")"
}

wait_node_online() {
	# wait_node_online BASE JAR NODE [HOST]
	local base=$1 jar=$2 node=$3 host=${4:-}
	local state=""
	QUIET=1
	for _ in $(seq 1 240); do
		call "wait-$jar" GET "$base/api/nodes" "$jar" --host "$host"
		state=$(jq -r --arg id "$node" '.nodes[] | select(.id == $id) | .status' \
			"$(body_of "wait-$jar")" 2>/dev/null | head -1 || true)
		if [ "$state" = "online" ]; then
			QUIET=0
			return 0
		fi
		sleep 0.5
	done
	QUIET=0
	die "node $node on $base never reached status online (last '$state')"
}

node_field() {
	# node_field JAR NODE JQ_EXPR [HOST]
	local jar=$1 node=$2 expr=$3 host=${4:-}
	call "node-$jar" GET "$BASE_A/api/nodes" "$jar" --host "$host"
	jq -r --arg id "$node" ".nodes[] | select(.id == \$id) | $expr" \
		"$(body_of "node-$jar")" 2>/dev/null | head -1 || true
}

snapshot_logs() {
	local name=$1 file=$2
	docker logs "$name" >"$TMP/logs/$file.log" 2>&1 || true
}

log_count() {
	# log_count CONTAINER PATTERN
	local count
	count=$(docker logs "$1" 2>&1 | grep -c -- "$2" 2>/dev/null || true)
	printf '%s' "${count:-0}"
}

start_panel_a() {
	docker rm -f "$PANEL_A" >/dev/null 2>&1 || true
	docker run -d --name "$PANEL_A" --network "$NET" --network-alias panel-a \
		-v "$VOL_A:/opt/saopanel" \
		-e SAOPANEL_LISTEN=:8080 \
		-e SAOPANEL_ENTRANCE=off \
		-e SAOPANEL_PANEL_ID="$PANEL_A_ID" \
		-e SAOPANEL_LOG_LEVEL=debug \
		"$IMAGE" >/dev/null || die "docker run of panel A failed"
	BOOTS_A=$((BOOTS_A + 1))
	wait_health "$BASE_A" "$PANEL_A"
	snapshot_logs "$PANEL_A" "a-boot$BOOTS_A"
	ensure_admin "$BASE_A" a "$LABEL_A"
}

start_panel_b() {
	docker rm -f "$PANEL_B" >/dev/null 2>&1 || true
	docker run -d --name "$PANEL_B" --network "$NET" --network-alias panel-b \
		-v "$VOL_B:/opt/saopanel" \
		-e SAOPANEL_LISTEN=:8080 \
		-e SAOPANEL_ENTRANCE=off \
		-e SAOPANEL_PANEL_ID="$PANEL_B_ID" \
		-e SAOPANEL_LOG_LEVEL=debug \
		"$IMAGE" >/dev/null || die "docker run of panel B failed"
	BOOTS_B=$((BOOTS_B + 1))
	wait_health "$BASE_B" "$PANEL_B"
	snapshot_logs "$PANEL_B" "b-boot$BOOTS_B"
	ensure_admin "$BASE_B" b "$LABEL_B"
}

# ---------------------------------------------------------------------------
# preflight removes leftovers from an interrupted run and records the baseline
# the final residue check compares against. It never deletes pre-existing
# user resources that do not carry this acceptance's names.
preflight() {
	for tool in docker jq sha256sum tar; do
		command -v "$tool" >/dev/null || die "$tool is required"
	done
	[ -x "$GO" ] || die "go toolchain not found at $GO"
	cleanup_accept
	docker ps -a --format '{{.Names}}' | sort >"$TMP/ps.before"
	docker volume ls -q | sort >"$TMP/volumes.before"
	docker network ls --format '{{.Name}}' | sort >"$TMP/networks.before"
	docker images --format '{{.Repository}}:{{.Tag}}' | sort >"$TMP/images.before"
	docker system df >"$TMP/df.before" 2>&1 || true
	BASE_ID_BEFORE=$(docker image inspect -f '{{.Id}}' "$BASE_IMAGE" 2>/dev/null || true)
	[ -n "$BASE_ID_BEFORE" ] || die "base image $BASE_IMAGE is missing"
	FORMAL_ID_BEFORE=$(docker image inspect -f '{{.Id}}' "$FORMAL_IMAGE" 2>/dev/null || true)
	if [ -z "$FORMAL_ID_BEFORE" ]; then
		info "formal image $FORMAL_IMAGE is absent; this run builds only a temporary current image"
	else
		info "formal image $FORMAL_IMAGE present at ${FORMAL_ID_BEFORE#sha256:}; it will not be modified"
	fi
}

printf '== 1. build the current checkout and a temporary image ==\n'
preflight
client_source
seed_source
(
	cd "$ROOT"
	"$GO" build -trimpath -buildvcs=false -ldflags '-s -w' -o "$TMP/build/saopanel" ./cmd/saopanel
	"$GO" build -trimpath -buildvcs=false -ldflags '-s -w' -o "$TMP/build/saopanel-agent" ./cmd/agent
	"$GO" build -trimpath -buildvcs=false -ldflags '-s -w' -o "$TMP/build/p8http" \
		"./build/p8t-two-panel.$$/helper"
	"$GO" build -trimpath -buildvcs=false -ldflags '-s -w' -o "$TMP/build/p8twoseed" \
		"./build/p8t-two-panel.$$/seed"
) || die "go build failed"
rm -rf "$TMP/helper" "$TMP/seed"
ok "built saopanel, saopanel-agent and the two generated helpers from the current checkout"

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
printf '\n== 2. private network, two panels, two agents ==\n'
docker network create --internal "$NET" >/dev/null || die "cannot create network $NET"
docker volume create "$VOL_A" >/dev/null
docker volume create "$VOL_B" >/dev/null
docker run -d --name "$CLIENT" --network "$NET" -v "$TMP:/work" \
	--entrypoint sleep "$IMAGE" 3600 >/dev/null || die "docker run of the client failed"
ok "internal network $NET created; client container attached; no ports published"

start_panel_b
B_ID=$(home_id "$BASE_B" b)
[ -n "$B_ID" ] || die "panel B has no home node"
start_panel_a
A_ID=$(home_id "$BASE_A" a)
[ -n "$A_ID" ] || die "panel A has no home node"
wait_node_online "$BASE_A" a "$A_ID"
wait_node_online "$BASE_B" b "$B_ID"
[ "$A_ID" != "$B_ID" ] || die "both panels report the same agent id ($A_ID)"
A_AGENT_ID=$(docker exec "$PANEL_A" cat /opt/saopanel/etc/agent/agent.id)
B_AGENT_ID=$(docker exec "$PANEL_B" cat /opt/saopanel/etc/agent/agent.id)
[ "$A_AGENT_ID" = "$A_ID" ] || die "A agent.id $A_AGENT_ID != home node $A_ID"
[ "$B_AGENT_ID" = "$B_ID" ] || die "B agent.id $B_AGENT_ID != home node $B_ID"
ok "panel A home node $A_ID and panel B home node $B_ID are distinct agents, each online in its own panel"
grep -q 'panel_id=panel-a' "$TMP/logs/a-boot1.log" ||
	die "panel A did not log panel_id=panel-a"
grep -q 'panel_id=panel-b' "$TMP/logs/b-boot1.log" ||
	die "panel B did not log panel_id=panel-b"
ok "each panel has its own lease identity: A=panel-a, B=panel-b"

# ---------------------------------------------------------------------------
printf '\n== 3. A node B row: Relay-Panel entry ==\n'
CSRF=$(csrf_of a)
call create-b POST "$BASE_A/api/nodes" a \
	--header "X-CSRF-Token: $CSRF" \
	--header 'Content-Type: application/json' \
	--body "{\"node_id\":\"$B_ID\",\"name\":\"panel-b\",\"hostname\":\"panel-b\"}"
expect_code create-b 201 "reserve the imported B row"
[ "$(jq -r '.node.id' "$(body_of create-b)")" = "$B_ID" ] ||
	die "created node id does not match B's agent id"
ok "A reserved node $B_ID for B's agent identity (201; import, no A-side enrollment)"

CSRF=$(csrf_of a)
call set-entry PUT "$BASE_A/api/nodes/$B_ID/entry-mode" a \
	--header "X-CSRF-Token: $CSRF" \
	--header 'Content-Type: application/json' \
	--body '{"mode":"relay","public_url":"http://panel-b:8080","relay_host":"relay-b.test"}'
expect_code set-entry 200 "configure Relay-Panel"
jq -e --arg id "$B_ID" '
	.node.id == $id and
	.node.entry_mode == "relay" and
	.node.public_url == "http://panel-b:8080" and
	.node.relay_host == "relay-b.test"' "$(body_of set-entry)" >/dev/null ||
	die "entry mode did not persist relay/public_url/relay_host: $(cat "$(body_of set-entry)")"
ok "node $B_ID: entry_mode=relay public_url=http://panel-b:8080 relay_host=relay-b.test"

# ---------------------------------------------------------------------------
printf '\n== 4. Relay-Panel: Host relay-b.test returns B, not A ==\n'
call relay-root GET "$BASE_A/" b-relay --host relay-b.test
expect_code relay-root 200 "relay root"
call direct-root GET "$BASE_B/" b
expect_code direct-root 200 "direct B root"
RELAY_SHA=$(sha256sum "$(body_of relay-root)" | awk '{print $1}')
DIRECT_SHA=$(sha256sum "$(body_of direct-root)" | awk '{print $1}')
[ "$RELAY_SHA" = "$DIRECT_SHA" ] ||
	die "relay root sha256 $RELAY_SHA != direct B root $DIRECT_SHA"
ok "A with Host: relay-b.test returns B's SPA root byte for byte (sha256=${RELAY_SHA:0:12})"
# Log in to B through the relay Host so the session/nodes checks below use a
# relay-origin cookie jar, not the direct-B jar.
ensure_admin "$BASE_A" b-relay "$LABEL_B-relay" relay-b.test
ASSET=$(grep -oE '(src|href)="/[^"]+"' "$(body_of direct-root)" | head -1)
[ -n "$ASSET" ] || die "B's SPA root has no absolute asset path"
case "$ASSET" in
*'"/assets/'*) ;;
*) die "B's SPA root asset is not an /assets root path: $ASSET" ;;
esac
if grep -q '/relay/' "$(body_of relay-root)"; then
	die "the relayed SPA root contains /relay/"
fi
if grep -q '/relay/' "$TMP/resp/relay-root.hdr"; then
	die "the relayed response headers contain /relay/"
fi
ok "SPA root paths stay absolute /assets paths; neither body nor headers carry a /relay/{id} prefix ($ASSET)"

# B's own session/nodes API through the relay must be B's, not A's. B has one
# node (its agent); A has two (its own and the imported B row).
call relay-session GET "$BASE_A/api/auth/session" b-relay --host relay-b.test
expect_code relay-session 200 "relay session"
jq -e '.authenticated == true and .setup_required == false' "$(body_of relay-session)" >/dev/null ||
	die "relay session is not B's authenticated session: $(cat "$(body_of relay-session)")"
call relay-nodes GET "$BASE_A/api/nodes" b-relay --host relay-b.test
expect_code relay-nodes 200 "relay node list"
RELAY_COUNT=$(jq -r '.count' "$(body_of relay-nodes)")
RELAY_HOME=$(jq -r '.home_node_id' "$(body_of relay-nodes)")
[ "$RELAY_COUNT" = "1" ] || die "relay node list count=$RELAY_COUNT, want B's single node"
[ "$RELAY_HOME" = "$B_ID" ] || die "relay home node=$RELAY_HOME, want $B_ID"
call direct-nodes GET "$BASE_B/api/nodes" b
expect_code direct-nodes 200 "direct B node list"
[ "$(jq -r '.count' "$(body_of direct-nodes)")" = "$RELAY_COUNT" ] ||
	die "relay and direct B node counts differ"
ok "relay /api/auth/session and /api/nodes are B's own origin (count=1, home=$B_ID), not A's two-node view"

# Set-Cookie is B's, unchanged by A: same names, Path=/, HttpOnly session, no
# Domain (host-only at the relay Host) and no Secure on this plain-http run.
if ! grep -i '^Set-Cookie:' "$TMP/resp/$LABEL_B-login.hdr" >"$TMP/cookies.b"; then
	die "direct B login response has no Set-Cookie"
fi
if ! grep -i '^Set-Cookie:' "$TMP/resp/$LABEL_B-relay-login.hdr" >"$TMP/cookies.relay"; then
	die "relayed B login response has no Set-Cookie"
fi
[ -s "$TMP/cookies.b" ] && [ -s "$TMP/cookies.relay" ] || die "missing Set-Cookie on a B login"
B_NAMES=$(sed -E 's/^Set-Cookie:[[:space:]]*([^=]+)=.*/\1/' "$TMP/cookies.b" | sort | tr '\n' ' ')
R_NAMES=$(sed -E 's/^Set-Cookie:[[:space:]]*([^=]+)=.*/\1/' "$TMP/cookies.relay" | sort | tr '\n' ' ')
[ "$B_NAMES" = "$R_NAMES" ] || die "relay Set-Cookie names '$R_NAMES' != direct B '$B_NAMES'"
grep -q 'Path=/' "$TMP/cookies.relay" || die "relay Set-Cookie lost Path=/"
grep -q 'sp_session=.*HttpOnly' "$TMP/cookies.relay" || die "relay session cookie is not HttpOnly"
grep -q 'saopanel_csrf=.*SameSite=Strict' "$TMP/cookies.relay" || die "relay CSRF cookie lost SameSite=Strict"
if grep -qiE ';[[:space:]]*Domain=' "$TMP/cookies.relay"; then
	die "relay Set-Cookie gained a Domain attribute"
fi
if grep -qiE ';[[:space:]]*Secure([;[:space:]]|$)' "$TMP/cookies.relay"; then
	die "plain-http relay Set-Cookie gained Secure"
fi
ok "B's Set-Cookie passes through the relay unchanged: names [$R_NAMES] Path=/, HttpOnly session, SameSite=Strict, no Domain/Secure"

# Unknown Host is A's own route. A's session sees both rows; B's log must not
# gain the request.
B_NODES_BEFORE=$(log_count "$PANEL_B" 'path=/api/nodes')
call unknown-host GET "$BASE_A/api/nodes" a --host unknown.test
expect_code unknown-host 200 "unknown Host falls through to A"
UNKNOWN_COUNT=$(jq -r '.count' "$(body_of unknown-host)")
[ "$UNKNOWN_COUNT" = "2" ] || die "unknown Host node count=$UNKNOWN_COUNT, want A's two rows"
B_NODES_AFTER=$(log_count "$PANEL_B" 'path=/api/nodes')
[ "$B_NODES_BEFORE" = "$B_NODES_AFTER" ] ||
	die "B served the unknown-Host request ($B_NODES_BEFORE -> $B_NODES_AFTER)"
ok "unknown Host is A's normal route (count=2, no proxy): B's /api/nodes log count did not move ($B_NODES_BEFORE)"

call retired GET "$BASE_A/relay/$B_ID/api/auth/session" a
expect_code retired 404 "retired path prefix"
[ "$(jq -r '.error.code // empty' "$(body_of retired)")" = "relay_path_proxy_removed" ] ||
	die "retired /relay path did not answer relay_path_proxy_removed"
ok "/relay/{id}/ remains retired: 404 relay_path_proxy_removed, no proxy to B"

# ---------------------------------------------------------------------------
printf '\n== 5. Direct B entry ==\n'
[ "$(sha256sum "$(body_of direct-root)" | awk '{print $1}')" = "$DIRECT_SHA" ] ||
	die "direct B root changed during the run"
[ "$(jq -r '.count' "$(body_of direct-nodes)")" = "1" ] ||
	die "direct B node list is not B's own view"
ok "http://panel-b:8080 answers directly with B's root and B's one-node API (no A in the path)"

# ---------------------------------------------------------------------------
printf '\n== 6. writer leases: A real, B real, cross-panel seeded ==\n'
printf 'p8t-two-panel A write\n' >"$TMP/bodies/a-write.txt"
CSRF=$(csrf_of a)
call a-write PUT "$BASE_A/api/v1/files/content?path=%2Fopt%2Fsaopanel%2Fdata%2Ftwo-panel-a.txt" a \
	--header "X-CSRF-Token: $CSRF" \
	--header 'Content-Type: application/octet-stream' \
	--body-file /work/bodies/a-write.txt
expect_code a-write 200 "approved write on A"
A_FILE_SHA=$(docker exec "$PANEL_A" sha256sum /opt/saopanel/data/two-panel-a.txt | awk '{print $1}')
[ "$(jq -r '.data.sha256' "$(body_of a-write)")" = "$A_FILE_SHA" ] ||
	die "A write digest does not match the node file"
call a-nodes-after-write GET "$BASE_A/api/nodes" a
A_LEASE_HOLDER=$(jq -r --arg id "$A_ID" '.nodes[] | select(.id == $id) | .writer_lease.holder_panel_id // empty' "$(body_of a-nodes-after-write)")
A_LEASE_EPOCH=$(jq -r --arg id "$A_ID" '.nodes[] | select(.id == $id) | .writer_lease.epoch // 0' "$(body_of a-nodes-after-write)")
[ "$A_LEASE_HOLDER" = "$PANEL_A_ID" ] || die "A lease holder '$A_LEASE_HOLDER', want $PANEL_A_ID"
[ "${A_LEASE_EPOCH:-0}" -ge 1 ] || die "A lease epoch '$A_LEASE_EPOCH'"
ok "A's approved write landed on node $A_ID (sha256=${A_FILE_SHA:0:12}) and acquired holder=$A_LEASE_HOLDER epoch=$A_LEASE_EPOCH"

printf 'p8t-two-panel B write\n' >"$TMP/bodies/b-write.txt"
CSRF=$(csrf_of b)
call b-write PUT "$BASE_B/api/v1/files/content?path=%2Fopt%2Fsaopanel%2Fdata%2Ftwo-panel-b.txt" b \
	--header "X-CSRF-Token: $CSRF" \
	--header 'Content-Type: application/octet-stream' \
	--body-file /work/bodies/b-write.txt
expect_code b-write 200 "approved write on B"
B_FILE_SHA=$(docker exec "$PANEL_B" sha256sum /opt/saopanel/data/two-panel-b.txt | awk '{print $1}')
[ "$(jq -r '.data.sha256' "$(body_of b-write)")" = "$B_FILE_SHA" ] ||
	die "B write digest does not match the node file"
call b-nodes-after-write GET "$BASE_B/api/nodes" b
B_LEASE_HOLDER=$(jq -r --arg id "$B_ID" '.nodes[] | select(.id == $id) | .writer_lease.holder_panel_id // empty' "$(body_of b-nodes-after-write)")
[ "$B_LEASE_HOLDER" = "$PANEL_B_ID" ] || die "B lease holder '$B_LEASE_HOLDER', want $PANEL_B_ID"
ok "B's direct approved write landed on node $B_ID and acquired holder=$B_LEASE_HOLDER in B's own database"

CSRF=$(csrf_of b)
call b-force POST "$BASE_B/api/nodes/$B_ID/writer-lease/force" b \
	--header "X-CSRF-Token: $CSRF" \
	--header 'Content-Type: application/json' \
	--body "{\"confirm\":\"$B_ID\"}"
expect_code b-force 200 "direct B force takeover"
B_FORCE_HOLDER=$(jq -r '.lease.holder_panel_id' "$(body_of b-force)")
B_FORCE_EPOCH=$(jq -r '.lease.epoch' "$(body_of b-force)")
[ "$B_FORCE_HOLDER" = "$PANEL_B_ID" ] || die "B force holder '$B_FORCE_HOLDER'"
[ "${B_FORCE_EPOCH:-0}" -ge 2 ] || die "B force epoch '$B_FORCE_EPOCH' did not advance"
ok "B's direct force route keeps the lease on $B_FORCE_HOLDER and bumps the epoch to $B_FORCE_EPOCH"

# A live cross-panel lease conflict cannot be produced by two independent panel
# databases: a lease is a row in one SQLite database. Record panel-b as the
# foreign holder of B's node in A's database through the production repository
# call, then exercise A's real HTTP routes. This is reported as seeded.
docker stop "$PANEL_A" >/dev/null || die "cannot stop panel A"
SEED_OUT=$(docker run --rm -v "$VOL_A:/vol" -v "$TMP/build:/helper:ro" \
	--entrypoint /helper/p8twoseed "$IMAGE" \
	-db /vol/state/saopanel.db -node "$B_ID" -holder "$PANEL_B_ID" -ttl 600s) ||
	die "p8twoseed failed"
SEED_EPOCH=$(printf '%s' "$SEED_OUT" | jq -r '.epoch')
SEED_HOLDER=$(printf '%s' "$SEED_OUT" | jq -r '.holder_panel_id')
[ "$SEED_HOLDER" = "$PANEL_B_ID" ] || die "seeded lease holder is '$SEED_HOLDER'"
[ "${SEED_EPOCH:-0}" -ge 1 ] || die "seeded lease epoch '$SEED_EPOCH'"
info "seeded foreign lease (test-only): node=$B_ID holder=$SEED_HOLDER epoch=$SEED_EPOCH (source: nodehub.Registry.ForceWriterLease)"
skip "live cross-panel writer-lease conflict is not representable with independent panel databases; the seeded holder exercises A's real control-anchor/force routes (see docs/evidence/P8-6-two-panel-e2e.md §4.1)"
start_panel_a
A_ID=$(home_id "$BASE_A" a)
wait_node_online "$BASE_A" a "$A_ID"
ok "panel A restarted and reads node $B_ID with the seeded foreign holder without losing its own home node"

call a-nodes-seeded GET "$BASE_A/api/nodes" a
SEED_SEEN=$(jq -r --arg id "$B_ID" '.nodes[] | select(.id == $id) | .writer_lease.holder_panel_id // empty' "$(body_of a-nodes-seeded)")
[ "$SEED_SEEN" = "$PANEL_B_ID" ] || die "A's node list does not show the foreign holder ('$SEED_SEEN')"

CSRF=$(csrf_of a)
call anchor-conflict PUT "$BASE_A/api/nodes/$B_ID/control-anchor" a \
	--header "X-CSRF-Token: $CSRF" \
	--header 'Content-Type: application/json' \
	--body "{\"panel_id\":\"$PANEL_B_ID\",\"confirm\":\"$B_ID\"}"
expect_code anchor-conflict 423 "control anchor while a foreign panel holds the lease"
[ "$(jq -r '.error.code // empty' "$(body_of anchor-conflict)")" = "node_write_lease_conflict" ] ||
	die "anchor conflict is not node_write_lease_conflict: $(cat "$(body_of anchor-conflict)")"
[ "$(jq -r '.error.holder_panel_id // empty' "$(body_of anchor-conflict)")" = "$PANEL_B_ID" ] ||
	die "anchor conflict does not name the holder"
CONFLICT_EPOCH=$(jq -r '.error.epoch // 0' "$(body_of anchor-conflict)")
[ "$CONFLICT_EPOCH" = "$SEED_EPOCH" ] ||
	die "anchor conflict epoch $CONFLICT_EPOCH != seeded $SEED_EPOCH"
ok "control-anchor answers 423 node_write_lease_conflict with holder=$PANEL_B_ID epoch=$CONFLICT_EPOCH (no fake handoff)"

CSRF=$(csrf_of a)
call force POST "$BASE_A/api/nodes/$B_ID/writer-lease/force" a \
	--header "X-CSRF-Token: $CSRF" \
	--header 'Content-Type: application/json' \
	--body "{\"confirm\":\"$B_ID\"}"
expect_code force 200 "explicit force takeover"
FORCE_HOLDER=$(jq -r '.lease.holder_panel_id' "$(body_of force)")
FORCE_EPOCH=$(jq -r '.lease.epoch' "$(body_of force)")
[ "$FORCE_HOLDER" = "$PANEL_A_ID" ] || die "force holder '$FORCE_HOLDER'"
[ "${FORCE_EPOCH:-0}" -gt "$SEED_EPOCH" ] ||
	die "force epoch $FORCE_EPOCH did not advance past seeded $SEED_EPOCH"
ok "A's explicit force takeover moved the lease to $FORCE_HOLDER with epoch $FORCE_EPOCH (bumped from $SEED_EPOCH)"

CSRF=$(csrf_of a)
call anchor-ok PUT "$BASE_A/api/nodes/$B_ID/control-anchor" a \
	--header "X-CSRF-Token: $CSRF" \
	--header 'Content-Type: application/json' \
	--body "{\"panel_id\":\"$PANEL_B_ID\",\"confirm\":\"$B_ID\"}"
expect_code anchor-ok 200 "control anchor after force"
jq -e --arg id "$B_ID" '
	.restart_required == true and
	.node.id == $id and
	.node.control_panel_id == "panel-b" and
	.node.entry_mode == "relay" and
	.node.public_url == "http://panel-b:8080" and
	.node.relay_host == "relay-b.test"' "$(body_of anchor-ok)" >/dev/null ||
	die "control-anchor response is not the persisted relay entry: $(cat "$(body_of anchor-ok)")"
ok "control-anchor persists control_panel_id=panel-b, keeps relay entry fields and returns restart_required=true"

call a-nodes-anchor GET "$BASE_A/api/nodes" a
jq -e --arg id "$B_ID" '
	.nodes[] | select(.id == $id) |
	.control_panel_id == "panel-b" and .writer_lease == null' "$(body_of a-nodes-anchor)" >/dev/null ||
	die "node $B_ID does not show the released lease and desired panel"
ok "after the anchor, A's B row has control_panel_id=panel-b and no writer lease (A released its own row)"

# Desired panel survives an A restart; relay still serves B.
start_panel_a
call a-nodes-persist GET "$BASE_A/api/nodes" a
jq -e --arg id "$B_ID" '.nodes[] | select(.id == $id) | .control_panel_id == "panel-b"' \
	"$(body_of a-nodes-persist)" >/dev/null ||
	die "control_panel_id did not survive the A restart"
call relay-root-after GET "$BASE_A/" b-relay --host relay-b.test
expect_code relay-root-after 200 "relay after A restart"
[ "$(sha256sum "$(body_of relay-root-after)" | awk '{print $1}')" = "$DIRECT_SHA" ] ||
	die "relay root after the A restart differs from B's root"
ok "A restart preserved control_panel_id=panel-b on node $B_ID and the relay still returns B's root"

# No fake live rebind: B's agent never moved to A; A did not gain a B session.
A_B_CONNECT=$(log_count "$PANEL_A" "agent connected\" node=$B_ID")
A_B_TUNNEL=$(log_count "$PANEL_A" "agent tunnel (connected|response).*node=$B_ID")
B_CONNECTS=$(log_count "$PANEL_B" "agent connected\" node=$B_ID")
[ "$A_B_CONNECT" = "0" ] || die "A logged a live agent session for B ($A_B_CONNECT)"
[ "$A_B_TUNNEL" = "0" ] || die "A logged a tunnel data-plane line for B ($A_B_TUNNEL)"
[ "$B_CONNECTS" -ge 1 ] || die "B did not keep its own agent session"
call b-nodes-post GET "$BASE_B/api/nodes" b
expect_code b-nodes-post 200 "B node list after the anchor"
B_HOME_PRESENCE=$(jq -r --arg id "$B_ID" '.nodes[] | select(.id == $id) | .presence' "$(body_of b-nodes-post)")
[ "$B_HOME_PRESENCE" = "online" ] || die "B's agent is no longer online in B ($B_HOME_PRESENCE)"
A_B_PRESENCE=$(jq -r --arg id "$B_ID" '.nodes[] | select(.id == $id) | .presence' "$(body_of a-nodes-persist)")
A_B_LIFECYCLE=$(jq -r --arg id "$B_ID" '.nodes[] | select(.id == $id) | .lifecycle' "$(body_of a-nodes-persist)")
A_B_HAS_API=$(jq -r --arg id "$B_ID" '.nodes[] | select(.id == $id) | .has_agent_api' "$(body_of a-nodes-persist)")
[ "$A_B_PRESENCE" = "offline" ] || die "A reports B presence=$A_B_PRESENCE after the anchor"
[ "$A_B_LIFECYCLE" = "pending" ] || die "A reports B lifecycle=$A_B_LIFECYCLE after the anchor"
[ "$A_B_HAS_API" = "false" ] || die "A reports has_agent_api=$A_B_HAS_API for B"
ok "no live rebind: B's agent stayed with B (connections=$B_CONNECTS, presence=online); A still shows B as offline/pending with has_agent_api=false and no B session or tunnel"

# ---------------------------------------------------------------------------
printf '\n== 7. nct/tunnel: A relay Host is browser-only and does not tunnel B ==\n'
call a-inventory-b GET "$BASE_A/api/nodes/$B_ID/inventory" a
expect_code a-inventory-b 503 "A data-plane read for B"
[ "$(jq -r '.error.code // empty' "$(body_of a-inventory-b)")" = "agent_api_unavailable" ] ||
	die "A's B read is not agent_api_unavailable: $(cat "$(body_of a-inventory-b)")"
ok "A's BFF read for node $B_ID answers 503 agent_api_unavailable (the browser relay is not a data plane)"

CRED_EPOCH=$(jq -r --arg id "$B_ID" '.nodes[] | select(.id == $id) | .credential_epoch' "$(body_of a-nodes-persist)")
CRED_PREFIX=$(jq -r --arg id "$B_ID" '.nodes[] | select(.id == $id) | .credential_prefix // empty' "$(body_of a-nodes-persist)")
[ "${CRED_EPOCH:-1}" = "0" ] || die "A reports a B credential epoch ($CRED_EPOCH); the row is not an import"
[ -z "$CRED_PREFIX" ] || die "A reports a B credential prefix ($CRED_PREFIX)"
ok "A holds no B node credential (epoch=0, no prefix), so A never received an nct_ for B's agent"
B_TUNNEL_TARGET=$(docker logs "$PANEL_B" 2>&1 | grep 'agent tunnel started' | tail -1)
[ -n "$B_TUNNEL_TARGET" ] || die "B's built-in agent did not start its tunnel client"
printf '%s' "$B_TUNNEL_TARGET" | grep -q 'url=ws://127.0.0.1:8080/agent/tunnel' ||
	die "B's agent tunnel target is not B's own panel: $B_TUNNEL_TARGET"
if printf '%s' "$B_TUNNEL_TARGET" | grep -q 'panel-a'; then
	die "B's agent tunnel targets panel A"
fi
B_TUNNEL_REJECT=$(log_count "$PANEL_B" 'agent tunnel rejected.*bearer is not a node credential')
[ "${B_TUNNEL_REJECT:-0}" -ge 1 ] ||
	die "B panel did not record the built-in agent's global-token tunnel refusal"
ok "B's built-in agent tunnels only to B (its global token is refused by /agent/tunnel); A never appears as its target"

A_B_ENROLL=$(log_count "$PANEL_A" "agent enrollment.*node=$B_ID")
[ "$A_B_ENROLL" = "0" ] || die "A performed an enrollment for B ($A_B_ENROLL)"
ok "A's relay Host proxied browser HTTP only: zero B enrollments, zero B tunnels, zero B agent sessions in A's logs"

# ---------------------------------------------------------------------------
printf '\n== 8. B direct entry survives A being stopped ==\n'
docker stop "$PANEL_A" >/dev/null || die "cannot stop panel A for the independence check"
call direct-after-a-stop GET "$BASE_B/api/nodes" b
expect_code direct-after-a-stop 200 "direct B with A stopped"
[ "$(jq -r '.count' "$(body_of direct-after-a-stop)")" = "1" ] ||
	die "B's direct node view changed when A stopped"
ok "http://panel-b:8080 still answers with B's one-node API while A is stopped"

# ---------------------------------------------------------------------------
printf '\n== 9. cleanup and residue ==\n'
snapshot_logs "$PANEL_B" "b-final"
docker system df >"$TMP/df.before-cleanup" 2>&1 || true
if [ "$KEEP" = "1" ]; then
	info "KEEP=1: resources kept; residue checks skipped"
else
	cleanup_accept
	for name in "$PANEL_A" "$PANEL_B" "$CLIENT"; do
		if docker ps -a --format '{{.Names}}' | grep -qx "$name"; then
			die "container $name survived cleanup"
		fi
	done
	for vol in "$VOL_A" "$VOL_B"; do
		if docker volume ls -q | grep -qx "$vol"; then
			die "volume $vol survived cleanup"
		fi
	done
	if docker network ls --format '{{.Name}}' | grep -qx "$NET"; then
		die "network $NET survived cleanup"
	fi
	if docker image inspect "$IMAGE" >/dev/null 2>&1; then
		die "image $IMAGE survived cleanup"
	fi
	ok "containers, client, network, volumes and the temporary image removed; build cache pruned"
	docker ps -a --format '{{.Names}}' | sort >"$TMP/ps.after"
	docker volume ls -q | sort >"$TMP/volumes.after"
	docker network ls --format '{{.Name}}' | sort >"$TMP/networks.after"
	docker images --format '{{.Repository}}:{{.Tag}}' | sort >"$TMP/images.after"
	diff -u "$TMP/ps.before" "$TMP/ps.after" >/dev/null ||
		die "the container list changed: $(diff -u "$TMP/ps.before" "$TMP/ps.after" | tail -8)"
	diff -u "$TMP/volumes.before" "$TMP/volumes.after" >/dev/null ||
		die "the volume list changed: $(diff -u "$TMP/volumes.before" "$TMP/volumes.after" | tail -8)"
	diff -u "$TMP/networks.before" "$TMP/networks.after" >/dev/null ||
		die "the network list changed: $(diff -u "$TMP/networks.before" "$TMP/networks.after" | tail -8)"
	diff -u "$TMP/images.before" "$TMP/images.after" >/dev/null ||
		die "the image list changed: $(diff -u "$TMP/images.before" "$TMP/images.after" | tail -8)"
	ok "Docker container/volume/network/image lists match the pre-run baseline (no residue)"
	BASE_ID_FINAL=$(docker image inspect -f '{{.Id}}' "$BASE_IMAGE")
	[ "$BASE_ID_FINAL" = "$BASE_ID_BEFORE" ] || die "the base image changed during the run"
	FORMAL_ID_FINAL=$(docker image inspect -f '{{.Id}}' "$FORMAL_IMAGE" 2>/dev/null || true)
	[ "$FORMAL_ID_FINAL" = "$FORMAL_ID_BEFORE" ] || die "the formal image changed during the run"
	ok "base image $BASE_IMAGE is unchanged (${BASE_ID_BEFORE#sha256:}); formal image is still absent/unchanged"
	DOCKER_DF=$(docker system df --format '{{.Type}}={{.TotalCount}}')
	printf '%s\n' "$DOCKER_DF"
fi

printf '\nP8-6 two-panel E2E PASSED (boots_a=%s, boots_b=%s, node_a=%s, node_b=%s, image=%s)\n' \
	"$BOOTS_A" "$BOOTS_B" "$A_ID" "$B_ID" "$IMAGE"
