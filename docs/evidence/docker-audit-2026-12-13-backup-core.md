# Docker 审查 2026-12-13 — backup-core（`internal/dockerbackup/**`）

阶段 A（只读审查 + 临时验证）已完成；阶段 B（修复）已按队长批准实施，状态见第 6 节。
批准范围：BC-1…BC-9、BC-11、BC-12、BC-14、BC-15（切片内）；BC-13、BC-16 暂缓；BC-10 与 BC-3 / BC-4 的接线由其他切片实施。

## 1. 范围与方法

- 完整读过 `internal/dockerbackup/` 全部 47 个文件（33 个源文件 + 14 个测试文件，约 9400 行），未抽样。
- 顺着数据流读了相邻层（只读）：`pkg/protocol/docker_backup*.go`、`internal/agentcore/docker_backup*.go`、
  `api_docker_backup*.go`、`docker_backups.go`、`docker_container_backups.go`、`docker_compose_backup_control.go`、
  `docker_compose_store.go`、`docker_compose_dirs.go`、`internal/api/nodes_docker_backup*.go`、
  `internal/dockerctl/{storage,volumes_inspect,images_extra,images_inspect,containers,containers_inspect_backup,normalize,client}.go`、
  `internal/paths/paths.go`、`web/src/views/docker/useBundleImport.ts`、`BackupImportModal.vue`。
- 设计依据：`docs/plan/24-Docker-项目备份迁移.md`（文档较旧，以代码为准）。
- 旧审计（2026-12-09）几乎没有覆盖备份核心，见第 4 节。
- 验证手段：
  - 基线：`go test -count=1 ./internal/dockerbackup/` 通过（5.5 s）。
  - 临时探针 `internal/dockerbackup/zz_audit_probe_test.go`（阶段 A 允许的临时 `_test.go`）。每个探针**断言当前（缺陷）行为**，
    全绿即证据。已从探针里删掉一个耗时 113 s 的用例（BC-9，结论见该条），其余探针 + 原测试共 2.6 s。
    阶段 B 已把这些探针改写成修复后的回归测试并入现有 `*_test.go`（见 6.1），`zz_audit_probe_test.go` 已删除。
  - 未执行任何破坏性 Docker 操作。唯一用到的 compose 命令是 `docker compose config`（纯本地解析，不接触守护进程），
    用于验证 BC-10。
- 已核查且**成立**的部分（不列为发现）：tar-slip / 绝对路径 / `..` / 符号链接 / 硬链接 / 设备 / setuid 条目在读入与卷解压两侧都被拒绝；
  `bundleTarget` join 后二次越界检查；清单字段校验（格式版本、路径白名单、SHA256 长度、bind 前缀）；
  归档全程流式（manifest ≤ 1 MiB、compose ≤ 1 MiB、镜像/卷/bind 走 `io.Copy`）；导出临时文件与暂存目录在每条错误路径上清理；
  归档 0600、暂存目录 0700；AES-256-GCM + 每帧随机 nonce + 帧序号 AAD + Argon2id(3, 64 MiB, 4, 32)；
  口令不出现在 manifest / 结果 / 错误串 / 审计字段；项目 bind 解析后再次 `pathWithin` 项目目录；导出 stop→读→start 使用独立 ctx。

## 2. 发现表

| ID | 严重度 | 位置 | 问题 | 证据类型 | 状态 |
|---|---|---|---|---|---|
| BC-1 | high | `extract.go:183-188` | 卷归档里的**目录**权限被恢复成 0700（文件权限正常），非 root 容器无法遍历 | 探针实测 | 已修复 |
| BC-2 | high | `restore.go:43-46,194-208` | 回滚复用请求 ctx：取消/超时后删卷失败，残留半解压卷，`rolled_back` 仍为 true | 探针实测 | 已修复 |
| BC-3 | medium | `restore.go:131-134,153-161` | `Persist` 在 `up` 之前落库且回滚不撤销：`up` 失败后项目仍登记，重试被"同名项目已存在"挡住 | 探针 + 代码推导 | 已修复（回调待接线） |
| BC-4 | medium | `restore.go:163-175,202-208` | `up -d` 部分失败后不清理 compose 已创建的容器/网络，随后 `force` 删卷 | 代码推导（禁止实跑 compose up） | 已修复（回调待接线） |
| BC-5 | medium | `binds_plan.go:78-81` + `restore_steps.go:84-101,323-327` | 根 bind `.:/x` 把 `compose.yaml` 打包两次（bind 数据 + compose 侧文件），恢复时 O_EXCL 必失败 | 探针实测 | 已修复 |
| BC-6 | medium | `composeplan.go:113-118` + `binds.go:70-76` | 前缀重叠的两个 bind（`./data` + `./data/db`，或 `.` + `./data`）导出成功、导入必失败 | 探针实测 | 已修复 |
| BC-7 | medium | `composeplan.go:52-96`、`export.go:25-27` | `env_file` / `configs.file` / `secrets.file` / `include` 引用的文件既不打包也不进 `unsupported` | 探针 + compose 语义 | 已修复（仅告警） |
| BC-8 | medium | `ports.go:49-67`、`portscan.go:75-84`、`restore_steps.go:296` | 空的 / 只有注释的 / tab 缩进的 `.env` 让恢复预检直接失败 | 探针实测 | 已修复 |
| BC-9 | medium | `binds.go:100-102`、`volumes.go:99-102` vs `read_entries.go:48-51` | 条目上限导出按"每 bind / 每卷"计，导入按"整包"计：导出成功、导入超限 | 探针实测（113 s） | 已修复 |
| BC-10 | medium | `ports.go:46-48` vs `agentcore/docker_compose_store.go:221-228` | 预检探测 / 改写覆盖文件里的端口，但面板的 `up` 只传 `--file compose.yaml`，从不加载覆盖文件 | `docker compose config` 实测 + 代码 | 跨切片（未动） |
| BC-11 | low | `ports.go:99-113` | 长语法 `host_ip: "::1"` 恒被判"端口被占用"，而 `port_overrides` 不接受地址，无法绕行 | 探针实测 | 已修复 |
| BC-12 | low | `extract.go:137,189-191` | 卷解压的**第一个**文件跳过磁盘空间守卫（`free` 初值 0） | 探针实测 | 已修复 |
| BC-13 | low | `binds_plan.go:64-71` vs `binds.go:176-217` | bind 摘要与写入是两次读；期间文件变化 → 导出报成功但归档无法导入 | 探针实测 | 暂缓（需重新设计摘要时机） |
| BC-14 | low | `container_project.go:157-200,202-227` | 容器 bind 源过滤在解析符号链接**之前**做，且接受 `/`、`/etc`、面板根等 | 探针 + 代码 | 已修复（仅解析后再过滤，接受清单不变） |
| BC-15 | low | `disk.go:14-16`、`read_entries.go:193-195`、`extract.go:189-191` | `ErrDiskLow` 声明后从未使用；磁盘不足返回 `docker_error`（502）而非注释承诺的 422 | grep + 代码 | 已修复（导入路径 422；恢复路径仍被 `coded()` 压成 502，见第 6 节） |
| BC-16 | low | `restore_steps.go:47-61` | bind 树内逐条目属主（tar 头里已记录并参与摘要）被统一成 bind 根的 uid/gid | 代码 + 现有测试 | 暂缓（功能变更） |

