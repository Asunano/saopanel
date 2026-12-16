# Docker 功能审查与修复 — `host` 切片 — 2026-12-13

审查员：`audit-host`（工作树 `/root/work/docker-audit-worktrees/host`，分支 `audit/host`）。
阶段 A（审查）→ 阶段 B（修复）均已完成；只改了本切片拥有的文件和本报告。

## 1. 范围与方法

### 1.1 完整读过的自有文件

- `internal/agentcore/`：`docker_host.go`、`docker_host_plan.go`、`docker_host_mirror.go`、`docker_host_service.go`、
  `docker_host_uninstall.go`、`api_docker_host.go`、`api_docker_host_install.go`、`api_docker_host_mirror.go`、
  `api_docker_host_service.go`、`api_docker_host_uninstall.go`、`api_approval_docker_host.go` 及全部同名 `_test.go`。
- `internal/modules/docker/`：`host.go`、`http_host.go`、`service.go`、`host_test.go`。
- `internal/api/`：`docker_registries.go`、`docker_registry_inject.go`、`nodes_docker_host_install_test.go`、
  `nodes_docker_host_service_test.go`、`nodes_docker_host_settings_test.go` 及两个 `_test.go`。
- `internal/core/dockerregistry/`：`cipher.go`、`store.go`、`types.go`、`validate.go`、`store_test.go`。
- `internal/config/docker.go`、`docker_test.go`；`pkg/protocol/docker_host.go`。

### 1.2 顺着数据流读到的相邻层（只读）

`pkg/protocol/docker.go`；`internal/dockerctl/{host_config,errors,info,allowlist,client}.go`；
`internal/agentcore/{docker_tool,api_docker,api_server,api_write_deadline,api_request_audit,api_files_write}.go`；
`internal/api/{nodes_docker,nodes_docker_policy,nodes_docker_status,nodes_proxy,nodes_proxy_read,nodes_docker_pull,nodes_docker_push,nodes_docker_images,router,auth_middleware}.go`；
`internal/bff/agentclient.go`；`internal/modules/docker/agent.go`；`internal/config/{config,load,settings}.go`；
`web/src/api/{docker,dockerRegistries}.ts`；
`web/src/views/docker/components/{DockerHostPanel,DockerSettingsTab,DockerMirrorSettings,DockerDaemonServiceCard,DockerUninstallCard,DockerRegistriesTab,RegistryEditorModal,ImagePushModal,ImagePullModal}.vue`、`web/src/views/docker/index.vue`；
旧审计 `docs/evidence/docker-audit-backend.md`、`docker-audit-ui.md`、`docker-fix-backend.md`；`docs/plan/22-P10-Docker-完善.md`（T1/T3）。

### 1.3 主机事实（全部只读）

- 本机 Docker 29.10.1（docker-ce，非 `docker.io`），root，shell umask 0077。
- `/lib/systemd/system/docker.service`（`Requires=docker.socket`、`Type=notify`）、`/lib/systemd/system/docker.socket`
  （**没有** `PartOf=docker.service`），两者均 `enabled` + `active`。
- `systemctl is-active docker` → `active`/exit 0；`systemctl is-active <不存在的单元>` → `inactive`/exit 3；
  `systemctl stop <不存在的单元>` → `Unit … not loaded.`/exit 5。
- `/var/lib/dpkg/info/docker-ce.postinst` 与 `/usr/bin/deb-systemd-invoke`：全新安装会 `enable` 并 `start` 服务。
- `dockerd --validate --config-file <工作树内临时文件>`：确认面板写出的扁平 `proxies` 形式有效（见 §6）。临时文件已删除。

### 1.4 验证方式

阶段 A 的临时测试（`zz_audit_host_temp_test.go` ×2）已改写成正式回归测试并删除；未执行任何破坏性 Docker 操作
（未 stop/restart 服务、未写 `/etc/docker/daemon.json`）。验证命令与退出码见 §8。

## 2. 发现与状态

