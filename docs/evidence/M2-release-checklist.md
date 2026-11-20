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

`saopanel-apps` 仓库现状（`f481d8f`）：

```
apps/nginx/{build.sh,manifest.yaml.tmpl,test.conf,mime.types}
.github/workflows/build-app.yml      # on: push tags ['nginx-v*']
git tag -l                           # 空
dist/                                # 不存在
```

- CI 已写好（按 tag 构建 amd64/arm64、校验 SHA256SUMS、上传 artifact），但**从未打过
  `nginx-v*` tag**，所以没有任何官方产物；
- `manifest.yaml.tmpl` 仍是占位符：`<org>`、`<arch>`、`<sha256>`、`<domain>`、
  `releases/download/nginx-v1.31.9-sao-r1/...`；
- 面板侧 `/usr/share/saopanel/apps` 因此没有可安装的包，应用商店里 nginx 装不上。

后果：M3 站点模块的生产路径是“面板装 nginx → 建站”，这条现在只能靠发行版 nginx 兜底
（M3 S1 验收就是这么做的）。**要发 M2，这一条必须先闭环**：打 tag → CI 出包 → 回填
manifest → 在干净机器上从面板装一次并建一个静态站点。

### 3.2 system 后端（crond）继续 hold

`systemBackendPublished = false`：`/tasks` 恒返回 `backends.system=false`，
`system_reason="experimental: the crond backend is not published in M2"`，表单里该项灰显。
原因：crond 写入路径在单元的 `NoNewPrivileges` 下**未验证**。M4 决定去留；若保留，写路径要
搬到 agent（root）。**M2 发布不含此项**，文档与 UI 都必须这么写。

### 3.3 发布动作本身（一件都还没做）

| 步骤 | 命令 | 状态 |
|---|---|---|
| 干净树 | `make verify-clean` | ⛔ 未跑（需要先定 tag/branch） |
| 全量门禁 | `make test lint-arch lint-web units-check` | ✅ 本地通过（见 §5 的环境例外） |
| 构建 | `make build` | ✅ `bin/saopanel`、`bin/saopanel-agent` |
| 版本一致 | `make verify-version` | ⛔ 未跑（`COMMIT` 必须等于 HEAD，不能在 dirty 树上出包） |
| 出包 | `make release`（tar.gz + SHA256SUMS） | ⛔ 未做 |
| 全新机安装演练 | `install.sh` 从零装 + 建站 + 重启恢复 | ⛔ 未做（仅在既有机器上升级过） |
| 升级/回滚演练 | 旧版本 → 新版本 → 回滚 | ⛔ 未做 |
| 证据归档 | 把 §2 的输出落到 `docs/evidence/` 并打上 tag | ⛔ 未做 |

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
| `go test ./...` | 通过（1 条例外） | |
| `internal/jobs/process: TestNewDetectsSystemdFromTheManagerDirectory` | 容器内失败 | **既有、环境相关**：用例走 `probeScope()` 真调 `systemd-run`；在 `04c26f4` 的干净 worktree 上同样失败。GitHub runner 有 systemd，不受影响 |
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
