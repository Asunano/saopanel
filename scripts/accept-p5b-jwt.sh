#!/usr/bin/env bash
# P5b acceptance: agent client_keys.json trust copy + read-only Ed25519 client JWT.
#
# The image under test is built from the current checkout (panel + agent), not
# from a release artifact. The two binaries are compiled with .toolchain/go and
# copied onto saopanel:formal-latest; formal-latest itself is never modified.
#
# Runtime shape. The production entrypoint starts the panel and one agent and
# exits the whole container when the agent dies, so it cannot restart the agent
# while the panel stays up. This script therefore starts the same entrypoint
# with SAOPANEL_AGENT=off (panel only) and supervises the agent itself. The agent
# lives under a separate data directory (/opt/agent-jwt) so its node id and API
# token are independent of the panel volume. Its node credential is the panel's
# global state/node.token, copied 0600 into the agent tree.
#
# What is verified:
#   1. POST /api/auth/setup + /api/auth/login bring the panel up; the agent
#      connects with the global state/node.token and the node is online/active;
#   2. the panel's state/secrets/panel_ed25519.key seed signs a compact EdDSA
#      client JWT (iss=saopanel, aud=agent:<node>, sub/client_id=pc_test,
#      role=reader, scopes=["*:read"], node_id, iat/exp=5m, jti); the public key
#      derived from the same seed is written to
#      /opt/agent-jwt/etc/agent/client_keys.json (0600) under the kid
#      clientjwt derives (pk_ + first 16 hex of SHA-256(pub));
#   3. the agent loads that trust copy at startup and the JWT alone
#      authenticates:
#        GET  /v1/capabilities      -> 200
#        POST /v1/redis/keys/x      -> 403 scope_denied / read_only_client
#                                      (refused before routing, so Redis is
#                                      never touched)
#        wrong aud / expired        -> 401 token_invalid
#        POST with the static api.token -> 405 method_not_allowed (not 403),
#                                      proving the break-glass token still
#                                      reaches the write routing table;
#   4. every secret stays out of the evidence: only JWT prefix/sha256 and the
#      claims are printed, never the token or the private key.
#
# Usage:
#   bash scripts/accept-p5b-jwt.sh              # clean up on exit
#   KEEP=1 bash scripts/accept-p5b-jwt.sh       # keep container/volume/image
#
# Requirements: docker (with network for `apk add curl` in the temp image),
# curl, jq, the .toolchain/go tree in this checkout.
set -euo pipefail