| ID | 严重度 | 状态 | 位置 | 问题 | 修复 | 回归测试 |
|---|---|---|---|---|---|---|
| HO-1 | high | 已修复 | `internal/agentcore/docker_host_service.go` | stop 只停 `docker.service`，`docker.socket` 仍在监听；agent 的探测 `connect()` 触发 socket 激活，守护进程被拉起 | stop 成功后追加 `systemctl stop docker.socket`（“not loaded” 跳过，其它失败报错）；前后状态改用 `systemctl is-active` / `rc-service … status` / `service … status`，不再 connect；stop 还要求 socket 单元非 active | `TestDockerServiceStopStopsSocketUnit`、`…WithoutSocketUnit`、`…ReportsListeningSocket`、`…FailsWhenSocketUnitRefuses`、`TestDockerServiceNeverDialsTheSocket`、`TestDockerServiceStatusArgv`、`TestDockerServiceOpenRCArgv` |
| HO-2 | high | 已修复 | `internal/agentcore/api_docker_host.go` | 四条主机写路由被 agent 的 30s WriteTimeout 截断，面板 502 而操作仍在继续 | `runWrite` 之前 `extendWriteDeadline`：install 120s、mirror 180s、service 150s、uninstall 400s；uninstall 仍用独立于请求的 ctx | `TestAPIDockerHostWritesExtendWriteDeadline` |
| HO-3 | high | 已修复 | `internal/agentcore/docker_host_mirror.go` | 重启后不等待守护进程就 `docker info`；openrc/sysv 上验证失败 → 回滚并再重启 | 重启后 `waitDaemonBudget(10s)` 等单元就绪，`docker info` 连不上时每 500ms 重试到 15s；“未就绪 / 没有应答”保留文件并报错，只有镜像源不匹配（或列表无法解析）才回滚 | `TestDockerMirrorWaitsForDaemonBeforeVerify`、`…KeepsConfigWhenDaemonNeverAnswers`、`…KeepsConfigWhenUnitStaysInactive`、`TestDockerMirrorApplyRollsBackOnVerifyMismatch` |
| HO-4 | medium | 已修复（含一次回归修正） | `internal/api/docker_registry_inject.go`、`internal/core/dockerregistry/validate.go` | push 只按 `registry_id` 注入凭据，不校验镜像地址的 host | 注入前比较“引用解析到的仓库”（`ReferenceHostOf`，Docker 规则）与“仓库地址的主机”（`RegistryHostOf`），不一致返回 422 `registry_mismatch`，不转发 | `TestPushInjectsHubCredentialForUnqualifiedReference`、`TestPushRefusesHubReferenceForPrivateRow`、`TestPushRefusesRegistryFromAnotherHost`、`TestPushInjectsLocalhostCredential`、`TestReferenceHostOf` |
| HO-5 | medium | 已修复 | `internal/agentcore/docker_host_data_root.go`（新）、`docker_host_uninstall.go` | `keep_data=false` 固定删 `/var/lib/docker`，不读 `data-root`；`DataRemoved` 只由开关推导 | 读取 daemon.json 的 `data-root`：缺省 → `/var/lib/docker`；合法 → 删它；不可解析 / 不合法 → 不删任何目录、`data_removed=false` + 明确错误。`DataRemoved` 改为实际删除结果 | `TestDockerUninstallRemovesConfiguredDataRoot`、`TestDockerUninstallRefusesUnusableDataRoot`（11 种）、`…RefusesDefaultDirWithoutMarkers`、`…MissingDefaultDataDirIsNotAFailure`、`TestDockerUninstallRemovesData` |
| HO-6 | medium | 不在本切片 | `internal/api/nodes_proxy_read.go`（panel） | 主机状态读：agent 10s > 面板 5s | 由 panel 修复（读预算 ≥ 15s） | — |
| HO-7 | low | 已修复 | `internal/core/dockerregistry/validate.go` | 单标签仓库地址被接受，并匹配 Docker 实际解析到 Hub 的非限定引用 | `NormalizeURL` 拒绝无点、无端口且非 `localhost` 的主机 | `TestRegistryRejectsSingleLabelHost`、`TestRegistryDuplicateAndValidation` |
| HO-8 | low | 已修复 | `internal/agentcore/api_docker_host_install.go` | install 请求体未严格解码，未知字段被静默接受 | 改用 `decodeDockerJSON`（未知字段 422） | `TestAPIDockerHostInstallRejectsUnknownField` |
| HO-9 | low | 已修复 | `internal/agentcore/docker_host.go` | 不带镜像源的 install 不检查 root | `requireRoot()` 无条件执行 | `TestDockerInstallRequiresRoot` |
| HO-10 | low | 已修复 | `internal/agentcore/docker_host_daemon_file.go`（新） | 写 daemon.json 用新 inode，0600 变 0644；备份固定 0644 | 写入沿用原文件权限位（必要时显式 chmod），备份沿用原文件权限 | `TestDockerMirrorKeepsDaemonFileMode`、`TestDockerMirrorKeepsWideModeUnderStrictUmask` |
| HO-11 | low | 已修复 | `internal/agentcore/docker_host_plan.go` | API 带镜像源 install 时，apt postinst 先启动 dockerd，`enable --now` 是空操作 | 带镜像源的计划改为 `enable` + `restart`（openrc / sysv 同理）；不带镜像源不变 | `TestDockerInstallWithMirrorRestartsService` |
| HO-12 | low | 已修复 | `internal/core/dockerregistry/store.go` | 密钥丢失后空密码更新返回 `has_password:true` 且无 `credential_error` | update 复用 `withKey(keyOK)` | `TestRegistryUpdateReportsMissingKey` |
| HO-13 | low | agent 侧按批准不动 | `internal/agentcore/docker_host_uninstall.go` | 卸载回滚路径 363s > 面板 330s | agent 预算不动；面板 370s、前端 380s（见 §4） | — |
| HO-14 | low | 设计如此，不修 | `internal/api/nodes_docker.go:104` | v1 对 `/v1/docker/host/` 整段豁免 `docker.enabled` | 队长裁定：计划文档 §2.1 明确 install / mirror / uninstall / service 豁免；模块路径只豁免三项是模块自身的收窄 | — |
| 追加 | — | 已修复 | `internal/modules/docker/service.go:311-314` | `executeRequest` 的 Inspect 分支绕过 `managedContainer` | 改为 `m.managedContainer(ctx, req.ID)`（纵深防御，与 HTTP 路径一致） | `go test ./internal/modules/docker` 全绿 |

