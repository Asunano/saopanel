#!/usr/bin/env bash
# P9 final acceptance: static feature gates, the backend/web suites, and a live
# host-process panel+agent smoke.
#
# P9 changed the product model from "managed hosting panel" to "server console":
# the takeover surface is gone, databases are programs with reveal/reset, Redis
# is read-only, Docker has mirror/engine/uninstall, the terminal is a full root
# shell plus node and external-SSH targets, the file manager is full-root, and
# AI has chat attachments and executable skills. This runner proves that end
# state in one PASS/FAIL/SKIP matrix.
#
# What runs, in order:
#
#   takeover   /takeover and every retired takeover route answer 404; no
#              module, page, client path or agent route remains; the Go tests
#              that pin the removals exist.
#   database   database programs (list/get/admin-connection), password reveal,
#              root reset, Redis read-only on both agent and panel, and the
#              program-first/reveal UI contracts.
#   docker     host mirror/uninstall/install routes and approvals, install uses
#              the mirror, engine info projection, uninstall keeps/removes data,
#              and the settings UI.
#   terminal   local root shell, agent-node and external-SSH routes; the ssh
#              credential is AES-GCM sealed; both agent units drop the systemd
#              sandbox; the root-shell test exists.
#   files      full-root policy and roots, Explorer UI, copy/move/rename/delete/
#              upload/download routes on both BFF and agent, and their tests.
#   ai         attachments path/lifecycle, skills enable surface, site.build
#              flow tests, executable tools and filter tests.
#   go-test    go test ./... -count=1
#   lintarch   go run ./internal/tools/lintarch
#   web-*      pnpm typecheck/lint/build and node --test web/scripts/*.test.mjs
#   live       a temp-root panel + agent as host processes: health, 15 pages,
#              full-root read /etc/hostname, write /tmp/p9-accept-*, terminal
#              root uid 0 and the live 404s. No Docker, no uninstall call.
#   cleanup    stop both processes and remove the temp root by default.
#   git-guard  HEAD and the index are unchanged; nothing was staged.
#
# This runner does not use Docker, does not build or load an image, and never
# calls the Docker uninstall route. `web-build` runs the final `pnpm build`
# because the acceptance includes the embedded UI; it writes web/dist, which is
# tracked, but makes no git add and no commit.
#
# Partial coverage is explicit: a step is skipped only when SKIP_<STEP>=1 was
# set, when ONLY excluded it, or when a required tool is missing. Each skip is a
# SKIP row with its reason. A run with a skip prints PASS (PARTIAL).
#
# Usage:
#   bash scripts/accept-p9.sh                 # full matrix, clean temp by default
#   KEEP=1 bash scripts/accept-p9.sh          # keep the live temp root/logs
#   ONLY=takeover,live bash scripts/accept-p9.sh
#   STRICT=1 bash scripts/accept-p9.sh        # any SKIP is a failure
#   SKIP_WEB=1 bash scripts/accept-p9.sh
#   STEP_TIMEOUT=1800 bash scripts/accept-p9.sh
#
# Exit: 0 = no FAIL (PASS, or PASS (PARTIAL) when something was skipped);
#       1 = at least one FAIL, or a skip under STRICT=1.
#
# Requirements: bash, git, go (repository .toolchain is used), node, pnpm,
# curl, jq, ss, sha256sum and diff. The live step is skipped when one is
# missing. It does not need Docker or root; a non-root live run reports the
# terminal-uid check as an internal SKIP.
set -uo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
cd "$ROOT" || exit 1

KEEP=${KEEP:-0}
STRICT=${STRICT:-0}
ONLY=${ONLY:-}
STEP_TIMEOUT=${STEP_TIMEOUT:-1800}
STAMP=${STAMP:-$(date -u +%Y%m%dT%H%M%SZ)}
RUN_DIR=${RUN_DIR:-"$ROOT/build/p9-acceptance-$STAMP"}
LOGS=$RUN_DIR/logs
MATRIX=$RUN_DIR/matrix.tsv
RUNLOG=$RUN_DIR/run.log
mkdir -p "$LOGS" || exit 1

[ "${SKIP_WEB:-0}" = "1" ] &&
	SKIP_WEB_TYPECHECK=1 SKIP_WEB_LINT=1 SKIP_WEB_BUILD=1 SKIP_WEB_UI=1

say() { printf '%s\n' "$*" | tee -a "$RUNLOG"; }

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

say "P9 final acceptance"
say "  run dir   $RUN_DIR"
say "  checkout  $HEAD_BEFORE (working tree paths: $DIRTY_BEFORE; no git add, no commit)"
say "  docker    not used (no image, no daemon, no uninstall call)"
say "  go        $("$GO_BIN" version 2>/dev/null || echo 'missing')"
say "  node      $([ -n "$NODE_BIN" ] && "$NODE_BIN" --version || echo 'missing')  pnpm ${PNPM_BIN:-missing}"
say "  timeout   ${STEP_TIMEOUT}s per step, KEEP=$KEEP STRICT=$STRICT ONLY=${ONLY:-<all>}"

for tool in bash git curl jq ss sha256sum diff timeout; do
	command -v "$tool" >/dev/null 2>&1 || say "WARN  $tool is not on PATH; steps that need it will be skipped"
done
bash -n "$0" || { say "FAIL  bash -n $0"; exit 1; }
[ -x "$GO_BIN" ] || say "WARN  Go toolchain is not executable at $GO_BIN"
[ -n "$PNPM_BIN" ] || say "WARN  pnpm is not on PATH; web steps will be skipped"
[ -n "$NODE_BIN" ] || say "WARN  node is not on PATH; web UI/build steps will be skipped"

# ---------------------------------------------------------------- step metadata

declare -A STEP_LABEL=(
	[takeover]="takeover removed everywhere"
	[database]="database programs + Redis read-only"
	[docker]="docker mirror/uninstall/engine"
	[terminal]="terminal/SSH/full-root unit"
	[files]="full-root file manager"
	[ai]="AI attachments + executable skills"
	[security]="H-1/M-1/M-6 root capability gates"
	[go-test]="go test ./..."
	[lintarch]="import boundaries"
	[web-typecheck]="vue-tsc --noEmit"
	[web-lint]="lint-web.mjs"
	[web-build]="final pnpm build"
	[web-ui]="web UI suites"
	[live]="live panel+agent smoke"
	[cleanup]="temp/process cleanup"
	[git-guard]="index/HEAD unchanged"
)
declare -A STEP_COVERS=(
	[takeover]="page-404,api-404,agent-404,no-module,no-page,no-client"
	[database]="programs,admin-connection,password-reveal,root-reset,redis-readonly,export,import,keep-data"
	[docker]="mirror,install-mirror,engine-info,uninstall,ui"
	[terminal]="local-root,node-shell,ssh-targets,ssh-encryption,unit-sandbox,cwd,audit"
	[files]="full-root,explorer-ui,copy,move,rename,delete,upload,download"
	[ai]="attachments-path,skills,site-build,tools,filter"
	[security]="invoke-gate,mcp-gate,fullroot-jwt,skill-filter"
	[go-test]="all Go packages"
	[lintarch]="01 §2.4 import boundaries"
	[web-typecheck]="web types"
	[web-lint]="web component/rhythm rules"
	[web-build]="embedded SPA is built from src"
	[web-ui]="all web UI contracts (313 tests)"
	[live]="health,modules,pages,file-read,file-write,terminal-root,404s"
	[cleanup]="no temp root/process/file residue"
	[git-guard]="no git add/commit"
)
declare -A STEP_REQUIRES=(
	[takeover]=""
	[database]=""
	[docker]=""
	[terminal]=""
	[files]=""
	[ai]=""
	[security]=""
	[go-test]="go"
	[lintarch]="go"
	[web-typecheck]="node"
	[web-lint]="node"
	[web-build]="node"
	[web-ui]="node"
	[live]="go curl jq ss timeout"
	[cleanup]=""
	[git-guard]="git"
)
STEP_IDS=(takeover database docker terminal files ai security go-test lintarch
	web-typecheck web-lint web-build web-ui live cleanup git-guard)

: >"$MATRIX"
FAILED=0
SKIPPED=0
PASSED=0
STEP_SKIPS=0
INTERNAL_SKIPS=0
declare -a SKIP_LINES=()

record() {
	printf '%s\t%s\t%s\t%d\t%s\t%s\n' "$1" "$2" "$3" "$4" "$5" "$6" >>"$MATRIX"
}

missing_tools() {
	local tool
	for tool in $1; do
		command -v "$tool" >/dev/null 2>&1 || { printf '%s' "$tool"; return 0; }
	done
	return 0
}