### BC-1（high）卷目录权限恢复成 0700

- **位置**：`internal/dockerbackup/extract.go:183-188`（目录分支只有 `MkdirAll(target, 0o700)` + `applyOwner`，没有 `chmod`）；
  对照 `extract.go:71`（文件有 `chmod`）与 `read_entries.go:163-171`（bind 目录有 `chmod`）。`extract.go:225-226` 的 `volumeDirMode` 是未使用的常量。
- **触发**：任意卷归档里含目录条目且目录不是"属主独占"权限。典型：root:root 0755 的目录被非 root 进程消费（nginx/apache/php-fpm 官方镜像的 html 目录、`/var/log` 卷），或依赖组权限（0775）。
- **观察 vs 期望**：归档头 `drwxr-xr-x` → 恢复后 `drwx------`（探针：archived 0755，restored 0700）。期望与文件一样按 `header.Mode&0o777` 还原。
- **验证**：`TestProbeVolumeDirModeIsNotRestored`（卷 tar 含 `sub/` 0755 + `sub/file` 0644，`ExtractVolumeTar` 后 `sub` 为 0700）。
- **修复**：`extractGuard` 记录目录目标与模式，循环结束后倒序 `os.Chmod(target, os.FileMode(header.Mode&0o777))`（与 `container_project.go:290-297` 的 `applyBindDirModes` 同思路；不要在子项写入前 chmod，否则非 root agent 遇到 0555 目录会 EACCES）。顺带删除未使用的 `volumeDirMode`。
- **回归测试**：新增 `extract_test.go::TestExtractVolumeTarRestoresDirMode`：0755 / 0775 / 0555 三种目录恢复后模式一致，文件模式不变。
- **风险**：低。只影响新建卷（`restoreVolume` 只解压本次创建的卷）。

**已实施**：`extractGuard` 记录每个目录的目标与归档模式（`extract.go`），整棵树写完后由 `finishDirs` 倒序 `chmod`（子目录先于父目录）；未使用的 `volumeDirMode` 已删除。回归测试 `read_test.go::TestExtractVolumeTarRestoresDirMode`（0755 / 0775 / 0555 目录与文件模式）。

### BC-2（high）回滚使用已取消的 ctx，残留半解压卷

- **位置**：`restore.go:43-46`（`run.rollback(ctx)`）、`restore.go:194-208`（`run.r.Docker.RemoveVolume(ctx, name, name, true)`）；`dockerctl/storage.go:185-206` 的 `RemoveVolume` 走 `c.do(ctx, …)`，ctx 取消即失败。导出侧对同类问题有明确处理（`export_consistency.go:14-17,70-74`），恢复侧没有。
- **触发**：恢复进行中请求被取消——浏览器关页/刷新（前端 `useBundleImport.restore` 没有 AbortController，关页即断）、面板到 agent 的 BFF 调用被取消、agent 30 分钟预算到期。
- **观察 vs 期望**：探针输出 `rolled_back=true rollback_errors=[删除本次创建的卷 demo_dbdata 失败：context canceled] removed=[]`；卷目录与半解压数据留在宿主机。期望：回滚用独立 ctx 真正删掉本次创建的卷。
- **危害链**：会话随即变为 `failed`，重试要重新上传；若用户用 `volume_policy=skip` 重试，这个**半解压**卷会被静默复用。
- **验证**：`TestProbeRollbackUsesCancelledContext`（`ComposeUp` 里 `cancel()`，假 Docker 的 `RemoveVolume` 遵守 ctx）。
- **修复**：`rollback` 内 `ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), dockerBackupRestartTimeout)`（go.mod 为 go 1.23），目录删除与删卷都用它。
- **回归测试**：`restore_test.go::TestRestoreRollbackSurvivesCancelledContext`：取消后 `len(docker.removed)==1` 且 `RollbackErrors` 为空。
- **风险**：低。回滚最长多跑 10 分钟（与导出重启同预算）。

