#!/usr/bin/env bash
# P7 acceptance: prove the legacy shell is gone and the product still works.
#
# P7-0..P7-6 deleted the panel-owned domain modules (site, appstore, database,
# redis, file, cron, system, logs), the panel job queue and the legacy tables.
# The pages survived because navigation moved to the static panelnav catalog;
# the abilities survived because the agent owns them and the panel proxies
# /api/v1. This script asserts exactly that end state:
#
#   1. a fresh installation root, setup and login
#   2. /api/modules has the 16 pages, and the 8 deleted modules are pages only
#   3. every old /api/<domain> route is a 404 not_found (GET and POST)
#   4. /api/jobs is gone while /api/v1/jobs is the agent read surface
#   5. files/sites/apps/database/cron/logs v1 reads stay 200; writes run where
#      the environment can execute them (see SKIP lines)
#   6. the panel database has none of the 15 dropped tables and still has the
#      node/client-key tables; migration 0044 is recorded as applied
#   7. config example/README carry no migrate.*/site.source/appstore.source and
#      web/src calls no /api/file or /api/jobs URL
#   8. containers, volumes, images and the work directory are removed again
#
# Docker is preferred. The image is built from the local alpine base and the
# host-built static binaries, so it needs no network. When Docker is unavailable
# or the base image cannot be obtained, the script runs the same checks against
# host binaries and says so; it never turns partial coverage into PASS.
#
#   scripts/accept-p7.sh                 # docker if possible, else host
#   MODE=host scripts/accept-p7.sh       # force the host binary path
#   MODE=docker scripts/accept-p7.sh     # fail instead of falling back
#   SAOPANEL_P7_IMAGE=saopanel:custom scripts/accept-p7.sh
#   KEEP=1 scripts/accept-p7.sh          # keep runtime and work dir for debug
#
# Requires bash, curl, python3 and a Go toolchain (the repository's
# .toolchain/go is used when go is not on PATH). It does not need the sqlite3
# binary: build/p7-accept/probe reads the database through modernc.org/sqlite.
set -uo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
cd "$ROOT" || exit 1

MODE_REQUEST=${MODE:-auto}
KEEP=${KEEP:-0}
ADMIN_PASS=${ADMIN_PASS:-P7-accept-123456}
BASE_IMAGE=${BASE_IMAGE:-alpine:3.20}
WORK=$ROOT/build/p7-accept
JAR=$WORK/jar
BODY=$WORK/body
RUN_ID=$$
CONTAINER=${CONTAINER:-p7-accept-$RUN_ID}
VOLUME=${VOLUME:-p7-accept-$RUN_ID}
IMAGE=${SAOPANEL_P7_IMAGE:-saopanel:p7-accept-$RUN_ID}
IMAGE_OWNED=0
MODE=
BASE_URL=
PANEL_ROOT=
HOST_ROOT=
CONTAINER_STARTED=0
PANEL_PID=
AGENT_PID=
STOPPED=0
PORT=${PORT:-}

PASSES=0 FAILS=0 SKIPS=0 CHECKS=0
pass() { CHECKS=$((CHECKS + 1)); PASSES=$((PASSES + 1)); echo "PASS  $*"; }
fail() { CHECKS=$((CHECKS + 1)); FAILS=$((FAILS + 1)); echo "FAIL  $*"; }
skip() { CHECKS=$((CHECKS + 1)); SKIPS=$((SKIPS + 1)); echo "SKIP  $*"; }
note() { echo "      $*"; }

# ---------------------------------------------------------------- environment

GO_BIN=$(command -v go 2>/dev/null || true)
if [ -z "$GO_BIN" ] && [ -x "$ROOT/.toolchain/go/bin/go" ]; then
	GO_BIN=$ROOT/.toolchain/go/bin/go
fi
if [ -d "$ROOT/.toolchain/gocache" ] && [ -z "${GOCACHE:-}" ]; then
	export GOCACHE=$ROOT/.toolchain/gocache
fi
if [ -d "$ROOT/.toolchain/gopath/pkg/mod" ] && [ -z "${GOMODCACHE:-}" ]; then
	export GOMODCACHE=$ROOT/.toolchain/gopath/pkg/mod
fi
export GOPROXY=${GOPROXY:-off}
export GOTOOLCHAIN=${GOTOOLCHAIN:-local}
export CGO_ENABLED=0
umask 0022

json_get() { # file, dotted path (dict keys and [n] indexes)
	python3 - "$1" "$2" <<'PY'
import json, sys
try:
    cur = json.load(open(sys.argv[1]))
except Exception:
    print("")
    raise SystemExit
for key in sys.argv[2].split("."):
    if not key:
        continue
    if key.endswith("]") and "[" in key:
        name, idx = key[:-1].split("[", 1)
        cur = cur.get(name) if isinstance(cur, dict) else None
        if not isinstance(cur, list) or int(idx) >= len(cur):
            print("")
            raise SystemExit
        cur = cur[int(idx)]
    else:
        cur = cur.get(key) if isinstance(cur, dict) else None
    if cur is None:
        print("")
        raise SystemExit
print(json.dumps(cur, separators=(",", ":")) if isinstance(cur, (dict, list)) else cur)
PY
}

pick_port() {
	python3 - <<'PY'
import socket
s = socket.socket()
s.bind(("127.0.0.1", 0))
print(s.getsockname()[1])
s.close()
PY
}

