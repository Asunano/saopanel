#!/usr/bin/env bash
# P8 final acceptance orchestrator.
#
# P8 closed the remote-node layer: the agent tunnel, the mTLS data plane, the
# shared panel DB writer lease, the Host-based Relay-Panel, entry_mode, the
# control-anchor restart, explicit force takeover, chunked upload, the Docker
# image archive path, nct_ revocation, the direct overview, WSS/TLS with an
# operator certificate, and certificate reload on SIGHUP. Each runtime slice has
# its own acceptance script; this runner is the one command that executes all of
# them in a clean state and reports a single PASS/FAIL/SKIP matrix. It is an
# orchestrator, not a test: it runs the scripts that carry the assertions. The
# static cert-reload gate remains inline (definitions and tests only); the real
# host-process rotation is the separate `cert-reload-e2e` step.
#
# What runs, in order:
#
#   rollout          scripts/accept-p8-rollout.sh   static docs/config/routes,
#                    including the api_transport/entry-mode/direct-overview
#                    admin surface and the P8 script inventory
#   go-test          go test ./... -count=1         backend suites
#   lintarch         go run ./internal/tools/lintarch
#   web-typecheck    pnpm --dir web run typecheck
#   web-lint         pnpm --dir web run lint
#   web-build        vite build to a temp dir, byte-compared with web/dist
#   web-ui           node --test web/scripts/*.test.mjs
#   web-ui-p8        the four P8 UI contract suites (overview, entry_mode,
#                    control anchor, writer lease) run explicitly
#   tunnel           scripts/accept-p8-tunnel.sh    /agent/tunnel E2E
#   mtls             scripts/accept-p8-mtls.sh      mTLS data plane E2E
#   wss              scripts/accept-p8-wss.sh       WSS/TLS cross-host E2E with
#                    a panel_tls certificate and an outbound wss:// node
#   cert-reload      static cert reload/SIGHUP definitions (tlsreload, the
#                    agent listener and panel client reload paths, both SIGHUP
#                    watchers, systemd ExecReload, rotation tests)
#   cert-reload-e2e  scripts/accept-p8-cert-reload.sh  real panel + agent host
#                    processes rotate cert/key/client-CA with SIGHUP and the
#                    panel's next-call mtime path; no Docker
#   two-panel        scripts/accept-p8-two-panel.sh relay/entry/anchor/force
#   shared-db        scripts/accept-p8-shared-db-lease.sh  one DB, two panels,
#                    plus the live direct-overview read across A and B
#   overview-live    scripts/accept-p8-direct-overview.sh  direct-overview E2E
#   upload           scripts/accept-p8-upload.sh    70 MiB chunked upload E2E
#   revoke           scripts/accept-p8-revoke.sh    nct_ revocation E2E
#   docker-image     scripts/accept-p8-docker-image.sh  image archive upload,
#                    build and load through the real Engine
#   cleanup          remove every resource/temp tree this run created, compare
#                    the Docker lists to the pre-run baseline, record df
#   git-guard        HEAD and the index are unchanged; nothing was staged
#
# Clean state. Every Docker step uses its own fixed names (p8e-*, p8m-*, p8w-*,
# p8t-*, p8u-*, p8r-*, p8i-e2e-*); the runner removes those names and their
# temporary images before each step, so a leaked previous run cannot turn a red
# step green or a green step red. Scripts that stop on failure still self-clean
# through their EXIT trap; this runner repeats the removal afterwards and
# proves the lists match.
#
# Partial coverage is explicit, never silent. A step can be skipped only when
# SKIP_<STEP>=1 was set by the caller, when a required tool is missing, or when
# ONLY= selected another set. Each skip is a SKIP row in the matrix with its
# reason, and a run with any skip prints "PASS (PARTIAL)" instead of "PASS".
# A script that prints SKIP lines internally (the two-panel script has one
# documented model limit) keeps its PASS rows and the SKIP lines are listed in
# the summary; they are not turned into PASSes.
#
# Defaults, all of which the run prints:
#   cleaners run unless KEEP=1; logs stay in build/p8-acceptance-<stamp>/;
#   no git add, no git commit, no production file is written. Only build/ (a
#   gitignored tree) and the fixed Docker names above are touched.
#
# Usage:
#   bash scripts/accept-p8.sh                   # full matrix, clean up after
#   KEEP=1 bash scripts/accept-p8.sh            # keep containers/temp for debug
#   ONLY=tunnel,mtls bash scripts/accept-p8.sh  # debug subset (reported PARTIAL)
#   STRICT=1 bash scripts/accept-p8.sh          # any SKIP is a failure
#   STEP_TIMEOUT=3600 bash scripts/accept-p8.sh # per-step wall clock (seconds)
#
# SKIP_* switches (default 0, i.e. everything runs):
#   SKIP_ROLLOUT SKIP_GO_TEST SKIP_LINTARCH
#   SKIP_WEB_TYPECHECK SKIP_WEB_LINT SKIP_WEB_BUILD SKIP_WEB_UI SKIP_WEB_UI_P8
#   SKIP_TUNNEL SKIP_MTLS SKIP_WSS SKIP_CERT_RELOAD SKIP_CERT_RELOAD_E2E
#   SKIP_TWO_PANEL
#   SKIP_SHARED_DB SKIP_OVERVIEW_LIVE
#   SKIP_UPLOAD SKIP_REVOKE SKIP_DOCKER_IMAGE
#   SKIP_CLEANUP SKIP_GIT_GUARD
#   SKIP_WEB=1 is shorthand for the five web steps, SKIP_DOCKER=1 for the seven
#   Docker/Engine E2E steps. A skip is echoed, counted and shown in the matrix.
#
# Exit: 0 = no FAIL (PASS, or PASS (PARTIAL) when something was skipped);
#       1 = at least one FAIL, or a skip under STRICT=1.
#
# Requirements: bash, git, go (the repository .toolchain/go is used when go is
# not on PATH), node with web/node_modules installed, and for the runtime slices
# a reachable Docker daemon (the seven Docker/Engine E2E steps) plus curl, jq,
# tar, sha256sum, openssl (mTLS, WSS and cert-reload E2E), file (WSS binary
# check), timeout and ss (cert-reload E2E), sqlite3 (shared DB and direct
# overview) and, for the image slice, root, the Docker socket, dd and ss.
# Missing tools skip the affected steps with a reason.
set -uo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
cd "$ROOT" || exit 1