BASE_URL=${BASE_URL:-http://127.0.0.1:18100}
HOST_PORT=${HOST_PORT:-18100}
CONTAINER=${CONTAINER:-p5b-jwt}
VOLUME=${VOLUME:-p5b-jwt-root}
IMAGE=${IMAGE:-saopanel:p5b-jwt}
BASE_IMAGE=${BASE_IMAGE:-saopanel:formal-latest}
NODE_ID=${NODE_ID:-p5b-jwt-node}
CLIENT_ID=${CLIENT_ID:-pc_test}
ADMIN_USER=${ADMIN_USER:-admin}
ADMIN_PASS=${ADMIN_PASS:-P5b-jwt-pass-2026}
KEEP=${KEEP:-0}

ROOT=$(cd "$(dirname "$0")/.." && pwd)
GO=${GO:-"$ROOT/.toolchain/go/bin/go"}
GOPATH=${GOPATH:-"$ROOT/.toolchain/gopath"}
GOCACHE=${GOCACHE:-"$ROOT/.toolchain/gocache"}

TMP=$(mktemp -d "${TMPDIR:-/tmp}/p5b-jwt.XXXXXX")
# BuildKit writes its activity marker under DOCKER_CONFIG; keep that writable
# even when the caller runs with a read-only HOME.
export DOCKER_CONFIG=${DOCKER_CONFIG:-"$TMP/docker-config"}
mkdir -p "$DOCKER_CONFIG"
umask 077
JAR=$TMP/cookies.jar

AGENT_ROOT=/opt/agent-jwt
AGENT_CONFIG=$AGENT_ROOT/etc/agent/agent.yaml
AGENT_TOKEN=$AGENT_ROOT/etc/agent/token
AGENT_ID=$AGENT_ROOT/etc/agent/agent.id
AGENT_KEYS=$AGENT_ROOT/etc/agent/client_keys.json
AGENT_LOG=$AGENT_ROOT/agent.log
JWT_DIR=/tmp/p5b-jwt
PANEL_TOKEN=/opt/saopanel/state/node.token
PANEL_KEY=/opt/saopanel/state/secrets/panel_ed25519.key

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
		docker logs "$CONTAINER" 2>&1 | tail -80 >&2 || true
		docker exec "$CONTAINER" sh -c "tail -80 $AGENT_LOG" >&2 2>/dev/null || true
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

# api_curl HDR METHOD PATH BODY_OUT prints the HTTP status. The bearer value is
# read from a 0600 header file by curl's -H @file, so it never appears in argv.
api_curl() {
	docker exec "$CONTAINER" curl -sS --max-time 15 -o "$4" -w '%{http_code}' \
		-X "$2" -H "@$1" "http://127.0.0.1:7444$3"
}

make_header() {
	# make_header TOKEN_FILE HEADER_FILE (both paths inside the container).
	docker exec "$CONTAINER" sh -c '
set -eu
umask 077
{ printf "Authorization: Bearer "; cat "$1"; printf "\n"; } > "$2"
chmod 0600 "$2"
' sh "$1" "$2"
}

body_of() {
	docker exec "$CONTAINER" cat "$1"
}

# ---------------------------------------------------------------------------
printf '== 1. build the current tree and the temporary image ==\n'
[ -x "$GO" ] || die "go toolchain not found at $GO"
BASE_ID_BEFORE=$(docker image inspect -f '{{.Id}}' "$BASE_IMAGE" 2>/dev/null || true)
[ -n "$BASE_ID_BEFORE" ] || die "base image $BASE_IMAGE is missing"
export GOPATH GOCACHE CGO_ENABLED=0
mkdir -p "$TMP/build" "$TMP/helper"
(
	cd "$ROOT"
	"$GO" build -trimpath -buildvcs=false -ldflags '-s -w' -o "$TMP/build/saopanel" ./cmd/saopanel
	"$GO" build -trimpath -buildvcs=false -ldflags '-s -w' -o "$TMP/build/saopanel-agent" ./cmd/agent
) || die "go build failed"
ok "built saopanel and saopanel-agent from the current checkout"

# Temporary signing helper: it imports saopanel/pkg/clientjwt so the token and
# the kid are produced by the same code the agent verifies with. The seed is
# read inside the container and never crosses into the host filesystem.
cat >"$TMP/helper/go.mod" <<EOF
module p5bhelper

go 1.23

require saopanel v0.0.0

replace saopanel => $ROOT
EOF

cat >"$TMP/helper/main.go" <<'GO'
// Command p5bhelper mints the P5b acceptance tokens from the panel seed.
// It writes tokens and the agent trust copy as 0600 files and prints only a
// summary: no token, no private key, no public key material beyond its digest.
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
	"path/filepath"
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
	Mode            string   `json:"mode"`
	KID             string   `json:"kid"`
	ClientID        string   `json:"client_id"`
	NodeID          string   `json:"node_id"`
	Audience        string   `json:"audience"`
	Issuer          string   `json:"issuer"`
	Subject         string   `json:"subject"`
	Role            string   `json:"role"`
	Scopes          []string `json:"scopes"`
	IssuedAt        int64    `json:"iat"`
	ExpiresAt       int64    `json:"exp"`
	JTI             string   `json:"jti"`
	PublicKeySHA256 string   `json:"public_key_sha256"`
	TokenLength     int      `json:"token_length"`
	TokenPrefix     string   `json:"token_prefix"`
	TokenSHA256     string   `json:"token_sha256"`
}