**已实施**：`rollback` 改用 `context.WithoutCancel(ctx)` + 独立的 `dockerBackupRollbackTimeout`（5 分钟）；`rolled_back` 现在只在 `rollback_errors` 为空时为 true；每一步清理失败都逐条写进 `rollback_errors`（守护进程已报告卷不存在视为无残留）。回归测试 `restore_rollback_test.go::TestRestoreRollbackSurvivesCancelledContext`（`up` 里取消 ctx，断言卷被删、目录被删、`rolled_back=true`）。

### BC-3（medium）`Persist` 不回滚

- **位置**：`restore.go:115-135`（`persistProject` 在 `startProject` 之前）、`restore.go:194-208`（回滚不撤销）；
  胶水层 `agentcore/docker_backup_import_wire.go:147-153`（`Persist` = `compose.persistProjectDir` 写库，`ProjectExists` = `compose.lookup` 读库）。
- **触发**：`Start=true`，`docker compose up -d` 失败（端口被抢占、缺少 external 网络、容器起不来）。
- **观察 vs 期望**：探针 `persisted=1` 且 `rolled_back=true`——项目目录和卷被删了，但 compose 项目表里留下一行指向不存在的目录。期望：回滚后不残留登记。后果：重试时 `ProjectExists` 返回 true，预检报"同名 Compose 项目已存在"，用户必须先去面板删项目。
- **验证**：探针（`persisted=1`）+ `agentcore/docker_compose_dirs.go:119-124,201-213` 推导重试冲突。
- **修复（任选）**：(a) `Restorer` 增加可选 `Forget func(ctx, project) error`，`restoreRun` 记录 `persisted`，回滚时在 BC-2 的独立 ctx 上调用；胶水层接 `compose.dirs.Delete`（跨切片请求 1）。(b) 把 `persistProject` 挪到 `startProject` 成功之后，并且"up 已成功、persist 失败"时**不回滚**（栈已在运行）。
- **回归测试**：`restore_test.go::TestRestoreRollbackForgetsPersistedProject`：up 失败 → `Forget` 被调用一次；up 成功 → 不调用。
- **风险**：(a) 需胶水层配合；(b) 改变落库时机，需确认 `runIn` 不依赖库里的行（已确认：`docker_compose_store.go:221-228` 直接用传入的 dir）。

**已实施**：`Restorer` 新增可选字段 `Forget func(ctx, project) error`；`restoreRun` 记录 `persisted`，回滚时在独立 ctx 上调用 `Forget`（仅当项目目录确实已删除），失败写入 `rollback_errors` 并把 `rolled_back` 置 false。回调为 nil 时行为与之前一致。回归测试 `restore_rollback_test.go::TestRestoreRollbackSurvivesCancelledContext`（up 失败后 `Forget` 恰好调用一次）、`TestRestoreRollbackReportsFailedForget`、`TestRestoreWithoutStartNeverRunsComposeDown`（成功路径不调用）。**接线在 backup-glue**。

### BC-4（medium）`up -d` 部分失败后的 compose 残留

- **位置**：`restore.go:163-175`（失败即返回错误）、`restore.go:202-208`（随后 `force` 删卷）；胶水层 `docker_backup_import_wire.go:144-146`（`up -d --remove-orphans`）。
- **触发**：`Start=true`，`up -d` 在第二个服务上失败（探针与 up 之间的端口竞态、BC-1 的目录权限、挂载路径问题）。compose 会留下已创建/已启动的第一个容器和默认网络。
- **观察 vs 期望**：回滚只删项目目录和本次创建的卷；容器与网络留着，且仍在运行的容器引用的卷被 `force` 删除。期望：先让 compose 收尾再删目录与卷。
- **验证**：代码推导（BRIEF 禁止 `docker compose up`，未实跑）。
- **修复**：`Restorer` 增加可选 `ComposeDown func(ctx, dir, project) error`；`startProject` 失败时在独立 ctx 上先执行（`down --remove-orphans`），再走现有回滚。胶水层接 `compose.runIn(ctx, dir, project, "down", "--remove-orphans")`（跨切片请求 1）。
- **回归测试**：`restore_test.go::TestRestoreFailedStartRunsComposeDown`：记录调用顺序为 up → down → 删目录 → 删卷。
- **风险**：`down` 只作用于本次新建的项目（预检已保证目录与项目都不存在）。

**已实施**：`Restorer` 新增可选字段 `ComposeDown func(ctx, dir, project) error`；`startProject` 记录 `startAttempted`，回滚第一步先执行 `ComposeDown`（独立 ctx）。`down` 失败时**停止后续清理**（目录、卷、登记都保留，容器可能仍在使用它们），把残留写进 `rollback_errors`，`rolled_back=false`。回调为 nil 时行为与之前一致。回归测试 `restore_rollback_test.go::TestRestoreFailedStartRunsComposeDownBeforeRemoving`（事件顺序 `persist,up,down`）、`TestRestoreRollbackStopsWhenComposeDownFails`、`TestRestoreWithoutStartNeverRunsComposeDown`。**接线在 backup-glue**。