KEEP=${KEEP:-0}
STRICT=${STRICT:-0}
ONLY=${ONLY:-}
STEP_TIMEOUT=${STEP_TIMEOUT:-2400}
STAMP=${STAMP:-$(date -u +%Y%m%dT%H%M%SZ)}
RUN_DIR=${RUN_DIR:-"$ROOT/build/p8-acceptance-$STAMP"}
LOGS=$RUN_DIR/logs
MATRIX=$RUN_DIR/matrix.tsv
RUNLOG=$RUN_DIR/run.log
DF_BEFORE=$RUN_DIR/docker-df.before
DF_AFTER=$RUN_DIR/docker-df.after
mkdir -p "$LOGS" || exit 1

# The skip matrix, applied before the per-step SKIP_<STEP> lookup.
[ "${SKIP_WEB:-0}" = "1" ] && SKIP_WEB_TYPECHECK=1 SKIP_WEB_LINT=1 SKIP_WEB_BUILD=1 SKIP_WEB_UI=1 SKIP_WEB_UI_P8=1
[ "${SKIP_DOCKER:-0}" = "1" ] && SKIP_TUNNEL=1 SKIP_MTLS=1 SKIP_WSS=1 SKIP_TWO_PANEL=1 SKIP_UPLOAD=1 SKIP_REVOKE=1 SKIP_DOCKER_IMAGE=1

say() { printf '%s\n' "$*" | tee -a "$RUNLOG"; }
say_raw() { printf '%s\n' "$*" | tee -a "$RUNLOG"; }
die() { say "FAIL  $*"; exit 1; }

tmo() { timeout -k 30 "$STEP_TIMEOUT" "$@"; }

# --------------------------------------------------------------------- preflight

HEAD_BEFORE=$(git rev-parse HEAD 2>/dev/null || echo unknown)
STAGED_BEFORE=$(git diff --cached --name-only 2>/dev/null | sort | sha256sum | awk '{print $1}')
DIRTY_BEFORE=$(git status --porcelain 2>/dev/null | wc -l | tr -d ' ')

GO_BIN=${GO_BIN:-$(command -v go 2>/dev/null || true)}
[ -n "$GO_BIN" ] || GO_BIN=$ROOT/.toolchain/go/bin/go
if [ -d "$ROOT/.toolchain/go" ]; then
	export GOROOT=$ROOT/.toolchain/go
	export GOPATH=$ROOT/.toolchain/gopath
	export GOCACHE=$ROOT/.toolchain/gocache
	export GOMODCACHE=$ROOT/.toolchain/gopath/pkg/mod
	export PATH=$GOROOT/bin:$PATH