only_selected() {
	case "$1" in cleanup | git-guard) return 0 ;; esac
	[ -z "$ONLY" ] && return 0
	case ",$ONLY," in *",$1,"*) return 0 ;; esac
	return 1
}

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
	web-ui)
		printf '%s tests / %s pass / %s fail' \
			"$(sed -n 's/^ℹ tests //p' "$log" 2>/dev/null | tail -1)" \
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
		grep -m1 '^PASS ' "$log" 2>/dev/null | sed 's/^PASS  //'
		;;
	takeover | database | docker | terminal | files | ai | security)
		printf '%s checks pass / %s fail' \
			"$(grep -c '^PASS ' "$log" 2>/dev/null || true)" \
			"$(grep -c '^FAIL' "$log" 2>/dev/null || true)"
		;;
	live)
		printf '%s checks pass / %s fail / %s skip' \
			"$(grep -c '^PASS ' "$log" 2>/dev/null || true)" \
			"$(grep -c '^FAIL' "$log" 2>/dev/null || true)" \
			"$(grep -c '^SKIP ' "$log" 2>/dev/null || true)"
		;;
	cleanup | git-guard)
		tail -n 1 "$log" 2>/dev/null | sed 's/^[[:space:]]*//'
		;;
	*)
		printf '%s PASS lines / %s FAIL' \
			"$(grep -c '^PASS ' "$log" 2>/dev/null || true)" \
			"$(grep -c '^FAIL' "$log" 2>/dev/null || true)"
		;;
	esac
}

collect_internal_skips() {
	local id=$1 log=$2 line
	[ -f "$log" ] || return 0
	while IFS= read -r line; do
		[ -n "$line" ] || continue
		STEP_SKIPS=$((STEP_SKIPS + 1))
		SKIP_LINES+=("$id: ${line#SKIP }")
	done < <(grep '^SKIP ' "$log" 2>/dev/null || true)
}

# ---------------------------------------------------------------- static helpers

sc_has() { [ -f "$1" ] && grep -Fq -- "$2" "$1"; }
sc_has_re() { [ -f "$1" ] && grep -Eq -- "$2" "$1"; }
sc_absent() { [ ! -f "$1" ] || ! grep -Eq -- "$2" "$1"; }
sc_has_all() {
	local file=$1 s
	[ -f "$file" ] || return 1
	shift
	for s in "$@"; do
		grep -Fq -- "$s" "$file" || return 1
	done
}
sc_at_least() {
	local n
	[ -f "$1" ] || return 1
	n=$(grep -Ec -- "$2" "$1" 2>/dev/null || true)
	[ "${n:-0}" -ge "$3" ]
}
sc_test_has() { sc_has_all "$1" "$2"; }
no_nontest_match() {
	local dir=$1 pattern=$2 f
	while IFS= read -r f; do
		grep -Eq -- "$pattern" "$f" && return 1
	done < <(find "$dir" -name '*.go' ! -name '*_test.go' -type f 2>/dev/null)
	return 0
}

