# P9 final acceptance — server console end state

> 2026-12-07 (UTC). Orchestrator: `scripts/accept-p9.sh`. This document records
> the clean full run that proves the P9 end state across backend, web, the
> H-1/M-1/M-6 security fixes, and a live host-process panel+agent pair.
>
> **Result: P9 ACCEPTANCE PASS — 16/16 steps, 0 FAIL, 0 SKIP.**
> **78 static feature checks + 15 live checks passed; `go test ./...` is 81
> packages ok / 0 FAIL; web UI is 313/313; step time 146s (≈2m26s).**
>
> Retained run log (gitignored): `build/p9-final-security2.log`, containing the
> matrix, step checks and live output. The per-step
> `build/p9-acceptance-final-security2/` directory is not present in the current
> tree; the log is the retained copy for this run.

## 1. Scope and command

```bash
cd /root/work/saopanel-git
STAMP=final-security2 bash scripts/accept-p9.sh        # exit 0
```

The runner executes sixteen steps in order and collects the PASS/FAIL/SKIP rows
itself:

| Step | Command or gate |
|---|---|
| `takeover` | static: page/API/agent 404s, no module/page/client/OpenAPI refs |
| `database` | static: programs, admin-connection, reveal, root reset, Redis read-only, export/import/keep_data, UI |
| `docker` | static: host mirror/install/uninstall tools, install-with-mirror, engine info, UI |
| `terminal` | static: local/node/external-SSH routes, AES-GCM credential, unit sandbox, cwd, open/close audit |
| `files` | static: full-root policy/roots, Explorer UI, copy/move/rename/delete/upload/download |
| `ai` | static: attachment path/lifecycle, skills enable, site.build, tools/filter |
| `security` | static: H-1 invoke/MCP root gates, M-1 FullRoot/JWT split, M-6 skill filter |
| `go-test` | `go test ./... -count=1` (umask 022) |
| `lintarch` | `go run ./internal/tools/lintarch` |
| `web-typecheck` | `pnpm --dir web run typecheck` |
| `web-lint` | `pnpm --dir web run lint` |
| `web-build` | final `pnpm --dir web run build` + index asset check |
| `web-ui` | `node --test web/scripts/*.test.mjs` |
| `live` | temp-root panel + agent host processes, HTTP/WS smoke |
| `cleanup` | remove the temp root and `/tmp/p9-accept-*`; no Docker resources |
| `git-guard` | HEAD unchanged and the index untouched |

The static steps are grep/test-inventory gates over the production sources; the
Go suites they name are what prove behaviour. The live step is the only one that
starts processes.

No Docker is used: no daemon call, no image build/load, no container/volume, and
no call to `POST /v1/docker/host/uninstall`. `web-build` does write the tracked
`web/dist` (the task explicitly allows the final build because UI acceptance is
part of the run); it makes no `git add` and no commit.

## 2. Environment

| Item | Value |
|---|---|
| Repository | `/root/work/saopanel-git` |
| HEAD | `9d4a759ac102fda92786378b3b43e53930e3ff33` (unchanged before/after) |
| Working tree | 1591 uncommitted paths at the run; the P9 work is not committed |
| Go | go1.23.12 linux/amd64 (`.toolchain/go`) |
| Node / pnpm | v24.9.0 / 10.34.9, `web/node_modules` installed |
| `web/dist` | rebuilt by the run: 74 files |
| Privilege | uid 0 (the live terminal opened `root`) |
| Docker | **not used**; no formal image exists or is built |
| Network | no pull; Go builds use the local module cache |

## 3. Matrix