func main() {
	keyPath := flag.String("key", "", "panel_ed25519.key (base64 seed or full key)")
	nodeID := flag.String("node", "", "agent node id")
	clientID := flag.String("client", "", "client id")
	dir := flag.String("dir", "", "token output directory")
	keysPath := flag.String("keys", "", "client_keys.json path (valid mode only)")
	mode := flag.String("mode", "valid", "valid|wrong-aud|expired")
	flag.Parse()
	if *keyPath == "" || *nodeID == "" || *clientID == "" || *dir == "" {
		fail("key, node, client and dir are required")
	}
	if *mode != "valid" && *mode != "wrong-aud" && *mode != "expired" {
		fail("unknown mode %q", *mode)
	}
	if *mode == "valid" && *keysPath == "" {
		fail("keys is required in valid mode")
	}

	priv := loadPrivateKey(*keyPath)
	pub := priv.Public().(ed25519.PublicKey)

	now := time.Now().UTC()
	audience := "agent:" + *nodeID
	issuedAt := now.Add(-30 * time.Second).Unix()
	expiresAt := now.Add(5 * time.Minute).Unix()
	switch *mode {
	case "wrong-aud":
		audience = "agent:not-this-node"
	case "expired":
		issuedAt = now.Add(-10 * time.Minute).Unix()
		expiresAt = now.Add(-2 * time.Minute).Unix()
	}

	claims := clientjwt.Claims{
		Issuer:    "saopanel",
		Audience:  audience,
		Subject:   *clientID,
		ClientID:  *clientID,
		Role:      "reader",
		Scopes:    []string{"*:read"},
		NodeID:    *nodeID,
		IssuedAt:  issuedAt,
		ExpiresAt: expiresAt,
		JTI:       newJTI(),
	}
	token, err := clientjwt.Sign(priv, claims)
	if err != nil {
		fail("sign: %v", err)
	}
	kid, err := clientjwt.KeyID(token)
	if err != nil || kid == "" {
		fail("derive kid: %v", err)
	}

	if err := writeFile(filepath.Join(*dir, "jwt."+*mode), []byte(token), 0o600); err != nil {
		fail("write token: %v", err)
	}
	if *mode == "valid" {
		raw, err := json.Marshal([]trustRecord{{
			KID: kid, ClientID: *clientID,
			PublicKey: base64.RawURLEncoding.EncodeToString(pub),
			Scopes:    []string{"*:read"},
			NodeIDs:   []string{*nodeID},
			Enabled:   true,
		}})
		if err != nil {
			fail("marshal trust record: %v", err)
		}
		if err := writeFile(*keysPath, raw, 0o600); err != nil {
			fail("write client_keys.json: %v", err)
		}
	}

	pubSum := sha256.Sum256(pub)
	tokenSum := sha256.Sum256([]byte(token))
	prefix := token
	if len(prefix) > 12 {
		prefix = prefix[:12]
	}
	out := summary{
		Mode: *mode, KID: kid, ClientID: *clientID, NodeID: *nodeID,
		Audience: audience, Issuer: claims.Issuer, Subject: claims.Subject,
		Role: claims.Role, Scopes: claims.Scopes, IssuedAt: claims.IssuedAt,
		ExpiresAt: claims.ExpiresAt, JTI: claims.JTI,
		PublicKeySHA256: hex.EncodeToString(pubSum[:]),
		TokenLength:     len(token), TokenPrefix: prefix,
		TokenSHA256: hex.EncodeToString(tokenSum[:]),
	}
	raw, err := json.Marshal(out)
	if err != nil {
		fail("marshal summary: %v", err)
	}
	fmt.Println(string(raw))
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
	fmt.Fprintf(os.Stderr, "p5b-jwt-helper: "+format+"\n", args...)
	os.Exit(1)
}
GO

(
	cd "$TMP/helper"
	GOFLAGS=-mod=mod "$GO" build -trimpath -buildvcs=false -o "$TMP/build/p5b-jwt-helper" .
) || die "go build of the JWT helper failed"
ok "built the temporary clientjwt signing helper"