cleanup_docker() {
	docker rm -f "$CONTAINER" >/dev/null 2>&1 || true
	docker volume rm "$VOLUME" >/dev/null 2>&1 || true
	if [ "$IMAGE_OWNED" = 1 ]; then
		docker rmi -f "$IMAGE" >/dev/null 2>&1 || true
	fi
}

cleanup_host() {
	if [ -n "$PANEL_PID" ]; then kill -TERM "$PANEL_PID" >/dev/null 2>&1 || true; fi
	if [ -n "$AGENT_PID" ]; then kill -TERM "$AGENT_PID" >/dev/null 2>&1 || true; fi
	for _ in $(seq 1 20); do
		kill -0 "$PANEL_PID" >/dev/null 2>&1 || break
		sleep 0.1
	done
	if [ -n "$HOST_ROOT" ] && [ -d "$HOST_ROOT" ]; then rm -rf "$HOST_ROOT"; fi
}

cleanup() {
	if [ "$KEEP" = 1 ]; then
		echo "KEEP=1: runtime and $WORK left in place for debugging"
		return
	fi
	if [ "$MODE" = docker ]; then cleanup_docker; fi
	if [ "$MODE" = host ]; then cleanup_host; fi
	rm -rf "$WORK"
}

fatal() {
	echo "FATAL $*"
	echo "-------------------------------------------"
	echo "P7 ACCEPTANCE FAIL (startup): $*"
	exit 1
}

stop_runtime() {
	[ "$STOPPED" = 1 ] && return
	STOPPED=1
	if [ "$MODE" = docker ]; then
		docker stop -t 10 "$CONTAINER" >/dev/null 2>&1 || true
		return
	fi
	[ -n "$PANEL_PID" ] && kill -TERM "$PANEL_PID" >/dev/null 2>&1 || true
	[ -n "$AGENT_PID" ] && kill -TERM "$AGENT_PID" >/dev/null 2>&1 || true
	for _ in $(seq 1 50); do
		kill -0 "$PANEL_PID" >/dev/null 2>&1 || break
		sleep 0.1
	done
}

# ------------------------------------------------------------------- startup

build_tools() {
	echo "== build host binaries (static, so alpine can run them)"
	mkdir -p "$WORK/bin" "$WORK/docker" "$WORK/probe"
	"$GO_BIN" build -trimpath -o "$WORK/bin/saopanel" ./cmd/saopanel \
		|| fatal "go build ./cmd/saopanel"
	"$GO_BIN" build -trimpath -o "$WORK/bin/saopanel-agent" ./cmd/agent \
		|| fatal "go build ./cmd/agent"
	chmod 0755 "$WORK/bin/saopanel" "$WORK/bin/saopanel-agent"
	cat >"$WORK/probe/main.go" <<'PROBE'
// p7probe is generated by scripts/accept-p7.sh into build/ (gitignored); it is
// never shipped. It reads the panel SQLite database without the sqlite3 CLI and
// prints the module roster the server actually registers.
//
//	p7probe tables <db>      {"tables":[...]}
//	p7probe migrations <db>  {"applied":[...]}
//	p7probe registry          {"registered":[...],"menus":[...]}
package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"

	"saopanel/internal/core/registry"
	"saopanel/internal/modules"

	_ "modernc.org/sqlite"
)

func main() {
	if len(os.Args) < 2 {
		fail("usage: p7probe tables|migrations <db> | registry")
	}
	switch os.Args[1] {
	case "tables":
		if len(os.Args) != 3 {
			fail("usage: p7probe tables <db>")
		}
		withDB(os.Args[2], func(db *sql.DB) {
			rows, err := db.Query(`SELECT name FROM sqlite_master WHERE type='table' ORDER BY name`)
			if err != nil {
				fail("query sqlite_master: " + err.Error())
			}
			defer rows.Close()
			out := []string{}
			for rows.Next() {
				var name string
				if err := rows.Scan(&name); err != nil {
					fail("scan: " + err.Error())
				}
				out = append(out, name)
			}
			if err := rows.Err(); err != nil {
				fail("rows: " + err.Error())
			}
			emit(map[string]any{"tables": out})
		})
	case "migrations":
		if len(os.Args) != 3 {
			fail("usage: p7probe migrations <db>")
		}
		withDB(os.Args[2], func(db *sql.DB) {
			rows, err := db.Query(`SELECT version FROM schema_migrations ORDER BY version`)
			if err != nil {
				fail("query schema_migrations: " + err.Error())
			}
			defer rows.Close()
			out := []string{}
			for rows.Next() {
				var v string
				if err := rows.Scan(&v); err != nil {
					fail("scan: " + err.Error())
				}
				out = append(out, v)
			}
			if err := rows.Err(); err != nil {
				fail("rows: " + err.Error())
			}
			emit(map[string]any{"applied": out})
		})
	case "registry":
		roster()
	default:
		fail("unknown command " + os.Args[1])
	}
}

// withDB opens a copy read/write so SQLite can replay a copied -wal. The running
// panel's database is never opened here: the caller stops the panel first.
func withDB(path string, fn func(*sql.DB)) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		fail("open " + path + ": " + err.Error())
	}
	defer db.Close()
	fn(db)
}

func roster() {
	reg := registry.New()
	if err := modules.Register(reg, modules.Deps{}); err != nil {
		fail("register modules: " + err.Error())
	}
	menus := []map[string]any{}
	for _, m := range reg.AllMenus() {
		menus = append(menus, map[string]any{
			"name": m.Name, "path": m.Path, "component": m.Component,
			"enabled": m.Enabled, "health": m.Health,
		})
	}
	emit(map[string]any{"registered": reg.Names(), "menus": menus})
}