```text
STEP           STATUS     TIME  NOTE
takeover       PASS         1s  10 checks pass / 0 fail
database       PASS         0s  17 checks pass / 0 fail
docker         PASS         0s  10 checks pass / 0 fail
terminal       PASS         0s  12 checks pass / 0 fail
files          PASS         0s  9 checks pass / 0 fail
ai             PASS         0s  11 checks pass / 0 fail
security       PASS         0s  9 checks pass / 0 fail
go-test        PASS        91s  81 packages ok / 0 FAIL
lintarch       PASS         0s  lint-arch: 0 violation(s)
web-typecheck  PASS        28s  no type errors
web-lint       PASS         1s  lint-web: 0 violation(s)
web-build      PASS        13s  pnpm build produced 74 files; every index.html asset exists
web-ui         PASS         8s  313 tests / 313 pass / 0 fail
live           PASS         4s  15 checks pass / 0 fail / 0 skip
cleanup        PASS         0s  temp residue cleaned; no Docker image/container/volume touched
git-guard      PASS         0s  HEAD 9d4a759… unchanged and the index is untouched
```

`P9 ACCEPTANCE PASS (16/16 steps passed)`

## 4. Static feature evidence

### 4.1 `takeover` — 10 checks

- `/takeover` and `/takeover/*` are answered by the retired-page handler with
  `page_removed`; the Go tests pin `/takeover` and `/takeover/`.
- The retired-domain test covers `/api/takeover/*`, `/api/v1/takeover/*` and the
  node shape `/api/nodes/n1/v1/takeover/*` as `404 not_found`.
- The agent test covers `/v1/takeover`, `/v1/takeover/runtimes`,
  `/v1/takeover/nginx` and `/v1/takeover/nginx/apply` as `404 not_found`.
- No takeover route in `routes_manifest.go`, no module registration, no page in
  `panelnav`, no `web/src/views/takeover`, no client `/takeover` path, no
  non-test agentcore implementation, no generated-OpenAPI endpoint.

### 4.2 `database` + Redis — 17 checks

- `/v1/database/programs` (list/get) and `POST
  /v1/database/programs/{id}/admin-connection` carry
  `database.program.admin` (destructive); the panel BFF repeats that tool and
  the confirm is the program id.
- `POST /v1/database/servers/{id}/root-password` is POST-only, names
  `database.password`, and confirms the account (`root`/`postgres`).
- `GET /api/v1/database/passwords/{server}/{user}?host=` is panel-owned,
  admin-gated, repeatable, audits `database.password.reveal` without the value,
  and returns `database_password_not_saved` for external-only accounts.
- Agent Redis is `GET/HEAD` only (`/v1/redis/status`, `/v1/redis/keys`,
  `/v1/redis/keys/{key}`); no delete/backup/write route exists. The panel proxy
  has no write method, and its tests pin the 405/read-only answers.
- Export/import (M-4): `POST /v1/database/servers/{id}/export` (full instance),
  `POST /v1/database/databases/{id}/export` (schema), `GET
  /v1/database/imports` and `POST /v1/database/databases/{id}/import`; the BFF
  forwards with `database.export` (write) and `database.import` (destructive),
  and `DatabaseTransferPanel.vue` exposes “导出 SQL”, file import and scheduled
  backup.
- Uninstall keep_data (M-5): `POST /v1/apps/{id}/uninstall` takes `confirm` and
  `keep_data`; `ProgramUninstallDialog.vue` defaults the switch to keep data;
  the installer only removes `<data>/<id>` with `DeleteData && !KeepData`.
- Web: program-first page (`ProgramCards`, collapsed advanced adoption),
  program lifecycle/admin connection, `PasswordRevealButton`, and
  `ServerRootCredential` with “only panel-set passwords can be shown”.

### 4.3 `docker` — 10 checks

- Agent host routes: `GET /v1/docker/host`, `POST /v1/docker/host/install`,
  `PUT /v1/docker/host/mirror`, `POST /v1/docker/host/uninstall`, with tools
  `docker.host.install`, `docker.host.mirror`, `docker.host.uninstall`.
- Mirror writes merge `daemon.json`, back up the old bytes, restart Docker,
  verify the mirrors, and roll back on failure.
- Install accepts `registry_mirrors` (`RegistryMirrors`) and the plan writes the
  config **before** the service starts (`StartWithMirror` → `planWithMirror`).