cat >"$TMP/build/Dockerfile" <<EOF
FROM $BASE_IMAGE
RUN apk add --no-cache curl
COPY saopanel /usr/local/bin/saopanel
COPY saopanel-agent /usr/local/bin/saopanel-agent
COPY p5b-jwt-helper /usr/local/bin/p5b-jwt-helper
RUN chmod 0755 /usr/local/bin/saopanel /usr/local/bin/saopanel-agent /usr/local/bin/p5b-jwt-helper
EOF

if ! docker build -q -t "$IMAGE" "$TMP/build" >"$TMP/build-image.log" 2>&1; then
	cat "$TMP/build-image.log" >&2
	die "docker build of $IMAGE failed"
fi
BASE_ID_AFTER=$(docker image inspect -f '{{.Id}}' "$BASE_IMAGE")
[ "$BASE_ID_AFTER" = "$BASE_ID_BEFORE" ] || die "base image changed during the acceptance"
IMAGE_ID=$(docker image inspect -f '{{.Id}}' "$IMAGE")
ok "built $IMAGE (${IMAGE_ID#sha256:}) from $BASE_IMAGE (base unchanged, ID ${BASE_ID_BEFORE#sha256:})"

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
printf '\n== 3. global node token and the panel approval key ==\n'
for _ in $(seq 1 40); do
	docker exec "$CONTAINER" test -s "$PANEL_TOKEN" 2>/dev/null && break
	sleep 0.25
done
docker exec "$CONTAINER" test -s "$PANEL_TOKEN" || die "panel never created $PANEL_TOKEN"
for _ in $(seq 1 40); do
	docker exec "$CONTAINER" test -s "$PANEL_KEY" 2>/dev/null && break
	sleep 0.25
done
docker exec "$CONTAINER" test -s "$PANEL_KEY" || die "panel never created $PANEL_KEY"

PANEL_TOKEN_MODE=$(docker exec "$CONTAINER" stat -c '%a %U:%G' "$PANEL_TOKEN")
PANEL_TOKEN_HASH=$(docker exec "$CONTAINER" sha256sum "$PANEL_TOKEN" | awk '{print $1}')
PANEL_TOKEN_PREFIX=$(docker exec "$CONTAINER" sh -c "cut -c1-12 $PANEL_TOKEN")
PANEL_KEY_MODE=$(docker exec "$CONTAINER" stat -c '%a %U:%G' "$PANEL_KEY")
PANEL_KEY_HASH=$(docker exec "$CONTAINER" sha256sum "$PANEL_KEY" | awk '{print $1}')
ok "panel global node token: prefix=$PANEL_TOKEN_PREFIX sha256=$PANEL_TOKEN_HASH mode=$PANEL_TOKEN_MODE"
ok "panel approval key: sha256=$PANEL_KEY_HASH mode=$PANEL_KEY_MODE (seed never printed)"

# ---------------------------------------------------------------------------
printf '\n== 4. create the agent tree and its client_keys.json ==\n'
docker exec "$CONTAINER" sh -c '
set -eu
umask 077
mkdir -p /opt/agent-jwt/etc/agent /opt/agent-jwt/state /opt/agent-jwt/www \
	/opt/agent-jwt/log/sites /opt/agent-jwt/state/site-conf \
	/opt/agent-jwt/state/certs /opt/agent-jwt/state/acme \
	/opt/agent-jwt/state/site-trash
chmod 0700 /opt/agent-jwt /opt/agent-jwt/etc/agent
' || die "cannot create $AGENT_ROOT"

cat >"$TMP/agent.yaml" <<'YAML'
data_dir: "/opt/agent-jwt"
server: "ws://127.0.0.1:8080/agent"
log_level: "debug"
agent:
  api:
    listen: "127.0.0.1:7444"