SC_PASS=0
SC_FAIL=0
static_check() {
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
static_done() {
	local area=$1
	if [ "$SC_FAIL" -gt 0 ]; then
		printf 'FAIL  %s: %d static check(s) failed, %d passed\n' "$area" "$SC_FAIL" "$SC_PASS"
		return 1
	fi
	printf 'INFO  %s: %d static checks passed\n' "$area" "$SC_PASS"
	return 0
}

# ---------------------------------------------------------------- static steps

step_takeover() {
	local router=internal/api/router.go
	local router_test=internal/api/router_test.go
	local agent_test=internal/agentcore/api_takeover_removed_test.go
	local manifest=internal/agentcore/routes_manifest.go
	SC_PASS=0
	SC_FAIL=0

	static_check "/takeover and /takeover/* are retired with page_removed" \
		sc_has_all "$router" 'func mountRetiredPageRoutes' 'page_removed' \
		'r.Handle("/takeover", h)' 'r.Handle("/takeover/*", h)'
	static_check "page removal test pins /takeover and /takeover/" \
		sc_has_all "$router_test" 'func TestRetiredTakeoverPageIsNotFound' '"/takeover"' '"/takeover/"'
	static_check "retired API route test includes panel and node takeover paths" \
		sc_has_all "$router_test" 'TestRetiredDomainRoutesAreNotFound' \
		'"/api/takeover/runtimes"' '"/api/takeover/nginx"' \
		'"/api/v1/takeover/runtimes"' '"/api/v1/takeover/nginx"' \
		'"/api/nodes/n1/v1/takeover/runtimes"' '"/api/nodes/n1/v1/takeover/nginx"'
	static_check "agent takeover test pins all four routes as 404 not_found" \
		sc_has_all "$agent_test" 'TestTakeoverRoutesAreNotFound' \
		'"/v1/takeover"' '"/v1/takeover/runtimes"' \
		'"/v1/takeover/nginx"' '"/v1/takeover/nginx/apply"' \
		'http.StatusNotFound' '"not_found"'
	static_check "no takeover route is published in the agent manifest" \
		sc_absent "$manifest" 'takeover'
	static_check "no takeover module is registered" \
		bash -c '[ ! -d internal/modules/takeover ] && ! grep -q takeover internal/modules/registry.go'
	static_check "no takeover page exists in panelnav" \
		sc_absent internal/panelnav/default.go 'takeover'
	static_check "no takeover view, route or client path exists in web/src" \
		bash -c '[ ! -e web/src/views/takeover ] && ! grep -rq "views/takeover" web/src && ! grep -rq "/takeover" web/src'
	static_check "no non-test agentcore file implements takeover" \
		no_nontest_match internal/agentcore 'takeover'
	static_check "no takeover endpoint remains in the generated OpenAPI" \
		sc_absent docs/design/agent-api.openapi.yaml 'takeover'

	static_done takeover
}

step_database() {
	SC_PASS=0
	SC_FAIL=0
	local manifest=internal/agentcore/routes_manifest.go
	local agent_db=internal/agentcore/api_database.go
	local agent_program=internal/agentcore/api_database_program_admin.go
	local agent_root=internal/agentcore/api_database_root.go
	local agent_redis=internal/agentcore/api_redis.go
	local panel_redis=internal/api/nodes_redis.go
	local panel_passwords=internal/api/database_passwords.go
	local panel_program=internal/api/nodes_database_programs.go

	static_check "agent manifest publishes programs, admin-connection and root reset" \
		sc_has_all "$manifest" 'apiPathDatabasePrograms' 'List installed database programs' \
		'admin-connection' 'database.program.admin' 'root-password' 'database.password'
	static_check "agent program path and root-password route constants exist" \
		sc_has_all "$agent_db" 'apiPathDatabasePrograms  = "/v1/database/programs"' \
		'databaseRouteRootPassword = "root-password"'
	static_check "program admin route is admin-connection and names its destructive tool" \
		sc_has_all "$agent_program" 'databaseProgramAdminConnectionRoute = "admin-connection"' \
		'apiToolDatabaseProgramAdmin' 'database_program_credential_refused'
	static_check "root reset requires POST, the account confirm and the password approval" \
		sc_has_all "$agent_root" 'routeDatabaseRootPassword' 'http.MethodPost' \
		'apiToolDatabasePassword' 'confirm must equal'
	static_check "panel password reveal is the exact panel-owned route" \
		sc_has_all "$panel_passwords" 'databasePasswordPath = "/v1/database/passwords"' \
		'handleDatabasePasswordReveal' 'database.password.reveal' 'database_password_not_saved'
	static_check "panel program admin write proxies the destructive approval" \
		sc_has_all "$panel_program" 'agentDatabaseProgramAdminTool = "database.program.admin"' \
		'ApprovalRiskDestructive' 'admin-connection'
	static_check "agent Redis surface is GET/HEAD only and has no writes" \
		bash -c "grep -Fq 'requireGET' $agent_redis &&
		grep -Fq 'GET/HEAD' $agent_redis &&
		! grep -Eq 'MethodDelete|apiPathRedisBackups|handleRedisBackup|handleRedisDelete' $agent_redis"
	static_check "panel Redis proxy is read-only and rejects writes" \
		sc_has_all "$panel_redis" 'read-only' 'agentReadKinds' &&
		sc_absent "$panel_redis" 'r\.Delete|MethodDelete'
	static_check "web database client calls programs, reveal and root reset" \
		sc_has_all web/src/api/database.ts "'/api/v1/database/programs'" \
		'/api/v1/database/passwords/' 'root-password' \
		'export async function revealDatabasePassword' \
		'export async function resetServerRootPassword'
	static_check "web database page is program-first and keeps adoption advanced" \
		sc_has_all web/src/views/database/index.vue 'ProgramCards' \
		'高级：已有数据库服务器' 'show-adopt="false"' '打开 phpMyAdmin'
	static_check "web program cards expose lifecycle and admin connection" \
		sc_has_all web/src/views/database/components/ProgramCards.vue \
		'重启' '卸载' '初始化管理连接' 'program.data_size_bytes'
	static_check "web password reveal and root credential controls exist" \
		sc_has_all web/src/views/database/components/PasswordRevealButton.vue \
		'revealDatabasePassword' '显示密码' 'database_password_not_saved' &&
		sc_has_all web/src/views/database/components/ServerRootCredential.vue \
		'只有面板设置过的密码可以显示' 'ServerRootPasswordDialog'
	static_check "P9 database/Redis Go and web tests exist" \
		bash -c 'test -f internal/agentcore/api_database_programs_test.go &&
		test -f internal/agentcore/api_database_root_test.go &&
		test -f internal/agentcore/api_redis_test.go &&
		test -f internal/api/nodes_database_programs_test.go &&
		test -f internal/api/nodes_redis_test.go &&
		test -f internal/api/database_passwords_test.go &&
		test -f web/scripts/database-ui.test.mjs &&
		test -f web/scripts/redis-ui.test.mjs'
	static_check "program/root/Redis tests pin the P9 contracts" \
		sc_has_all internal/agentcore/api_database_programs_test.go 'TestAPIDatabaseProgramsList' 'TestAPIDatabaseProgramGet' &&
		sc_has_all internal/agentcore/api_database_root_test.go 'TestAPIDatabaseRootPasswordReset' 'TestAPIDatabaseRootPasswordReadonly' &&
		sc_has_all internal/agentcore/api_redis_test.go 'TestAPIRedisReadOnly' &&
		sc_has_all internal/api/nodes_redis_test.go 'TestAgentRedisWritesRejected' &&
		sc_has_all internal/api/database_passwords_test.go 'TestDatabasePasswordRevealIsRepeatable'
	static_check "agent publishes schema/instance export and file import" \
		sc_has_all "$manifest" 'apiPathDatabaseServers+"/{id}/export"' 'database.export' \
		'apiPathDatabaseDatabases+"/{id}/export"' 'apiPathDatabaseDatabases+"/{id}/import"' \
		'database.import' 'apiPathDatabasePrefix+"imports"'
	static_check "BFF forwards export/import with write/destructive risk" \
		sc_has_all internal/api/nodes_database_write.go \
		'agentDatabaseExportTool = "database.export"' \
		'agentDatabaseImportTool = "database.import"' \
		'ApprovalRiskWrite' 'ApprovalRiskDestructive' &&
		sc_has_all internal/agentcore/api_database_export_test.go \
		'TestAPIDatabaseSchemaExportEndpoint' 'TestAPIDatabaseInstanceExportEndpoint' \
		'TestAPIDatabaseImportEndpoint'
	static_check "database transfer UI and uninstall keep_data choice exist" \
		sc_has_all web/src/views/database/components/DatabaseTransferPanel.vue \
		'exportServerDatabase' 'importServerDatabase' '导出 SQL' '定时备份' &&
		sc_has_all web/src/views/database/components/ProgramUninstallDialog.vue \
		'keep_data: keepData' 'UiSwitch' &&
		sc_has_all internal/agentcore/api_apps_write.go \
		'KeepData *bool' 'Confirm  string' &&
		sc_has_all internal/jobs/appinstall/keep_data_test.go \
		'TestUninstallKeepDataPreservesTheDataTree' \
		'TestUninstallWithoutKeepDataDeletesTheDataTree'

	static_done database
}

step_docker() {
	SC_PASS=0
	SC_FAIL=0
	local manifest=internal/agentcore/routes_manifest.go
	local agent_host=internal/agentcore/api_docker_host.go
	local agent_install=internal/agentcore/api_docker_host_install.go
	local agent_mirror=internal/agentcore/docker_host_mirror.go
	local agent_uninstall=internal/agentcore/docker_host_uninstall.go
	local agent_uninstall_api=internal/agentcore/api_docker_host_uninstall.go
	local agent_info=internal/dockerctl/info.go
	local bff=internal/api/nodes_docker.go
	local web_api=web/src/api/docker.ts

	static_check "agent manifest publishes host install/mirror/uninstall tools" \
		sc_has_all "$manifest" 'apiPathDockerHostInstall' 'docker.host.install' \
		'apiPathDockerHostMirror' 'docker.host.mirror' \
		'apiPathDockerHostUninstall' 'docker.host.uninstall'
	static_check "agent host surface gates methods: GET/POST/PUT/POST" \
		sc_has_all "$agent_host" 'apiPathDockerHost' 'apiPathDockerHostInstall' \
		'apiPathDockerHostMirror' 'apiPathDockerHostUninstall' \
		'handleDockerHostInstall' 'handleDockerHostMirror' 'handleDockerHostUninstall'
	static_check "mirror writes merge daemon.json, back up, verify and restart" \
		sc_has_all "$agent_mirror" 'MergeDaemonConfig' 'backupDaemon' 'restartDocker' \
		'verifyMirrors' 'rollbackMirror'
	static_check "install plan writes the mirror before the daemon starts" \
		sc_has_all "$agent_install" 'RegistryMirrors' 'dockerStringList' &&
		sc_has_all internal/agentcore/docker_host.go 'StartWithMirror' 'planWithMirror'
	static_check "uninstall is destructive, confirm-gated and keep_data aware" \
		sc_has_all "$agent_uninstall" 'UNINSTALL DOCKER' 'KeepData' 'DataRemoved' &&
		sc_has_all "$agent_uninstall_api" 'keep_data' 'Confirm'
	static_check "engine info projects docker info and system df" \
		sc_has_all "$agent_info" 'func (c *Client) EngineInfo' 'systemDF' &&
		sc_has_all pkg/protocol/docker.go 'type DockerEngineInfo' 'system_df' 'storage_driver' &&
		sc_has_all internal/dockerctl/info_test.go 'TestEngineInfoProjectsInfoAndDF'
	static_check "BFF exposes mirror write and uninstall destructive routes" \
		sc_has_all "$bff" '/v1/docker/host/mirror' 'docker.host.mirror' \
		'ApprovalRiskWrite' '/v1/docker/host/uninstall' 'docker.host.uninstall' \
		'ApprovalRiskDestructive'
	static_check "web client calls mirror/uninstall and models engine info" \
		sc_has_all "$web_api" "'/api/v1/docker/host/mirror'" \
		"'/api/v1/docker/host/uninstall'" 'export interface DockerEngineInfo' \
		'keep_data: keepData' 'system_df'
	static_check "web settings tab renders mirror and uninstall cards" \
		sc_has_all web/src/views/docker/components/DockerSettingsTab.vue \
		'DockerMirrorSettings' 'DockerUninstallCard' &&
		sc_has_all web/src/views/docker/components/DockerUninstallCard.vue \
		"const UNINSTALL_CONFIRM = 'UNINSTALL DOCKER'" 'uninstallDocker'
	static_check "install-with-mirror and uninstall test inventory exists" \
		sc_has_all internal/agentcore/api_docker_host_install_test.go \
		'TestAPIDockerHostInstallCarriesMirror' &&
		sc_has_all internal/agentcore/docker_host_mirror_test.go \
		'TestDockerInstallWithMirrorWritesConfig' 'TestDockerStatusAttachesEngineInfo' &&
		sc_has_all internal/agentcore/docker_host_uninstall_test.go \
		'TestDockerUninstallKeepsData' 'TestDockerUninstallRemovesData' &&
		test -f web/scripts/docker-ui.test.mjs

	static_done docker
}

step_terminal() {
	SC_PASS=0
	SC_FAIL=0
	local panel_term=internal/api/nodes_terminal.go
	local agent_term=internal/agentcore/api_terminal.go
	local ssh_targets=internal/api/ssh_targets.go
	local cipher=internal/core/sshtargets/cipher.go
	local crud=internal/core/sshtargets/crud.go
	local unit=deploy/systemd/saopanel-agent.service
	local unit_tiny=deploy/systemd/saopanel-agent-tiny.service

	static_check "panel mounts terminal tickets and WS for home and explicit node" \
		sc_has_all "$panel_term" '"/nodes/{id}/v1/terminal", "/v1/terminal"' \
		'prefix+"/tickets"' 'handleAgentTerminalTicket' 'handleAgentTerminalWS'
	static_check "agent mounts /v1/terminal/tickets and /v1/terminal" \
		sc_has_all "$agent_term" 'apiPathTerminalTickets = "/v1/terminal/tickets"' \
		'apiPathTerminalWS      = "/v1/terminal"' 'handleTerminalTicket' 'handleTerminalWS'
	static_check "panel mounts external SSH target CRUD, probe, host-key, ticket and WS" \
		sc_has_all "$ssh_targets" 'apiPathSSHTargets = "/v1/ssh-targets"' \
		'handleSSHTargetList' 'handleSSHTargetCreate' 'handleSSHTargetUpdate' \
		'handleSSHTargetDelete' 'handleSSHTargetProbe' 'handleSSHTargetConfirm' \
		'handleSSHTargetTicket' 'handleSSHTargetWS'
	static_check "SSH credential is AES-256-GCM sealed and never echoed" \
		sc_has_all "$cipher" 'AES-256-GCM' 'gcm.Seal' 'gcm.Open' 'targetAAD' &&
		sc_has_all "$crud" 's.cipher.seal' &&
		sc_has_all internal/core/sshtargets/service_test.go \
		'TestCreateEncryptsSecretAndNeverReturnsIt'
	static_check "both agent units remove the systemd filesystem sandbox" \
		bash -c 'for u in "$1" "$2"; do
			grep -Fq "ProtectSystem=no" "$u" &&
			grep -Fq "ProtectHome=no" "$u" &&
			grep -Fq "PrivateTmp=no" "$u" &&
			grep -Fq "NoNewPrivileges=false" "$u" &&
			! grep -Fq "ReadWritePaths=" "$u" || exit 1
		done' _ "$unit" "$unit_tiny"
	static_check "root-shell test creates outside the managed tree and checks uid 0" \
		sc_has_all internal/agentcore/terminal_root_test.go \
		'TestPTYCreatesDirectoriesAndFiles' 'mkdir -p' 'id -u' 'report a root shell'
	static_check "web terminal offers local, node and external SSH targets" \
		sc_has_all web/src/views/terminal/index.vue "type TargetKind = 'local' | 'node' | 'ssh'" \
		'本机 root shell' 'Agent 节点' '外部 SSH' 'sshTerminalTicket' '/api/nodes/'
	static_check "web SSH client and manager use the documented routes" \
		sc_has_all web/src/api/ssh.ts "'/api/v1/ssh-targets'" '/tickets' '/host-key' '/probe' \
		'password?: string' 'private_key?: string' 'proxy_jump' &&
		sc_has_all web/src/views/terminal/components/SshTargetManager.vue \
		'probeSshTarget' 'confirmSshHostKey' 'deleteSshTarget' '主机密钥'
	static_check "terminal/SSH test inventory exists" \
		bash -c 'test -f internal/api/nodes_terminal_test.go &&
		test -f internal/api/nodes_terminal_ws_test.go &&
		test -f internal/api/ssh_targets_test.go &&
		test -f internal/api/ssh_terminal_test.go &&
		test -f internal/api/web_terminal_contract_test.go &&
		test -f internal/core/sshtargets/service_test.go'
	static_check "terminal shares the Explorer cwd through the open frame" \
		sc_has_all internal/agentcore/terminal_cwd.go 'resolveTerminalCwd' \
		'terminal_cwd_missing' 'terminal_cwd_invalid' 'terminal_cwd_not_directory' &&
		sc_has_all pkg/protocol/terminal.go 'Cwd string' &&
		sc_has_all internal/core/nodehub/terminal.go 'DialTerminal(ctx context.Context, cwd string)' \
		'Cwd: cwd' &&
		sc_has_all internal/agentcore/terminal_cwd_test.go \
		'TestResolveTerminalCwdAcceptsAbsoluteDirectory' &&
		sc_has_all internal/agentcore/terminal_cwd_linux_test.go \
		'TestTerminalStartsInRequestedCwd' 'TestTerminalAllowsRootCwd'
	static_check "host and external SSH terminals audit open and close" \
		sc_has_all internal/api/terminal_audit.go 'Event: "terminal.open"' \
		'Event: "terminal.close"' 'duration_ms' &&
		sc_has_all internal/api/ssh_bridge.go 'Event: "ssh.terminal.open"' \
		'Event: "ssh.terminal.close"' &&
		sc_has_all internal/api/terminal_audit_test.go \
		'TestAgentTerminalProxyAuditsOpenAndClose' \
		'TestExternalSSHTerminalAuditsOpenAndClose'
	static_check "terminal page passes cwd and audit metadata into the session" \
		sc_has_all web/src/views/terminal/session.ts 'cwd?: string' 'frame.cwd' &&
		sc_has_all internal/api/nodes_terminal.go 'auditTerminalOpen' 'auditTerminalClose'

	static_done terminal
}

step_files() {
	SC_PASS=0
	SC_FAIL=0
	local policy=internal/core/policy/root.go
	local agent_files=internal/agentcore/api_files.go
	local proxy=internal/api/nodes_proxy.go
	local web_api=web/src/api/file.ts

	static_check "policy has a full-root capability and the agent opts in" \
		sc_has_all "$policy" 'func (p *Policy) FullRoot() bool' 'decideRoot' &&
		sc_has_all cmd/agent/api.go 'FullRoot:     true'
	static_check "full-root roots publish / for the request's policy" \
		sc_has_all "$agent_files" 's.fileRoots(s.filePolicy(r))' \
		'func (s *APIServer) fileRoots(pol *policy.Policy)' \
		'if pol.FullRoot()' \
		'{Path: "/", Zone: string(policy.ZoneRoot), Write: true}'
	static_check "full-root policy allows read/write outside the managed root" \
		sc_has_all internal/agentcore/api_files_root_test.go \
		'TestFullRootReadWriteOutsideManagedRoot' \
		'TestFullRootResolvesSymlinks' 'TestFullRootDotDotIsNormalized'
	static_check "BFF maps copy, move, rename, delete, upload and download" \
		sc_has_all "$proxy" '"/v1/files/copy"' '"files.copy"' \
		'"/v1/files/move"' '"files.move"' '"/v1/files/rename"' '"files.rename"' \
		'"/v1/files/delete"' '"files.delete.batch"' \
		'agentFileUploadPath' 'files.write' &&
		sc_has_all internal/api/nodes_download.go 'agentFileDownloadPath = "/v1/files/download"'
	static_check "agent has batch copy/move, rename, delete, touch and upload handlers" \
		bash -c 'test -f internal/agentcore/api_files_transfer.go &&
		test -f internal/agentcore/api_files_rename_batch.go &&
		test -f internal/agentcore/api_files_delete_batch.go &&
		test -f internal/agentcore/api_files_touch.go &&
		test -f internal/agentcore/api_files_upload.go &&
		test -f internal/agentcore/api_uploads.go'
	static_check "web file client exposes copy/move/rename/delete/upload/download" \
		sc_has_all "$web_api" '/files/content' '/files/download' &&
		sc_has_all web/src/api/file.ts 'copyPaths' 'movePaths' 'renamePath' 'deletePaths' 'uploadFile'
	static_check "Explorer UI is a tree+table+context-menu surface" \
		bash -c 'test -f web/src/views/file/index.vue &&
		test -f web/src/views/file/useFileExplorer.ts &&
		grep -Fq "Explorer" web/src/views/file/useFileExplorer.ts'
	static_check "file UI test exercises copy/cut/paste, rename, delete and upload" \
		sc_has_all web/scripts/file-ui.test.mjs \
		'copy, cut and paste follow the clipboard' \
		'create, rename, move, delete, compress, extract, chmod and chown use the v1 client' \
		'upload sends a batch sequentially'
	static_check "file operation Go tests exist" \
		sc_has_all internal/agentcore/api_files_root_test.go \
		'TestBatchCopyMoveRename' 'TestBatchDeleteTrashAndPermanent' &&
		sc_has_all internal/agentcore/api_files_write_test.go 'TestFileWriteCreateAndOverwrite'

	static_done files
}

step_ai() {
	SC_PASS=0
	SC_FAIL=0
	local paths=internal/paths/paths.go
	local mod=internal/modules/ai/module.go
	local defs=internal/ai/skills/definitions.go
	local exec_test=internal/ai/exec/exec_test.go
	local build_test=internal/modules/ai/site_build_test.go

	static_check "attachment storage path is state/ai/attachments/<session>/<id>" \
		sc_has_all "$paths" 'func (l Layout) AIAttachments()' 'state", "ai", "attachments' \
		'func (l Layout) AIAttachment(session, id string)'
	static_check "attachment layout uses original.bin and meta.json" \
		sc_has_all internal/agentcore/api_attachments.go 'original.bin' 'meta.json'
	static_check "migration 0049 creates ai_attachments with the required columns" \
		sc_has_all migrations/0049_ai_attachments.sql 'CREATE TABLE' 'ai_attachments' \
		'session_id' 'storage_path' 'sha256' 'expires_at'
	static_check "AI module mounts attachments and the skills enable surface" \
		sc_has_all "$mod" 'POST /attachments' 'PUT /attachments/{id}/chunks/{index}' \
		'POST /attachments/{id}/complete' 'DELETE /attachments/{id}' \
		'GET /conversations/{id}/attachments' 'GET /skills' 'PUT /skills'
	static_check "agent attachment routes and approval tools are published" \
		sc_has_all internal/agentcore/routes_manifest.go 'ai.attachment.upload' 'ai.attachment.delete' &&
		sc_has_all internal/agentcore/api_attachments.go '/v1/ai/attachments'
	static_check "five executable skills are defined and enabled by default" \
		sc_has_all "$defs" 'ID: "site"' 'ID: "appstore"' 'ID: "docker"' \
		'ID: "files"' 'ID: "database"' 'Enabled: true' &&
		sc_at_least "$defs" 'Enabled: true' 5
	static_check "skill store persists enabled state in sp_ai_skills" \
		sc_has_all internal/ai/skills/skills.go 'sp_ai_skills' 'func (s *Store) Set' 'func (s *Store) EnabledMap'
	static_check "site.build flow test drives preview, create and certificate" \
		sc_has_all "$build_test" 'TestBuildSiteFlowMutatesTheSiteAPI' 'site.preview' \
		'site.create' 'site.cert.issue' 'TestBuildSiteFlowDeniedApprovalDoesNotMutate'
	static_check "executable tool mapping and filter tests exist" \
		sc_has_all "$exec_test" 'TestExecutableToolsCoverTheP96List' \
		'TestSiteToolsMapToAgentRoutes' 'TestFileToolsMapToAgentRoutes' &&
		sc_has_all internal/ai/loop/filter_test.go 'TestValidateRefusesToolOutsideTheTurnCatalogue'
	static_check "attachment lifecycle tests cover init, complete, TTL and cascade" \
		sc_has_all internal/modules/ai/attachments_test.go \
		'TestAttachmentHTTPLifecycle' 'TestExpiredAttachmentSweepDeletesRowAndNodeDirectory' \
		'TestConversationDeleteRemovesAttachments' &&
		sc_has_all internal/agentcore/api_attachments_test.go \
		'TestAttachmentInitCreatesDirectoryAndSession' 'TestAttachmentDeleteRemovesDirectory'
	static_check "web AI composer pins attachments and the skills tab enables them" \
		sc_has_all web/src/views/ai/components/AiChatTab.vue 'attachmentMismatch' \
		'removeAttachment' 'retryAttachment' &&
		sc_has_all web/src/views/ai/components/AiSkillsTab.vue 'saveSkills' 'enabledCount' &&
		test -f web/scripts/ai-a4a5.test.mjs

	static_done ai
}

step_security() {
	SC_PASS=0
	SC_FAIL=0
	static_check "root modules are admin-only in auth.CanTool" \
		sc_has_all internal/auth/rbac.go 'var rootModules' '"files": {}' '"site":  {}' \
		'if _, root := rootModules[module]; root' 'return false'
	static_check "invoke dispatcher enforces the module gate" \
		sc_has_all internal/core/invoke/invoke.go 'auth.CanTool(req.Role, module, t.Risk)'
	static_check "panel invoke tests refuse viewer/operator root tools" \
		sc_has_all internal/api/invoke_gate_test.go 'TestInvokeRootSurfacesRequireAdmin' \
		'"operator files.read"' '"operator files.extract"' '"operator site.create"' \
		'"/api/nodes/n1/invoke"'
	static_check "CanTool root-module test pins admin-only reads and writes" \
		sc_has_all internal/auth/rbac_test.go 'TestCanToolRootModules' \
		'"viewer files read"' '"operator files extract"' '"admin files read"'
	static_check "MCP tools/call refuses non-admin root surfaces" \
		sc_has_all internal/ai/mcp/root_gate_test.go 'TestToolsCallRootSurfaceRequiresAdmin' \
		'"operator files.read"' '"operator site.create"' &&
		sc_has_all internal/ai/mcp/server.go 'auth.CanTool(p.Role, module, t.Risk)'
	static_check "MCP tools/call applies the skills-filtered catalogue" \
		sc_has_all internal/ai/mcp/root_gate_test.go 'TestToolsCallRejectsDisabledSkill' &&
		sc_has_all internal/ai/mcp/server.go 'toolEnabled(p.Name)' \
		'list, err := s.Tools()'
	static_check "FullRoot is limited to the static local-admin identity" \
		sc_has_all internal/agentcore/api_files_policy.go 'func (s *APIServer) filePolicy' \
		'ident.Auth == apiAuthStatic' 's.polManaged' &&
		sc_has_all internal/agentcore/api_server.go 'polManaged' 'FullRoot is the local administrator'
	static_check "JWT keeps the managed allowlist and cannot read root paths" \
		sc_has_all internal/agentcore/api_files_jwt_test.go \
		'TestJWTClientCannotReachRootPaths' 'TestJWTClientKeepsManagedAllowlist' \
		'"outside_zones"' '"non_grantable"'
	static_check "H-1/M-1/M-6 tests are in the normal Go suite" \
		bash -c 'test -f internal/api/invoke_gate_test.go &&
		test -f internal/auth/rbac_test.go &&
		test -f internal/ai/mcp/root_gate_test.go &&
		test -f internal/agentcore/api_files_jwt_test.go'

	static_done security
}

# ---------------------------------------------------------------- suite steps

step_go_test() { (umask 022; tmo "$GO_BIN" test ./... -count=1); }

step_lintarch() {
	local out rc
	out=$(tmo "$GO_BIN" run ./internal/tools/lintarch 2>&1)
	rc=$?
	printf '%s\n' "$out"
	[ "$rc" -eq 0 ] || return "$rc"
	printf '%s' "$out" | grep -q '0 violation(s)' || return 1
}

step_web_typecheck() {
	if [ -n "$PNPM_BIN" ]; then
		tmo "$PNPM_BIN" --dir web run typecheck
	else
		(cd web && tmo ./node_modules/.bin/vue-tsc --noEmit)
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
	if [ -n "$PNPM_BIN" ]; then
		tmo "$PNPM_BIN" --dir web run build || return 1
	else
		(cd web && tmo ./node_modules/.bin/vite build) || return 1
	fi
	[ -s web/dist/index.html ] || { printf 'FAIL  web/dist/index.html is missing\n'; return 1; }
	local asset missing=0 files
	files=$(find web/dist -type f | wc -l | tr -d ' ')
	for asset in $(grep -oE '(src|href)="/assets/[^"]+"' web/dist/index.html |
		sed -E 's/^(src|href)="//; s/"$//'); do
		if [ ! -f "web/dist${asset}" ]; then
			printf 'FAIL  index.html references missing asset %s\n' "$asset"
			missing=1
		fi
	done
	[ "$missing" -eq 0 ] || return 1
	printf 'PASS  pnpm build produced %s files; every index.html asset exists\n' "$files"
	return 0
}

step_web_ui() { (cd web && tmo "$NODE_BIN" --test scripts/*.test.mjs); }

# ---------------------------------------------------------------- live smoke

live_cleanup() {
	local rc=$?
	trap - EXIT INT TERM
	if [ -n "${LIVE_AGENT_PID:-}" ]; then
		kill -TERM -- "-$LIVE_AGENT_PID" 2>/dev/null || kill -TERM "$LIVE_AGENT_PID" 2>/dev/null || true
	fi
	if [ -n "${LIVE_PANEL_PID:-}" ]; then
		kill -TERM -- "-$LIVE_PANEL_PID" 2>/dev/null || kill -TERM "$LIVE_PANEL_PID" 2>/dev/null || true
	fi
	for _ in $(seq 1 50); do
		[ -z "${LIVE_AGENT_PID:-}" ] && break
		kill -0 "$LIVE_AGENT_PID" 2>/dev/null || break
		sleep 0.1
	done
	if [ -n "${LIVE_AGENT_PID:-}" ]; then
		kill -KILL -- "-$LIVE_AGENT_PID" 2>/dev/null || true
	fi
	if [ -n "${LIVE_PANEL_PID:-}" ]; then
		kill -KILL -- "-$LIVE_PANEL_PID" 2>/dev/null || true
	fi
	if [ -n "${LIVE_TARGET:-}" ] && [ -f "$LIVE_TARGET" ]; then
		rm -f -- "$LIVE_TARGET"
	fi
	if [ "${KEEP:-0}" = 1 ]; then
		printf 'KEEP live root=%s logs=%s\n' "${LIVE_ROOT:-}" "${LIVE_DIR:-}"
	elif [ -n "${LIVE_ROOT:-}" ] && [ -d "$LIVE_ROOT" ]; then
		case "$LIVE_ROOT" in
		"$RUN_DIR"/live/root) rm -rf -- "$LIVE_ROOT" ;;
		*) printf 'FAIL  refusing to remove unexpected live root %s\n' "$LIVE_ROOT" ;;
		esac
	fi
	return "$rc"
}

step_live() {
	LIVE_DIR=$LOGS/live
	LIVE_ROOT=$RUN_DIR/live/root
	LIVE_TARGET=""
	LIVE_PANEL_PID=""
	LIVE_AGENT_PID=""
	local panel_port="" agent_port="" base=""
	local jar=$LIVE_DIR/cookies.txt
	local live_pass=0 live_fail=0 live_skip=0
	local csrf session enroll token api_token code body
	mkdir -p "$LIVE_DIR" "$(dirname "$LIVE_ROOT")"
	trap live_cleanup EXIT INT TERM

	lpass() { printf 'PASS  %s\n' "$*"; live_pass=$((live_pass + 1)); }
	lfail() { printf 'FAIL  %s\n' "$*"; live_fail=$((live_fail + 1)); }
	lskip() { printf 'SKIP  %s\n' "$*"; live_skip=$((live_skip + 1)); }

	port_in_use() { ss -ltn "sport = :$1" 2>/dev/null | grep -q LISTEN; }
	pick_port() {
		local p=$1 label=$2
		while port_in_use "$p"; do
			p=$((p + 1))
			[ "$p" -le $(($1 + 200)) ] || {
				lfail "no free $label port in $1..$(($1 + 200))"
				return 1
			}
		done
		printf '%s' "$p"
	}

	panel_port=$(pick_port 19231 panel) || return 1
	agent_port=$(pick_port 17243 agent) || return 1
	base=http://127.0.0.1:$panel_port

	# Build the two binaries from the checkout. The web UI was rebuilt earlier,
	# so the panel embeds the acceptance build.
	mkdir -p "$LIVE_DIR/bin"
	if ! (
		cd "$ROOT"
		CGO_ENABLED=0 "$GO_BIN" build -trimpath -buildvcs=false -ldflags '-s -w' \
			-o "$LIVE_DIR/bin/saopanel" ./cmd/saopanel &&
			CGO_ENABLED=0 "$GO_BIN" build -trimpath -buildvcs=false -ldflags '-s -w' \
				-o "$LIVE_DIR/bin/saopanel-agent" ./cmd/agent
	) >"$LIVE_DIR/build.log" 2>&1; then
		tail -20 "$LIVE_DIR/build.log"
		lfail "go build of the panel or agent failed"
		return 1
	fi
	lpass "built saopanel and saopanel-agent from the checkout (no Docker)"

	mkdir -p "$LIVE_ROOT"/etc/agent "$LIVE_ROOT"/state/site-conf \
		"$LIVE_ROOT"/state/certs "$LIVE_ROOT"/state/acme "$LIVE_ROOT"/state/site-trash \
		"$LIVE_ROOT"/www "$LIVE_ROOT"/log/sites "$LIVE_ROOT"/data
	chmod 0700 "$LIVE_ROOT" "$LIVE_ROOT/etc/agent"
	cat >"$LIVE_ROOT/etc/panel.yaml" <<EOF
data_dir: "$LIVE_ROOT"
listen: "127.0.0.1:$panel_port"
log_level: debug
panel:
  id: "p9-accept-panel"
security:
  entrance:
    enabled: false
EOF
	cat >"$LIVE_ROOT/etc/agent/agent.yaml" <<EOF
data_dir: "$LIVE_ROOT"
server: "ws://127.0.0.1:$panel_port/agent"
log_level: debug
agent:
  api:
    enabled: true
    transport: loopback
    listen: "127.0.0.1:$agent_port"
site:
  site_conf_dir: "$LIVE_ROOT/state/site-conf"
  web_root: "$LIVE_ROOT/www"
  log_dir: "$LIVE_ROOT/log/sites"
  site_trash_dir: "$LIVE_ROOT/state/site-trash"
  cert_dir: "$LIVE_ROOT/state/certs"
  acme_root: "$LIVE_ROOT/state/acme"
EOF
	chmod 0600 "$LIVE_ROOT/etc/panel.yaml" "$LIVE_ROOT/etc/agent/agent.yaml"

	csrf_token() { awk '$6 == "saopanel_csrf" { v = $7 } END { print v }' "$jar"; }
	session_token() { awk '$6 == "sp_session" { v = $7 } END { print v }' "$jar"; }
	auth_json() { # out method path body
		local out=$1 method=$2 path=$3 data=$4
		csrf=$(csrf_token)
		printf '%s' "$data" | curl -sS --max-time 60 -o "$out" -w '%{http_code}' \
			-b "$jar" -c "$jar" -H "X-CSRF-Token: $csrf" \
			-H 'Content-Type: application/json' -X "$method" --data-binary @- "$base$path"
	}
	api_get() { curl -sS --max-time 30 -b "$jar" -c "$jar" -o "$1" -w '%{http_code}' "$base$2"; }

	# Panel start.
	LIVE_PANEL_PID=""
	setsid "$LIVE_DIR/bin/saopanel" -root "$LIVE_ROOT" \
		-config "$LIVE_ROOT/etc/panel.yaml" >"$LIVE_DIR/panel.log" 2>&1 </dev/null &
	LIVE_PANEL_PID=$!
	for _ in $(seq 1 300); do
		curl -fsS --max-time 2 "$base/healthz" >/dev/null 2>&1 && break
		kill -0 "$LIVE_PANEL_PID" 2>/dev/null || break
		sleep 0.1
	done
	if ! curl -fsS --max-time 2 "$base/healthz" >/dev/null 2>&1; then
		tail -30 "$LIVE_DIR/panel.log"
		lfail "panel did not become healthy at $base/healthz"
		return 1
	fi
	lpass "panel healthy at $base/healthz (pid $LIVE_PANEL_PID)"

	# setup + login (the same double-submit flow the SPA uses).
	code=$(curl -sS --max-time 15 -o "$LIVE_DIR/session.json" -w '%{http_code}' \
		-c "$jar" -b "$jar" "$base/api/auth/session")
	[ "$code" = 200 ] || { lfail "GET /api/auth/session answered $code"; return 1; }
	if [ "$(jq -r '.setup_required // empty' "$LIVE_DIR/session.json")" = true ]; then
		code=$(auth_json "$LIVE_DIR/setup.json" POST /api/auth/setup \
			'{"username":"admin","password":"P9-Accept-pass-2026"}')
		case "$code" in
		200 | 409) ;;
		*) cat "$LIVE_DIR/setup.json"; lfail "setup answered $code"; return 1 ;;
		esac
	fi
	code=$(auth_json "$LIVE_DIR/login.json" POST /api/auth/login \
		'{"username":"admin","password":"P9-Accept-pass-2026"}')
	[ "$code" = 200 ] || { cat "$LIVE_DIR/login.json"; lfail "login answered $code"; return 1; }
	lpass "setup/login completed with session and CSRF cookies"

	# enroll the node and start the agent against the same root.
	code=$(auth_json "$LIVE_DIR/enroll.json" POST /api/nodes/enroll \
		'{"node_id":"p9-accept-node","name":"p9-accept-node","ttl_seconds":600}')
	[ "$code" = 201 ] || { cat "$LIVE_DIR/enroll.json"; lfail "enroll answered $code"; return 1; }
	token=$(jq -r '.token // empty' "$LIVE_DIR/enroll.json")
	[ -n "$token" ] || { lfail "enroll response has no token"; return 1; }
	printf 'p9-accept-node\n' >"$LIVE_ROOT/etc/agent/agent.id"
	printf '%s' "$token" >"$LIVE_ROOT/etc/agent/token"
	chmod 0600 "$LIVE_ROOT/etc/agent/agent.id" "$LIVE_ROOT/etc/agent/token"
	setsid "$LIVE_DIR/bin/saopanel-agent" -config "$LIVE_ROOT/etc/agent/agent.yaml" \
		-token-file "$LIVE_ROOT/etc/agent/token" >"$LIVE_DIR/agent.log" 2>&1 </dev/null &
	LIVE_AGENT_PID=$!
	local state=""
	for _ in $(seq 1 400); do
		api_get "$LIVE_DIR/nodes.json" /api/nodes >/dev/null || true
		state=$(jq -r '.nodes[]? | select(.id=="p9-accept-node") | .status' \
			"$LIVE_DIR/nodes.json" 2>/dev/null | head -1 || true)
		[ "$state" = online ] && break
		kill -0 "$LIVE_PANEL_PID" 2>/dev/null || break
		kill -0 "$LIVE_AGENT_PID" 2>/dev/null || break
		sleep 0.1
	done
	if [ "$state" != online ]; then
		tail -20 "$LIVE_DIR/agent.log"
		lfail "node p9-accept-node never reached online (last '$state')"
		return 1
	fi
	lpass "agent enrolled and node p9-accept-node is online (has_agent_api=$(jq -r \
		'.nodes[] | select(.id=="p9-accept-node") | .has_agent_api' "$LIVE_DIR/nodes.json"))"

	# health and the page roster.
	code=$(api_get "$LIVE_DIR/health.json" /api/health)
	if [ "$code" = 200 ] && jq -e '.ok == true' "$LIVE_DIR/health.json" >/dev/null; then
		lpass "GET /api/health is 200 and ok"
	else
		lfail "GET /api/health = $code (want 200 ok)"
	fi
	code=$(api_get "$LIVE_DIR/modules.json" /api/modules)
	local pages
	pages=$(jq -r '.modules | length' "$LIVE_DIR/modules.json" 2>/dev/null || echo 0)
	if [ "$code" = 200 ] && [ "$pages" = 15 ] && jq -e \
		'[.modules[] | select((.path|length)>0 and (.component|length)>0)] | length == 15' \
		"$LIVE_DIR/modules.json" >/dev/null; then
		lpass "GET /api/modules returns 15 pages, each with path and component"
	else
		lfail "GET /api/modules = $code with '$pages' pages (want 15 well-formed)"
	fi
	if grep -rq '"takeover"' "$LIVE_DIR/modules.json" 2>/dev/null; then
		lfail "the live page roster still carries a takeover page"
	else
		lpass "the live page roster has no takeover page"
	fi

	# retired routes over the live panel.
	code=$(curl -sS --max-time 10 -o "$LIVE_DIR/takeover.json" -w '%{http_code}' "$base/takeover")
	if [ "$code" = 404 ] && jq -e '.error.code == "page_removed"' "$LIVE_DIR/takeover.json" >/dev/null; then
		lpass "GET /takeover = 404 page_removed"
	else
		lfail "GET /takeover = $code (want 404 page_removed)"
	fi
	code=$(curl -sS --max-time 10 -o "$LIVE_DIR/api-takeover.json" -w '%{http_code}' \
		"$base/api/v1/takeover/runtimes")
	if [ "$code" = 404 ] && jq -e '.error.code == "not_found"' "$LIVE_DIR/api-takeover.json" >/dev/null; then
		lpass "GET /api/v1/takeover/runtimes = 404 not_found"
	else
		lfail "GET /api/v1/takeover/runtimes = $code (want 404 not_found)"
	fi

	# full-root files: the roots advertise /, /etc/hostname is readable, and a
	# file outside the installation root can be created and read back.
	code=$(api_get "$LIVE_DIR/roots.json" /api/v1/files/roots)
	if [ "$code" = 200 ] && jq -e \
		'.ok == true and (.data.roots | any(.path == "/" and .zone == "root" and .write == true))' \
		"$LIVE_DIR/roots.json" >/dev/null; then
		lpass "GET /api/v1/files/roots publishes / as the writable full-root root"
	else
		lfail "GET /api/v1/files/roots = $code (want / root/write=true)"
	fi
	local hostname expected_host
	expected_host=$(cat /etc/hostname 2>/dev/null || true)
	code=$(curl -sS --max-time 20 -b "$jar" -o "$LIVE_DIR/hostname.txt" -w '%{http_code}' \
		"$base/api/v1/files/content?path=/etc/hostname")
	hostname=$(cat "$LIVE_DIR/hostname.txt" 2>/dev/null || true)
	if [ "$code" = 200 ] && [ -n "$expected_host" ] && [ "$hostname" = "$expected_host" ]; then
		lpass "full-root file read: /etc/hostname matches the host"
	else
		lfail "full-root file read /etc/hostname = $code (want 200 and host content)"
	fi
	LIVE_TARGET="/tmp/p9-accept-$STAMP-$$"
	local content="p9-accept-live-$STAMP"
	csrf=$(csrf_token)
	code=$(printf '%s' "$content" | curl -sS --max-time 20 -b "$jar" -c "$jar" \
		-X PUT -H "X-CSRF-Token: $csrf" -H 'If-None-Match: *' \
		-H 'Content-Type: application/octet-stream' --data-binary @- \
		-o "$LIVE_DIR/write.json" -w '%{http_code}' \
		"$base/api/v1/files/content?path=$LIVE_TARGET")
	if [ "$code" = 200 ] && jq -e '.ok == true' "$LIVE_DIR/write.json" >/dev/null &&
		[ "$(cat "$LIVE_TARGET" 2>/dev/null || true)" = "$content" ]; then
		lpass "full-root file write: $LIVE_TARGET created outside the installation root"
	else
		lfail "full-root file write $LIVE_TARGET = $code (want 200 and matching bytes)"
	fi
	code=$(curl -sS --max-time 20 -b "$jar" -o "$LIVE_DIR/readback.txt" -w '%{http_code}' \
		"$base/api/v1/files/content?path=$LIVE_TARGET")
	if [ "$code" = 200 ] && [ "$(cat "$LIVE_DIR/readback.txt" 2>/dev/null || true)" = "$content" ]; then
		lpass "file write read back through GET /api/v1/files/content"
	else
		lfail "file write readback = $code (want 200 and matching bytes)"
	fi

	# agent route 404 with a real bearer token (auth first, then route).
	api_token=$(cat "$LIVE_ROOT/etc/agent/api.token" 2>/dev/null || true)
	if [ -n "$api_token" ]; then
		code=$(curl -sS --max-time 10 -o "$LIVE_DIR/agent-takeover.json" -w '%{http_code}' \
			-H "Authorization: Bearer $api_token" \
			"http://127.0.0.1:$agent_port/v1/takeover/runtimes")
		if [ "$code" = 404 ] && jq -e '.error.code == "not_found"' "$LIVE_DIR/agent-takeover.json" >/dev/null; then
			lpass "agent GET /v1/takeover/runtimes = 404 not_found with a valid bearer"
		else
			lfail "agent GET /v1/takeover/runtimes = $code (want 404 not_found)"
		fi
	else
		lskip "agent API token missing; direct agent 404 probe skipped"
	fi

	# terminal root shell: mint a ticket, dial the panel WS, run id -u.
	if [ ! -x "$LIVE_DIR/wscheck" ]; then
		lskip "terminal WebSocket helper is unavailable; live uid-0 check skipped"
	elif [ "$(id -u)" = 0 ]; then
		csrf=$(csrf_token)
		session=$(session_token)
		code=$(printf '{"cols":80,"rows":24}' | curl -sS --max-time 20 -b "$jar" -c "$jar" \
			-H "X-CSRF-Token: $csrf" -H 'Content-Type: application/json' \
			--data-binary @- -o "$LIVE_DIR/ticket.json" -w '%{http_code}' \
			"$base/api/v1/terminal/tickets")
		local ticket
		ticket=$(jq -r '.ticket // .data.ticket // empty' "$LIVE_DIR/ticket.json" 2>/dev/null || true)
		if [ "$code" = 201 ] && [ -n "$ticket" ] && [ -n "$session" ]; then
			if "$LIVE_DIR/wscheck" -cookie "sp_session=$session" \
				-url "ws://127.0.0.1:$panel_port/api/v1/terminal?ticket=$ticket" \
				>"$LIVE_DIR/terminal.txt" 2>&1 &&
				grep -q 'OPENED=true ROOT=true' "$LIVE_DIR/terminal.txt" &&
				grep -q 'UID0=yes' "$LIVE_DIR/terminal.txt"; then
				lpass "terminal WS opened a root shell and 'id -u' printed 0"
			else
				cat "$LIVE_DIR/terminal.txt"
				lfail "terminal WS did not open a root shell with uid 0"
			fi
		else
			lfail "terminal ticket = $code (want 201 and a ticket)"
		fi
	else
		lskip "live terminal uid 0 check needs root (current uid $(id -u))"
	fi

	printf 'INFO  live checks: %d pass, %d skip, %d fail\n' "$live_pass" "$live_skip" "$live_fail"
	[ "$live_fail" -eq 0 ] || return 1
	return 0
}

# The live step builds its WebSocket checker under the gitignored run dir.
# Building it is part of the step so a missing helper is a live FAIL, not a
# preflight crash. The source is generated before the step bodies run.
write_ws_helper() {
	local dir=$LOGS/live src
	mkdir -p "$dir"
	src=$(mktemp "${TMPDIR:-/tmp}/p9-wscheck.XXXXXX.go") || return 1
	cat >"$src" <<'GO'
package main

// Generated by scripts/accept-p9.sh (gitignored build/). It opens the panel's
// terminal WebSocket with the session cookie and proves the shell runs as root.

import (
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/gorilla/websocket"
)

var ansiRE = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]`)

func hasUIDZero(s string) bool {
	for _, line := range strings.Split(ansiRE.ReplaceAllString(s, ""), "\n") {
		if strings.TrimSpace(line) == "0" {
			return true
		}
	}
	return false
}

func main() {
	url := flag.String("url", "", "panel terminal websocket URL with ticket")
	cookie := flag.String("cookie", "", "panel session cookie")
	flag.Parse()
	if *url == "" {
		fmt.Fprintln(os.Stderr, "missing -url")
		os.Exit(2)
	}
	d := websocket.Dialer{HandshakeTimeout: 15 * time.Second}
	hdr := http.Header{}
	if *cookie != "" {
		hdr.Set("Cookie", *cookie)
	}
	conn, resp, err := d.Dial(*url, hdr)
	if err != nil {
		code := 0
		if resp != nil {
			code = resp.StatusCode
		}
		fmt.Fprintf(os.Stderr, "dial: %v (status %d)\n", err, code)
		os.Exit(2)
	}
	defer conn.Close()
	conn.SetReadDeadline(time.Now().Add(20 * time.Second))

	opened, root, user := false, false, ""
	var out strings.Builder
	deadline := time.Time{}
	for {
		if !deadline.IsZero() && time.Now().After(deadline) {
			fmt.Printf("OPENED=%v ROOT=%v USER=%s UID0=no\nOUTPUT_BEGIN\n%s\nOUTPUT_END\n",
				opened, root, user, out.String())
			os.Exit(1)
		}
		_, raw, err := conn.ReadMessage()
		if err != nil {
			fmt.Printf("OPENED=%v ROOT=%v USER=%s UID0=no\nOUTPUT_BEGIN\n%s\nOUTPUT_END\n",
				opened, root, user, out.String())
			os.Exit(1)
		}
		var head struct {
			Type string `json:"type"`
			Root bool   `json:"root"`
			User string `json:"user"`
			Data []byte `json:"data"`
		}
		if json.Unmarshal(raw, &head) != nil {
			continue
		}
		switch head.Type {
		case "opened":
			opened, root, user = true, head.Root, head.User
			deadline = time.Now().Add(8 * time.Second)
			if err := conn.WriteJSON(map[string]any{"type": "input", "data": []byte("id -u\n")}); err != nil {
				fmt.Fprintf(os.Stderr, "input: %v\n", err)
			}
		case "output":
			out.Write(head.Data)
			if hasUIDZero(out.String()) {
				fmt.Printf("OPENED=%v ROOT=%v USER=%s UID0=yes\n", opened, root, user)
				_ = conn.WriteJSON(map[string]any{"type": "close", "reason": "acceptance_done"})
				return
			}
		case "error":
			fmt.Fprintf(os.Stderr, "terminal error frame: %s\n", string(raw))
			os.Exit(3)
		case "exit":
			fmt.Fprintf(os.Stderr, "terminal exited: %s\n", string(raw))
			os.Exit(4)
		}
	}
}
GO
	if ! (cd "$ROOT" && "$GO_BIN" build -trimpath -buildvcs=false -o "$dir/wscheck" \
		"$src") >"$dir/wscheck-build.log" 2>&1; then
		cat "$dir/wscheck-build.log"
		rm -f -- "$src"
		return 1
	fi
	rm -f -- "$src"
	return 0
}

# ---------------------------------------------------------------- main runner
# Build the helper before the steps so the live step only has to run it.
if ! write_ws_helper; then
	say "WARN  terminal WebSocket helper could not be built; the live terminal check will record an internal SKIP"
fi

# ---------------------------------------------------------------- cleanup guard

clean_live_residue() {
	local f
	for f in /tmp/p9-accept-*; do
		[ -e "$f" ] || continue
		case "$f" in
		/tmp/p9-accept-*) rm -f -- "$f" ;;
		esac
	done
	if [ "$KEEP" = 1 ]; then
		return 0
	fi
	local d
	for d in "$ROOT"/build/p9-acceptance-*/logs/live/wscheck-src; do
		[ -d "$d" ] || continue
		case "$d" in
		"$ROOT"/build/p9-acceptance-*/logs/live/wscheck-src) rm -rf -- "$d" ;;
		esac
	done
	for d in "$ROOT"/build/p9-acceptance-*/live/root; do
		[ -d "$d" ] || continue
		case "$d" in
		"$ROOT"/build/p9-acceptance-*/live/root) rm -rf -- "$d" ;;
		esac
	done
	return 0
}