- Uninstall requires `UNINSTALL DOCKER`, honors `keep_data`, reports
  `DataRemoved`, and rolls back on package failure.
- Engine info projects `docker info` + `/system/df` (`DockerEngineInfo`,
  `system_df`, `storage_driver`); the settings tab renders `DockerMirrorSettings`
  and `DockerUninstallCard`.

### 4.4 `terminal` — 12 checks

- Panel mounts tickets and WS for both `/api/v1/terminal` (home node) and
  `/api/nodes/{id}/v1/terminal`; agent mounts `/v1/terminal/tickets` and
  `/v1/terminal`.
- External SSH: `/v1/ssh-targets` list/create/update/delete, `/probe`,
  `/host-key`, `/tickets`, `/ws`; the web client and manager call those routes.
- The SSH credential is sealed with AES-256-GCM before it reaches SQLite and is
  never returned; the test asserts “encrypt and never echo”.
- Both agent units (`saopanel-agent.service`, `saopanel-agent-tiny.service`)
  remove the old filesystem sandbox: `ProtectSystem=no`, `ProtectHome=no`,
  `PrivateTmp=no`, `NoNewPrivileges=false`, and no `ReadWritePaths=`.
- The root-shell test creates directories/files outside the managed tree and
  requires `id -u` → `0` when the agent runs as root.
- Cwd sharing (M-2): `protocol.TerminalOpen.Cwd` travels from the browser through
  `Hub.DialTerminal(ctx, cwd)` to `resolveTerminalCwd` (absolute, symlink-resolved,
  directory, NUL/relative/missing rejected); tests include
  `TestTerminalStartsInRequestedCwd` and `TestTerminalAllowsRootCwd`.
- Audit (M-3): the BFF emits `terminal.open`/`terminal.close` with node, actor,
  target, session, remote and `duration_ms`; the SSH bridge emits
  `ssh.terminal.open`/`ssh.terminal.close`. Tests:
  `TestAgentTerminalProxyAuditsOpenAndClose` and
  `TestExternalSSHTerminalAuditsOpenAndClose`.
- Web terminal offers all three targets: `local`, `node`, `ssh` (labels
  “本机 root shell”, “Agent 节点”, “外部 SSH”), and passes `cwd` into the
  session.

### 4.5 `files` — 9 checks

- `policy.FullRoot()` + `cmd/agent` `FullRoot: true`; `GET /v1/files/roots`
  publishes exactly `/` with `zone=root`, `write=true` for the request's policy.
- Tests cover read/write outside the managed root, symlink resolution, `..`
  normalization, symlink-loop/NUL rejection.
- Explorer UI (`web/src/views/file/index.vue`, `useFileExplorer.ts`) and its
  313-test UI suite cover copy/cut/paste, rename, move, delete (trash/permanent),
  compress/extract, chmod/chown and batched upload.
- BFF maps `POST /v1/files/copy`, `/move`, `/rename`, `/delete` (batch),
  `/upload` (`files.upload`) and `GET /v1/files/download`; agent handlers exist
  for each and the batch tests assert the semantics.

### 4.6 `ai` — 11 checks

- Attachments live on the node at
  `state/ai/attachments/<session>/<attachment-id>/original.bin` + `meta.json`;
  migration `0049_ai_attachments.sql` stores the panel metadata
  (`session_id`, `storage_path`, `sha256`, `expires_at`).
- Panel routes: init/chunk/complete/delete and
  `GET /conversations/{id}/attachments`; agent routes carry
  `ai.attachment.upload` / `ai.attachment.delete`.
- Five executable skills (`site`, `appstore`, `docker`, `files`, `database`)
  are enabled by default; `sp_ai_skills` persists enable state and the tool
  filter removes a disabled namespace even when the model names it.
- `site_build_test.go` drives the real loop and tools against a fake agent:
  preview → create → certificate, plus “denied approval writes nothing”.
