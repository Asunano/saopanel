# M2 发布清单（功能收口 · 发布未收口）

- 日期：2026-11-20
- 结论：**M2 功能收口，发布未收口。** 这份文档不是“M2 完成”的证明，是“还差什么才能发”的清单。
- 代码线：`04c26f4`（M2 主体）+ `a7ef132`（cron: run_as）+ `3d898a6`（api: approval actor）
  + `495ada1`（cron: @reboot）+ `e5cd671`（web: cron form）+ `5701ecb`（gofmt）

## 1. 什么算“功能收口”

用户能在这台 1C1G 的 Debian 12 上，用面板把下面这些事做完，且每一步都有可追溯的记录：

| # | 能力 | 状态 | 证据 |
|---|---|---|---|
| 1 | cron internal 后端：建/改/删/启停/立即跑/历史 | ✅ | `docs/evidence/` 与真机走查（§4） |
| 2 | 每个 job 一个 scope：`MemoryMax=256M`、`CPUQuota=50%`、`RuntimeMaxSec=7200` | ✅ | `04c26f4`；真机 `systemctl show` 见 §2.1 |
| 3 | 日志一致性：job 日志与 jobs 元数据同一事务（`ExecGroup`） | ✅ | `04c26f4` |
| 4 | Tiny 档：`MemoryHigh=64M`、`GOMEMLIMIT=48MiB`、`high=0` | ✅ | §2.1 |
| 5 | cron 执行用户默认为 `saopanel`；root 需 `run_as=root` + destructive 审批 + 输入任务名 | ✅ | §2.2 |
| 6 | `@reboot`：每靴一次（`boot_id`），面板重启不重跑 | ✅ | §2.3 |
| 7 | 浏览器 UI 走查（cron 建/改/立即跑/历史/root 门禁） | ✅ | §4 |
| 8 | system 后端（crond） | ⛔ **hold，不发布** | §3.2 |

## 2. 功能收口的证据（真机 23.94.128.9，tiny）

### 2.1 scope 与内存

```
$ systemctl show saopanel -p MemoryHigh
MemoryHigh=67108864
$ cat /sys/fs/cgroup/system.slice/saopanel.service/memory.events
low 0 / high 0 / max 0 / oom 0 / oom_kill 0
$ MemoryCurrent ≈ 25MB
```

60MB 作业在 scope 内成功：`memory.max=268435456`、`cpu.max=50000 100000`，payload 为
`setpriv --reuid=999 --regid=994 --clear-groups -- saopanel-agent run-job`。

### 2.2 root 门禁

| 场景 | 结果 |
|---|---|
| 默认任务 `/usr/bin/id` | `uid=999(saopanel) gid=994(saopanel) groups=994(saopanel)` |
| 默认任务跑 `/root/job60.sh` | `permission denied`（证明默认已降权） |
| root 任务、确认名打错 | `422 root_task_confirm_mismatch` |
| root 任务、无审批 nonce | `422 root_task_needs_approval` |
| mint 审批 | `201`，`tool=cron.root`，`actor=admin` |
| 带 nonce 保存 | `200` |
| nonce 重放 | `422 approval nonce was already used` |
| root 立即运行 | 需单独 `cron.root.run` 审批；运行日志 `uid=0(root) gid=0(root)` |

### 2.3 `@reboot`

重启 #1 提交并成功；重启 #2 `skipped="already ran in this boot"`；
`last_boot_id=7bb27586-...`（`/proc/sys/kernel/random/boot_id`）。
修复点：`495ada1` 之前，panel 先于 agent 重连时会白白“花掉”这次 boot，现在先
`waitExecutor`（最多 2 分钟）再记账。

## 3. 发布未收口：还差什么

### 3.1 应用商店没有官方产物（阻塞 M3 的生产路径）

`saopanel-apps` 仓库现状（本地 `628986e` + tag `nginx-v1.31.9-sao-r1`）：