## 3. 修复细节

### HO-1

- `Service` 现在用 `runServiceCommand` 执行固定命令；systemd + stop 时再执行 `systemctl stop docker.socket`：
  输出含 `not loaded` 视为“主机没有 socket 单元”，其它失败返回 `停止 docker.socket 失败：…`。
- 状态读取：`unitActive` → `dockerServiceStatusArgv`（`systemctl is-active docker` / `rc-service docker status` / `service docker status`），
  只有没有状态命令的 init 才回退到 socket。`waitDaemon` 轮询单元状态；stop 成功后额外要求 `systemctl is-active docker.socket` 非 active，
  否则 `Verified=false`。
- 整个生命周期不再有任何 connect（`TestDockerServiceNeverDialsTheSocket`）。

### HO-2

`routeDockerHostSurface` 在四个 `s.runWrite` 之前调用 `extendWriteDeadline(w, …)`；常量在同文件。
测试用一个实现 `SetWriteDeadline` 的 recorder 断言四条路由都设置了不低于 agent 预算的 deadline。

### HO-3

`ApplyMirror` → `verifyAfterRestart`：单元未在 10s 内就绪 → 报错“Docker 已重启但服务未就绪，配置已写入但未验证”，不回滚；
`verifyMirrors` 在预算内重试 `docker info`，连不上 → `errDockerDaemonNotReady` → 报错并保留文件；
镜像源不匹配或列表无法解析 → 原有的回滚路径。最坏耗时 3 + 60 + 10 + 15 + 60 = 148s，仍在面板 150s 内。

### HO-4

- 引用侧 `ReferenceHostOf`（`validate.go`）：没有 `/` 的引用，或第一段不含 `.`、不含 `:` 且不是 `localhost` → `docker.io`；
  否则取第一段并做 Hub 别名归一（`index.docker.io` / `registry-1.docker.io` / `docker.io` → `docker.io`）。带 scheme 的写法按地址处理。
- 仓库地址侧 `RegistryHostOf`（原 `hostOf`）不变：去 scheme、取第一段、Hub 别名归一，不做“非限定 → docker.io”。
- `injectPushCredential` 用 `ReferenceHostOf(reference) != RegistryHostOf(cred.Server)` 判定。
- 回归修正：首版用 `hostOf` 比较引用，把 `myuser/app:1.0`、`app:1.0` 判成与 Hub 行不匹配；改为两个函数后
  非限定引用 + Hub 行注入，非限定引用 + 私有行 422，单标签行 `myregistry` + `myregistry/team/app` 仍 422（函数级测试）。
- pull 侧 `Store.Resolve` 未改，仍按精确 host 匹配（非限定引用不会用到 Hub 行凭据）。

### HO-5

合法性规则（`docker_host_data_root.go`）：绝对路径；不含 `..` 段和控制字符；清理后至少两级目录；不在系统目录清单里
（`/`、`/etc`、`/usr`、`/var`、`/var/lib`、`/home`、`/root`、`/boot`、`/opt`、`/srv`、`/tmp`、`/run`、`/proc`、`/sys`、`/dev`、`/bin`、`/sbin`、`/lib`、`/lib64`）；
必须是普通目录（符号链接拒绝）；必须含有 Docker 数据根标志条目之一（`image`、`overlay2`、`overlay`、`aufs`、`btrfs`、`devicemapper`、`vfs`、`zfs`、
`fuse-overlayfs`、`volumes`、`containers`、`network`、`buildkit`、`trust`、`swarm`、`plugins`、`rootfs`、`runtimes`、`engine-id`、`config.v2.json`）。
缺省的 `/var/lib/docker` 同样要求标志条目；它不存在时视为“无需删除”（不是失败）。
daemon.json 不可解析或 `data-root` 不是非空字符串 → 不删任何目录。删除仍走 `runner`（`rm -rf <目标>`），受卸载计划 5 分钟预算约束。