- Attachment tests cover init/complete lifecycle, path-escape rejection, TTL
  sweep deleting row+node directory, and conversation deletion cascading.
- Web: composer pins attachments to their upload node and shows the mismatch
  banner; `AiSkillsTab` saves enable switches.

### 4.7 `security` — 9 checks (H-1, M-1, M-6)

- **H-1 (non-admin root tools):** `auth.CanTool` now treats `files` and `site`
  as `rootModules`; every risk level is administrator-only. The invoke
  dispatcher calls `auth.CanTool(req.Role, module, t.Risk)`. Tests:
  `TestInvokeRootSurfacesRequireAdmin` (viewer/operator `files.read`,
  `files.extract`, `site.create` on both `/api/invoke` and
  `/api/nodes/{id}/invoke` → 403), `TestCanToolRootModules`, and the MCP
  `TestToolsCallRootSurfaceRequiresAdmin` (+ `TestToolsListHidesRootSurfacesFromOperators`).
- **M-1 (FullRoot for JWT):** `filePolicy(r)` gives full root only to
  `ident.Auth == apiAuthStatic`; every other identity uses `polManaged`, the
  pre-P9 managed allowlist. `TestJWTClientCannotReachRootPaths` gets 403
  `path_denied` (`outside_zones` / `non_grantable`) for secrets, the panel DB,
  download/stat/properties/list/search; `TestJWTClientKeepsManagedAllowlist`
  still reads the managed `www` tree and is not offered `/` as a root.
- **M-6 (MCP ignores skill switches):** `tools/call` now asks
  `toolEnabled(name)`, which reads the same `s.Tools()` catalogue that
  `tools/list` publishes. `TestToolsCallRejectsDisabledSkill` proves a disabled
  tool is refused and mints no approval, while an enabled read still works.

## 5. Live smoke evidence

The live step builds statically linked panel/agent binaries from the checkout,
creates a fresh temp root, starts both as host processes on free loopback ports,
enrolls one node, and runs 15 checks:

```text
PASS  built saopanel and saopanel-agent from the checkout (no Docker)
PASS  panel healthy at http://127.0.0.1:19231/healthz (pid 3092)
PASS  setup/login completed with session and CSRF cookies
PASS  agent enrolled and node p9-accept-node is online (has_agent_api=true)
PASS  GET /api/health is 200 and ok
PASS  GET /api/modules returns 15 pages, each with path and component
PASS  the live page roster has no takeover page
PASS  GET /takeover = 404 page_removed
PASS  GET /api/v1/takeover/runtimes = 404 not_found
PASS  GET /api/v1/files/roots publishes / as the writable full-root root
PASS  full-root file read: /etc/hostname matches the host
PASS  full-root file write: /tmp/p9-accept-final-security2-3 created outside the installation root
PASS  file write read back through GET /api/v1/files/content
PASS  agent GET /v1/takeover/runtimes = 404 not_found with a valid bearer
PASS  terminal WS opened a root shell and 'id -u' printed 0
```

Details that matter:

- `/api/modules` returns exactly 15 pages, each with a non-empty `path` and
  `component`, and no takeover page.
- The panel's `/takeover` is a JSON `404 page_removed`, not the SPA shell; the
  agent's `/v1/takeover/runtimes` is `404 not_found` even with a valid bearer
  token (proving the route table, not auth, removed it).
- The file write targets `/tmp/p9-accept-final-security2-3`, outside the
  installation root and outside the old managed tree; the write and read-back
  both succeed through the panel BFF and agent full-root policy.
- The terminal is opened over the panel's node terminal path
  (`/api/v1/terminal` → agent `/v1/terminal`) with a real one-time ticket, a
  session cookie and a WebSocket; the `opened` frame reports `root=true` and
  `id -u` prints `0`.

## 6. Counts