```
apps/nginx/{build.sh,manifest.yaml.tmpl,test.conf,mime.types}
apps/{release.sh,publish.sh}          # 渲染 manifest / 脏树即拒的发布闸门
.github/workflows/build-app.yml      # on: push tags ['nginx-v*']，含 qemu + manifest 校验
git tag -l                           # nginx-v1.31.9-sao-r1（仅本地）
dist/                                # 本地演练产物（不入库）
```

2026-11-21 修掉的三件事：

1. `manifest.yaml.tmpl` 不再有 `<org>/<arch>/<sha256>/<domain>` 占位符：改成
   `install.artefacts[]`（每架构一条 url/sha256/size），由 `apps/release.sh` 从实际产物渲染，
   占位符未替换、架构缺失、`SHA256SUMS` 对不上都直接拒绝；面板侧
   `internal/appstore/manifest` 用 `KnownFields(true)` 读同一份，`release.sh` 打包前还会再用
   面板自己的 loader 跑一遍（`internal/tools/manifestcheck`）。
2. `build.sh` 真的能出“到哪儿都能跑”的静态包：digest 固定的 Alpine 3.20 + 自建 zlib 1.3.1 /
   OpenSSL 3.3.2，`--with-ld-opt=-static`，产物用 `file`（ET_EXEC）与 `ldd`（无 `=>`）双校验，
   并把 `nginx -V` 原文落盘给 CI 断言。
3. 本地 dry-run 出过一次 amd64：`nginx-1.31.9-sao-r1-linux-amd64.tar.gz`，6,167,912 B，
   sha256 `a1e4e87853d3cd071b5707ae73c7bcacb038eb3f90e3e817e93cd9a226b3e73e`。

仍然没闭环：

- **arm64 没有产物**：本机没有 binfmt、docker 也无 mount 权限，x86 上出不了 arm64 静态包；
  workflow 里的 `setup-qemu-action` 已就位，但**要 push 才跑**。
- **apps 仓没 push**：`628986e` 与 tag 都在本地，`apps/publish.sh` 需要 `REMOTE_URL` 与凭据。
- 面板包里的 manifest 仍是演练地址（`http://127.0.0.1:9000/...`）；正式包要等 CI 出包后用
  正式 `URL_BASE` 重渲染。

后果与下一步：M3 站点模块的生产路径本身**已经通了**——干净机上用本地打的 amd64 包从商店装
nginx、建站、卸载重装全绿（`M3-S1-rerun.md`）。但“发 M2”要求的是**官方产物**，所以顺序仍是
push → CI 出双架构 → 回填正式 manifest → 用正式包在干净机再跑一遍 `accept-s1.sh`。

### 3.2 system 后端（crond）继续 hold

`systemBackendPublished = false`：`/tasks` 恒返回 `backends.system=false`，
`system_reason="experimental: the crond backend is not published in M2"`，表单里该项灰显。
原因：crond 写入路径在单元的 `NoNewPrivileges` 下**未验证**。M4 决定去留；若保留，写路径要
搬到 agent（root）。**M2 发布不含此项**，文档与 UI 都必须这么写。

### 3.3 发布动作本身（一件都还没做）

| 步骤 | 命令 | 状态 |
|---|---|---|
| 干净树 | `make verify-clean` | ✅ 历史改写前为 `1b214b8`，对应当前 `c9280c7`（对照见 `M3-S1-rerun.md` §1a） |
| 全量门禁 | `make ci`（= test + lint-arch + lint-web + units-check + build + verify-version） | ✅ 干净树上一次跑完，0 violation |
| 构建 | `make build` | ✅ `bin/saopanel`、`bin/saopanel-agent` |
| 版本一致 | `make verify-version` | ✅ 当时报 `commit 1b214b8` == HEAD（改写后对应 `c9280c7`） |
| 出包 | `make release`（tar.gz + SHA256SUMS） | ✅ amd64：`saopanel_0.3.0-s1_linux_amd64.tar.gz`，sha256 `09d1224f…d8acf2` |
| 全新机安装演练 | `install.sh` 从零装 + 建站 + 重启恢复 | ✅ 容器化 Debian 12，见 `M3-S1-rerun.md` |
| 升级/回滚演练 | 旧版本 → 新版本 → 回滚 | ✅ `M2-rollback-drill.md`：自动回滚（exit 1、旧版本恢复、探针 200）+ 手动退回（三命令全 0、探针 200）；演练抓到 install.sh 清空 PORT 的缺陷，`b2ca677` 修复 |
| 证据归档 | 把输出落到 `docs/evidence/` 并打上 tag | ✅ 文档与日志已归档；⛔ tag 未打（等官方产物） |