fi
export GOPROXY=${GOPROXY:-https://goproxy.cn,direct}
export GOROOT=${GOROOT:-$(dirname "$(dirname "$GO_BIN")")}
export GOPATH=${GOPATH:-"$ROOT/.toolchain/gopath"}

PNPM_BIN=$(command -v pnpm 2>/dev/null || true)
NODE_BIN=$(command -v node 2>/dev/null || true)

DOCKER_OK=0
if command -v docker >/dev/null 2>&1 && docker info >/dev/null 2>&1; then
	DOCKER_OK=1
fi

say "P8 final acceptance"
say "  run dir   $RUN_DIR"
say "  checkout  $HEAD_BEFORE (working tree paths: $DIRTY_BEFORE; this run makes no git add and no commit)"
say "  docker    $([ "$DOCKER_OK" = 1 ] && docker version --format '{{.Server.Version}}' 2>/dev/null || echo 'unavailable')"
say "  go        $("$GO_BIN" version 2>/dev/null || echo 'missing')"
say "  node      $([ -n "$NODE_BIN" ] && "$NODE_BIN" --version || echo 'missing')  pnpm ${PNPM_BIN:-missing}"
say "  timeout   ${STEP_TIMEOUT}s per step, KEEP=$KEEP STRICT=$STRICT ONLY=${ONLY:-<all>}"

for tool in bash git curl jq tar sha256sum openssl file; do
	command -v "$tool" >/dev/null 2>&1 || say "WARN  $tool is not on PATH; steps that need it will be skipped"
done
for s in scripts/accept-p8-rollout.sh scripts/accept-p8-tunnel.sh scripts/accept-p8-mtls.sh \
	scripts/accept-p8-wss.sh scripts/accept-p8-cert-reload.sh \
	scripts/accept-p8-two-panel.sh scripts/accept-p8-shared-db-lease.sh \
	scripts/accept-p8-direct-overview.sh scripts/accept-p8-upload.sh \
	scripts/accept-p8-revoke.sh scripts/accept-p8-docker-image.sh; do
	[ -f "$s" ] || die "missing $s"
	bash -n "$s" || die "bash -n $s"
done
bash -n scripts/accept-p8.sh || die "bash -n scripts/accept-p8.sh"
say "PASS  all eleven P8 scripts exist and pass bash -n"

# Docker baseline: the residue check compares these lists, not only df.
if [ "$DOCKER_OK" = 1 ]; then
	docker system df >"$DF_BEFORE" 2>&1 || true
	docker ps -a --format '{{.Names}}' | sort >"$RUN_DIR/docker-ps.before"
	docker volume ls -q | sort >"$RUN_DIR/docker-volumes.before"
	docker network ls --format '{{.Name}}' | sort >"$RUN_DIR/docker-networks.before"
	docker images --format '{{.Repository}}:{{.Tag}}' | sort >"$RUN_DIR/docker-images.before"
	say "  docker df  $(docker system df --format '{{.Type}}={{.TotalCount}}' 2>/dev/null | tr '\n' ' ')"
else
	printf 'docker unavailable at %s\n' "$(date -u +%FT%TZ)" >"$DF_BEFORE"
fi

# ---------------------------------------------------------------- step helpers

declare -A STEP_LABEL=(
	[rollout]="static rollout runbook"
	[go-test]="go test ./..."
	[lintarch]="import boundaries"
	[web-typecheck]="vue-tsc --noEmit"
	[web-lint]="lint-web.mjs"
	[web-build]="vite build + dist compare"
	[web-ui]="web UI suites"
	[web-ui-p8]="P8 UI contracts"
	[tunnel]="tunnel E2E"
	[mtls]="mTLS E2E"
	[wss]="WSS/TLS cross-host E2E"
	[cert-reload]="cert reload/SIGHUP definitions"
	[cert-reload-e2e]="cert rotation E2E (host processes)"
	[two-panel]="two-panel relay/anchor E2E"
	[shared-db]="shared DB lease"
	[upload]="70 MiB chunked upload E2E"
	[overview-live]="direct overview E2E"
	[revoke]="nct_ revocation E2E"
	[docker-image]="image archive E2E"
	[cleanup]="resource/temp cleanup"
	[git-guard]="index/HEAD unchanged"
)
declare -A STEP_COVERS=(
	[rollout]="rollout-docs,config-keys,defaults,relay-retired,credentials,admin-routes,api-transport,direct-overview,script-inventory"
	[go-test]="backend suites (nodes, tunnel, writer lease, upload, overview)"
	[lintarch]="01 §2.4 import boundaries"
	[web-typecheck]="web types"
	[web-lint]="web component/rhythm rules"
	[web-build]="embedded SPA matches src"
	[web-ui]="all web UI contracts"
	[web-ui-p8]="direct-overview,entry-mode,control-anchor,writer-lease UI"
	[tunnel]="tunnel,node-enroll,credential-epoch,transport-persist,panel-restart,upload-through-tunnel"
	[mtls]="mtls,server-verify,client-identity,no-loopback-fallback"
	[wss]="wss-tls,panel-cert,ca-trust,plaintext-refused,enrollment,wss-control-link,wss-tunnel,no-loopback,reconnect,hygiene,cleanup"
	[cert-reload]="tlsreload,sighup,agent-listener-reload,panel-client-reload,systemd-exec-reload,rotation-tests"
	[cert-reload-e2e]="build,enroll,mtls-baseline,agent-rotation,panel-rotation,bad-reload,no-restart,secret-hygiene,cleanup"
	[two-panel]="host-relay,entry-mode,control-anchor,force-lease,anchor-restart"
	[shared-db]="shared-db-lease,epoch,expiry,force,concurrency,sqlite,direct-overview-live"
	[upload]="chunked-upload,idempotency,limits,range,memory"
	[overview-live]="direct-overview,live-read,boundary,separate-db-503,redirect-502,timeout-504,read-only"
	[revoke]="revoke,terminal-row,no-fallback,re-enroll-refused,new-node-recovery,credential-hygiene"
	[docker-image]="image-upload,inbox-guard,build,load,>64MiB,cancel,df"
	[cleanup]="no docker/temp residue"
	[git-guard]="no git add/commit"
)
declare -A STEP_REQUIRES=(
	[rollout]=""
	[go-test]="go"
	[lintarch]="go"
	[web-typecheck]="node"
	[web-lint]="node"
	[web-build]="node"
	[web-ui]="node"
	[web-ui-p8]="node"
	[tunnel]="docker curl jq tar sha256sum"
	[mtls]="docker curl jq openssl tar sha256sum"
	[wss]="docker curl jq openssl sha256sum file go"
	[cert-reload]=""
	[cert-reload-e2e]="go curl jq openssl timeout ss sha256sum install setsid"
	[two-panel]="docker jq tar sha256sum"
	[shared-db]="go curl jq sqlite3 sha256sum"
	[upload]="docker curl jq tar sha256sum"
	[overview-live]="go curl jq sqlite3 sha256sum"
	[revoke]="docker curl jq tar sha256sum go"
	[docker-image]="docker curl jq tar sha256sum dd ss go"
	[cleanup]=""
	[git-guard]="git"
)
STEP_IDS=(rollout go-test lintarch web-typecheck web-lint web-build web-ui web-ui-p8
	tunnel mtls wss cert-reload cert-reload-e2e two-panel shared-db overview-live upload revoke
	docker-image cleanup git-guard)

: >"$MATRIX"
FAILED=0
SKIPPED=0
PASSED=0
STEP_SKIPS=0
INTERNAL_SKIPS=0
declare -a SKIP_LINES=()

record() {
	# record ID LABEL STATUS SECONDS NOTE COVERS
	printf '%s\t%s\t%s\t%d\t%s\t%s\n' "$1" "$2" "$3" "$4" "$5" "$6" >>"$MATRIX"
}

missing_tools() {
	local req=$1 tool
	for tool in $req; do
		command -v "$tool" >/dev/null 2>&1 || { printf '%s' "$tool"; return 0; }
	done
	return 0
}

only_selected() {
	# cleanup and git-guard are safety checks, never dropped by an ONLY subset.
	case "$1" in cleanup | git-guard) return 0 ;; esac
	[ -z "$ONLY" ] && return 0
	case ",$ONLY," in *",$1,"*) return 0 ;; esac
	return 1
}