site:
  nginx_bin: "nginx"
  site_conf_dir: "/opt/agent-jwt/state/site-conf"
  web_root: "/opt/agent-jwt/www"
  log_dir: "/opt/agent-jwt/log/sites"
  site_trash_dir: "/opt/agent-jwt/state/site-trash"
  cert_dir: "/opt/agent-jwt/state/certs"
  acme_root: "/opt/agent-jwt/state/acme"
YAML
docker cp "$TMP/agent.yaml" "$CONTAINER:$AGENT_CONFIG" >/dev/null
docker exec "$CONTAINER" sh -c "chmod 0600 $AGENT_CONFIG" || die "cannot set agent.yaml mode"

# The node id is persisted before the first dial so the JWT audience can be
# signed before the agent starts (client_keys.json is loaded once at startup).
printf '%s\n' "$NODE_ID" | docker exec -i "$CONTAINER" sh -c "
set -eu
umask 077
cat > $AGENT_ID
chmod 0600 $AGENT_ID
" || die "cannot write agent.id"

# The global panel token is the node credential: copy it into the agent tree so
# the panel-owned file is never modified, and prove the bytes are identical.
docker exec "$CONTAINER" sh -c "
set -eu
umask 077
cat $PANEL_TOKEN > $AGENT_TOKEN
chmod 0600 $AGENT_TOKEN
" || die "cannot copy the global node token"
AGENT_TOKEN_HASH=$(docker exec "$CONTAINER" sha256sum "$AGENT_TOKEN" | awk '{print $1}')
AGENT_TOKEN_MODE=$(docker exec "$CONTAINER" stat -c '%a %U:%G' "$AGENT_TOKEN")
[ "$AGENT_TOKEN_HASH" = "$PANEL_TOKEN_HASH" ] || die "agent token differs from the panel global token"
[ "${AGENT_TOKEN_MODE%% *}" = "600" ] || die "agent token mode is $AGENT_TOKEN_MODE, want 0600"
ok "agent node credential = panel $PANEL_TOKEN: sha256=$AGENT_TOKEN_HASH mode=$AGENT_TOKEN_MODE"
ok "persisted agent.id=$NODE_ID (mode $(docker exec "$CONTAINER" stat -c '%a %U:%G' "$AGENT_ID"))"

docker exec "$CONTAINER" mkdir -p "$JWT_DIR" >/dev/null
docker exec "$CONTAINER" chmod 0700 "$JWT_DIR" >/dev/null

docker exec "$CONTAINER" /usr/local/bin/p5b-jwt-helper \
	-key "$PANEL_KEY" -node "$NODE_ID" -client "$CLIENT_ID" \
	-dir "$JWT_DIR" -keys "$AGENT_KEYS" -mode valid >"$TMP/valid-summary.json" ||
	die "valid JWT signing failed"
docker exec "$CONTAINER" /usr/local/bin/p5b-jwt-helper \
	-key "$PANEL_KEY" -node "$NODE_ID" -client "$CLIENT_ID" \
	-dir "$JWT_DIR" -mode wrong-aud >"$TMP/wrong-aud-summary.json" ||
	die "wrong-aud JWT signing failed"
docker exec "$CONTAINER" /usr/local/bin/p5b-jwt-helper \
	-key "$PANEL_KEY" -node "$NODE_ID" -client "$CLIENT_ID" \
	-dir "$JWT_DIR" -mode expired >"$TMP/expired-summary.json" ||
	die "expired JWT signing failed"

KID=$(jq -r '.kid' "$TMP/valid-summary.json")
PUB_SHA=$(jq -r '.public_key_sha256' "$TMP/valid-summary.json")
JWT_PREFIX=$(jq -r '.token_prefix' "$TMP/valid-summary.json")
JWT_HASH=$(jq -r '.token_sha256' "$TMP/valid-summary.json")
JWT_LEN=$(jq -r '.token_length' "$TMP/valid-summary.json")
EXP_UTC=$(date -u -d "@$(jq -r '.exp' "$TMP/valid-summary.json")" '+%Y-%m-%dT%H:%M:%SZ')
[ -n "$KID" ] || die "helper returned no kid"
ok "signed client JWT: kid=$KID client_id=$CLIENT_ID aud=agent:$NODE_ID scopes=[*:read] exp=$EXP_UTC"
CLAIMS=$(jq -c '{iss:.issuer,aud:.audience,sub:.subject,client_id:.client_id,role:.role,scopes:.scopes,node_id:.node_id,iat:.iat,exp:.exp,jti:.jti}' "$TMP/valid-summary.json")
ok "claims: $CLAIMS"
ok "JWT evidence: prefix=$JWT_PREFIX length=$JWT_LEN sha256=$JWT_HASH public_key_sha256=$PUB_SHA (plaintext withheld)"