func emit(v any) {
	enc := json.NewEncoder(os.Stdout)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		fail("encode: " + err.Error())
	}
}

func fail(msg string) {
	fmt.Fprintln(os.Stderr, "p7probe:", msg)
	os.Exit(1)
}
PROBE
	"$GO_BIN" build -trimpath -o "$WORK/bin/p7probe" "./build/p7-accept/probe" \
		|| fatal "go build probe"
	chmod 0755 "$WORK/bin/p7probe"
	pass "binaries built (saopanel, saopanel-agent, p7probe)"
}

wait_health() {
	local code
	for _ in $(seq 1 120); do
		code=$(curl -s -o /dev/null -w '%{http_code}' "$BASE_URL/healthz" 2>/dev/null || true)
		[ "$code" = 200 ] && return 0
		sleep 0.5
	done
	return 1
}

wait_agent() {
	for _ in $(seq 1 120); do
		code=$(get /api/v1/jobs)
		[ "$code" = 200 ] && return 0
		sleep 0.5
	done
	return 1
}

start_docker() {
	DOCKER_REASON=
	if ! command -v docker >/dev/null 2>&1; then DOCKER_REASON="docker CLI not found"; return 1; fi
	if ! docker info >/dev/null 2>&1; then DOCKER_REASON="docker daemon unavailable"; return 1; fi
	mkdir -p "$WORK/docker-config"
	export DOCKER_CONFIG=$WORK/docker-config

	if [ -z "${SAOPANEL_P7_IMAGE:-}" ]; then
		if ! docker image inspect "$BASE_IMAGE" >/dev/null 2>&1; then
			if ! timeout 60 docker pull "$BASE_IMAGE" >/dev/null 2>&1; then
				DOCKER_REASON="base image $BASE_IMAGE absent and registry unreachable"
				return 1
			fi
		fi
		cp "$WORK/bin/saopanel" "$WORK/bin/saopanel-agent" "$WORK/docker/" || return 1
		chmod 0755 "$WORK/docker/saopanel" "$WORK/docker/saopanel-agent"
		cat >"$WORK/docker/entrypoint.sh" <<'ENTRY'
#!/bin/sh
# Acceptance-only entrypoint: one process pair, no accounts, no setpriv. The
# product entrypoint (deploy/entrypoint.sh) is exercised by the deployment docs;
# P7 acceptance only needs the panel API and the agent link.
set -eu
ROOT=${SAOPANEL_ROOT:-/opt/saopanel}
mkdir -p "$ROOT"/state/site-conf "$ROOT"/state/site-trash "$ROOT"/state/certs \
  "$ROOT"/state/acme "$ROOT"/state/backups "$ROOT"/state/snapshots "$ROOT"/state/work \
  "$ROOT"/state/secrets "$ROOT"/log/sites "$ROOT"/log/apps "$ROOT"/data "$ROOT"/apps \
  "$ROOT"/www "$ROOT"/etc/agent "$ROOT"/share/manifests
saopanel serve &
panel=$!
i=0
while [ ! -s "$ROOT/state/node.token" ] && [ "$i" -lt 120 ]; do sleep 0.5; i=$((i+1)); done
saopanel-agent -data "$ROOT" -server ws://127.0.0.1:8080/agent -token-file "$ROOT/state/node.token" &
agent=$!
trap 'kill -TERM $panel $agent 2>/dev/null || true; wait 2>/dev/null || true' INT TERM
wait $panel
ENTRY
		chmod 0755 "$WORK/docker/entrypoint.sh"
		cat >"$WORK/docker/Dockerfile" <<DOCKERFILE
FROM $BASE_IMAGE
COPY saopanel /usr/local/bin/saopanel
COPY saopanel-agent /usr/local/bin/saopanel-agent
COPY entrypoint.sh /usr/local/bin/entrypoint
RUN chmod 0755 /usr/local/bin/saopanel /usr/local/bin/saopanel-agent /usr/local/bin/entrypoint
ENV SAOPANEL_ROOT=/opt/saopanel SAOPANEL_LISTEN=:8080 SAOPANEL_ENTRANCE=off
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/entrypoint"]
DOCKERFILE
		if ! docker build -q -t "$IMAGE" "$WORK/docker" >/dev/null 2>"$WORK/docker-build.err"; then
			DOCKER_REASON="offline image build failed: $(tail -1 "$WORK/docker-build.err" 2>/dev/null)"
			return 1
		fi
		IMAGE_OWNED=1
	fi

	docker rm -f "$CONTAINER" >/dev/null 2>&1 || true
	docker volume rm "$VOLUME" >/dev/null 2>&1 || true
	docker volume create "$VOLUME" >/dev/null || { DOCKER_REASON="docker volume create failed"; return 1; }
	docker run -d --name "$CONTAINER" -p "$PORT:8080" -e SAOPANEL_ENTRANCE=off \
		-v "$VOLUME:/opt/saopanel" "$IMAGE" >/dev/null 2>"$WORK/docker-run.err" || {
		DOCKER_REASON="docker run failed: $(tail -1 "$WORK/docker-run.err" 2>/dev/null)"
		cleanup_docker
		return 1
	}
	CONTAINER_STARTED=1
	if ! wait_health; then
		echo "FATAL docker container started but never became healthy"
		docker logs "$CONTAINER" 2>&1 | tail -20
		cleanup_docker
		exit 1
	fi
	return 0
}