### BC-5（medium）根 bind `.:/x` 的归档无法恢复

- **位置**：导出 `binds_plan.go:78-81`（`archive = "binds"`）+ `binds.go:70-76`（整棵项目目录以 `binds/` 为前缀入包，含 `compose.yaml`、`.env`）；
  恢复 `restore_steps.go:84-101`（`moveBindChildren` 把它们搬进项目目录）、`restore_steps.go:300,323-327`（`writeComposeCopy` 用 `O_EXCL` 再写一遍）。
- **触发**：compose 里 `volumes: [".:/app"]`。
- **观察 vs 期望**：探针 `写入 compose.yaml 失败: open …/compose/demo/compose.yaml: file exists`，`rolled_back=true`。期望：恢复成功，`compose.yaml` 是清单里的那份（端口改写后）。
- **验证**：`TestProbeRootBindAloneCannotBeRestored`。
- **修复**：`writeComposeCopy` 允许覆盖"本次恢复刚放进来的普通文件"（先写同目录临时文件再 `os.Rename`）。`run.dir` 是本次新建的空目录，目标只可能是根 bind 搬进来的文件。
- **回归测试**：`restore_test.go::TestRestoreRootBindWritesComposeFiles`：恢复成功、文件模式 0600、带 `port_overrides` 时内容为改写后的。
- **风险**：低。

**已实施**：`writeComposeCopy` 改为同目录临时文件 + `os.Rename` 原子替换（模式仍为 0600），根 bind 搬进来的同名文件被清单里的那份（带端口改写）覆盖。回归测试 `restore_import_test.go::TestRestoreRootBindReplacesPackedComposeFiles`（带 `port_overrides`、检查 0600、无临时文件残留）。

### BC-6（medium）前缀重叠的 bind 导出成功、导入必失败

- **位置**：`composeplan.go:113-118`（`seenBinds` 只按"清洗后完全相等"去重）；`binds.go:70-76`（每个 bind 各自生成 `binds/<path>` 前缀）；读入 `extract.go:49`（`O_EXCL`）与 `bindcheck.go:39-52`（最长前缀匹配）。
- **触发**：`./data:/data` + `./data/db:/db`，或 `.:/app` + `./data:/data`。子路径的文件在 tar 里出现两次。
- **观察 vs 期望**：探针 `ReadBundle … = 写入暂存文件失败: open …/extract/binds/data/db/x.txt: file exists`（即使没有重复条目，父 bind 的摘要也会因条目被最长前缀抢走而对不上）。期望：导出阶段就只保留一个 bind。
- **验证**：`TestProbeOverlappingBindsCannotBeImported`（nested / root-and-child 两种）。
- **修复**：`addVolume` 里对清洗后的相对路径做前缀判断：新路径是已有路径的祖先 → 移除已有的、加入新的；新路径是已有路径的后代 → 跳过新的，并写 `unsupported`（"与 ./data 重叠，已由 ./data 覆盖"）。
- **回归测试**：`export_test.go::TestExportOverlappingBindsKeepAncestorOnly`：计划里只剩 1 个 bind，`unsupported` 含"重叠"，`ReadBundle` 成功。
- **风险**：低；只影响导出计划。

**已实施**：`composePlan.addBind` 取代按"完全相等"去重：祖先路径覆盖后代（后代记入 `unsupported`），新路径是已有路径的祖先时移除已有的并记入 `unsupported`；完全相同的路径仍静默去重。回归测试 `paths_test.go::TestParseComposePlanOverlappingBinds`（两种顺序）、`export_test.go::TestExportOverlappingBindsKeepAncestorOnly`（导出后 `ReadBundle` 成功）。

### BC-7（medium）compose 引用的其它文件既不打包也不告警

- **位置**：`composeplan.go:52-96`（只解析 `image` / `build` / `volumes`）、`export.go:25-27,202-230`（只读 `compose.yaml`、`.env`、两个 override 名）。
- **触发**：`env_file: ./env/prod.env`、`configs: {app: {file: ./conf/app.conf}}`、`secrets.file`、`include:`、`extends.file`。
- **观察 vs 期望**：探针 `files=[compose/compose.yaml compose/.env] unsupported=[]`，导出报成功；恢复后 `up` 因"env file not found / failed to load config"失败。期望：至少进 `unsupported`（与 `build`、匿名卷、绝对 bind 的处理一致）。
- **验证**：`TestProbeEnvFileIsSilentlyDropped`（导出侧）+ compose 语义（未实跑 up）。
- **修复（最小）**：`parseComposePlan` 收集这些字段里项目内的相对路径，去重后写进 `unsupported`（"服务 X 的 env_file ./env/prod.env 未打包"）。完整方案是把它们作为 `compose/` 下的附加文件打包，需要同时放宽 `read_manifest.go:112-123` 的白名单与 `restore_steps.go:285-307`，改动较大，建议二期。
- **回归测试**：`export_test.go::TestExportNamesUnpackedEnvFile`。
- **风险**：低（只加告警）。

**已实施**：`parseComposePlan` 读取 `env_file`（字符串 / 列表 / `{path}`）、`extends.file`、顶层 `configs.*.file`、`secrets.*.file`、`include`，全部写入 `unsupported`（新文件 `composeplan_files.go`；`secrets` 额外注明"可能含明文凭据"）；项目根 `.env` 已打包，不再重复告警；**不打包任何 secrets 文件**。回归测试 `export_test.go::TestExportNamesUnpackedReferencedFiles`。