clean_p8_resources() {
	[ "$DOCKER_OK" = 1 ] || return 0
	docker rm -f p8e-panel p8e-agent-b p8u-panel p8u-agent-b p8m-panel \
		p8w-panel p8w-agent-b p8w-neg-rogue p8w-neg-noca p8w-neg-plain \
		p8t-two-panel-a p8t-two-panel-b p8t-two-client \
		p8r-panel p8r-agent-b p8r-agent-c >/dev/null 2>&1 || true
	# The image slice creates one throwaway container from its build tag; it has
	# no fixed name, so it is selected by the image repository it came from.
	local cid
	for cid in $(docker ps -a --format '{{.ID}} {{.Image}}' 2>/dev/null |
		awk '$2 ~ /^p8i-e2e-/ { print $1 }'); do
		docker rm -f "$cid" >/dev/null 2>&1 || true
	done
	docker network rm p8e-net p8u-net p8t-two-net p8r-net p8w-net >/dev/null 2>&1 || true
	docker volume rm p8e-panel-root p8e-agent-b-root p8u-panel-root p8u-agent-b-root \
		p8m-panel-root p8t-two-panel-a-root p8t-two-panel-b-root \
		p8r-panel-root p8r-agent-b-root p8r-agent-c-root >/dev/null 2>&1 || true
	docker rmi saopanel:p8e-tunnel saopanel:p8u-upload saopanel:p8m-mtls \
		saopanel:p8t-two-panel saopanel:p8r-revoke >/dev/null 2>&1 || true
	# p8i-e2e-<stamp>-<pid>:build|:large and any dangling layer they produced.
	local tag
	for tag in $(docker images --format '{{.Repository}}:{{.Tag}}' 2>/dev/null |
		grep -F 'p8i-e2e-' || true); do
		docker rmi -f "$tag" >/dev/null 2>&1 || true
	done
	return 0
}

clean_temp_trees() {
	rm -rf "$ROOT"/build/p8-shared-db-lease.* "$ROOT"/build/p8t-two-panel.* \
		"$ROOT"/build/p8-direct-overview.* "$ROOT"/build/p8w-wss.* \
		"$ROOT"/build/p8r-cert-reload.* 2>/dev/null || true
	rm -rf "${TMPDIR:-/tmp}"/p8e-tunnel.* "${TMPDIR:-/tmp}"/p8u-upload.* \
		"${TMPDIR:-/tmp}"/p8m-mtls.* "${TMPDIR:-/tmp}"/p8r-revoke.* \
		"${TMPDIR:-/tmp}"/p8i-docker-image.* 2>/dev/null || true
	return 0
}

# on_exit removes the fixed P8 resources even when a step aborts the run, unless
# KEEP=1 or the cleanup step already did it. It never hides a failure: it only
# removes containers/names this acceptance owns.
on_exit() {
	local rc=$?
	if [ "$KEEP" = 0 ] && [ "${SKIP_CLEANUP:-0}" = 0 ] && [ ! -e "$RUN_DIR/.cleaned" ]; then
		clean_p8_resources
		clean_temp_trees
	fi
	return "$rc"
}
trap on_exit EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

# note_for ID LOG: one short evidence phrase for the matrix.
note_for() {
	local id=$1 log=$2
	case "$id" in
	go-test)
		printf '%s packages ok / %s FAIL' \
			"$(grep -c '^ok[[:space:]]' "$log" 2>/dev/null || true)" \
			"$(grep -c '^FAIL' "$log" 2>/dev/null || true)"
		;;
	lintarch)
		tail -n 1 "$log" 2>/dev/null | sed 's/^[[:space:]]*//'
		;;
	web-ui | web-ui-p8)
		printf '%s tests pass / %s fail' \
			"$(sed -n 's/^ℹ pass //p' "$log" 2>/dev/null | tail -1)" \
			"$(sed -n 's/^ℹ fail //p' "$log" 2>/dev/null | tail -1)"
		;;
	web-typecheck)
		printf 'no type errors'
		;;
	web-lint)
		tail -n 1 "$log" 2>/dev/null | sed 's/^[[:space:]]*//'
		;;
	web-build)
		printf '%s' "$(grep -m1 '^PASS ' "$log" 2>/dev/null | sed 's/^PASS  //')"
		;;
	rollout)
		tail -n 1 "$log" 2>/dev/null | sed 's/^[[:space:]]*//'
		;;
	cleanup | git-guard)
		tail -n 1 "$log" 2>/dev/null | sed 's/^[[:space:]]*//'
		;;
	*)
		printf '%s PASS lines / %s SKIP / %s FAIL' \
			"$(grep -c '^PASS ' "$log" 2>/dev/null || true)" \
			"$(grep -c '^SKIP ' "$log" 2>/dev/null || true)" \
			"$(grep -c '^FAIL' "$log" 2>/dev/null || true)"
		;;
	esac
}