start_host() {
	MODE=host
	HOST_ROOT=$WORK/host-root
	PANEL_ROOT=$HOST_ROOT
	mkdir -p "$HOST_ROOT/state/site-conf" "$HOST_ROOT/state/site-trash" \
		"$HOST_ROOT/state/certs" "$HOST_ROOT/state/acme" "$HOST_ROOT/state/backups" \
		"$HOST_ROOT/state/snapshots" "$HOST_ROOT/state/work" "$HOST_ROOT/state/secrets" \
		"$HOST_ROOT/log/sites" "$HOST_ROOT/log/apps" "$HOST_ROOT/data" "$HOST_ROOT/apps" \
		"$HOST_ROOT/www" "$HOST_ROOT/etc/agent" "$HOST_ROOT/share/manifests"
	SAOPANEL_ROOT=$HOST_ROOT SAOPANEL_LISTEN=127.0.0.1:$PORT SAOPANEL_ENTRANCE=off \
		"$WORK/bin/saopanel" serve >"$WORK/panel.log" 2>&1 &
	PANEL_PID=$!
	if ! wait_health; then
		echo "FATAL host panel never became healthy"
		tail -20 "$WORK/panel.log" 2>/dev/null
		cleanup_host
		exit 1
	fi
	for _ in $(seq 1 120); do
		[ -s "$HOST_ROOT/state/node.token" ] && break
		sleep 0.5
	done
	SAOPANEL_ROOT=$HOST_ROOT "$WORK/bin/saopanel-agent" -data "$HOST_ROOT" \
		-server "ws://127.0.0.1:$PORT/agent" \
		-token-file "$HOST_ROOT/state/node.token" >"$WORK/agent.log" 2>&1 &
	AGENT_PID=$!
}

# --------------------------------------------------------------------- HTTP

csrf() { awk '$6 == "saopanel_csrf" { print $7 }' "$JAR" 2>/dev/null; }

req() { # method path [data] [extra curl args...]
	local method=$1 path=$2 data=
	if [ $# -ge 3 ]; then
		data=$3
		shift 3
	else
		shift 2
	fi
	local args=(-sS -X "$method" -b "$JAR" -c "$JAR" -o "$BODY" -w '%{http_code}')
	[ -n "$data" ] && args+=(--data-binary "$data")
	local token
	token=$(csrf)
	[ -n "$token" ] && args+=(-H "X-CSRF-Token: $token")
	args+=("$@")
	curl "${args[@]}" "$BASE_URL$path"
}

get() { req GET "$1" ''; }

login_and_setup() {
	local token code
	curl -sS -c "$JAR" -b "$JAR" "$BASE_URL/api/auth/session" >/dev/null 2>&1 || true
	token=$(csrf)
	code=$(curl -sS -c "$JAR" -b "$JAR" -H "X-CSRF-Token: $token" \
		-H 'Content-Type: application/json' \
		-d "{\"username\":\"admin\",\"password\":\"$ADMIN_PASS\"}" \
		-o "$BODY" -w '%{http_code}' "$BASE_URL/api/auth/setup" 2>/dev/null || true)
	case "$code" in
	200 | 409) : ;;
	*)
		fail "C1 setup returned $code: $(head -c 200 "$BODY" 2>/dev/null)"
		return 1
		;;
	esac
	token=$(csrf)
	code=$(curl -sS -c "$JAR" -b "$JAR" -H "X-CSRF-Token: $token" \
		-H 'Content-Type: application/json' \
		-d "{\"username\":\"admin\",\"password\":\"$ADMIN_PASS\"}" \
		-o "$BODY" -w '%{http_code}' "$BASE_URL/api/auth/login" 2>/dev/null || true)
	if [ "$code" != 200 ]; then
		fail "C1 login returned $code: $(head -c 200 "$BODY" 2>/dev/null)"
		return 1
	fi
	return 0
}

# ---------------------------------------------------------------- checks

DELETED_MODULES="site appstore database redis file cron logs system"
PAGE_KEYS="dashboard monitor site appstore database redis docker file logs cron terminal security system ai settings"