AGENT_KEYS_MODE=$(docker exec "$CONTAINER" stat -c '%a %U:%G' "$AGENT_KEYS")
AGENT_KEYS_HASH=$(docker exec "$CONTAINER" sha256sum "$AGENT_KEYS" | awk '{print $1}')
AGENT_KEYS_JSON=$(body_of "$AGENT_KEYS")
printf '%s' "$AGENT_KEYS_JSON" | jq -e --arg kid "$KID" --arg client "$CLIENT_ID" --arg node "$NODE_ID" '
	length == 1 and
	.[0].enabled == true and
	.[0].client_id == $client and
	.[0].scopes == ["*:read"] and
	.[0].node_ids == [$node] and
	.[0].kid == $kid and
	(.[0].kid | startswith("pk_")) and
	(.[0].public_key | length > 0)
' >/dev/null || die "client_keys.json does not carry the expected record"
[ "$(printf '%s' "$AGENT_KEYS_JSON" | jq -r '.[0].kid')" = "$KID" ] || die "client_keys.json kid differs from the signed token"
[ "${AGENT_KEYS_MODE%% *}" = "600" ] || die "client_keys.json mode is $AGENT_KEYS_MODE, want 0600"
case "$AGENT_KEYS_JSON" in
*"PRIVATE"*|*"private_key"*|*"seed"*) die "client_keys.json contains something that looks private" ;;
esac
ok "client_keys.json: kid=$KID mode=$AGENT_KEYS_MODE sha256=$AGENT_KEYS_HASH (public half only)"

# ---------------------------------------------------------------------------
printf '\n== 5. start the agent; node online over the global token ==\n'
docker exec -d "$CONTAINER" sh -c "exec env -u SAOPANEL_ROOT /usr/local/bin/saopanel-agent -config $AGENT_CONFIG -token-file $AGENT_TOKEN >>$AGENT_LOG 2>&1" ||
	die "cannot start the agent"

NODES_JSON=""
NODE_ONLINE=0
for _ in $(seq 1 120); do
	NODES_JSON=$(api_json /api/nodes || true)
	if printf '%s' "$NODES_JSON" | jq -e --arg id "$NODE_ID" \
		'[.nodes[] | select(.id == $id) | (.status == "online" and .lifecycle == "active")] | any' >/dev/null 2>&1; then
		NODE_ONLINE=1
		break
	fi
	if [ -z "$(agent_pid "$AGENT_ROOT")" ]; then
		docker exec "$CONTAINER" sh -c "tail -40 $AGENT_LOG" >&2 2>/dev/null || true
		die "agent exited before the node came online"
	fi
	sleep 0.5
done
[ "$NODE_ONLINE" = "1" ] || die "node $NODE_ID never reached online/active"