## 4. 浏览器 UI 走查（cron，2026-11-20）

工具：`agent-browser` + SSH 隧道 `-L 21300:127.0.0.1:21300`；入口 `/kp2ALJekEh` 表单登录。

| 步骤 | 结果 |
|---|---|
| 任务列表 | 有“用户”列，分别显示 `saopanel` / `root`（root 为红色 tag） |
| 新建任务 | 表达式 `*/5 * * * *`、命令、用户 saopanel → 保存成功，列表出现 |
| 编辑 | 改名称/超时 → 保存成功 |
| 立即运行 | toast `已提交 j...`，历史里出现，状态“成功” |
| 历史 | 弹窗列出 job / 状态 / 开始 / 结束 / 消息 |
| root 任务（确认名错） | 弹窗**不关**，红字 `root_task_confirm_mismatch` |
| root 任务（确认名对） | 保存成功 |
| root 立即运行 | 独立弹窗要求再输任务名 → 提交 → 历史成功 |

走查中修掉的 UI bug（`e5cd671`）：`UiSelect` 被 `<label>` 包裹导致点击触发两次（开又关）；
`UiModal` 用 `@ok` 时保存失败也关弹窗，错误看不见（改 `@before-ok` + 返回 boolean）。

截图：`/tmp/ui-cron-final.png`（本机临时文件，未入库）。

## 5. 门禁现状

| 门禁 | 结果 | 备注 |
|---|---|---|
| `go build ./...` / `go vet ./...` | 通过 | |
| `go test ./...` | 通过 | 已无例外 |
| `internal/jobs/process: TestNewDetectsSystemdFromTheManagerDirectory` | 通过 | 曾经在无 systemd 的机器上必失败：用例直接走 `probeScope()` 去起真进程。现在 `Options.ProbeScopes` 可注入，测试不再依赖“跑测试的机器”（`1b214b8`） |
| `make lint-arch` | 0 violation | M3 引入 rule 13 的具名例外（`//lint:allow-exec`，仅 agentcore 可用） |
| `make lint-web` | 0 violation | `web/src/views/cron/index.vue` 曾在 `e5cd671` 后超预算（401 行 / script 205 行），已把列定义与状态文案抽到 `views/cron/format.ts` |
| `make units-check` | 通过 | Tiny 面板单元里的手写注释与 `gen-units.sh` 不一致，已按生成结果收敛（64M 的值本身由 install.sh 生成） |

## 6. 发布前必须闭环的顺序（建议）

1. `saopanel-apps` 打 `nginx-v1.31.9-sao-r1` tag → CI 出 amd64/arm64 包 → 回填
   `manifest.yaml`（把 `<org>/<arch>/<sha256>/<size>/<domain>` 换成真值）→ 在面板里装一次；
2. 干净树上 `make ci`（含 `verify-clean`、`verify-version`）→ `make release`；
3. 全新机器 `install.sh` 从零安装演练（含 tiny 档），建一个静态站点并访问；
4. 升级 + 回滚演练；
5. 把 §2、§4 的证据和本次 M3 S1 的 `M3-S1.md` 一起归档，然后才写“M2 发布”。

在此之前，对外口径只有一句：**M2 功能收口，发布未收口。**