| Metric | Value |
|---|---:|
| Matrix steps | 16/16 PASS |
| FAIL / SKIP steps | 0 / 0 |
| Static feature checks | 78 |
| Live smoke checks | 15 |
| Total explicit checks | 93 |
| Go packages `ok` | 81 |
| Go `FAIL` | 0 |
| lint-arch violations | 0 |
| Web type errors | 0 |
| Web lint violations | 0 |
| Web build files | 74 |
| Web UI tests | 313/313 |
| Warnings inside passing steps | 0 |
| Step time total | 146s |

> Rechecked 2026-12-07 against `build/p9-final-security2.log`: 16/16 steps,
> 78 static checks, 15 live checks, 81 Go packages ok, 313/313 web tests,
> 74 build files, 146s. The run's working tree was 1591 paths; the tree before
> the final report was added is 1588 paths (1589 with it; see
> `P9-final-report.md` §7).

## 7. Cleanup and repository state

- The live panel and agent were stopped;
  `build/p9-acceptance-final-security2/live/root` was removed. The
  `/tmp/p9-accept-final-security2-3` probe file was also removed.
- The run's matrix, step logs and live output are retained in
  `build/p9-final-security2.log` (gitignored). The per-step run directory was
  not retained; the log is the reviewable evidence for the counts above.
- No Docker resource was created, so no container/volume/network/image cleanup
  was needed. The Docker uninstall route was never called.
- `git rev-parse HEAD` is unchanged and `git diff --cached` is empty. No
  `git add` and no commit were made. `web/dist` is rebuilt in the working tree
  by the allowed final `pnpm build`; it is tracked but not staged.

## 8. Remaining gaps (environment/scope-limited, not PASSes)

These are honest gaps in this run; each was either forbidden by the task, needs
hardware/services not present, or would require a destructive action:

1. **Real Docker Engine paths are not live-exercised.** Mirror, install,
   engine-info and uninstall are covered by source gates + Go tests
   (`docker_host_mirror_test.go`, `api_docker_host_install_test.go`,
   `docker_host_uninstall_test.go`, `dockerctl/info_test.go`). This run starts no
   daemon, builds/loads no image, and deliberately never invokes the destructive
   uninstall route. The task's “no formal image, no destructive Docker uninstall”
   constraint makes a live uninstall acceptance inapplicable here.
2. **No live MariaDB/PostgreSQL/Redis instance.** Program listing,
   admin-connection, password reveal/root reset, Redis read-only, and the new
   export/import paths are proven by Go tests and static route gates, not by a
   live engine. Running a real dump/import would mutate the host.
3. **External SSH targets are not live-connected.** CRUD, probe, host-key
   confirmation, one-use ticket and AES-GCM sealing are covered by
   `sshtargets`/`api/ssh_*_test.go`; no SSH host or credential is available in
   this environment for a real session.
4. **AI tool execution is not driven by a live model provider.** The “帮我建站”
   flow and attachment lifecycle are covered with a fake model/agent in
   `site_build_test.go` and `attachments_test.go`; no provider key/model is
   configured in this acceptance, so no real chat turn is made.
5. **H-1/M-1/M-6 are proven at the Go/HTTP test layer, not with a live
   multi-user browser session.** The gates execute in the real dispatcher and
   MCP server tests; the live smoke runs as a single administrator, so it does
   not attempt a viewer/operator login or a read-only JWT call.
6. **The live uid-0 check uses the node terminal path.** It opens
   `/api/v1/terminal` (panel → home agent) and verifies the agent shell is root.
   The panel-local module route (`POST /api/terminal/sessions` +
   `/api/terminal/ws`) is static/unit covered (`terminal_test.go`) but was not
   opened as a second live shell in this run.
7. **Full-root writes were tested under `/tmp`, not under `/etc` or `/root`.**
   The policy and Go fixtures cover writes outside the managed tree, symlinks
   and `..`; the live smoke intentionally avoids mutating host system files.

These gaps are stated here so they are not mistaken for PASS results. The run
does not claim live coverage for an environment it did not have.
