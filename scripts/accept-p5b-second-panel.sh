#!/usr/bin/env bash
# P5b acceptance: a second panel reads through the agent's read-only client JWT.
#
# The image under test is built from the current checkout (panel + agent), not
# from a release artifact. Both binaries are compiled with .toolchain/go and
# copied onto saopanel:formal-latest; formal-latest itself is never modified.
#
# Runtime shape. Two panel containers share one volume (one SQLite database,
# one panel Ed25519 key, one node token) and use --network host so all three
# processes see the same loopback:
#
#   panel A  127.0.0.1:18102  SAOPANEL_AGENT=off  (writes, static agent token)
#   agent    127.0.0.1:17444  ws://127.0.0.1:18102/agent
#   panel B  127.0.0.1:18103  SAOPANEL_AGENT=off, SAOPANEL_READ_ONLY=1,
#                             SAOPANEL_READ_ONLY_CLIENT_ID=pc_second
#
# The agent shares the volume at /opt/saopanel, which is the production layout:
# its loopback API token lands at etc/agent/api.token (0640 root:saopanel), the
# exact path the panel's BFF reads, and its trust copy at
# etc/agent/client_keys.json.
#
# What is verified:
#   1. panel A comes up on the shared volume; setup/login; the agent connects
#      with panel A's global state/node.token and the node is online/active;
#   2. the node id is read from panel A after that first connection, then the
#      agent is stopped, the panel public key is derived from
#      state/secrets/panel_ed25519.key, and etc/agent/client_keys.json is
#      written (0600) with client_id=pc_second, the clientjwt-derived kid,
#      public_key base64url, scopes ["*:read"], node_ids [node], enabled=true;
#      the agent is restarted so the trust copy is loaded once at startup;
#   3. panel B starts on the same volume with SAOPANEL_READ_ONLY=1 and logs in
#      against the shared auth database; it has no agent session of its own;
#   4. panel A GET /api/nodes/{id}/inventory -> 200 with the static token;
#      panel B GET /api/nodes/{id}/inventory and GET /api/v1/apps -> 200 only
#      if the durable agent_api_addr is readable from the shared database;
#      panel B POST /api/v1/apps/index/refresh -> 403 scope_denied;
#   5. panel B's log contains no JWT, private key or token material.
#
# Known blocker in this tree (recorded, not hidden): the durable address table
# node_api_addrs lives in migrations/node/0042_node_api_addrs.sql, which the
# agent database applies (store.OpenNode) but the panel database does not
# (store.Open embeds only the root migrations/*.sql). The panel's
# registry_apiaddr.go writes/reads the table in the panel database, so panel A
# logs "persist agent api address ... no such table: node_api_addrs" and panel B
# cannot resolve the address. The script records that failure. With
# DIAGNOSTIC=1 (the default) it then inserts the row the missing panel migration
# should have created and reruns the read-only assertions, clearly labelled
# DIAGNOSTIC; the script still exits non-zero because the unmodified flow
# failed. This is a test-only repair, never a product fix.
#
# Usage:
#   bash scripts/accept-p5b-second-panel.sh              # clean up on exit
#   KEEP=1 bash scripts/accept-p5b-second-panel.sh       # keep containers/volume/image
#   DIAGNOSTIC=0 bash scripts/accept-p5b-second-panel.sh # skip the diagnostic insert
#
# Requirements: docker, curl, jq, the .toolchain/go tree in this checkout. The
# temporary image needs no network (no apk add); the diagnostic database helper
# is built from the module cache with GOPROXY=off and is skipped if unavailable.
set -euo pipefail