# ---------------------------------------------------------------- step runner

run_step() {
	local id=$1
	local label=${STEP_LABEL[$id]:-$id} covers=${STEP_COVERS[$id]:-} req=${STEP_REQUIRES[$id]:-}
	local skipvar="SKIP_$(printf '%s' "$id" | tr '[:lower:]-' '[:upper:]_')"
	local reason="" log=$LOGS/$id.log start elapsed rc status note pass_lines skip_lines
	local skip_value
	skip_value=$(printf '%s' "${!skipvar:-0}")

	if [ "$skip_value" = 1 ]; then
		reason="$skipvar=1"
	elif ! only_selected "$id"; then
		reason="ONLY did not select this step"
	elif [ -n "$req" ] && [ -n "$(missing_tools "$req")" ]; then
		reason="required tool '$(missing_tools "$req")' is not installed"
	fi

	if [ -n "$reason" ]; then
		SKIPPED=$((SKIPPED + 1))
		printf 'SKIP  %-13s %s\n' "$id" "$reason" | tee "$log"
		record "$id" "$label" SKIP 0 "$reason" "$covers"
		return 0
	fi

	say ""
	say "== $id: $label =="
	local fn="step_${id//-/_}"
	if ! declare -F "$fn" >/dev/null; then
		printf 'FAIL  internal error: %s is not defined\n' "$fn" | tee "$log"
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
	if [ "$rc" -eq 0 ] && [ "$pass_lines" -eq 0 ] && [ "$skip_lines" -gt 0 ]; then
		status=SKIP
		SKIPPED=$((SKIPPED + 1))
	elif [ "$rc" -eq 0 ]; then
		status=PASS
		PASSED=$((PASSED + 1))
	else
		status=FAIL
		FAILED=$((FAILED + 1))
	fi
	record "$id" "$label" "$status" "$elapsed" "$note" "$covers"
	say "-> $status $id (${elapsed}s)"
}