check_modules() {
	echo "== C2 /api/modules"
	code=$(get /api/modules)
	[ "$code" = 200 ] || { fail "C2 /api/modules -> $code"; return; }
	if python3 - "$BODY" "$PAGE_KEYS" <<'PY'
import json, sys
body = json.load(open(sys.argv[1]))
expected = sys.argv[2].split()
mods = body.get("modules") or []
names = [m.get("name") for m in mods]
if len(mods) != 16:
    print(f"modules={len(mods)}, want 16", file=sys.stderr)
    raise SystemExit(1)
if sorted(names) != sorted(expected):
    print(f"names={names}", file=sys.stderr)
    raise SystemExit(1)
if len(set(names)) != 16:
    print("duplicate page names", file=sys.stderr)
    raise SystemExit(1)
for m in mods:
    if m.get("path") != "/" + m.get("name"):
        print(f"page {m.get('name')} path={m.get('path')}", file=sys.stderr)
        raise SystemExit(1)
    if not m.get("component"):
        print(f"page {m.get('name')} has no component", file=sys.stderr)
        raise SystemExit(1)
PY
	then
		pass "C2 /api/modules serves exactly 16 pages (unique names, routes, components)"
	else
		fail "C2 /api/modules roster mismatch: $(head -c 300 "$BODY")"
	fi

	"$WORK/bin/p7probe" registry >"$WORK/registry.json" 2>"$WORK/registry.err" \
		|| { fail "C2 registry probe: $(cat "$WORK/registry.err")"; return; }
	if python3 - "$WORK/registry.json" "$DELETED_MODULES" <<'PY'
import json, sys
body = json.load(open(sys.argv[1]))
registered = body.get("registered") or []
pages = [m["name"] for m in body.get("menus") or []]
deleted = sys.argv[2].split()
if len(registered) != 8:
    print(f"registered={len(registered)} {registered}, want 8", file=sys.stderr)
    raise SystemExit(1)
if len(pages) != 16:
    print(f"pages={len(pages)}, want 16", file=sys.stderr)
    raise SystemExit(1)
still = [n for n in deleted if n in registered]
if still:
    print(f"deleted modules still registered: {still}", file=sys.stderr)
    raise SystemExit(1)
missing_pages = [n for n in deleted if n not in pages]
if missing_pages:
    print(f"deleted modules lost their pages: {missing_pages}", file=sys.stderr)
    raise SystemExit(1)
PY
	then
		pass "C2 registry has 8 modules; the 8 deleted names are page-only (not registered)"
		note "registered: $(python3 -c 'import json,sys; print(", ".join(json.load(open(sys.argv[1]))["registered"]))' "$WORK/registry.json")"
	else
		fail "C2 registry roster mismatch: $(cat "$WORK/registry.json" | head -c 300)"
	fi

	local t code bad=0
	for t in file.list cron.create site.list database.list system.services; do
		code=$(req POST /api/invoke "{\"tool\":\"$t\"}" -H 'Content-Type: application/json')
		if [ "$code" != 404 ] || ! grep -q '"code":"tool_not_found"' "$BODY"; then
			fail "C2 retired tool $t -> $code $(head -c 160 "$BODY")"
			bad=1
		fi
	done
	code=$(req POST /api/invoke '{"tool":"host.info"}' -H 'Content-Type: application/json')
	if [ "$bad" = 0 ] && [ "$code" = 200 ]; then
		pass "C2 retired domain tools are unknown (5/5 404 tool_not_found); invoke stays alive (host.info 200)"
	elif [ "$code" != 200 ]; then
		fail "C2 live tool host.info -> $code $(head -c 200 "$BODY")"
	fi
}

OLD_PATHS="/api/file /api/file/roots /api/cron /api/cron/tasks /api/site /api/site/sites
/api/appstore /api/appstore/apps /api/database /api/database/servers
/api/redis /api/redis/status /api/system /api/system/services"

check_old_routes() {
	echo "== C3 retired domain routes"
	local p code bad=0 total=0
	for p in $OLD_PATHS; do
		code=$(get "$p")
		total=$((total + 1))
		if [ "$code" != 404 ] || ! grep -q '"code":"not_found"' "$BODY"; then
			fail "C3 GET $p -> $code $(head -c 160 "$BODY")"
			bad=1
		fi
		code=$(req POST "$p" '{}' -H 'Content-Type: application/json')
		total=$((total + 1))
		if [ "$code" != 404 ] || ! grep -q '"code":"not_found"' "$BODY"; then
			fail "C3 POST $p -> $code $(head -c 160 "$BODY")"
			bad=1
		fi
	done
	[ "$bad" = 0 ] && pass "C3 all old domain routes are 404 not_found ($total requests on 14 paths)"
}

check_jobs() {
	echo "== C4 panel jobs retired, agent jobs alive"
	local bad=0 code
	for spec in "GET /api/jobs" "POST /api/jobs" "GET /api/jobs/j1" \
		"GET /api/jobs/j1/logs" "POST /api/jobs/j1/cancel" "POST /api/jobs/j1/retry"; do
		set -- $spec
		code=$(req "$1" "$2" '{}' -H 'Content-Type: application/json')
		if [ "$code" != 404 ] || ! grep -q '"code":"not_found"' "$BODY"; then
			fail "C4 $1 $2 -> $code $(head -c 160 "$BODY")"
			bad=1
		fi
	done
	code=$(get /api/v1/jobs)
	if [ "$bad" = 0 ] && [ "$code" = 200 ] && grep -q '"ok":true' "$BODY"; then
		pass "C4 /api/jobs (list/create/detail/logs/cancel/retry) 404; /api/v1/jobs 200"
	elif [ "$code" != 200 ]; then
		fail "C4 /api/v1/jobs -> $code $(head -c 200 "$BODY")"
	fi
}