collect_internal_skips() {
	# collect_internal_skips ID LOG: keep SKIP lines visible in the summary.
	local id=$1 log=$2 line
	[ -f "$log" ] || return 0
	while IFS= read -r line; do
		[ -n "$line" ] || continue
		STEP_SKIPS=$((STEP_SKIPS + 1))
		SKIP_LINES+=("$id: ${line#SKIP }")
	done < <(grep '^SKIP ' "$log" 2>/dev/null || true)
}

# ---------------------------------------------------------------- step bodies
# Each body runs in a subshell that the caller pipes through tee; return status
# is the body's status. Output must keep the PASS/FAIL/SKIP prefixes.

step_rollout() { tmo bash scripts/accept-p8-rollout.sh; }

step_go_test() { ( umask 022; tmo "$GO_BIN" test ./... -count=1 ); }

step_lintarch() {
	local out
	out=$(tmo "$GO_BIN" run ./internal/tools/lintarch 2>&1)
	local rc=$?
	printf '%s\n' "$out"
	[ "$rc" -eq 0 ] || return "$rc"
	printf '%s' "$out" | grep -q '0 violation(s)' || return 1
}

step_web_typecheck() {
	if [ -n "$PNPM_BIN" ]; then
		tmo "$PNPM_BIN" --dir web run typecheck
	else
		( cd web && tmo ./node_modules/.bin/vue-tsc --noEmit )
	fi
}

step_web_lint() {
	if [ -n "$PNPM_BIN" ]; then
		tmo "$PNPM_BIN" --dir web run lint
	else
		tmo "$NODE_BIN" web/scripts/lint-web.mjs
	fi
}

step_web_build() {
	rm -rf "$RUN_DIR/web-dist"
	( cd web && tmo ./node_modules/.bin/vite build --outDir "$RUN_DIR/web-dist" --emptyOutDir ) || return 1
	if diff -rq web/dist "$RUN_DIR/web-dist" >"$RUN_DIR/web-dist.diff" 2>&1; then
		printf 'PASS  fresh vite build is byte-identical to web/dist (%s files)\n' \
			"$(find "$RUN_DIR/web-dist" -type f | wc -l | tr -d ' ')"
	else
		printf 'FAIL  web/dist is stale: a fresh build differs\n'
		head -20 "$RUN_DIR/web-dist.diff"
		return 1
	fi
}