### BC-8（medium）`.env` 必须能被 YAML 解析，否则恢复被拒

- **位置**：`ports.go:49-67`（`bundlePorts` 对清单里的**每个**文件调 `parseComposePorts`）、`portscan.go:75-84`（`composeRoot` 对空文档返回 `invalid(file+" 为空")`）、`restore_steps.go:296`（`rewriteComposePorts` 再解析一次）。
- **触发**：`.env` 为空、只有注释/空行，或以 tab 缩进（面板 `writeComposeEnv` 不写空文件，但用户可在项目目录里自建）。
- **观察 vs 期望**：探针 `.env ""` / `"# production overrides\n\n"` → `.env 为空`；`"\tFOO=bar\n"` → `.env 无法解析`；失败发生在预检（`buildPlan`），没有写入任何东西。期望：`.env` 不发布端口，解析失败或为空应视为"没有端口"。
- **验证**：`TestProbeDotEnvMustBeYAML`（empty / comment-only / tab-indent）。
- **修复**：`bundlePorts` 与 `rewriteComposePorts` 跳过名为 `.env` 的文件；`composeRoot` 对空文档返回 `(nil, nil)`（"没有端口"）而不是错误。
- **回归测试**：`restore_test.go::TestRestoreAllowsEmptyDotEnv`：空 `.env` 的包恢复成功。
- **风险**：低。

**已实施**：`bundlePorts` 跳过 `.env`；`rewriteComposePorts` 在该文件没有改写计划时直接返回原文（不再解析）；`composeRoot` 对空的**侧文件**返回"没有端口"而不是报错（空的 `compose.yaml` 仍然报错）。回归测试 `restore_import_test.go::TestRestoreAllowsSideFilesThatAreNotCompose`（空 / 仅注释 / tab 缩进的 `.env`，空 override）与 `TestRestoreStillRefusesEmptyMainCompose`。

### BC-9（medium）条目上限：导出按单项、导入按整包

- **位置**：导出 `binds.go:100-102`（每个 bind 各自 ≤ 200000）、`volumes.go:99-102`（每个卷各自 ≤ 200000）；导入 `read_entries.go:48-51`（整个包 ≤ 200000）。
- **触发**：两个 bind 各约 10 万文件（合计 > 200000 条目）。
- **观察 vs 期望**：探针 `export accepted two binds of 99999 files each`，随后 `ReadBundle … = 备份归档条目超过上限`。期望：导出阶段按整包计数并拒绝。
- **验证**：临时探针跑过一次（113 s，已从探针文件删除；日志即上述两行）。
- **修复**：`writeBundle` 在 `publish` 前统计 `1 + len(compose.files) + len(images) + len(volumes) + Σ len(bind.Nodes)`，超过 `maxBundleEntries` 即报错；为可测试性把预算做成 `Exporter.MaxEntries`（0 取默认）。
- **回归测试**：`export_test.go::TestExportRefusesBundleOverEntryBudget`（把 `MaxEntries` 调到 10，断言报错且没有发布归档）。
- **风险**：低。

**已实施**：`checkBundleEntries`（`export_manifest.go`）按读入器的整包口径统计 `1 + compose + 镜像 + 卷 + Σ bind 节点`，`writeBundle` 与 `packageContainerBundle` 在写归档前调用，超限直接拒绝导出（不发布归档）。回归测试 `export_test.go::TestCheckBundleEntriesCountsWholeBundle`（预算边界 ±1）。导出层的接线各只有一处调用，未做 20 万文件的端到端测试。

### BC-10（medium）覆盖文件的端口：预检与 `up` 不一致（跨切片）

- **位置**：本切片 `ports.go:46-48`（注释："compose loads it on the default command"）、`portoverride.go:131-139`（`file` 可指向覆盖文件）；
  实际 `agentcore/docker_compose_store.go:221-228` 的 `runIn` 固定传 `--project-directory dir --project-name p --file dir/compose.yaml`。
- **触发**：项目带 `compose.override.yaml` / `docker-compose.override.yml`，且覆盖文件发布了端口。
- **观察 vs 期望**：`docker compose --project-directory . --project-name audit --file ./compose.yaml config` 的输出**不含**覆盖文件的 `8091:81`；去掉 `--file` 后才出现。期望：面板的 `up` 与预检看到同一组端口。
- **后果**：(1) 覆盖文件里被占用的端口会让恢复预检报冲突，而 `up` 根本不会绑定它（假阳性）；(2) 写到覆盖文件里的 `port_overrides` 与 `PortChanges` 实际不生效。
- **验证**：本机 compose v5.8.1 `docker compose config`（只读解析）+ 代码。
- **修复**：compose 切片改 `runIn`——目录里存在覆盖文件时追加 `--file <dir>/compose.override.yaml`（按 compose 默认优先级只取一个）。本切片无需改动；若 compose 侧不改，则应把 `bundlePorts` 收窄到 `compose.yaml`，并拒绝指向覆盖文件的 override。
- **回归测试**：compose 切片 `TestRunInLoadsOverrideFile`；本切片保留 `TestRestoreOverrideFilePorts`。
- **风险**：改 `runIn` 会影响所有 compose 动作（save/up/down/logs），需要 compose 负责人评估。

### BC-11（low）IPv6 `host_ip` 恒报端口占用