check_v1_reads() {
	echo "== C5 v1 domain surfaces"
	local bad=0 spec p code
	for spec in \
		"files/files?path=$PANEL_ROOT/www" \
		"sites/sites" \
		"apps/apps" \
		"database/database/servers" \
		"cron/cron/tasks" \
		"logs/logs/lifecycle"; do
		p=${spec#*/}
		code=$(get "/api/v1/$p")
		if [ "$code" != 200 ]; then
			fail "C5 GET /api/v1/$p -> $code $(head -c 160 "$BODY")"
			bad=1
		fi
	done
	[ "$bad" = 0 ] && pass "C5 v1 reads 200: files, sites, apps, database, cron, logs"
}

check_v1_lifecycle() {
	echo "== C5 v1 lifecycle writes (environment permitting)"
	local code dir="$PANEL_ROOT/www/p7-accept-probe" file="$PANEL_ROOT/www/p7-accept-probe/hello.txt"
	JOB_ID=
	ROTATED=

	code=$(req POST /api/v1/files/directories \
		"{\"path\":\"$dir\",\"mode\":\"0755\"}" -H 'Content-Type: application/json')
	if [ "$code" = 200 ]; then
		pass "C5 files mkdir 200"
	else
		fail "C5 files mkdir -> $code $(head -c 160 "$BODY")"
	fi
	code=$(req PUT "/api/v1/files/content?path=$file" 'p7-accept-hello' \
		-H 'Content-Type: text/plain' -H 'If-None-Match: *')
	if [ "$code" = 200 ]; then
		pass "C5 files write 200"
	else
		fail "C5 files write -> $code $(head -c 160 "$BODY")"
	fi
	code=$(get "/api/v1/files/content?path=$file")
	if [ "$code" = 200 ] && grep -qx 'p7-accept-hello' "$BODY"; then
		pass "C5 files read round-trips the bytes"
	else
		fail "C5 files read -> $code $(head -c 160 "$BODY")"
	fi
	code=$(req DELETE "/api/v1/files?path=$file&confirm=hello.txt")
	if [ "$code" = 200 ]; then
		pass "C5 files delete to trash 200"
	else
		fail "C5 files delete -> $code $(head -c 160 "$BODY")"
	fi
	code=$(get "/api/v1/files?path=$dir")
	if [ "$code" = 200 ]; then
		pass "C5 files list after delete 200"
	else
		fail "C5 files list -> $code $(head -c 160 "$BODY")"
	fi

	code=$(req POST /api/v1/database/servers \
		'{"id":"p7accept","engine":"postgresql","name":"P7 acceptance probe","listen":"127.0.0.1:5432","management_mode":"adopted","version":"16.2"}' \
		-H 'Content-Type: application/json')
	if [ "$code" = 201 ]; then
		pass "C5 database server create 201"
	else
		fail "C5 database server create -> $code $(head -c 160 "$BODY")"
	fi
	code=$(get /api/v1/database/servers/p7accept)
	[ "$code" = 200 ] && pass "C5 database server read 200" \
		|| fail "C5 database server read -> $code $(head -c 160 "$BODY")"
	code=$(req DELETE "/api/v1/database/servers/p7accept?confirm=p7accept" '' \
		-H 'If-Match: "db:p7accept:1"')
	[ "$code" = 204 ] && pass "C5 database server delete 204" \
		|| fail "C5 database server delete -> $code $(head -c 160 "$BODY")"

	# The agent reconciles /etc/cron.d/saopanel on every cron write, even for an
	# internal task (it removes the system drop-in). A host-binary run on a
	# machine that does not allow writing /etc is environment-limited, not a P7
	# failure: report SKIP instead of inventing a PASS.
	if [ "$MODE" = host ]; then
		# A cron write reconciles /etc/cron.d/saopanel from the (fresh,
		# disposable) panel database. On a host that file belongs to the real
		# deployment, so the host-binary path never writes it.
		skip "C5 cron write: host mode does not reconcile the host's /etc/cron.d (reads are 200; docker path covers the write)"
	else
		code=$(req POST /api/v1/cron/tasks \
			'{"id":"p7cronroot","name":"p7cronroot","expr":"0 0 1 1 *","command":"/bin/true","backend":"internal","overlap":"skip","timeout_sec":30,"enabled":true,"type":"shell","params":{},"catch_up":false,"run_as":"root","confirm":"p7cronroot"}' \
			-H 'Content-Type: application/json')
		if [ "$code" = 201 ]; then
			pass "C5 cron task create 201"
		else
			fail "C5 cron task create -> $code $(head -c 160 "$BODY")"
		fi
		code=$(req POST "/api/v1/cron/tasks/p7cronroot/run?confirm=p7cronroot" '{}' \
			-H 'Content-Type: application/json')
		JOB_ID=$(json_get "$BODY" data.job_id)
		if [ "$code" = 202 ] && [ -n "$JOB_ID" ]; then
			pass "C5 cron run 202 (job $JOB_ID)"
		else
			fail "C5 cron run -> $code $(head -c 160 "$BODY")"
		fi
		if [ -n "$JOB_ID" ]; then
			local status="" i
			for i in $(seq 1 60); do
				code=$(get "/api/v1/jobs/$JOB_ID")
				status=$(json_get "$BODY" data.status)
				case "$status" in succeeded | failed | canceled | interrupted) break ;; esac
				sleep 0.5
			done
			if [ "$code" = 200 ] && [ "$status" = succeeded ]; then
				pass "C5 cron job reached succeeded through /api/v1/jobs/$JOB_ID"
			else
				fail "C5 cron job status=$status ($code)"
			fi
		fi
	fi

	code=$(get /api/v1/logs/lifecycle)
	[ "$code" = 200 ] && pass "C5 logs lifecycle read 200" \
		|| fail "C5 logs lifecycle read -> $code $(head -c 160 "$BODY")"
	code=$(req PUT /api/v1/logs/lifecycle \
		"{\"enabled\":true,\"dirs\":[\"$PANEL_ROOT/log\"],\"max_size_mb\":1,\"max_age_days\":7,\"keep_files\":3,\"compress\":true,\"schedule\":\"daily\"}" \
		-H 'Content-Type: application/json')
	[ "$code" = 200 ] && pass "C5 logs lifecycle policy write 200" \
		|| fail "C5 logs lifecycle policy -> $code $(head -c 160 "$BODY")"
	if [ "$MODE" = docker ]; then
		docker exec "$CONTAINER" sh -c "dd if=/dev/zero of=$PANEL_ROOT/log/p7accept.log bs=1M count=2 2>/dev/null" >/dev/null 2>&1 || true
	else
		dd if=/dev/zero of="$PANEL_ROOT/log/p7accept.log" bs=1M count=2 >/dev/null 2>&1 || true
	fi
	code=$(req POST /api/v1/logs/lifecycle/run '{}' -H 'Content-Type: application/json')
	ROTATED=$(json_get "$BODY" data.rotated)
	if [ "$code" = 200 ] && [ -n "$ROTATED" ] && [ "$ROTATED" -ge 1 ] 2>/dev/null; then
		pass "C5 logs lifecycle run 200 (rotated=$ROTATED)"
	else
		fail "C5 logs lifecycle run -> $code rotated=$ROTATED $(head -c 160 "$BODY")"
	fi

	# Sites and apps writes need host services the offline acceptance image does
	# not carry: a site apply runs `nginx -t` + reload, and an app install needs
	# the signed index/package network. Their reads are asserted in C5; the write
	# coverage is reported as SKIP instead of being faked.
	if [ "$MODE" = host ]; then
		# The host nginx on this machine is the panel-managed production
		# instance. A site apply runs `nginx -t` followed by `nginx -s reload`,
		# so a host-binary acceptance must not touch it. Container mode has no
		# nginx at all, which is reported below as an environment SKIP.
		skip "C5 site create: host mode refuses to run nginx -t/reload against the host's nginx (site reads are 200)"
	else
		code=$(req POST /api/v1/sites \
			"{\"id\":\"p7accept\",\"domains\":[\"p7accept.example.test\"],\"root\":\"$PANEL_ROOT/www/p7accept\",\"runtime\":\"static\"}" \
			-H 'Content-Type: application/json' -H 'If-None-Match: *')
		if [ "$code" = 201 ]; then
			pass "C5 site create 201"
			req DELETE "/api/v1/sites/p7accept?confirm=p7accept" '' -H 'If-Match: "site:p7accept:1"' >/dev/null
		else
			ecode=$(json_get "$BODY" error.code)
			if [ "$ecode" = nginx_missing ]; then
				skip "C5 site create: nginx absent in the offline image (reads are 200; site writes need a host nginx)"
			else
				fail "C5 site create -> $code $(head -c 200 "$BODY")"
			fi
		fi
	fi
	code=$(req POST /api/v1/apps/index/refresh '{}' -H 'Content-Type: application/json')
	if [ "$code" = 200 ]; then
		pass "C5 apps index refresh 200"
	else
		ecode=$(json_get "$BODY" error.code)
		if [ "$ecode" = appstore_index_unconfigured ]; then
			skip "C5 apps index refresh: no signed index configured/offline (app list is 200; installs need the package network)"
		else
			fail "C5 apps index refresh -> $code $(head -c 200 "$BODY")"
		fi
	fi
}