BASE_A=${BASE_A:-http://127.0.0.1:18102}
BASE_B=${BASE_B:-http://127.0.0.1:18103}
LISTEN_A=${LISTEN_A:-127.0.0.1:18102}
LISTEN_B=${LISTEN_B:-127.0.0.1:18103}
AGENT_LISTEN=${AGENT_LISTEN:-127.0.0.1:17444}
CONTAINER_A=${CONTAINER_A:-p5b-second-a}
CONTAINER_B=${CONTAINER_B:-p5b-second-b}
AGENT=${AGENT:-p5b-second-agent}
VOLUME=${VOLUME:-p5b-second-root}
IMAGE=${IMAGE:-saopanel:p5b-second}
BASE_IMAGE=${BASE_IMAGE:-saopanel:formal-latest}
CLIENT_ID=${CLIENT_ID:-pc_second}
ADMIN_USER=${ADMIN_USER:-admin}
ADMIN_PASS=${ADMIN_PASS:-P5b-second-pass-2026}
KEEP=${KEEP:-0}
DIAGNOSTIC=${DIAGNOSTIC:-1}

ROOT=$(cd "$(dirname "$0")/.." && pwd)
GO=${GO:-"$ROOT/.toolchain/go/bin/go"}
GOPATH=${GOPATH:-"$ROOT/.toolchain/gopath"}
GOCACHE=${GOCACHE:-"$ROOT/.toolchain/gocache"}

TMP=$(mktemp -d "${TMPDIR:-/tmp}/p5b-second.XXXXXX")
# BuildKit writes its activity marker under DOCKER_CONFIG; keep that writable
# even when the caller runs with a read-only HOME.
export DOCKER_CONFIG=${DOCKER_CONFIG:-"$TMP/docker-config"}
mkdir -p "$DOCKER_CONFIG"
umask 077
JAR_A=$TMP/a.jar
JAR_B=$TMP/b.jar

PANEL_ROOT=/opt/saopanel
PANEL_TOKEN=$PANEL_ROOT/state/node.token
PANEL_KEY=$PANEL_ROOT/state/secrets/panel_ed25519.key
PANEL_PUB=$PANEL_ROOT/etc/agent/panel_ed25519.pub
AGENT_KEYS=$PANEL_ROOT/etc/agent/client_keys.json
AGENT_TOKEN=$PANEL_ROOT/etc/agent/api.token
AGENT_CONFIG=$PANEL_ROOT/etc/agent/agent.yaml
AGENT_ID=$PANEL_ROOT/etc/agent/agent.id
# The diagnostic JWT is written inside the Docker volume, then copied into the
# shell's own filesystem with docker exec: a bind mount of mktemp's /tmp is not
# guaranteed to name the same directory the Docker daemon sees.
JWT_VOLUME=$PANEL_ROOT/state/p5b-second-jwt.readonly

PRIMARY_FAILED=0
TOKEN_HIDDEN=0
DB_HELPER_OK=0
EXPECTED_RESULT=0

ok() { printf 'PASS %s\n' "$*"; }
info() { printf 'INFO %s\n' "$*"; }
warn() { printf 'WARN %s\n' "$*"; }
fail() {
	printf 'FAIL %s\n' "$*" >&2
	PRIMARY_FAILED=1
}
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
	trap - EXIT
	if [ "$TOKEN_HIDDEN" = "1" ]; then
		docker exec -u 0 "$CONTAINER_A" chmod 0640 "$AGENT_TOKEN" >/dev/null 2>&1 || true
		docker exec -u 0 "$CONTAINER_A" chown root:saopanel "$AGENT_TOKEN" >/dev/null 2>&1 || true
	fi
	if [ "$status" -ne 0 ] && [ "$EXPECTED_RESULT" != "1" ]; then
		printf '\n== failure diagnostics ==\n' >&2
		for c in "$CONTAINER_A" "$CONTAINER_B" "$AGENT"; do
			if docker inspect "$c" >/dev/null 2>&1; then
				printf -- '-- docker logs %s (tail 120) --\n' "$c" >&2
				docker logs "$c" 2>&1 | tail -120 >&2 || true
			fi
		done
		for f in a-inv.json b-inv.json b-apps.json b-refresh.json; do
			if [ -s "$TMP/$f" ]; then
				printf -- '-- %s --\n' "$f" >&2
				cat "$TMP/$f" >&2
				printf '\n' >&2
			fi
		done
	fi
	if [ "$KEEP" = "1" ]; then
		printf 'KEEP containers=%s,%s,%s volume=%s image=%s tmp=%s\n' \
			"$CONTAINER_A" "$CONTAINER_B" "$AGENT" "$VOLUME" "$IMAGE" "$TMP" >&2
	else
		docker rm -f "$CONTAINER_A" "$CONTAINER_B" "$AGENT" >/dev/null 2>&1 || true
		docker volume rm "$VOLUME" >/dev/null 2>&1 || true
		docker rmi "$IMAGE" >/dev/null 2>&1 || true
		rm -rf "$TMP"
	fi
	exit "$status"
}
trap cleanup EXIT

csrf_token() {
	# csrf_token JAR
	awk '$6 == "saopanel_csrf" { v = $7 } END { print v }' "$1"
}

auth_json() {
	# auth_json BASE JAR OUT METHOD PATH BODY -> prints the HTTP status.
	local base=$1 jar=$2 out=$3 method=$4 path=$5 body=$6
	local csrf
	csrf=$(csrf_token "$jar")
	[ -n "$csrf" ] || die "no CSRF cookie in $jar"
	printf '%s' "$body" |
		curl -sS --max-time 15 -o "$out" -w '%{http_code}' -b "$jar" -c "$jar" \
			-H "X-CSRF-Token: $csrf" -H 'Content-Type: application/json' \
			-X "$method" -d @- "$base$path"
}

api_get() {
	# api_get BASE JAR PATH OUT -> prints the HTTP status.
	local base=$1 jar=$2 path=$3 out=$4
	curl -sS --max-time 15 -b "$jar" -o "$out" -w '%{http_code}' "$base$path"
}

wait_health() {
	# wait_health BASE NAME
	local base=$1 name=$2
	local i
	for i in $(seq 1 100); do
		if curl -fsS --max-time 2 "$base/healthz" >/dev/null 2>&1; then
			return 0
		fi
		if docker inspect "$name" >/dev/null 2>&1 &&
			! docker inspect -f '{{.State.Running}}' "$name" 2>/dev/null | grep -q true; then
			return 1
		fi
		sleep 0.5
	done
	return 1
}

node_field() {
	# node_field JSON JQ_EXPR [NODE]. No "// empty": a boolean false is a real
	# value here (home, has_agent_api) and must not disappear.
	local json=$1 expr=$2 node=${3:-}
	if [ -n "$node" ]; then
		printf '%s' "$json" | jq -r --arg id "$node" ".nodes[] | select(.id == \$id) | $expr"
	else
		printf '%s' "$json" | jq -r "$expr"
	fi
}

# ---------------------------------------------------------------------------
printf '== 1. build the current tree and the temporary image ==\n'
[ -x "$GO" ] || die "go toolchain not found at $GO"
command -v jq >/dev/null || die "jq is required"
BASE_ID_BEFORE=$(docker image inspect -f '{{.Id}}' "$BASE_IMAGE" 2>/dev/null || true)
[ -n "$BASE_ID_BEFORE" ] || die "base image $BASE_IMAGE is missing"
export GOPATH GOCACHE CGO_ENABLED=0
mkdir -p "$TMP/build" "$TMP/helper" "$TMP/dbhelper"
(
	cd "$ROOT"
	"$GO" build -trimpath -buildvcs=false -ldflags '-s -w' -o "$TMP/build/saopanel" ./cmd/saopanel
	"$GO" build -trimpath -buildvcs=false -ldflags '-s -w' -o "$TMP/build/saopanel-agent" ./cmd/agent
) || die "go build failed"
ok "built saopanel and saopanel-agent from the current checkout"

cat >"$TMP/helper/go.mod" <<EOF
module p5bsecondhelper

go 1.23

require saopanel v0.0.0

replace saopanel => $ROOT
EOF

cat >"$TMP/helper/main.go" <<'GO'
// Command p5b-second-helper derives the panel public key, writes the agent's
// client_keys.json trust copy and optionally signs one read-only client JWT.
// It prints a JSON summary and never prints the private seed or a token.
package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"saopanel/pkg/clientjwt"
)

type trustRecord struct {
	KID       string   `json:"kid"`
	ClientID  string   `json:"client_id"`
	PublicKey string   `json:"public_key"`
	Scopes    []string `json:"scopes"`
	NodeIDs   []string `json:"node_ids"`
	Enabled   bool     `json:"enabled"`
}

type summary struct {
	ClientID        string   `json:"client_id"`
	NodeID          string   `json:"node_id"`
	KID             string   `json:"kid"`
	Scopes          []string `json:"scopes"`
	PublicKeySHA256 string   `json:"public_key_sha256"`
	KeysSHA256      string   `json:"keys_sha256"`
	TokenPrefix     string   `json:"token_prefix,omitempty"`
	TokenSHA256     string   `json:"token_sha256,omitempty"`
	TokenLength     int      `json:"token_length,omitempty"`
}