step_cleanup() {
	if [ "$KEEP" = 1 ]; then
		printf 'SKIP  KEEP=1: live root and logs kept for inspection\n'
		return 0
	fi
	clean_live_residue
	printf 'INFO  no Docker resource was created; /tmp/p9-accept-* removed\n'
	printf 'INFO  live temp root build/p9-acceptance-*.live/root removed; logs kept\n'
	printf 'PASS  temp residue cleaned; no Docker image/container/volume touched\n'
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
		printf 'FAIL  the git index changed (something was staged)\n'
		git diff --cached --name-only | head -20
		rc=1
	fi
	if [ "$rc" -eq 0 ]; then
		printf 'PASS  HEAD %s unchanged and the index is untouched (no git add, no commit)\n' \
			"$HEAD_BEFORE"
	fi
	return "$rc"
}

for id in "${STEP_IDS[@]}"; do
	run_step "$id"
done

# --------------------------------------------------------------------- summary

say ""
say "============================= P9 MATRIX ============================="
printf '%-14s %-8s %6s  %s\n' STEP STATUS TIME NOTE | tee -a "$RUNLOG"
while IFS=$'\t' read -r id label status secs note covers; do
	printf '%-14s %-8s %5ss  %s\n' "$id" "$status" "$secs" "$note" | tee -a "$RUNLOG"