copy_panel_db() {
	mkdir -p "$WORK/db"
	local f
	if [ "$MODE" = docker ]; then
		for f in saopanel.db saopanel.db-wal saopanel.db-shm; do
			docker cp "$CONTAINER:/opt/saopanel/state/$f" "$WORK/db/$f" >/dev/null 2>&1 || true
		done
	else
		for f in saopanel.db saopanel.db-wal saopanel.db-shm; do
			[ -f "$HOST_ROOT/state/$f" ] && cp "$HOST_ROOT/state/$f" "$WORK/db/$f"
		done
	fi
}

check_db() {
	echo "== C6 panel database"
	stop_runtime
	copy_panel_db
	if [ ! -f "$WORK/db/saopanel.db" ]; then
		fail "C6 panel database not found at state/saopanel.db"
		return
	fi
	"$WORK/bin/p7probe" tables "$WORK/db/saopanel.db" >"$WORK/tables.json" 2>"$WORK/tables.err" \
		|| { fail "C6 table probe: $(cat "$WORK/tables.err")"; return; }
	"$WORK/bin/p7probe" migrations "$WORK/db/saopanel.db" >"$WORK/migrations.json" 2>"$WORK/migrations.err" \
		|| { fail "C6 migration probe: $(cat "$WORK/migrations.err")"; return; }

	if python3 - "$WORK/tables.json" <<'PY'
import json, sys
tables = set(json.load(open(sys.argv[1]))["tables"])
dropped = [
    "sp_site_databases", "sp_site_backups", "sp_site_certificates",
    "sp_site_versions", "sp_site_trash", "sp_sites",
    "sp_database_server_backups", "sp_databases", "sp_database_servers",
    "sp_database_sources", "sp_appstore_installed", "sp_cron_tasks",
    "job_logs", "job_attempts", "jobs",
]
kept = ["nodes", "panel_client_keys"]
present = [t for t in dropped if t in tables]
missing = [t for t in kept if t not in tables]
if len(dropped) != 15:
    print("internal: dropped list is not 15", file=sys.stderr)
    raise SystemExit(1)
if present:
    print("still present: " + ", ".join(present), file=sys.stderr)
    raise SystemExit(1)
if missing:
    print("kept table missing: " + ", ".join(missing), file=sys.stderr)
    raise SystemExit(1)
PY
	then
		pass "C6 all 15 legacy tables absent; nodes + panel_client_keys present"
		note "panel tables=$(python3 -c 'import json,sys; print(len(json.load(open(sys.argv[1]))["tables"]))' "$WORK/tables.json") (15 legacy names absent); kept lookups: $(grep -o '"nodes"\|"panel_client_keys"' "$WORK/tables.json" | tr '\n' ' ')"
	else
		fail "C6 table set wrong: $(python3 -c 'import json,sys; print(",".join(json.load(open(sys.argv[1]))["tables"]))' "$WORK/tables.json")"
	fi
	applied=$(python3 - "$WORK/migrations.json" <<'PY'
import json, sys
versions = json.load(open(sys.argv[1]))["applied"]
print([v for v in versions if v.startswith("0044")][0] if any(v.startswith("0044") for v in versions) else "")
PY
)
	if [ -n "$applied" ]; then
		pass "C6 $applied is recorded in schema_migrations"
	else
		fail "C6 0044_drop_legacy_panel_domain.sql is not recorded as applied"
	fi
}