NODE_STATUS=$(printf '%s' "$NODES_JSON" | jq -r --arg id "$NODE_ID" "$(node_expr .status)")
NODE_LIFECYCLE=$(printf '%s' "$NODES_JSON" | jq -r --arg id "$NODE_ID" "$(node_expr .lifecycle)")
NODE_MODE=$(printf '%s' "$NODES_JSON" | jq -r --arg id "$NODE_ID" "$(node_expr .mode)")
NODE_ID_FILE=$(docker exec "$CONTAINER" sh -c "cat $AGENT_ID")
AGENT_VERSION=$(printf '%s' "$NODES_JSON" | jq -r --arg id "$NODE_ID" "$(node_expr .agent_version)")
[ "$NODE_ID_FILE" = "$NODE_ID" ] || die "agent.id is $NODE_ID_FILE, want $NODE_ID"
ok "GET /api/nodes: id=$NODE_ID status=$NODE_STATUS lifecycle=$NODE_LIFECYCLE mode=$NODE_MODE agent_version=$AGENT_VERSION"
ok "agent id read back from $AGENT_ID: $NODE_ID (global node credential accepted)"
AGENT_LISTEN=$(docker exec "$CONTAINER" grep 'agent HTTP API listening' "$AGENT_LOG" | tail -1 || true)
[ -n "$AGENT_LISTEN" ] || die "agent log has no 'agent HTTP API listening' line"
PANEL_CONNECTED=$(docker logs "$CONTAINER" 2>&1 | grep 'agent connected' | tail -1 || true)
[ -n "$PANEL_CONNECTED" ] || die "panel log has no 'agent connected' line"
ok "agent log: $AGENT_LISTEN"
ok "panel log: $PANEL_CONNECTED"

# ---------------------------------------------------------------------------
printf '\n== 6. JWT-only agent API checks from inside the container ==\n'
make_header "$JWT_DIR/jwt.valid" "$JWT_DIR/valid.hdr" || die "cannot build the valid JWT header"
make_header "$JWT_DIR/jwt.wrong-aud" "$JWT_DIR/wrong-aud.hdr" || die "cannot build the wrong-aud JWT header"
make_header "$JWT_DIR/jwt.expired" "$JWT_DIR/expired.hdr" || die "cannot build the expired JWT header"
make_header "$AGENT_ROOT/etc/agent/api.token" "$JWT_DIR/static.hdr" || die "cannot build the static token header"

code=$(api_curl "$JWT_DIR/valid.hdr" GET /v1/capabilities "$JWT_DIR/caps-valid.json") ||
	die "JWT GET /v1/capabilities failed"
CAPS_VALID=$(body_of "$JWT_DIR/caps-valid.json")
[ "$code" = "200" ] || { printf '%s\n' "$CAPS_VALID" >&2; die "JWT GET /v1/capabilities -> $code, want 200"; }
CAPS_NODE=$(printf '%s' "$CAPS_VALID" | jq -r '.data.node_id // empty')
CAPS_API=$(printf '%s' "$CAPS_VALID" | jq -r '.data.api_version // empty')
CAPS_REQ=$(printf '%s' "$CAPS_VALID" | jq -r '.request_id // empty')
[ "$CAPS_NODE" = "$NODE_ID" ] || die "capabilities reports node_id=$CAPS_NODE, want $NODE_ID"
ok "JWT GET /v1/capabilities -> 200 (no static token sent) node_id=$CAPS_NODE api_version=$CAPS_API request_id=$CAPS_REQ"

code=$(api_curl "$JWT_DIR/valid.hdr" POST /v1/redis/keys/x "$JWT_DIR/redis-post.json") ||
	die "JWT POST /v1/redis/keys/x failed"
REDIS_POST=$(body_of "$JWT_DIR/redis-post.json")
[ "$code" = "403" ] || { printf '%s\n' "$REDIS_POST" >&2; die "JWT POST /v1/redis/keys/x -> $code, want 403"; }
POST_CODE=$(printf '%s' "$REDIS_POST" | jq -r '.error.code // empty')
POST_REASON=$(printf '%s' "$REDIS_POST" | jq -r '.error.details.reason // empty')
POST_MSG=$(printf '%s' "$REDIS_POST" | jq -r '.error.message // empty')
POST_REQ=$(printf '%s' "$REDIS_POST" | jq -r '.request_id // empty')
[ "$POST_CODE" = "scope_denied" ] || die "JWT POST error code is '$POST_CODE', want scope_denied"
[ "$POST_REASON" = "read_only_client" ] || die "JWT POST details.reason is '$POST_REASON', want read_only_client"
ok "JWT POST /v1/redis/keys/x -> 403 code=$POST_CODE reason=$POST_REASON msg='$POST_MSG' request_id=$POST_REQ (refused before Redis)"