- **位置**：`ports.go:99-113`（固定 `tcp4` / `udp4`，且 `net.JoinHostPort` 会给已带方括号的地址再套一层）；`portoverride.go:60-64`（override 不接受地址前缀）。
- **触发**：长语法 `host_ip: "::1"`（或 `"[::1]"`）。短语法 `[::1]:8080:80` 在 `portscan.go:142-146` 被整条忽略，不受影响。
- **观察 vs 期望**：探针 `ProbeHostPort("::1") = listen tcp4: address ::1: no suitable address found`、`("[::1]") = … missing port in address`；`parsePortSpec("[::1]:18080")` 被拒。期望：按地址族选 `tcp6`/`udp6`（或 `tcp`/`udp`），并去掉方括号。
- **验证**：`TestProbeIPv6PortIsAlwaysBusy`。
- **修复**：`ProbeHostPort` 先 `net.ParseIP`/`netip.ParseAddr`：IPv6 字面量去括号并用 `tcp6`/`udp6`，其余用 `tcp`/`udp`。
- **回归测试**：`ports_test.go::TestProbeHostPortIPv6`（`::1` + 一个空闲端口 → nil）。
- **风险**：低。

**已实施**（错误可精确定位、改动 15 行）：`ProbeHostPort` 用 `netip.ParseAddr` 识别 IPv6 字面量（含 `[::1]`），去括号后改用 `tcp6` / `udp6`；IPv4 与主机名保持 `tcp4` / `udp4`。回归测试 `ports_test.go::TestProbeHostPortIPv6`（空闲 / 被占用的 IPv6 端口、udp、IPv4 不变）与 `TestIPv6Host`。没有 IPv6 回环的主机仍会判为占用（此时确实无法绑定）。

### BC-12（low）卷解压第一个文件跳过磁盘守卫

- **位置**：`extract.go:137`（`extractGuard` 的 `free` 没有初始化）、`extract.go:189-191`（`&& g.free > 0`）、`extract.go:198-202`（写完第一个文件后才第一次探测）；对照 `read_entries.go:112`（读包器在 manifest 后立刻探测）。
- **触发**：目标文件系统几乎写满，且卷归档的第一个条目是文件。
- **观察 vs 期望**：探针 `ExtractVolumeTar with 1 byte free: err=<nil>`（文件已写出），同样 limits 下 `ReadBundle` 正确报错。期望：第一个文件之前就拒绝。
- **验证**：`TestProbeVolumeFirstFileSkipsDiskGuard`。
- **修复**：构造 `extractGuard` 时 `g.free, _ = limits.FreeSpace(dest); g.next = freeCheckEvery`。
- **回归测试**：`read_test.go::TestExtractVolumeTarDiskGuardFirstFile`。
- **风险**：无。

**已实施**：`newExtractGuard` 在第一个条目之前就探测可用空间（`free` 初值不再是 0）。回归测试 `read_test.go::TestExtractVolumeTarDiskGuardFirstFile`（1 字节可用时第一个文件不落盘、错误码为 `docker_backup_invalid`）。

### BC-13（low）bind 摘要与写入是两次读

- **位置**：`binds_plan.go:64-71`（`scanBind` + `bindDigest` 在收集阶段读一遍）、`export.go:151-174`（镜像、卷导出之后才 `publish`）、`archive.go:107-113` → `binds.go:176-217`（`writeBindNodes` 再读一遍，按 `node.Size` 截断）。
- **触发**：在线导出（`Stop=false`）时数据库向 bind 目录追加数据；或 stop 模式下宿主进程写 bind 目录。摘要覆盖 N+k 字节，tar 里只有 N 字节。
- **观察 vs 期望**：探针 `manifest digest … over 100 bytes (bindDigest), tar entry carries 100 bytes`（文件已是 110 字节）。导入时读入器按 tar 里的字节重算摘要 → "bind … 的摘要与清单不符"，导出却报成功。期望：导出时发现并明确失败。
- **验证**：`TestProbeBindDigestAndWriteAreTwoReads`。
- **修复**：`writeBindNodes` 边写边按同样格式累计摘要（头行 + 文件字节），一个 bind 写完后与 `stagedBind.Entry.SHA256` 比对，不一致就中止导出（"bind 数据在导出期间发生变化"）。
- **回归测试**：`binds_test.go::TestWriteBindNodesDetectsChangedFile`。
- **风险**：低；导出多一次哈希（本来 `bindDigest` 已经读过一遍，总 I/O 不增加）。

**暂缓**（队长决定）：需要重新设计摘要时机（边写边算并与清单比对）。当前行为不变：在线导出期间 bind 文件被改写时，导出会报成功而导入会报"摘要与清单不符"。

### BC-14（low）容器 bind 源过滤的盲区

- **位置**：`container_project.go:189-200`（`unsafeBindSource` 只看未解析的字符串）、`container_project.go:202-227`（`copyBindSource` 之后才 `EvalSymlinks`）、`container_project.go:229-280`（`copyBindDir` 会走进源目录下的任何子树）。
- **触发**：容器的 bind 源是 `/`（或 `/etc`、面板根），或是符号链接到 `/proc` 的路径。
- **观察 vs 期望**：探针 `unsafeBindSource` 接受 `/`、`/etc`、`/var/lib/docker`、`/opt/saopanel`；计划文档写的是"永远排除 docker.sock / /proc / /sys / /dev"。`/` 会被整树复制（走到 `/proc/kcore` 这类"普通文件"时可能长时间写盘，直到条目上限或 ENOSPC）。
- **验证**：`TestProbeHostRootBindIsAccepted` + 代码。
- **修复**：`copyBindSource` 解析后对 `resolved` 再跑一次 `unsafeBindSource`；拒绝 `/` 以及 `/proc`、`/sys`、`/dev` 的祖先；`copyBindDir` 跳过这三棵子树。
- **回归测试**：`container_export_test.go::TestContainerExportRefusesHostRootAndSymlinkedProc`。
- **风险**：低。导出的是管理员自己机器上的数据，不构成越权，但可能把面板密钥等复制进归档。