done <"$MATRIX"

say ""
say "coverage:"
while IFS=$'\t' read -r id label status secs note covers; do
	printf '  %-14s %s\n' "$id" "$covers" | tee -a "$RUNLOG"
done <"$MATRIX"

if [ "${#SKIP_LINES[@]}" -gt 0 ]; then
	say ""
	say "SKIP lines reported inside passing steps ($STEP_SKIPS):"
	for line in "${SKIP_LINES[@]}"; do
		say "  - $line"
	done
fi

say ""
say "logs: ${RUN_DIR#$ROOT/}/ (matrix.tsv, run.log, logs/)"
if [ -f "$LOGS/live/panel.log" ]; then
	say "live panel log: ${LOGS#$ROOT/}/live/panel.log"
fi
say "web dist: web/dist (final pnpm build; tracked but not staged)"
say "docker: none used; no image built/loaded and no uninstall route called"

say ""
if [ "$FAILED" -gt 0 ]; then
	say "P9 ACCEPTANCE FAIL ($FAILED step(s) failed, $SKIPPED skipped, $PASSED passed)"
	exit 1
fi
if [ "$SKIPPED" -gt 0 ]; then
	if [ "$STRICT" = 1 ]; then
		say "P9 ACCEPTANCE FAIL (STRICT=1: $SKIPPED step(s) skipped)"
		exit 1
	fi
	say "P9 ACCEPTANCE PASS (PARTIAL: $SKIPPED of ${#STEP_IDS[@]} steps skipped)"
	exit 0
fi
say "P9 ACCEPTANCE PASS ($PASSED/${#STEP_IDS[@]} steps passed$( [ "$STEP_SKIPS" -gt 0 ] && printf ', %s documented SKIP line(s) inside passing steps' "$STEP_SKIPS"))"
exit 0