step_web_ui() { ( cd web && tmo "$NODE_BIN" --test scripts/*.test.mjs ); }

step_web_ui_p8() {
	( cd web && tmo "$NODE_BIN" --test \
		scripts/node-direct-overview.test.mjs \
		scripts/node-entry-mode.test.mjs \
		scripts/node-control-anchor.test.mjs \
		scripts/node-writer-lease.test.mjs )
}

step_tunnel() { tmo bash scripts/accept-p8-tunnel.sh; }
step_mtls() { tmo bash scripts/accept-p8-mtls.sh; }
step_wss() { tmo bash scripts/accept-p8-wss.sh; }
step_cert_reload_e2e() { tmo bash scripts/accept-p8-cert-reload.sh; }
step_two_panel() { tmo bash scripts/accept-p8-two-panel.sh; }
step_shared_db() { tmo bash scripts/accept-p8-shared-db-lease.sh; }
step_overview_live() { tmo bash scripts/accept-p8-direct-overview.sh; }
step_upload() { tmo bash scripts/accept-p8-upload.sh; }
step_revoke() { tmo bash scripts/accept-p8-revoke.sh; }
step_docker_image() { tmo bash scripts/accept-p8-docker-image.sh; }

# ---------------------------------------------------------------- cert-reload
# The static definitions gate. It pins the reload/SIGHUP wiring and the rotation
# test names without starting a process, so a missing wire or test is caught even
# on a run that skips the live step. The real rotation is the separate
# `cert-reload-e2e` step, which builds the panel and agent, rotates files under
# two running host processes and drives the mTLS data plane; no Docker.
# This gate is read-only: grep/stat over tracked sources, no container, no write.

sc_has() { [ -f "$1" ] && grep -Fq -- "$2" "$1"; }
sc_has_re() { [ -f "$1" ] && grep -Eq -- "$2" "$1"; }

# sc_has_all FILE STRING...: every literal string is present.
sc_has_all() {
	local file=$1 s
	[ -f "$file" ] || return 1
	shift
	for s in "$@"; do
		grep -Fq -- "$s" "$file" || return 1
	done
}

# sc_at_least FILE ERE MIN: at least MIN lines match the extended regex.
sc_at_least() {
	local n
	[ -f "$1" ] || return 1
	n=$(grep -Ec -- "$2" "$1" 2>/dev/null || true)
	[ "${n:-0}" -ge "$3" ]
}

SC_PASS=0
SC_FAIL=0

static_check() {
	# static_check NAME COMMAND...: one PASS/FAIL row and the step counters.
	local name=$1
	shift
	if "$@"; then
		printf 'PASS  %s\n' "$name"
		SC_PASS=$((SC_PASS + 1))
	else
		printf 'FAIL  %s\n' "$name"
		SC_FAIL=$((SC_FAIL + 1))
	fi
}

step_cert_reload() {
	local tlsreload=internal/core/tlsreload/tlsreload.go
	local agent_reload=internal/agentcore/api_tls_reload.go
	local agent_tls=internal/agentcore/api_tls.go
	local agent_api=cmd/agent/api.go
	local agent_watch=cmd/agent/tls_reload.go
	local panel_watch=cmd/saopanel/mtls_reload.go
	local bff=internal/bff/mtls.go
	SC_PASS=0
	SC_FAIL=0

	# The atomic three-file loader both reload paths share.
	static_check "tlsreload defines Files/Material/Reloader" \
		sc_has_all "$tlsreload" 'type Files struct' 'type Material struct' 'func New(f Files) *Reloader'
	static_check "tlsreload Get(force bool) is the SIGHUP entry" \
		sc_has "$tlsreload" 'func (r *Reloader) Get(force bool) (*Material, error)'
	static_check "tlsreload caches on the (mtime, size) signature" \
		sc_has "$tlsreload" 'if !force && r.loaded && r.id == ids {'
	static_check "tlsreload keeps the previous material when a read fails" \
		sc_at_least "$tlsreload" 'return r\.cur, err' 2
	static_check "tlsreload records a version only after a complete parse" \
		sc_has "$tlsreload" 'r.cur, r.id, r.loaded = mat, ids, true'
	static_check "tlsreload parses cert, key and CA as one set" \
		sc_has_all "$tlsreload" 'ReadFile(f.CertFile)' 'ReadFile(f.KeyFile)' 'ReadFile(f.CAFile)' \
		'tls.X509KeyPair(certPEM, keyPEM)'
	static_check "tlsreload rejects a mismatched or half-written triple" \
		sc_has "$tlsreload" 'are not a usable matching keypair'

	# Agent mTLS listener: every handshake asks the reloader, SIGHUP forces it.
	static_check "agent API exposes HasTLS/ReloadTLS" \
		sc_has_all "$agent_reload" 'func (s *APIServer) HasTLS() bool' 'func (s *APIServer) ReloadTLS() error'
	static_check "agent handshake consults the reloader on every connection" \
		sc_has "$agent_reload" 's.tlsLoader.Get(false)'
	static_check "agent ReloadTLS forces the three-file re-read" \
		sc_has "$agent_reload" 's.tlsLoader.Get(true)'
	static_check "agent failed reload keeps the previous identity" \
		sc_has_all "$agent_reload" 'keeping the previous certificate and client CA' 'keeping the previous certificate'
	static_check "agent handshake hook is installed on the base config" \
		sc_has "$agent_reload" 'cfg.GetConfigForClient = s.getConfigForClient'
	static_check "agent server wires the handshake hook" \
		sc_has "$ROOT/internal/agentcore/api_server.go" 'wireTLSReload(tlsCfg, s)'
	static_check "agent TLS config is rebuilt from one Material with ClientAuth" \
		sc_has_all "$agent_tls" 'func serverTLSConfig(m *tlsreload.Material) *tls.Config' \
		'ClientAuth: tls.RequireAndVerifyClientCert'
	static_check "agent refuses the handshake when no identity ever loaded" \
		sc_has "$agent_reload" 'no usable TLS material'
	static_check "agent reload path imports the shared tlsreload core" \
		sc_has "$agent_tls" 'saopanel/internal/core/tlsreload'

	# Panel mTLS client: next call notices a replacement, SIGHUP forces it.
	static_check "panel mTLS client exposes HasMTLS/ReloadMTLS" \
		sc_has_all "$bff" 'func (c *Client) ReloadMTLS() error' 'func (c *Client) HasMTLS() bool'
	static_check "panel mTLS reload forces the three-file read" \
		sc_has "$bff" 't.reload.Get(true)'
	static_check "panel mTLS call notices a replaced file without SIGHUP" \
		sc_has "$bff" 't.reload.Get(false)'
	static_check "panel mTLS bad reload fails the call closed" \
		sc_has "$bff" 'ErrAgentAPIUnavailable, err'
	static_check "panel mTLS client still verifies the node chain" \
		sc_has_re "$bff" 'RootCAs:[[:space:]]+m\.Pool'
	static_check "panel reload path imports the shared tlsreload core" \
		sc_has "$bff" 'saopanel/internal/core/tlsreload'

	# The signal wiring: both daemons always consume SIGHUP.
	static_check "agent registers SIGHUP and owns the subscription" \
		sc_has_all "$agent_watch" 'signal.Notify(ch, syscall.SIGHUP)' 'func watchTLSReload(' 'func reloadOnSignal('
	static_check "agent consumes SIGHUP with the API disabled" \
		sc_has_all "$agent_api" 'watchTLSReload(ctx, nil, logger)' 'watchTLSReload(ctx, srv, logger)'
	static_check "agent watcher logs a no-op instead of implying a reload" \
		sc_has "$agent_watch" 'if !hasTLS() {'
	static_check "panel registers SIGHUP" \
		sc_has_all "$panel_watch" 'signal.Notify(ch, syscall.SIGHUP)' 'func watchMTLSReload('
	static_check "panel consumes SIGHUP when the app is built" \
		sc_has "$ROOT/cmd/saopanel/serve.go" 'watchMTLSReload(ctx, bffClient, b.logger)'
	static_check "panel watcher logs a no-op instead of implying a reload" \
		sc_has "$panel_watch" 'if !client.HasMTLS() {'
	static_check "every systemd unit sends SIGHUP on systemctl reload" \
		bash -c 'for u in "$1"/deploy/systemd/*.service; do grep -Fq "ExecReload=/bin/kill -HUP \$MAINPID" "$u" || exit 1; done' _ "$ROOT"

	# The rotation behaviour lives in the Go suites; these pin that they exist.
	static_check "agent SIGHUP loop test drives one reload per signal" \
		sc_has_all "$ROOT/cmd/agent/tls_reload_test.go" 'TestReloadOnSignalOncePerSignal' 'TestReloadOnSignalSkipsLoopback'
	static_check "panel client rotation test forces ReloadMTLS" \
		sc_has_all "$ROOT/internal/bff/mtls_reload_test.go" 'TestMTLSClientReloadsRotatedCertificate' 'ReloadMTLS()'
	static_check "panel client bad-reload test fails closed" \
		sc_has_all "$ROOT/internal/bff/mtls_reload_test.go" 'TestMTLSClientBadReloadFailsClosed' 'ErrAgentAPIUnavailable'
	static_check "agent listener rotation test forces ReloadTLS" \
		sc_has_all "$ROOT/internal/agentcore/api_mtls_reload_test.go" 'TestAPIMTLSReloadsServerCertAndClientCA' 'ReloadTLS()'
	static_check "agent listener bad-reload test keeps the previous identity" \
		sc_has_all "$ROOT/internal/agentcore/api_mtls_reload_test.go" \
		'TestAPIMTLSBadReloadKeepsPreviousIdentityAndRefusesPlaintext' 'plaintext received 200 after a failed reload'

	if [ "$SC_FAIL" -gt 0 ]; then
		printf 'FAIL  %d cert-reload static check(s) failed, %d passed\n' "$SC_FAIL" "$SC_PASS"
		return 1
	fi
	printf 'INFO  %d cert-reload static checks passed\n' "$SC_PASS"
	return 0
}

step_cleanup() {
	if [ "$KEEP" = 1 ]; then
		printf 'SKIP  KEEP=1: resources and temp trees kept for inspection\n'
		return 0
	fi
	clean_p8_resources
	clean_temp_trees
	: >"$RUN_DIR/.cleaned"
	local rc=0
	if [ "$DOCKER_OK" = 1 ]; then
		docker system df >"$DF_AFTER" 2>&1 || true
		docker ps -a --format '{{.Names}}' | sort >"$RUN_DIR/docker-ps.after"
		docker volume ls -q | sort >"$RUN_DIR/docker-volumes.after"
		docker network ls --format '{{.Name}}' | sort >"$RUN_DIR/docker-networks.after"
		docker images --format '{{.Repository}}:{{.Tag}}' | sort >"$RUN_DIR/docker-images.after"
		local f
		for f in docker-ps docker-volumes docker-networks docker-images; do
			if ! diff -u "$RUN_DIR/$f.before" "$RUN_DIR/$f.after" >"$RUN_DIR/$f.diff"; then
				printf 'FAIL  Docker %s changed across the run (residue)\n' "$f"
				tail -8 "$RUN_DIR/$f.diff"
				rc=1
			fi
		done
		local df
		df=$(docker system df --format '{{.Type}}={{.TotalCount}}' 2>/dev/null | tr '\n' ' ')
		printf 'INFO  docker system df after cleanup: %s\n' "$df"
		printf 'INFO  containers=%s volumes=%s networks=%s images=%s\n' \
			"$(wc -l <"$RUN_DIR/docker-ps.after" | tr -d ' ')" \
			"$(wc -l <"$RUN_DIR/docker-volumes.after" | tr -d ' ')" \
			"$(wc -l <"$RUN_DIR/docker-networks.after" | tr -d ' ')" \
			"$(wc -l <"$RUN_DIR/docker-images.after" | tr -d ' ')"
		printf 'INFO  docker system df saved in %s (before: %s)\n' \
			"${DF_AFTER#$ROOT/}" "${DF_BEFORE#$ROOT/}"
	else
		clean_temp_trees
		printf 'INFO  Docker unavailable; only temp trees were cleaned\n'
	fi
	if [ "$rc" -eq 0 ]; then
		printf 'PASS  Docker lists match the pre-run baseline; temp trees removed\n'
	fi
	return "$rc"
}

step_git_guard() {
	local head_after staged_after rc=0
	head_after=$(git rev-parse HEAD 2>/dev/null || echo unknown)
	staged_after=$(git diff --cached --name-only 2>/dev/null | sort | sha256sum | awk '{print $1}')
	if [ "$head_after" != "$HEAD_BEFORE" ]; then
		printf 'FAIL  HEAD moved during acceptance: %s -> %s\n' "$HEAD_BEFORE" "$head_after"
		rc=1
	fi
	if [ "$staged_after" != "$STAGED_BEFORE" ]; then
		printf 'FAIL  the git index changed during acceptance (something was staged)\n'
		git diff --cached --name-only | head -20
		rc=1
	fi
	if [ "$rc" -eq 0 ]; then
		printf 'PASS  HEAD %s unchanged and the index is untouched (no git add, no commit)\n' \
			"$HEAD_BEFORE"
	fi
	return "$rc"
}

# ---------------------------------------------------------------- run one step

run_step() {
	local id=$1
	local label=${STEP_LABEL[$id]} covers=${STEP_COVERS[$id]} req=${STEP_REQUIRES[$id]}
	local skipvar="SKIP_$(printf '%s' "$id" | tr '[:lower:]-' '[:upper:]_')"
	local reason="" log=$LOGS/$id.log start elapsed rc status note
	local pass_lines=0 skip_lines=0

	if ! only_selected "$id"; then
		reason="not selected by ONLY"
	fi
	if [ -z "$reason" ] && [ "${!skipvar:-0}" = "1" ]; then
		reason="$skipvar=1"
	fi
	if [ -z "$reason" ]; then
		case "$req" in
		*docker*) [ "$DOCKER_OK" = 1 ] || reason="docker daemon unavailable" ;;
		esac
		# The image slice runs a host agent against the real Docker socket; it
		# needs uid 0 and refuses to pretend otherwise.
		if [ "$id" = docker-image ] && [ "$(id -u)" != 0 ]; then
			reason="requires root (host agent + Docker socket)"
		fi
		case "$req" in
		*go*) [ -x "$GO_BIN" ] || reason="go toolchain missing" ;;
		esac
		case "$req" in
		*node*) { [ -n "$NODE_BIN" ] && [ -x web/node_modules/.bin/vue-tsc ]; } || reason="node or web/node_modules missing" ;;
		esac
		if [ -z "$reason" ]; then
			local missing
			missing=$(missing_tools "$req")
			if [ -n "$missing" ]; then
				reason="required tool '$missing' is not installed"
			fi
		fi
	fi

	if [ -n "$reason" ]; then
		SKIPPED=$((SKIPPED + 1))
		printf 'SKIP  %-13s %s\n' "$id" "$reason" | tee "$log" >&2
		record "$id" "$label" SKIP 0 "$reason" "$covers"
		return 0
	fi

	# Clean-state guard: remove the fixed names this step owns before it starts.
	[ "$KEEP" = 0 ] && clean_p8_resources

	say_raw ""
	say_raw "== $id: $label =="
	local fn="step_${id//-/_}"
	if ! declare -F "$fn" >/dev/null; then
		printf 'FAIL  internal error: %s is not defined\n' "$fn" | tee "$log" >&2
		record "$id" "$label" FAIL 0 "missing step function $fn" "$covers"
		FAILED=$((FAILED + 1))
		return 0
	fi
	start=$(date +%s)
	( "$fn" ) 2>&1 | tee "$log"
	rc=${PIPESTATUS[0]}
	elapsed=$(($(date +%s) - start))
	note=$(note_for "$id" "$log")
	collect_internal_skips "$id" "$log"
	pass_lines=$(grep -c '^PASS ' "$log" 2>/dev/null || true)
	skip_lines=$(grep -c '^SKIP ' "$log" 2>/dev/null || true)
	if [ "$rc" -eq 0 ]; then
		if [ "$pass_lines" -eq 0 ] && [ "$skip_lines" -gt 0 ]; then
			status=SKIP
			SKIPPED=$((SKIPPED + 1))
		else
			status=PASS
			PASSED=$((PASSED + 1))
		fi
	else
		status=FAIL
		FAILED=$((FAILED + 1))
	fi
	record "$id" "$label" "$status" "$elapsed" "$note" "$covers"
	say_raw "-> $status $id (${elapsed}s)"
}

# ------------------------------------------------------------------------ main

for id in "${STEP_IDS[@]}"; do
	run_step "$id"
done

# Docker df after a KEEP=1 run: record it without comparing, so the evidence is
# never missing the number the goal asks for.
if [ "$KEEP" = 1 ] && [ "$DOCKER_OK" = 1 ] && [ ! -s "$DF_AFTER" ]; then
	docker system df >"$DF_AFTER" 2>&1 || true
fi

# --------------------------------------------------------------------- summary

say_raw ""
say_raw "================================ P8 MATRIX ================================"
printf '%-14s %-8s %6s  %s\n' STEP STATUS TIME NOTE | tee -a "$RUNLOG"
while IFS=$'\t' read -r id label status secs note covers; do
	printf '%-14s %-8s %5ss  %s\n' "$id" "$status" "$secs" "$note" | tee -a "$RUNLOG"
done <"$MATRIX"
say_raw ""
say_raw "coverage:"
while IFS=$'\t' read -r id label status secs note covers; do
	printf '  %-14s %s\n' "$id" "$covers" | tee -a "$RUNLOG"
done <"$MATRIX"

if [ "${#SKIP_LINES[@]}" -gt 0 ]; then
	say_raw ""
	say_raw "SKIP lines reported inside passing steps ($STEP_SKIPS):"
	for line in "${SKIP_LINES[@]}"; do
		say_raw "  - $line"
	done
fi

say_raw ""
say_raw "logs:      ${RUN_DIR#$ROOT/}/ (matrix.tsv, run.log, logs/, docker-df.*)"
if [ -s "$DF_BEFORE" ] && [ -s "$DF_AFTER" ]; then
	say_raw "docker df before:"
	sed 's/^/  /' "$DF_BEFORE" | tee -a "$RUNLOG"
	say_raw "docker df after:"
	sed 's/^/  /' "$DF_AFTER" | tee -a "$RUNLOG"
fi

say_raw ""
if [ "$FAILED" -gt 0 ]; then
	say_raw "P8 ACCEPTANCE FAIL ($FAILED step(s) failed, $SKIPPED skipped, $PASSED passed)"
	exit 1
fi
if [ "$SKIPPED" -gt 0 ]; then
	if [ "$STRICT" = 1 ]; then
		say_raw "P8 ACCEPTANCE FAIL (STRICT=1: $SKIPPED step(s) skipped)"
		exit 1
	fi
	say_raw "P8 ACCEPTANCE PASS (PARTIAL: $SKIPPED of ${#STEP_IDS[@]} steps skipped, see the SKIP reasons above)"
	exit 0
fi
say_raw "P8 ACCEPTANCE PASS ($PASSED/${#STEP_IDS[@]} steps passed$( [ "$STEP_SKIPS" -gt 0 ] && printf ', %s documented SKIP line(s) inside passing steps' "$STEP_SKIPS"))"
exit 0