**已实施**：`prepareBindMount` 先 `EvalSymlinks` 再跑 `unsafeBindSource`（接受清单与消息不变）；解析不了的路径交给 `copyBindSource` 报"不存在"。按要求**没有**收紧到只允许面板根：`/`、`/etc` 等仍是允许的源。回归测试 `paths_test.go::TestContainerExportResolvesBindSourceBeforeFiltering`（指向 `docker.sock` 的符号链接被拒、指向普通目录的符号链接照常复制）。

### BC-15（low）磁盘不足的错误码与注释不符

- **位置**：`disk.go:14-16`（`ErrDiskLow` 声明为"让 API 层回 422"但全仓库无人使用）、`read_entries.go:193-195`、`extract.go:189-191`（返回 `coded(nil, …)` → `docker_error` → `api_docker.go:387-388` 的 502）。
- **触发**：导入解压或卷解压时目标盘空间不足。
- **观察 vs 期望**：用户看到 502 `docker_error`（文案正确）。期望：422 `docker_backup_invalid`（与 `restore.go:55-61` 的预检一致）。
- **验证**：`grep -rn ErrDiskLow` 只命中声明；映射见 `api_docker.go:368-389`。
- **修复**：这两处改用 `invalid(...)`（或删除 `ErrDiskLow` 并改注释）。
- **回归测试**：`read_test.go::TestReadBundleDiskGuard` 追加错误码断言。
- **风险**：无。

**已实施**：两处磁盘守卫改用 `invalid(...)`（`docker_backup_invalid` → 422），删除从未被使用的 `ErrDiskLow`。`read_test.go::TestReadBundleDiskGuard` 现在断言错误码。**残留**：恢复阶段卷解压的磁盘不足会被 `restore_steps.go` 的 `coded()` 包成 `docker_error`（502），与其它解压错误一致；改 `coded()` 会影响全包的错误码，未纳入本次范围。

### BC-16（low）bind 树内逐条目属主丢失

- **位置**：`restore_steps.go:47-61`（`chownTree(targets, uid, gid)` 用 bind **根**的 uid/gid 覆盖整棵树）；`read_entries.go:154-182`（暂存阶段不 chown）；`binds.go:182`（tar 头里逐条目 `Uid`/`Gid` 已写出并参与摘要）。
- **触发**：bind 目录里属主不一致（如 `./data` 属于 1000，其中 `db/` 属于 999）。
- **观察 vs 期望**：恢复后整棵树变成根的 uid/gid。现有测试只覆盖"全树同一属主"（`restore_ownership_test.go:16-30`）。
- **验证**：代码 + 现有测试。
- **修复（可选）**：`Limits` 增加 `PreserveOwnership bool`；`bindEntry` 写完文件/目录后 `chownTo(target, header.Uid, header.Gid)`；`applyBindOwnership` 仅在有 override 时再整树 chown。
- **回归测试**：`restore_ownership_test.go::TestRestoreBindKeepsPerEntryOwner`。
- **风险**：中（暂存目录里出现非本进程属主的文件）；建议只在一期做告警或留到二期。

**暂缓**（队长决定）：逐条目属主恢复属于功能变更。当前行为不变。

## 3. 跨切片请求（已批准，其他切片实施；本切片未动这些文件）

1. **backup-glue（`internal/agentcore/docker_backup_import_wire.go:137-154`）**：在 `backupRestorer()` 里给新字段接线——
   `ComposeDown: func(ctx, dir, project) error { _, err := compose.runIn(ctx, dir, project, "down", "--remove-orphans"); return err }`、
   `Forget: func(ctx, project) error { return compose.forgetProjectDir(ctx, project) }`（`compose.dirs.Delete`，compose 切片需新增这个小方法）。
   两个字段为 nil 时行为与阶段 A 之前完全一致（已由现有测试覆盖）。
2. **compose（`internal/agentcore/docker_compose_store.go:221-228`）**：BC-10——目录里存在覆盖文件时 `runIn` 追加 `--file <dir>/compose.override.yaml`（或 `docker-compose.override.yml`），让 `up` 与备份预检看到同一组端口。

## 4. 已验证为已修复或不成立的旧发现

- 旧后端审计 D3（"image export/import budget is not size-aware"）在**备份包**路径上不成立：导出与恢复都有独立预算（agent `dockerBackupTimeout` 30 分钟，`api_docker_backup_imports.go:258-260`；面板 40 分 30 秒，`nodes_docker_backups.go:39`），`ExportImage` / `LoadImage` 不再套用旧的 20 秒表。镜像 save/load 的普通路由不在本切片范围。
- 旧 UI 审计没有备份相关条目；`useBundleImport.ts:6-11` 已把"预检冲突即结束会话、重试需重新上传"写成了前后端一致的事实。
- 审查中提出但**实测不成立**、已放弃的假设：
  - `Bundle.SHA256` 不是整文件哈希——对导出的小归档实测相等（flate 预读到文件尾），且该字段在生产路径无人使用。
  - 常见 `.env` 写法（`export FOO=bar`、值里含 `*`、未闭合引号）并不会让 YAML 解析失败；只有空 / 仅注释 / tab 缩进会（见 BC-8）。