check_static() {
	echo "== C7 config, README and web sources"
	if grep -nE 'migrate\.|site\.source|appstore\.source' \
		deploy/config.example.yaml README.md >"$WORK/static-config.txt" 2>&1; then
		fail "C7 legacy switch in config/README: $(head -3 "$WORK/static-config.txt" | tr '\n' ' ')"
	else
		pass "C7 config example + README carry no migrate.*/site.source/appstore.source"
	fi
	local hits
	hits=$(grep -rnE "[\"']/api/(file|jobs)([/\"'?#]|$)" web/src 2>/dev/null || true)
	hits=$(printf '%s\n%s' "$hits" "$(grep -rn '`/api/\(file\|jobs\)' web/src 2>/dev/null || true)")
	hits=$(printf '%s\n' "$hits" | grep -v '^$' || true)
	if [ -z "$hits" ]; then
		pass "C7 web/src names no /api/file or /api/jobs call URL"
	else
		fail "C7 web/src still calls a retired URL: $(printf '%s' "$hits" | head -3 | tr '\n' ' ')"
	fi
}

check_cleanup() {
	echo "== C8 cleanup"
	if [ "$KEEP" = 1 ]; then
		skip "C8 cleanup skipped by KEEP=1 (debug)"
		return
	fi
	local left=0
	if [ "$MODE" = docker ]; then
		if [ -n "$(docker ps -a --filter "name=^${CONTAINER}$" --format '{{.Names}}' 2>/dev/null)" ]; then
			fail "C8 container $CONTAINER still exists"
			left=1
		fi
		if [ -n "$(docker volume ls -q --filter "name=^${VOLUME}$" 2>/dev/null)" ]; then
			fail "C8 volume $VOLUME still exists"
			left=1
		fi
		if [ "$IMAGE_OWNED" = 1 ] && [ -n "$(docker images -q "$IMAGE" 2>/dev/null)" ]; then
			fail "C8 image $IMAGE still exists"
			left=1
		fi
	fi
	if [ -d "$WORK" ]; then
		fail "C8 work directory $WORK still exists"
		left=1
	fi
	[ "$left" = 0 ] && pass "C8 container, volume, image and work directory removed"
}

# ---------------------------------------------------------------------- main

trap 'cleanup' EXIT
rm -rf "$WORK"
mkdir -p "$WORK"

command -v curl >/dev/null 2>&1 || fatal "curl is required"
command -v python3 >/dev/null 2>&1 || fatal "python3 is required"
[ -n "$GO_BIN" ] || fatal "Go toolchain not found (install go or unpack .toolchain/go)"

echo "P7 acceptance $(date -u +%Y-%m-%dT%H:%M:%SZ) root=$ROOT"
build_tools

[ -n "$PORT" ] || PORT=$(pick_port)
BASE_URL=http://127.0.0.1:$PORT

if [ "$MODE_REQUEST" != host ]; then
	if start_docker; then
		MODE=docker
		PANEL_ROOT=/opt/saopanel
		echo "PASS  C1 fresh docker volume $VOLUME + container $CONTAINER ($IMAGE, port $PORT)"
	else
		if [ "$MODE_REQUEST" = docker ]; then
			fatal "docker requested but unavailable: $DOCKER_REASON"
		fi
		echo "SKIP  C1 docker path: $DOCKER_REASON; falling back to host binaries"
		cleanup_docker
	fi
fi
if [ -z "$MODE" ]; then
	start_host
	echo "PASS  C1 fresh host root $HOST_ROOT + panel/agent (port $PORT)"
fi

if ! login_and_setup; then
	echo "-------------------------------------------"
	echo "P7 ACCEPTANCE FAIL (cannot reach an authenticated panel)"
	exit 1
fi
pass "C1 setup + login 200 on a fresh root"

if ! wait_agent; then
	fail "C1 agent never came online (/api/v1/jobs never returned 200)"
else
	pass "C1 node agent linked; /api/v1/jobs reachable"
fi

check_modules
check_old_routes
check_jobs
check_v1_reads
check_v1_lifecycle
check_db
check_static
cleanup
check_cleanup

echo "-------------------------------------------"
echo "mode=$MODE checks=$CHECKS pass=$PASSES fail=$FAILS skip=$SKIPS"
if [ "$FAILS" -eq 0 ]; then
	echo "P7 ACCEPTANCE PASS ($PASSES/$CHECKS checks, $SKIPS environment-limited)"
	if [ "$SKIPS" -gt 0 ]; then
		echo "coverage note: writes that need nginx or the app package network are SKIPPED, not PASSed"
	fi
	exit 0
fi
echo "P7 ACCEPTANCE FAIL ($FAILS/$CHECKS checks failed)"
exit 1