## 4. 预算链（HO-13）

| 环节 | 预算 |
|---|---|
| agent 卸载最坏耗时 | 363s = 300s（计划）+ 60s（失败回滚启动）+ 3s（`docker --version` 探测） |
| agent 写超时（HO-2） | 400s |
| 面板 `agentDockerHostUninstallTimeout` | 370s（panel 切片） |
| 浏览器 `UNINSTALL_TIMEOUT_MS` | 380s（web-compose 切片） |

其它三条：service agent 最坏 125s（5s 状态查询 + 90s 命令 + 30s 等待）/ deadline 150s / 面板 150s；mirror agent 最坏 148s / deadline 180s / 面板 150s；install deadline 120s / 面板 120s。

## 5. 跨切片请求（仍待对方处理）

| 目标切片 | 文件 | 精确改动 | 理由 |
|---|---|---|---|
| panel | `internal/api/nodes_proxy_read.go:64-86` | `agentReadTimeout` 增加 `/v1/docker/host` → ≥ 15s | HO-6（队长已派发） |
| panel | `internal/api/nodes_docker.go:57` | 卸载预算 330s → 370s | HO-13 |
| web-compose | `web/src/api/docker.ts`（`UNINSTALL_TIMEOUT_MS`） | 360s → 380s | HO-13 |
| web-compose（提示） | `web/src/api/docker.ts:808` | 镜像源保存用 `LONG_TIMEOUT_MS`（150s） | 回滚路径最长 148s |
| web-compose（提示） | `web/src/views/docker/components/DockerUninstallCard.vue:40-46` | 文案“将停止并删除全部容器”与实际只 stop 不符 | 用户可见的预期偏差 |
| web-compose（提示） | `web/src/api/dockerRegistries.ts` / `docker.ts` | 给 `registry_mismatch` 加一条提示文案 | HO-4 的新错误码 |

## 6. 已验证为已修复或不成立的旧发现 / 疑点

- **D18（keep_data 默认删除数据）**：已修。`pkg/protocol/docker.go:157-160`（`*bool`）、`internal/agentcore/api_docker_host_uninstall.go:17-20,48-52`、`docker_tool.go:209`；省略字段 → 保留。
- **H5（保存镜像源后安装不带镜像源）**：已修。`DockerSettingsTab.vue:100-105` → `index.vue:135-136` → `DockerHostPanel.vue:45-56,115`。
- **M4（保存镜像源无确认）**：已修。`DockerMirrorSettings.vue:38,93-100,245-253`。
- **M11（守护进程停止时无启动按钮）**：已修。`DockerDaemonServiceCard.vue` + `host.service` 路由。
- **L3（daemon.json 不可解析时仍可保存）**：已修。`DockerMirrorSettings.vue:57-59`；agent 侧拒绝覆盖并返回 422。
- **D1 / D7（v1 绕过 enabled / 读无管理员）**：容器、镜像、网络、卷、compose 已覆盖；主机路由的豁免按 HO-14 属设计如此。
- **“proxies 写法会让 dockerd 起不来”**：不成立。`dockerd --validate`（29.10.1）：扁平 `{"proxies":{"http-proxy":…}}` → `configuration OK`；嵌套 `{"proxies":{"default":{…}}}` 报 `the following directives don't match any configuration option: default`。
- **凭据泄漏**：未发现。`View` 不含密码；审计只记 metadata；错误串只含 URL；agent 侧 pull/push 审计只记 reference；BFF 与面板访问日志不记 body。
- **管理员 / CSRF**：注册表路由用 `requireAdminSession`（拒绝 API key）；主机代理用 `adminOK`；两者都在全局 `o.csrfMiddleware` 之下。
- **`internal/config/docker.go`**：`enabled` 默认 false；socket 默认 `/var/run/docker.sock`，非绝对路径启动失败；`allowed_containers` 去空白、丢空项。未发现缺陷。

## 7. 残留风险与未能验证项