func main() {
	keyPath := flag.String("key", "", "panel_ed25519.key")
	pubPath := flag.String("pub", "", "published panel_ed25519.pub to compare")
	keysPath := flag.String("keys", "", "client_keys.json output")
	clientID := flag.String("client", "", "client_id")
	nodeID := flag.String("node", "", "node id")
	jwtPath := flag.String("jwt", "", "optional read-only JWT output")
	flag.Parse()
	if *keyPath == "" || *keysPath == "" || *clientID == "" || *nodeID == "" {
		fail("key, keys, client and node are required")
	}
	priv := loadPrivateKey(*keyPath)
	pub := priv.Public().(ed25519.PublicKey)
	if *pubPath != "" {
		published, err := os.ReadFile(*pubPath)
		if err != nil {
			fail("read published public key: %v", err)
		}
		want, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(published)))
		if err != nil {
			fail("published public key is not base64: %v", err)
		}
		if !bytes.Equal(want, pub) {
			fail("published public key does not match the panel private key")
		}
	}
	// Derive the kid with the same code the agent verifies with: sign a
	// throwaway token and read its header.
	probe, err := clientjwt.Sign(priv, clientjwt.Claims{
		Issuer: "saopanel", Audience: "agent:" + *nodeID, Subject: *clientID,
		ClientID: *clientID, Role: "reader", Scopes: []string{"*:read"},
		NodeID: *nodeID, IssuedAt: time.Now().Unix(), ExpiresAt: time.Now().Add(time.Minute).Unix(),
		JTI: "probe",
	})
	if err != nil {
		fail("derive kid: %v", err)
	}
	kid, err := clientjwt.KeyID(probe)
	if err != nil || kid == "" {
		fail("derive kid: %v", err)
	}

	raw, err := json.Marshal([]trustRecord{{
		KID: kid, ClientID: *clientID,
		PublicKey: base64.RawURLEncoding.EncodeToString(pub),
		Scopes:    []string{"*:read"}, NodeIDs: []string{*nodeID}, Enabled: true,
	}})
	if err != nil {
		fail("marshal trust record: %v", err)
	}
	if err := writeFile(*keysPath, raw, 0o600); err != nil {
		fail("write client_keys.json: %v", err)
	}
	keysSum := sha256.Sum256(raw)

	out := summary{
		ClientID: *clientID, NodeID: *nodeID, KID: kid, Scopes: []string{"*:read"},
		PublicKeySHA256: hex.EncodeToString(sha256Sum(pub)),
		KeysSHA256:      hex.EncodeToString(keysSum[:]),
	}
	if *jwtPath != "" {
		now := time.Now()
		token, err := clientjwt.Sign(priv, clientjwt.Claims{
			Issuer: "saopanel", Audience: "agent:" + *nodeID, Subject: *clientID,
			ClientID: *clientID, Role: "reader", Scopes: []string{"*:read"},
			NodeID: *nodeID, IssuedAt: now.Add(-30 * time.Second).Unix(),
			ExpiresAt: now.Add(5 * time.Minute).Unix(), JTI: newJTI(),
		})
		if err != nil {
			fail("sign client jwt: %v", err)
		}
		if err := writeFile(*jwtPath, []byte(token), 0o600); err != nil {
			fail("write client jwt: %v", err)
		}
		sum := sha256.Sum256([]byte(token))
		prefix := token
		if len(prefix) > 12 {
			prefix = prefix[:12]
		}
		out.TokenPrefix = prefix
		out.TokenSHA256 = hex.EncodeToString(sum[:])
		out.TokenLength = len(token)
	}
	body, err := json.Marshal(out)
	if err != nil {
		fail("marshal summary: %v", err)
	}
	fmt.Println(string(body))
}

func sha256Sum(b []byte) []byte {
	sum := sha256.Sum256(b)
	return sum[:]
}

func loadPrivateKey(path string) ed25519.PrivateKey {
	raw, err := os.ReadFile(path)
	if err != nil {
		fail("read key: %v", err)
	}
	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil {
		fail("decode key: %v", err)
	}
	switch len(key) {
	case ed25519.SeedSize:
		return ed25519.NewKeyFromSeed(key)
	case ed25519.PrivateKeySize:
		full := ed25519.PrivateKey(key)
		if !bytes.Equal(ed25519.NewKeyFromSeed(full.Seed()), full) {
			fail("private key does not match its seed")
		}
		return full
	default:
		fail("private key is %d bytes, want %d or %d", len(key), ed25519.SeedSize, ed25519.PrivateKeySize)
		return nil
	}
}

func newJTI() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		fail("random jti: %v", err)
	}
	return "jti_" + hex.EncodeToString(b[:])
}

func writeFile(path string, data []byte, mode os.FileMode) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if err := f.Chmod(mode); err != nil {
		f.Close()
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func fail(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "p5b-second-helper: "+format+"\n", args...)
	os.Exit(1)
}
GO

(
	cd "$TMP/helper"
	GOFLAGS=-mod=mod GOPROXY=off GOSUMDB=off "$GO" build -trimpath -buildvcs=false \
		-o "$TMP/build/p5b-second-helper" .
) || die "go build of the client_keys helper failed"
ok "built the temporary client_keys/JWT helper"

# The diagnostic helper opens the panel database with the same pure-Go SQLite
# driver the panel uses. It is optional: if the module cache cannot satisfy it,
# the primary acceptance still runs and the diagnostic is skipped.
cat >"$TMP/dbhelper/go.mod" <<'EOF'
module p5bseconddb

go 1.23

require (
	golang.org/x/sys v0.32.0
	modernc.org/sqlite v1.34.5
)
EOF
cat >"$TMP/dbhelper/main.go" <<'GO'
// Command p5b-second-db is the acceptance's diagnostic SQLite probe. It reports
// whether the panel database has node_api_addrs and, with -fix, inserts the row
// the missing panel migration should have created. It is never part of the
// product image.
package main

import (
	"database/sql"
	"flag"
	"fmt"
	"os"

	_ "modernc.org/sqlite"
)