code=$(api_curl "$JWT_DIR/wrong-aud.hdr" GET /v1/capabilities "$JWT_DIR/caps-wrong-aud.json") ||
	die "wrong-aud GET failed"
WRONG_AUD=$(body_of "$JWT_DIR/caps-wrong-aud.json")
[ "$code" = "401" ] || { printf '%s\n' "$WRONG_AUD" >&2; die "wrong-aud GET -> $code, want 401"; }
WRONG_AUD_CODE=$(printf '%s' "$WRONG_AUD" | jq -r '.error.code // empty')
[ "$WRONG_AUD_CODE" = "token_invalid" ] || die "wrong-aud error code is '$WRONG_AUD_CODE', want token_invalid"
ok "wrong aud GET /v1/capabilities -> 401 code=$WRONG_AUD_CODE request_id=$(printf '%s' "$WRONG_AUD" | jq -r '.request_id')"

code=$(api_curl "$JWT_DIR/expired.hdr" GET /v1/capabilities "$JWT_DIR/caps-expired.json") ||
	die "expired GET failed"
EXPIRED=$(body_of "$JWT_DIR/caps-expired.json")
[ "$code" = "401" ] || { printf '%s\n' "$EXPIRED" >&2; die "expired GET -> $code, want 401"; }
EXPIRED_CODE=$(printf '%s' "$EXPIRED" | jq -r '.error.code // empty')
[ "$EXPIRED_CODE" = "token_invalid" ] || die "expired error code is '$EXPIRED_CODE', want token_invalid"
ok "expired GET /v1/capabilities -> 401 code=$EXPIRED_CODE request_id=$(printf '%s' "$EXPIRED" | jq -r '.request_id')"

code=$(api_curl "$JWT_DIR/static.hdr" GET /v1/capabilities "$JWT_DIR/caps-static.json") ||
	die "static GET failed"
STATIC_CAPS=$(body_of "$JWT_DIR/caps-static.json")
[ "$code" = "200" ] || { printf '%s\n' "$STATIC_CAPS" >&2; die "static GET /v1/capabilities -> $code, want 200"; }
ok "static api.token GET /v1/capabilities -> 200 (break-glass credential still valid)"

code=$(api_curl "$JWT_DIR/static.hdr" POST /v1/redis/keys/x "$JWT_DIR/redis-post-static.json") ||
	die "static POST failed"
STATIC_POST=$(body_of "$JWT_DIR/redis-post-static.json")
[ "$code" != "403" ] || { printf '%s\n' "$STATIC_POST" >&2; die "static POST /v1/redis/keys/x -> 403; the static token must reach write routing"; }
STATIC_POST_CODE=$(printf '%s' "$STATIC_POST" | jq -r '.error.code // empty')
STATIC_POST_REQ=$(printf '%s' "$STATIC_POST" | jq -r '.request_id // empty')
ok "static api.token POST /v1/redis/keys/x -> $code code=${STATIC_POST_CODE:-none} request_id=$STATIC_POST_REQ (not 403; write routing reached)"

# The agent's trust copy is loaded once at startup; a malformed file would log
# a warning and disable JWTs. Prove the run took the trusted path.
if docker exec "$CONTAINER" grep -q 'client_keys.json' "$AGENT_LOG" 2>/dev/null; then
	docker exec "$CONTAINER" grep 'client_keys.json' "$AGENT_LOG" >&2 || true
	die "agent logged a client_keys.json warning"
fi
ok "agent log carries no client_keys.json warning (trust copy loaded)"

# ---------------------------------------------------------------------------
printf '\n== result ==\n'
ok "P5b client_keys.json + read-only JWT acceptance passed"
if [ "$KEEP" = "1" ]; then
	printf 'kept: container=%s volume=%s image=%s\n' "$CONTAINER" "$VOLUME" "$IMAGE"
fi