## 5. 未能验证项

- BC-4（compose 部分失败后的容器残留）与 BC-7（缺 env_file 时 `up` 失败）：BRIEF 禁止 `docker compose up`，只做了代码路径与 compose 语义推导；
  阶段 B 的 `ComposeDown` 回调只用假实现验证了调用顺序与失败分支，没有对真实 compose 跑过 `down`。
- 真实 Docker 守护进程上的端到端导出/恢复（卷 mountpoint、镜像 load、compose up）：本机没有容器，未实跑；全部验证基于包内假 Docker 与真实导出/读入器。
- BC-16 的实际影响面（多少真实项目 bind 树内属主不一致）无法从代码判断。
- 面板自身的 nginx 超时（是否会在 60 s 断开恢复请求从而触发 BC-2）：仓库里没有面板的 nginx 模板，未能确认。

## 6. 阶段 B 实施记录

### 6.1 改动文件

| 文件 | 改动 |
|---|---|
| `internal/dockerbackup/extract.go` | BC-1 目录模式延后应用（`extractDir` / `finishDirs`）、BC-12 `newExtractGuard`、BC-15 错误码；删除 `volumeDirMode` |
| `internal/dockerbackup/read_entries.go` | BC-15 磁盘守卫错误码 |
| `internal/dockerbackup/disk.go` | BC-15 删除未使用的 `ErrDiskLow` |
| `internal/dockerbackup/restore.go` | BC-2/3/4 回滚（独立 ctx、`stopStartedProject` / `removeProjectDir` / `removeCreatedVolumes` / `forgetProject`、`rolled_back` 语义） |
| `internal/dockerbackup/preflight.go` | BC-3/4 `Restorer.Forget`、`Restorer.ComposeDown` 两个可选字段 |
| `internal/dockerbackup/restore_steps.go` | BC-5 `writeComposeCopy` 临时文件 + rename |
| `internal/dockerbackup/portrewrite.go` | BC-8 `rewritesFile` 提前返回 |
| `internal/dockerbackup/ports.go` | BC-8 `bundlePorts` 跳过 `.env`；BC-11 `ProbeHostPort` / `ipv6Host` |
| `internal/dockerbackup/portscan.go` | BC-8 空的侧文件不再报错 |
| `internal/dockerbackup/composeplan.go` | BC-6 `addBind` / `bindCovers`；BC-7 解析 `configs` / `secrets` / `include` / `env_file` / `extends` |
| `internal/dockerbackup/composeplan_files.go`（新，94 行） | BC-7 未打包文件的 `unsupported` 文案（从 `composeplan.go` 拆出以守住 400 行预算） |
| `internal/dockerbackup/export.go` | BC-9 `checkBundleEntries` 调用；`dotEnvFile` 常量 |
| `internal/dockerbackup/export_manifest.go` | BC-9 `checkBundleEntries` |
| `internal/dockerbackup/container_export.go` | BC-9 同上 |
| `internal/dockerbackup/container_project.go` | BC-14 先解析符号链接再过滤 |

测试：`read_test.go`（BC-1/12/15）、`restore_rollback_test.go`（新，BC-2/3/4）、`restore_import_test.go`（新，BC-5/8）、
`export_test.go`（BC-6/7/9）、`paths_test.go`（BC-6/14）、`ports_test.go`（BC-11）。
阶段 A 的探针文件 `zz_audit_probe_test.go` 已改写并入上述文件后删除；113 s 的 BC-9 探针没有保留。

统计：已跟踪文件 +543 / −47 行，3 个新文件 387 行；没有触碰 `internal/dockerbackup/` 以外的文件。

### 6.2 验证命令与退出码

| 命令 | 结果 |
|---|---|
| `gofmt -l <改动的 go 文件>` | 无输出（exit 0） |
| `flock … go vet ./internal/dockerbackup/` | exit 0 |
| `flock … go test -count=1 ./internal/dockerbackup/` | `ok saopanel/internal/dockerbackup 2.721s`（exit 0） |
| `flock … go test -count=3 -run '<新增用例>' ./internal/dockerbackup/` | `ok … 0.506s`（exit 0，无抖动） |
| `flock … go build ./...` | exit 0 |
| `flock … go run ./internal/tools/lintarch` | `0 violation(s)`（exit 0） |
| `flock … go test -count=1 -run 'TestBackupImport\|TestDockerBackup\|TestDockerContainerBackup' ./internal/agentcore/` | `ok`（25 个用例全过，exit 0） |

### 6.3 遗留风险

- BC-3 / BC-4 的回调在 backup-glue 接线前为 nil：回滚行为与阶段 A 之前一致（不 `down`、不撤销登记），新测试用显式回调覆盖。
- BC-15 残留：恢复阶段卷解压的磁盘不足仍是 `docker_error`（502）。
- BC-7 只告警不打包：带 `env_file` / `configs` / `secrets` / `include` 的项目恢复后仍需手动补文件，`up` 才会成功。
- BC-9 的导出层接线各一处调用，只有单元级回归测试（预算边界），没有 20 万文件的端到端测试。
- BC-13、BC-16 按队长决定暂缓，行为未变。
- BC-4 的 `down` 失败即停止清理是本次新增的保守策略：此时项目目录、卷、登记都保留，需人工处理。