func main() {
	dbPath := flag.String("db", "", "database path")
	node := flag.String("node", "", "node id")
	addr := flag.String("addr", "", "agent api address")
	fix := flag.Bool("fix", false, "create the table and upsert the row")
	flag.Parse()
	if *dbPath == "" {
		fmt.Fprintln(os.Stderr, "db is required")
		os.Exit(1)
	}
	db, err := sql.Open("sqlite", "file:"+*dbPath+"?_pragma=busy_timeout(5000)")
	if err != nil {
		fmt.Fprintln(os.Stderr, "open:", err)
		os.Exit(1)
	}
	defer db.Close()
	var name string
	err = db.QueryRow(`SELECT name FROM sqlite_master WHERE type='table' AND name='node_api_addrs'`).Scan(&name)
	if err != nil {
		if !*fix {
			fmt.Println("table=missing")
			return
		}
		if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS node_api_addrs (
			node_id TEXT PRIMARY KEY, addr TEXT NOT NULL, updated_at TEXT NOT NULL)`); err != nil {
			fmt.Fprintln(os.Stderr, "create:", err)
			os.Exit(1)
		}
	}
	if *fix {
		if *node == "" || *addr == "" {
			fmt.Fprintln(os.Stderr, "node and addr are required with -fix")
			os.Exit(1)
		}
		if _, err := db.Exec(`INSERT INTO node_api_addrs(node_id, addr, updated_at)
			VALUES(?, ?, datetime('now'))
			ON CONFLICT(node_id) DO UPDATE SET addr=excluded.addr, updated_at=excluded.updated_at`,
			*node, *addr); err != nil {
			fmt.Fprintln(os.Stderr, "upsert:", err)
			os.Exit(1)
		}
		fmt.Println("table=present row=upserted")
		return
	}
	var count int
	_ = db.QueryRow(`SELECT COUNT(1) FROM node_api_addrs`).Scan(&count)
	fmt.Printf("table=present rows=%d\n", count)
}
GO
if (
	cd "$TMP/dbhelper"
	GOFLAGS=-mod=mod GOPROXY=off GOSUMDB=off "$GO" build -trimpath -buildvcs=false \
		-o "$TMP/build/p5b-second-db" .
) >"$TMP/dbhelper-build.log" 2>&1; then
	DB_HELPER_OK=1
	ok "built the temporary diagnostic SQLite helper"
else
	warn "diagnostic SQLite helper unavailable; diagnostic branch will be skipped"
	sed -n '1,20p' "$TMP/dbhelper-build.log" >&2 || true
fi

{
	printf 'FROM %s\n' "$BASE_IMAGE"
	printf 'COPY saopanel /usr/local/bin/saopanel\n'
	printf 'COPY saopanel-agent /usr/local/bin/saopanel-agent\n'
	printf 'COPY p5b-second-helper /usr/local/bin/p5b-second-helper\n'
	if [ "$DB_HELPER_OK" = "1" ]; then
		printf 'COPY p5b-second-db /usr/local/bin/p5b-second-db\n'
	fi
	printf 'RUN chmod 0755 /usr/local/bin/saopanel /usr/local/bin/saopanel-agent /usr/local/bin/p5b-second-helper'
	if [ "$DB_HELPER_OK" = "1" ]; then
		printf ' /usr/local/bin/p5b-second-db'
	fi
	printf '\n'
} >"$TMP/build/Dockerfile"

if ! docker build -q -t "$IMAGE" "$TMP/build" >"$TMP/build-image.log" 2>&1; then
	cat "$TMP/build-image.log" >&2
	die "docker build of $IMAGE failed"
fi
BASE_ID_AFTER=$(docker image inspect -f '{{.Id}}' "$BASE_IMAGE")
[ "$BASE_ID_AFTER" = "$BASE_ID_BEFORE" ] || die "base image changed during the acceptance"
IMAGE_ID=$(docker image inspect -f '{{.Id}}' "$IMAGE")
ok "built $IMAGE (${IMAGE_ID#sha256:}) from $BASE_IMAGE (base unchanged, ID ${BASE_ID_BEFORE#sha256:})"

# ---------------------------------------------------------------------------
printf '\n== 2. fresh shared volume; start panel A ==\n'
docker rm -f "$CONTAINER_A" "$CONTAINER_B" "$AGENT" >/dev/null 2>&1 || true
docker volume rm "$VOLUME" >/dev/null 2>&1 || true
docker volume create "$VOLUME" >/dev/null

# SAOPANEL_AGENT=off skips the entrypoint's directory/chown block, so prepare
# the same layout the normal entrypoint would create before the panel starts.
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
ok "prepared $VOLUME for the panel-only entrypoint (state, etc/agent 1770 root:saopanel)"

docker run -d --name "$CONTAINER_A" --network host \
	-v "$VOLUME:$PANEL_ROOT" \
	-e SAOPANEL_ENTRANCE=off \
	-e SAOPANEL_AGENT=off \
	-e SAOPANEL_LISTEN="$LISTEN_A" \
	-e SAOPANEL_LOG_LEVEL=debug \
	"$IMAGE" >/dev/null || die "docker run of panel A failed"
wait_health "$BASE_A" "$CONTAINER_A" || {
	docker logs "$CONTAINER_A" 2>&1 | tail -40 >&2 || true
	die "panel A did not become healthy at $BASE_A/healthz"
}
ok "panel A healthy at $BASE_A/healthz (container $CONTAINER_A, host network)"

session_code=$(curl -sS --max-time 10 -o "$TMP/a-session.json" -w '%{http_code}' \
	-c "$JAR_A" -b "$JAR_A" "$BASE_A/api/auth/session")
[ "$session_code" = "200" ] || die "panel A session bootstrap answered $session_code"
setup_required=$(jq -r '.setup_required | tostring' "$TMP/a-session.json")
if [ "$setup_required" = "true" ]; then
	code=$(auth_json "$BASE_A" "$JAR_A" "$TMP/a-setup.json" POST /api/auth/setup \
		"$(jq -nc --arg u "$ADMIN_USER" --arg p "$ADMIN_PASS" '{username:$u,password:$p}')")
	case "$code" in
	200) ok "panel A administrator created via /api/auth/setup" ;;
	409) info "panel A administrator already exists (reused volume)" ;;
	*) cat "$TMP/a-setup.json" >&2; die "panel A setup answered $code" ;;
	esac
else
	info "panel A administrator already present"
fi
code=$(auth_json "$BASE_A" "$JAR_A" "$TMP/a-login.json" POST /api/auth/login \
	"$(jq -nc --arg u "$ADMIN_USER" --arg p "$ADMIN_PASS" '{username:$u,password:$p}')")
case "$code" in
200) ok "panel A login as $ADMIN_USER succeeded" ;;
202) die "panel A login requires a second factor; this acceptance cannot continue" ;;
*) cat "$TMP/a-login.json" >&2; die "panel A login answered $code" ;;
esac

for _ in $(seq 1 60); do
	docker exec "$CONTAINER_A" test -s "$PANEL_TOKEN" 2>/dev/null && break
	sleep 0.25
done
docker exec "$CONTAINER_A" test -s "$PANEL_TOKEN" || die "panel A never created $PANEL_TOKEN"
for _ in $(seq 1 60); do
	docker exec "$CONTAINER_A" test -s "$PANEL_KEY" 2>/dev/null && break
	sleep 0.25
done
docker exec "$CONTAINER_A" test -s "$PANEL_KEY" || die "panel A never created $PANEL_KEY"

PANEL_TOKEN_MODE=$(docker exec "$CONTAINER_A" stat -c '%a %U:%G' "$PANEL_TOKEN")
PANEL_TOKEN_HASH=$(docker exec "$CONTAINER_A" sha256sum "$PANEL_TOKEN" | awk '{print $1}')
PANEL_TOKEN_PREFIX=$(docker exec "$CONTAINER_A" sh -c "cut -c1-12 $PANEL_TOKEN")
PANEL_KEY_MODE=$(docker exec "$CONTAINER_A" stat -c '%a %U:%G' "$PANEL_KEY")
PANEL_KEY_HASH=$(docker exec "$CONTAINER_A" sha256sum "$PANEL_KEY" | awk '{print $1}')
ok "panel A global node token: prefix=$PANEL_TOKEN_PREFIX sha256=$PANEL_TOKEN_HASH mode=$PANEL_TOKEN_MODE"
ok "panel A signing key: sha256=$PANEL_KEY_HASH mode=$PANEL_KEY_MODE (seed never printed)"

# ---------------------------------------------------------------------------
printf '\n== 3. first agent start: learn the node id ==\n'
cat >"$TMP/agent.yaml" <<YAML
data_dir: "$PANEL_ROOT"
server: "ws://$LISTEN_A/agent"
log_level: "debug"
agent:
  api:
    listen: "$AGENT_LISTEN"
site:
  nginx_bin: "nginx"
  site_conf_dir: "$PANEL_ROOT/state/site-conf"
  web_root: "$PANEL_ROOT/www"
  log_dir: "$PANEL_ROOT/log/sites"
  site_trash_dir: "$PANEL_ROOT/state/site-trash"
  cert_dir: "$PANEL_ROOT/state/certs"
  acme_root: "$PANEL_ROOT/state/acme"
YAML
docker cp "$TMP/agent.yaml" "$CONTAINER_A:$AGENT_CONFIG" >/dev/null
docker exec -u 0 "$CONTAINER_A" sh -c "chown root:root $AGENT_CONFIG; chmod 0600 $AGENT_CONFIG" ||
	die "cannot install agent.yaml"

docker run -d --name "$AGENT" --network host \
	-v "$VOLUME:$PANEL_ROOT" \
	--entrypoint /usr/local/bin/saopanel-agent \
	"$IMAGE" -config "$AGENT_CONFIG" -token-file "$PANEL_TOKEN" >/dev/null ||
	die "docker run of the agent failed"

NODE_ID=""
NODES_JSON=""
for _ in $(seq 1 120); do
	NODES_JSON=$(curl -sS --max-time 10 -b "$JAR_A" "$BASE_A/api/nodes" || true)
	NODE_ID=$(printf '%s' "$NODES_JSON" |
		jq -r '[.nodes[] | select(.presence == "online")][0].id // empty' 2>/dev/null || true)
	[ -n "$NODE_ID" ] && break
	if docker inspect "$AGENT" >/dev/null 2>&1 &&
		! docker inspect -f '{{.State.Running}}' "$AGENT" 2>/dev/null | grep -q true; then
		docker logs "$AGENT" 2>&1 | tail -60 >&2 || true
		die "agent exited before the node came online"
	fi
	sleep 0.5
done
[ -n "$NODE_ID" ] || die "node never reached online on panel A"
NODE_PRESENCE=$(node_field "$NODES_JSON" '.presence' "$NODE_ID")
NODE_LIFECYCLE=$(node_field "$NODES_JSON" '.lifecycle' "$NODE_ID")
NODE_HOME=$(node_field "$NODES_JSON" '.home' "$NODE_ID")
NODE_HAS_API=$(node_field "$NODES_JSON" '.has_agent_api' "$NODE_ID")
NODE_VERSION=$(node_field "$NODES_JSON" '.agent_version' "$NODE_ID")
ok "panel A GET /api/nodes: id=$NODE_ID presence=$NODE_PRESENCE lifecycle=$NODE_LIFECYCLE home=$NODE_HOME has_agent_api=$NODE_HAS_API agent_version=$NODE_VERSION"

AGENT_LOG_LISTEN=$(docker logs "$AGENT" 2>&1 | grep 'agent HTTP API listening' | tail -1 || true)
[ -n "$AGENT_LOG_LISTEN" ] || die "agent log has no 'agent HTTP API listening' line"
PANEL_CONNECTED=$(docker logs "$CONTAINER_A" 2>&1 | grep 'agent connected' | tail -1 || true)
[ -n "$PANEL_CONNECTED" ] || die "panel A log has no 'agent connected' line"
ok "agent log: $AGENT_LOG_LISTEN"
ok "panel A log: $PANEL_CONNECTED"

docker exec "$CONTAINER_A" test -s "$AGENT_TOKEN" || die "agent never created $AGENT_TOKEN"
AGENT_TOKEN_MODE=$(docker exec "$CONTAINER_A" stat -c '%a %U:%G' "$AGENT_TOKEN")
AGENT_TOKEN_HASH=$(docker exec "$CONTAINER_A" sha256sum "$AGENT_TOKEN" | awk '{print $1}')
AGENT_ID_FILE=$(docker exec "$CONTAINER_A" sh -c "cat $AGENT_ID 2>/dev/null" || true)
AGENT_ID_MODE=$(docker exec "$CONTAINER_A" stat -c '%a %U:%G' "$AGENT_ID" 2>/dev/null || true)
[ "$AGENT_ID_FILE" = "$NODE_ID" ] || die "agent.id is '$AGENT_ID_FILE', want '$NODE_ID'"
ok "agent loopback token: mode=$AGENT_TOKEN_MODE sha256=$AGENT_TOKEN_HASH (plaintext withheld)"
ok "persisted agent.id=$NODE_ID (mode $AGENT_ID_MODE)"

# The first attach is where the hub tries to persist the durable address. Record
# the warning now: it is the root cause of the second panel's failure.
PERSIST_WARN=$(docker logs "$CONTAINER_A" 2>&1 | grep 'persist agent api address' | tail -1 || true)
if [ -n "$PERSIST_WARN" ]; then
	warn "panel A durable address write failed: $PERSIST_WARN"
else
	info "panel A logged no durable address write failure"
fi

# ---------------------------------------------------------------------------
printf '\n== 4. stop the agent; write the client_keys.json trust copy ==\n'
docker stop -t 10 "$AGENT" >/dev/null || die "cannot stop the agent for the trust-copy write"
ok "agent stopped so client_keys.json is loaded by the next start"

HELPER_SUMMARY=$(docker run --rm \
	-v "$VOLUME:$PANEL_ROOT" \
	--entrypoint /usr/local/bin/p5b-second-helper "$IMAGE" \
	-key "$PANEL_KEY" -pub "$PANEL_PUB" -keys "$AGENT_KEYS" \
	-client "$CLIENT_ID" -node "$NODE_ID" -jwt "$JWT_VOLUME") ||
	die "client_keys helper failed"
printf '%s\n' "$HELPER_SUMMARY" >"$TMP/helper-summary.json"
KID=$(printf '%s' "$HELPER_SUMMARY" | jq -r '.kid // empty')
PUB_SHA=$(printf '%s' "$HELPER_SUMMARY" | jq -r '.public_key_sha256 // empty')
KEYS_SHA=$(printf '%s' "$HELPER_SUMMARY" | jq -r '.keys_sha256 // empty')
JWT_PREFIX=$(printf '%s' "$HELPER_SUMMARY" | jq -r '.token_prefix // empty')
JWT_HASH=$(printf '%s' "$HELPER_SUMMARY" | jq -r '.token_sha256 // empty')
JWT_LEN=$(printf '%s' "$HELPER_SUMMARY" | jq -r '.token_length // empty')
[ -n "$KID" ] || die "helper returned no kid"
[ -n "$PUB_SHA" ] || die "helper returned no public key digest"
[ "${KID#pk_}" != "$KID" ] || die "kid '$KID' does not use the clientjwt pk_ prefix"
[ "${PUB_SHA:0:16}" = "${KID#pk_}" ] || die "kid '$KID' is not the first 16 hex of public_key_sha256"
ok "derived panel public key: kid=$KID public_key_sha256=$PUB_SHA (matches $PANEL_PUB)"
ok "signed diagnostic client JWT: prefix=$JWT_PREFIX length=$JWT_LEN sha256=$JWT_HASH (plaintext withheld)"
docker exec "$CONTAINER_A" cat "$JWT_VOLUME" >"$TMP/jwt.readonly" ||
	die "cannot copy the diagnostic JWT out of the volume"
chmod 0600 "$TMP/jwt.readonly"
docker exec -u 0 "$CONTAINER_A" rm -f "$JWT_VOLUME" || die "cannot remove the volume copy of the diagnostic JWT"
ok "diagnostic JWT copied to the shell as 0600; the volume copy was removed"

AGENT_KEYS_MODE=$(docker exec "$CONTAINER_A" stat -c '%a %U:%G' "$AGENT_KEYS")
AGENT_KEYS_HASH=$(docker exec "$CONTAINER_A" sha256sum "$AGENT_KEYS" | awk '{print $1}')
AGENT_KEYS_JSON=$(docker exec "$CONTAINER_A" cat "$AGENT_KEYS")
printf '%s' "$AGENT_KEYS_JSON" | jq -e \
	--arg kid "$KID" --arg client "$CLIENT_ID" --arg node "$NODE_ID" '
	length == 1 and
	.[0].enabled == true and
	.[0].client_id == $client and
	.[0].scopes == ["*:read"] and
	.[0].node_ids == [$node] and
	.[0].kid == $kid and
	(.[0].kid | startswith("pk_")) and
	(.[0].public_key | length == 43) and
	(.[0].public_key | contains("=") | not)
' >/dev/null || die "client_keys.json does not carry the expected record"
[ "${AGENT_KEYS_MODE%% *}" = "600" ] || die "client_keys.json mode is $AGENT_KEYS_MODE, want 0600"
[ "$AGENT_KEYS_HASH" = "$KEYS_SHA" ] || die "client_keys.json hash differs from the helper summary"
case "$AGENT_KEYS_JSON" in
*"PRIVATE"*|*"private_key"*|*"seed"*) die "client_keys.json contains something that looks private" ;;
esac
PUB_B64=$(printf '%s' "$AGENT_KEYS_JSON" | jq -r '.[0].public_key')
# GNU base64 exits non-zero on the missing padding even though it decodes the
# 32 bytes; the byte count is the assertion, not base64's exit status.
PUB_BYTES=$(printf '%s' "$PUB_B64" | tr '_-' '/+' | base64 -d 2>/dev/null | wc -c | tr -d ' ' || true)
[ "$PUB_BYTES" = "32" ] || die "client_keys.json public_key decodes to $PUB_BYTES bytes, want 32"
ok "client_keys.json: kid=$KID client_id=$CLIENT_ID node_ids=[$NODE_ID] mode=$AGENT_KEYS_MODE sha256=$AGENT_KEYS_HASH public_key=32-byte base64url"

# ---------------------------------------------------------------------------
printf '\n== 5. restart the agent so it loads the trust copy ==\n'
docker start "$AGENT" >/dev/null || die "cannot restart the agent"
NODE_ONLINE=0
for _ in $(seq 1 120); do
	NODES_JSON=$(curl -sS --max-time 10 -b "$JAR_A" "$BASE_A/api/nodes" || true)
	if printf '%s' "$NODES_JSON" | jq -e --arg id "$NODE_ID" \
		'[.nodes[] | select(.id == $id and .presence == "online" and .lifecycle == "active")] | any' >/dev/null 2>&1; then
		NODE_ONLINE=1
		break
	fi
	sleep 0.5
done
[ "$NODE_ONLINE" = "1" ] || die "node $NODE_ID never came back online after the trust-copy restart"
NODE_ID_AFTER=$(node_field "$NODES_JSON" '.id' "$NODE_ID")
[ "$NODE_ID_AFTER" = "$NODE_ID" ] || die "agent node id changed across restart: $NODE_ID -> $NODE_ID_AFTER"
if docker logs "$AGENT" 2>&1 | grep -q 'client_keys.json'; then
	docker logs "$AGENT" 2>&1 | grep 'client_keys.json' >&2 || true
	die "agent logged a client_keys.json warning; the trust copy was not loaded"
fi
ok "node $NODE_ID back online; agent log carries no client_keys.json warning (trust copy loaded)"

# ---------------------------------------------------------------------------
printf '\n== 6. start panel B on the same volume, read-only ==\n'
docker run -d --name "$CONTAINER_B" --network host \
	-v "$VOLUME:$PANEL_ROOT" \
	-e SAOPANEL_ENTRANCE=off \
	-e SAOPANEL_AGENT=off \
	-e SAOPANEL_READ_ONLY=1 \
	-e SAOPANEL_READ_ONLY_CLIENT_ID="$CLIENT_ID" \
	-e SAOPANEL_LISTEN="$LISTEN_B" \
	-e SAOPANEL_LOG_LEVEL=debug \
	"$IMAGE" >/dev/null || die "docker run of panel B failed"
wait_health "$BASE_B" "$CONTAINER_B" || {
	docker logs "$CONTAINER_B" 2>&1 | tail -40 >&2 || true
	die "panel B did not become healthy at $BASE_B/healthz"
}
ok "panel B healthy at $BASE_B/healthz (container $CONTAINER_B, host network)"

session_code=$(curl -sS --max-time 10 -o "$TMP/b-session.json" -w '%{http_code}' \
	-c "$JAR_B" -b "$JAR_B" "$BASE_B/api/auth/session")
[ "$session_code" = "200" ] || die "panel B session bootstrap answered $session_code"
B_SETUP=$(jq -r '.setup_required | tostring' "$TMP/b-session.json")
[ "$B_SETUP" = "false" ] || die "panel B sees setup_required=$B_SETUP; the shared auth database is not shared"
ok "panel B sees setup_required=false (shared auth database)"
code=$(auth_json "$BASE_B" "$JAR_B" "$TMP/b-login.json" POST /api/auth/login \
	"$(jq -nc --arg u "$ADMIN_USER" --arg p "$ADMIN_PASS" '{username:$u,password:$p}')")
case "$code" in
200) ok "panel B login as $ADMIN_USER succeeded against the shared auth database" ;;
202) die "panel B login requires a second factor; this acceptance cannot continue" ;;
*) cat "$TMP/b-login.json" >&2; die "panel B login answered $code" ;;
esac

for _ in $(seq 1 40); do
	if docker logs "$CONTAINER_B" 2>&1 | grep -q 'read-only panel mode: node reads use signed client JWTs'; then
		break
	fi
	sleep 0.25
done
B_READONLY_LINE=$(docker logs "$CONTAINER_B" 2>&1 | grep 'read-only panel mode: node reads use signed client JWTs' | tail -1 || true)
[ -n "$B_READONLY_LINE" ] || die "panel B did not log the read-only mode line"
ok "panel B log: $B_READONLY_LINE"

B_NODES_JSON=$(curl -sS --max-time 10 -b "$JAR_B" "$BASE_B/api/nodes" || true)
B_NODE_PRESENCE=$(node_field "$B_NODES_JSON" '.presence' "$NODE_ID")
B_NODE_LIFECYCLE=$(node_field "$B_NODES_JSON" '.lifecycle' "$NODE_ID")
B_NODE_HOME=$(node_field "$B_NODES_JSON" '.home' "$NODE_ID")
B_NODE_HAS_API=$(node_field "$B_NODES_JSON" '.has_agent_api' "$NODE_ID")
ok "panel B GET /api/nodes: id=$NODE_ID presence=$B_NODE_PRESENCE lifecycle=$B_NODE_LIFECYCLE home=$B_NODE_HOME has_agent_api=$B_NODE_HAS_API"
[ "$B_NODE_LIFECYCLE" = "active" ] || fail "panel B sees lifecycle=$B_NODE_LIFECYCLE, want active"
[ "$B_NODE_HOME" = "true" ] || fail "panel B does not see the home node; /api/v1/... cannot resolve a node"
[ "$B_NODE_HAS_API" = "false" ] || warn "panel B reports has_agent_api=$B_NODE_HAS_API; it has a live agent session, so this run does not prove the durable address path"
if docker logs "$CONTAINER_B" 2>&1 | grep -q 'agent connected'; then
	fail "panel B logged 'agent connected'; it has a live agent session and the durable-address path is not being tested"
else
	ok "panel B log has no 'agent connected' line (no live agent session of its own)"
fi

# The literal /api/v1/inventory is not a panel route in this tree; the inventory
# read is the agent's /v1/inventory proxied by /api/nodes/{id}/inventory
# (web/src/api.ts:507). Probe the literal path once so the route-name
# discrepancy is in the evidence, not just in the doc.
ROUTE_CODE=$(api_get "$BASE_B" "$JAR_B" /api/v1/inventory "$TMP/b-v1-inventory-route.json" || true)
info "route note: GET /api/v1/inventory -> ${ROUTE_CODE:-no-status} (not a panel route; inventory is /api/nodes/{id}/inventory)"

# ---------------------------------------------------------------------------
printf '\n== 7. primary assertions (unmodified flow) ==\n'
A_INV_CODE=$(api_get "$BASE_A" "$JAR_A" "/api/nodes/$NODE_ID/inventory" "$TMP/a-inv.json" || true)
if [ "$A_INV_CODE" = "200" ] && jq -e --arg node "$NODE_ID" \
	'.ok == true and .data.node_id == $node and (.data.host.hostname | length > 0)' "$TMP/a-inv.json" >/dev/null 2>&1; then
	ok "panel A GET /api/nodes/$NODE_ID/inventory -> 200 (static agent token)"
	info "panel A inventory body: $(jq -c '{ok,request_id,node_id:.data.node_id,host:.data.host.hostname,counts:.data.counts}' "$TMP/a-inv.json")"
else
	cat "$TMP/a-inv.json" 2>/dev/null >&2 || true
	fail "panel A inventory -> ${A_INV_CODE:-no-status}, want 200"
fi

B_INV_CODE=$(api_get "$BASE_B" "$JAR_B" "/api/nodes/$NODE_ID/inventory" "$TMP/b-inv.json" || true)
if [ "$B_INV_CODE" = "200" ] && jq -e --arg node "$NODE_ID" \
	'.ok == true and .data.node_id == $node and (.data.host.hostname | length > 0)' "$TMP/b-inv.json" >/dev/null 2>&1; then
	ok "panel B GET /api/nodes/$NODE_ID/inventory -> 200 (durable agent_api_addr + read-only JWT)"
	info "panel B inventory body: $(jq -c '{ok,request_id,node_id:.data.node_id,error}' "$TMP/b-inv.json")"
else
	B_INV_ERROR=$(jq -r '.error.code + ": " + .error.message' "$TMP/b-inv.json" 2>/dev/null || true)
	fail "panel B inventory -> ${B_INV_CODE:-no-status} (${B_INV_ERROR:-no error body}), want 200"
	info "panel B inventory body: $(cat "$TMP/b-inv.json" 2>/dev/null || true)"
fi

B_APPS_CODE=$(api_get "$BASE_B" "$JAR_B" /api/v1/apps "$TMP/b-apps.json" || true)
if [ "$B_APPS_CODE" = "200" ] && jq -e '.ok == true and (.data.items | type == "array")' "$TMP/b-apps.json" >/dev/null 2>&1; then
	ok "panel B GET /api/v1/apps -> 200 (read-only JWT)"
	info "panel B apps body: $(jq -c '{ok,request_id,items:(.data.items|length),error}' "$TMP/b-apps.json")"
else
	B_APPS_ERROR=$(jq -r '.error.code + ": " + .error.message' "$TMP/b-apps.json" 2>/dev/null || true)
	fail "panel B GET /api/v1/apps -> ${B_APPS_CODE:-no-status} (${B_APPS_ERROR:-no error body}), want 200"
	info "panel B apps body: $(cat "$TMP/b-apps.json" 2>/dev/null || true)"
fi

B_REFRESH_CODE=$(auth_json "$BASE_B" "$JAR_B" "$TMP/b-refresh.json" POST /api/v1/apps/index/refresh '' || true)
if [ "$B_REFRESH_CODE" = "403" ] && jq -e \
	'.error.code == "scope_denied" and (.error.message | contains("read-only"))' "$TMP/b-refresh.json" >/dev/null 2>&1; then
	ok "panel B POST /api/v1/apps/index/refresh -> 403 scope_denied (read-only panel client)"
	info "panel B refresh body: $(cat "$TMP/b-refresh.json")"
else
	B_REFRESH_BODY=$(cat "$TMP/b-refresh.json" 2>/dev/null || true)
	fail "panel B POST /api/v1/apps/index/refresh -> ${B_REFRESH_CODE:-no-status} ($B_REFRESH_BODY), want 403 scope_denied"
	info "panel B refresh body: $B_REFRESH_BODY"
fi

# Panel B's log is the place a token or a private key would leak. Check for a
# compact JWT, PEM private keys, the panel key path and the word seed.
B_LOG=$(docker logs "$CONTAINER_B" 2>&1 || true)
if printf '%s' "$B_LOG" | grep -Eq 'eyJ[A-Za-z0-9_-]{10,}\.|BEGIN [A-Z ]*PRIVATE KEY|panel_ed25519\.key|private_key|seed='; then
	printf '%s\n' "$B_LOG" | grep -En 'eyJ[A-Za-z0-9_-]{10,}\.|BEGIN [A-Z ]*PRIVATE KEY|panel_ed25519\.key|private_key|seed=' >&2 || true
	fail "panel B log contains token/private-key material"
else
	ok "panel B log carries no JWT, private key, panel key path or seed marker"
fi

# ---------------------------------------------------------------------------
printf '\n== 8. root cause of the primary failure ==\n'
if [ "$PRIMARY_FAILED" = "1" ] && [ "$DB_HELPER_OK" = "1" ]; then
	PANEL_DB_CHECK=$(docker run --rm -v "$VOLUME:$PANEL_ROOT" \
		--entrypoint /usr/local/bin/p5b-second-db "$IMAGE" -db "$PANEL_ROOT/state/saopanel.db" || true)
	AGENT_DB_CHECK=$(docker run --rm -v "$VOLUME:$PANEL_ROOT" \
		--entrypoint /usr/local/bin/p5b-second-db "$IMAGE" -db "$PANEL_ROOT/state/node.db" || true)
	info "panel database state/saopanel.db: $PANEL_DB_CHECK"
	info "agent database state/node.db: $AGENT_DB_CHECK"
	if [ "$PANEL_DB_CHECK" = "table=missing" ]; then
		fail "panel DB has no node_api_addrs table: migrations/node/0042_node_api_addrs.sql is applied to the agent DB (store.OpenNode) but not to the panel DB (store.Open embeds only migrations/*.sql); internal/core/nodehub/registry_apiaddr.go writes it in the panel DB"
	fi
else
	info "root-cause probe skipped (primary passed or diagnostic helper unavailable)"
fi

# ---------------------------------------------------------------------------
printf '\n== 9. diagnostic: supply the missing durable row and exercise the JWT ==\n'
if [ "$DIAGNOSTIC" != "1" ] || [ "$DB_HELPER_OK" != "1" ] || [ "$PRIMARY_FAILED" != "1" ]; then
	info "diagnostic branch skipped (DIAGNOSTIC=$DIAGNOSTIC DB_HELPER_OK=$DB_HELPER_OK PRIMARY_FAILED=$PRIMARY_FAILED)"
else
	warn "DIAGNOSTIC ONLY: inserting the node_api_addrs row the panel migration never created; this does not make the unmodified flow pass"
	DOCKER_DIAG=$(docker run --rm -v "$VOLUME:$PANEL_ROOT" \
		--entrypoint /usr/local/bin/p5b-second-db "$IMAGE" \
		-db "$PANEL_ROOT/state/saopanel.db" -node "$NODE_ID" -addr "http://$AGENT_LISTEN" -fix) ||
		die "diagnostic durable-address insert failed"
	info "diagnostic insert: $DOCKER_DIAG"

	D_INV_CODE=$(api_get "$BASE_B" "$JAR_B" "/api/nodes/$NODE_ID/inventory" "$TMP/diag-b-inv.json" || true)
	if [ "$D_INV_CODE" = "200" ] && jq -e --arg node "$NODE_ID" \
		'.ok == true and .data.node_id == $node' "$TMP/diag-b-inv.json" >/dev/null 2>&1; then
		ok "DIAGNOSTIC panel B GET /api/nodes/$NODE_ID/inventory -> 200 after the missing row is supplied"
		info "DIAGNOSTIC panel B inventory body: $(jq -c '{ok,request_id,node_id:.data.node_id,error}' "$TMP/diag-b-inv.json")"
	else
		cat "$TMP/diag-b-inv.json" 2>/dev/null >&2 || true
		fail "DIAGNOSTIC panel B inventory -> ${D_INV_CODE:-no-status}, want 200"
	fi

	D_APPS_CODE=$(api_get "$BASE_B" "$JAR_B" /api/v1/apps "$TMP/diag-b-apps.json" || true)
	if [ "$D_APPS_CODE" = "200" ] && jq -e '.ok == true and (.data.items | type == "array")' "$TMP/diag-b-apps.json" >/dev/null 2>&1; then
		ok "DIAGNOSTIC panel B GET /api/v1/apps -> 200 after the missing row is supplied"
		info "DIAGNOSTIC panel B apps body: $(jq -c '{ok,request_id,items:(.data.items|length),error}' "$TMP/diag-b-apps.json")"
	else
		cat "$TMP/diag-b-apps.json" 2>/dev/null >&2 || true
		fail "DIAGNOSTIC panel B GET /api/v1/apps -> ${D_APPS_CODE:-no-status}, want 200"
	fi

	D_REFRESH_CODE=$(auth_json "$BASE_B" "$JAR_B" "$TMP/diag-b-refresh.json" POST /api/v1/apps/index/refresh '' || true)
	if [ "$D_REFRESH_CODE" = "403" ] && jq -e \
		'.error.code == "scope_denied" and (.error.message | contains("read-only"))' "$TMP/diag-b-refresh.json" >/dev/null 2>&1; then
		ok "DIAGNOSTIC panel B POST /api/v1/apps/index/refresh -> 403 scope_denied (read-only panel client)"
		info "DIAGNOSTIC panel B refresh body: $(cat "$TMP/diag-b-refresh.json")"
	else
		cat "$TMP/diag-b-refresh.json" 2>/dev/null >&2 || true
		fail "DIAGNOSTIC panel B POST /api/v1/apps/index/refresh -> ${D_REFRESH_CODE:-no-status}, want 403 scope_denied"
	fi

	# With the static token unreadable to panel A, a panel B read that still
	# succeeds proves B used its client JWT, not the shared static token.
	TOKEN_HIDDEN=1
	docker exec -u 0 "$CONTAINER_A" chmod 0000 "$AGENT_TOKEN" || die "cannot hide the static agent token"
	A_NO_TOKEN_CODE=$(api_get "$BASE_A" "$JAR_A" "/api/nodes/$NODE_ID/inventory" "$TMP/diag-a-notoken.json" || true)
	B_NO_TOKEN_CODE=$(api_get "$BASE_B" "$JAR_B" "/api/nodes/$NODE_ID/inventory" "$TMP/diag-b-notoken.json" || true)
	if [ "$A_NO_TOKEN_CODE" != "200" ] && [ "$B_NO_TOKEN_CODE" = "200" ]; then
		ok "DIAGNOSTIC with etc/agent/api.token mode 0000: panel A inventory -> $A_NO_TOKEN_CODE, panel B inventory -> 200 (B does not use the static token)"
	else
		fail "DIAGNOSTIC static-token isolation failed: panel A -> $A_NO_TOKEN_CODE, panel B -> $B_NO_TOKEN_CODE"
	fi
	docker exec -u 0 "$CONTAINER_A" chmod 0640 "$AGENT_TOKEN" || die "cannot restore the static agent token"
	docker exec -u 0 "$CONTAINER_A" chown root:saopanel "$AGENT_TOKEN" || die "cannot restore the static agent token owner"
	TOKEN_HIDDEN=0
	ok "DIAGNOSTIC static agent token restored (0640 root:saopanel)"

	# The panel's POST is refused locally before the agent is called. The agent's
	# own method gate is proven separately with the JWT the helper signed.
	umask 077
	{ printf 'Authorization: Bearer '; cat "$TMP/jwt.readonly"; printf '\n'; } >"$TMP/jwt.hdr"
	chmod 0600 "$TMP/jwt.hdr"
	D_AGENT_GET=$(curl -sS --max-time 10 -o "$TMP/diag-agent-caps.json" -w '%{http_code}' \
		-H "@$TMP/jwt.hdr" "http://$AGENT_LISTEN/v1/capabilities" || true)
	if [ "$D_AGENT_GET" = "200" ] && jq -e --arg node "$NODE_ID" \
		'.ok == true and .data.node_id == $node' "$TMP/diag-agent-caps.json" >/dev/null 2>&1; then
		ok "DIAGNOSTIC agent GET /v1/capabilities with the client JWT -> 200 (no static token sent)"
	else
		cat "$TMP/diag-agent-caps.json" 2>/dev/null >&2 || true
		fail "DIAGNOSTIC agent JWT GET /v1/capabilities -> ${D_AGENT_GET:-no-status}, want 200"
	fi
	D_AGENT_POST=$(curl -sS --max-time 10 -o "$TMP/diag-agent-post.json" -w '%{http_code}' \
		-X POST -H "@$TMP/jwt.hdr" "http://$AGENT_LISTEN/v1/apps/index/refresh" || true)
	if [ "$D_AGENT_POST" = "403" ] && jq -e \
		'.error.code == "scope_denied" and .error.details.reason == "read_only_client"' "$TMP/diag-agent-post.json" >/dev/null 2>&1; then
		ok "DIAGNOSTIC agent POST /v1/apps/index/refresh with the client JWT -> 403 scope_denied details.reason=read_only_client"
		info "DIAGNOSTIC agent POST body: $(cat "$TMP/diag-agent-post.json")"
	else
		cat "$TMP/diag-agent-post.json" 2>/dev/null >&2 || true
		fail "DIAGNOSTIC agent JWT POST -> ${D_AGENT_POST:-no-status}, want 403 scope_denied/read_only_client"
	fi

	# The durable address is what panel B used; show the successful agent call in
	# panel B's own log. This line is emitted at debug level by the BFF.
	B_AGENT_CALL=$(docker logs "$CONTAINER_B" 2>&1 | grep 'agent api response' | tail -1 || true)
	if [ -n "$B_AGENT_CALL" ]; then
		ok "DIAGNOSTIC panel B log: $B_AGENT_CALL"
	else
		warn "panel B log has no 'agent api response' debug line"
	fi
fi

# ---------------------------------------------------------------------------
printf '\n== result ==\n'
if [ "$PRIMARY_FAILED" = "1" ]; then
	printf 'RESULT FAIL: the unmodified second-panel flow did not pass; see the FAIL lines and the DIAGNOSTIC section above.\n'
	if [ "$KEEP" = "1" ]; then
		printf 'kept: containers=%s,%s,%s volume=%s image=%s\n' \
			"$CONTAINER_A" "$CONTAINER_B" "$AGENT" "$VOLUME" "$IMAGE"
	fi
	EXPECTED_RESULT=1
	exit 1
fi
ok "P5b second-panel read-only JWT acceptance passed"
if [ "$KEEP" = "1" ]; then
	printf 'kept: containers=%s,%s,%s volume=%s image=%s\n' \
		"$CONTAINER_A" "$CONTAINER_B" "$AGENT" "$VOLUME" "$IMAGE"
fi