- `Status()` 仍用 `dialSocket`：`docker.socket` active 而 `docker.service` 已死时，主机卡会报 `daemon_running: true`，且这次读取会触发 socket 激活。不在批准范围内，未改。
- openrc 的 `rc-service docker status` 是进程级（fork 后即 started），`Service` 可能略早报告 `Verified=true`。
- 卸载只认 daemon.json 的 `data-root`；通过 `dockerd` 参数或 systemd drop-in 指定的数据根不会被发现。数据根被拒绝时，包已卸载、结果为 `failed`，回滚启动会因单元已删除而失败。
- HO-7：已存在的单标签仓库行在改 URL 之前无法更新，且仍会匹配非限定引用。
- HO-4：非限定引用 + 私有行返回 422；pull 侧仍按精确 host 匹配，保存的 Hub 凭据只对显式 `docker.io/...` 的拉取生效。
- HO-3：守护进程在 15s 内始终不应答时保留新配置、不回滚（按批准）。
- HO-1 / HO-3 / HO-6 未在线复现（禁止停 docker、无 Alpine 主机、无大卷主机）；`proxies` 只验证了 29.10.1；未跑前端。

## 8. 验证命令与退出码

```bash
export PATH=/root/work/saopanel-git/.toolchain/go/bin:$PATH
export GOPATH=/root/work/saopanel-git/.toolchain/gopath GOCACHE=/root/work/saopanel-git/.toolchain/gocache
gofmt -l <改过的 go 文件>                                   # 无输出，exit 0
flock /root/work/docker-audit-worktrees/.heavy.lock go vet ./internal/agentcore ./internal/api ./internal/modules/docker ./internal/config ./internal/core/dockerregistry   # exit 0
flock /root/work/docker-audit-worktrees/.heavy.lock go test ./internal/agentcore ./internal/api ./internal/modules/docker ./internal/config ./internal/core/dockerregistry -count=1   # exit 0，5 包 ok
# 备注：回归修正后的第一次全量运行里，与本切片无关的 TestPTYCreatesDirectoriesAndFiles 在负载下失败一次；单独重跑与再次全量均通过（exit 0）
flock /root/work/docker-audit-worktrees/.heavy.lock go build ./...               # exit 0
flock /root/work/docker-audit-worktrees/.heavy.lock go run ./internal/tools/lintarch   # 0 violation(s)，exit 0
```

## 9. 改动文件清单

| 文件 | 变化 |
|---|---|
| `internal/agentcore/docker_host_service.go` | +106 / −（重写生命周期与单元状态探测） |
| `internal/agentcore/docker_host_mirror.go` | +165 / −（等待就绪、验证重试与分类；文件辅助函数移出） |
| `internal/agentcore/docker_host_daemon_file.go` | 新增 100 行（读 / 备份 / 写 / 恢复，权限保留） |
| `internal/agentcore/docker_host_data_root.go` | 新增 140 行（data-root 解析与安全校验） |
| `internal/agentcore/docker_host_uninstall.go` | +20 / −（数据目录步骤、`DataRemoved` 来源） |
| `internal/agentcore/docker_host_plan.go` | +22 / −（带镜像源时 enable + restart） |
| `internal/agentcore/docker_host.go` | +25 / −（root 校验、`dataDir`、`verifyWait`） |
| `internal/agentcore/api_docker_host.go` | +15（四个写超时） |
| `internal/agentcore/api_docker_host_install.go` | +5 / −（严格解码） |
| `internal/agentcore/api_docker_host_deadline_test.go` | 新增 60 行 |
| `internal/agentcore/docker_host_service_test.go` | +244 / − |
| `internal/agentcore/docker_host_mirror_verify_test.go` | 新增 192 行 |
| `internal/agentcore/docker_host_uninstall_test.go` | +154 / − |
| `internal/agentcore/docker_host_test.go` | +60 |
| `internal/agentcore/docker_host_mirror_test.go` | +2 |
| `internal/agentcore/api_docker_host_install_test.go` | +18 |
| `internal/api/docker_registry_inject.go` | +9 |
| `internal/api/docker_registry_inject_test.go` | +34；回归修正后重写（Hub / 私有 / localhost 三组） |
| `internal/api/docker_registries.go` | +2 / −1（错误文案） |
| `internal/core/dockerregistry/validate.go` | +6；回归修正新增 `ReferenceHostOf` |
| `internal/core/dockerregistry/store.go` | +8 / − |
| `internal/core/dockerregistry/store_test.go` | +49；回归修正新增 `TestReferenceHostOf` |
| `internal/modules/docker/service.go` | +5 / −（Inspect 走 `managedContainer`） |

合计：19 个文件修改（+886 / −200，含 HO-4 回归修正），4 个文件新增（492 行），2 个临时测试文件已删除。
