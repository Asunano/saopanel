# P11 F2/F3/F5 修复证据（data-root 迁移 / 命名卷文案 / compose 路由）

- 执行者：`p11-fix-data-root`
- 时间：2026-12-11 14:30–14:45 UTC
- 工作树：`/root/work/saopanel-git`（与 `p11-fix-compose-dir`、`p11-ui-integration`
  等 agent 共享）
- 输入：`docs/evidence/P11-backend-review.md` 的 F2/F3/F5
- 约束：不部署、不停 Docker、不执行迁移、不改 daemon、不改前端、不做 Compose 目录
  安全修复（F1 属另一个 agent）、不 `git add/commit`

## 1. 结论

| 项 | 处理 | 状态 |
|---|---|---|
| F2 `migrate-docker-data-root.sh --data-root` | 删除该选项：参数解析阶段直接拒绝，早于任何停服务/复制；目标固定 `<root>/docker/data` | 已修复，测试覆盖 |
| F2 派生一致性（附加发现） | `--root` 带尾斜杠会派生 `<root>//docker/data`，第 5 步 `DockerRootDir` 比较必失败 | 已修复，测试覆盖 |
| F3 过期的“命名卷”文案 | 共享工作树中已由并发 agent 于 14:36–14:37 更新；本次只核对，不重复改动 | 当前文本正确，已构建/测试 |
| F5 `P11-backend-compose.md` 路由说法 | 改为：`POST /api/v1/compose` 为 405，创建/更新走 `PUT /api/v1/compose/{p}`；两条 storage 路由都存在 | 已修复 |

## 2. F2：`--data-root` 不存在“半支持”

### 2.1 原问题

`deploy/migrate-docker-data-root.sh` 的 usage/解析接受 `--data-root`，rsync 与
`DockerRootDir` 校验都用该值，但调用 helper 时只传 `--root`/`--daemon-json`：

```bash
run bash "$HELPER" ensure --root "$ROOT_DIR" --daemon-json "$DAEMON_JSON" --force
```

而 `deploy/docker-data-root.sh` 没有 `--data-root`，`deploy/install.sh:690-694`
把 `DOCKER_DATA_DIR` 固定派生为 `$ROOT/docker/data`。结果：`--execute` 会先停
panel/agent/全部容器/dockerd、rsync 整个数据目录，再写错 data-root；第 5 步校验失败
后回滚，整个维护窗口白做（不会静默损坏，但留下目标副本）。

### 2.2 选择：禁止，而不是把自定义目标打通

没有采用“helper 增 `--data-root` 并透传”，因为 `<root>/docker/data` 不是迁移脚本
一处的约定，而是整条链路的单一路径：

| 位置 | 派生方式 |
|---|---|
| `deploy/install.sh:626,690-694` | `ROOT=${ROOT%/}`；`DOCKER_DATA_DIR=$ROOT/docker/data` |
| `deploy/docker-data-root.sh` | source install.sh，复用 `DOCKER_DATA_DIR` |
| `internal/paths` | `DockerData()` 由同一 `Layout` 派生，storage API 的 `data_root` 也用它 |
| `deploy/install.sh:2086-2093` | `--purge` 保护检查同一个 `DOCKER_DATA_DIR` |
| 面板 UI / 存储页 | 展示同一个 `data_root` |

只给迁移脚本一个自定义目标，会造出“dockerd 在 A、面板认为在 B、purge 保护检查 B”
的第二套答案；要正确支持必须同时改 install.sh 的派生 seam、paths、storage 契约和
purge 保护，超出本次“最小、可验证修复”的范围，也会扩大运维面。因此选择禁止：
保留 canonical 默认，任何 `--data-root` 在解析期失败。

### 2.3 具体改动

`deploy/migrate-docker-data-root.sh`：

- usage 删除 `--data-root <dir>`，改为明确说明目标固定（`deploy/migrate-docker-data-root.sh:82-84`）。
- 解析分支改为拒绝，`--data-root` 与 `--data-root=...` 都覆盖
  （`deploy/migrate-docker-data-root.sh:117-122`）：

  ```bash
  --data-root | --data-root=*)
      die "--data-root is not supported: the target is always <root>/docker/data (use --root to move the whole tree)"
      ;;
  ```

- `DATA_ROOT` 不再有初值/条件赋值，只在 `ROOT_DIR` 归一化后派生一次
  （`deploy/migrate-docker-data-root.sh:135-139`）：

  ```bash
  ROOT_DIR=${ROOT_DIR%/}
  DATA_ROOT=$ROOT_DIR/docker/data
  ```

- “目标非空”报错不再建议“换一个空的 `--data-root`”，只提示移走
  （`deploy/migrate-docker-data-root.sh:299`）。
- `README.md` 原本就没有宣传该参数（全仓只在本脚本与测试中出现），无需改。

拒绝发生在 `say` 头、preflight、`systemctl stop`、`mkdir`、`rsync` 之前，退出码 2。

### 2.4 附加发现：尾斜杠导致的双斜杠

原顺序是先 `DATA_ROOT=$ROOT_DIR/docker/data`、后 `ROOT_DIR=${ROOT_DIR%/}`。
`--root /opt/saopanel/` 会得到 `/opt/saopanel//docker/data`：

- `mkdir`/`rsync` 仍落在同一目录（内核接受双斜杠）；
- 但 helper 收到的是去掉尾斜杠的 `--root`，写进 daemon.json 的是
  `/opt/saopanel/docker/data`；
- `dockerd` 的 `DockerRootDir` 也是单斜杠，第 5 步字符串比较失败并回滚。

已改为先归一化 `ROOT_DIR` 再派生；回归测试给 migrate plan 与 helper merge 都传带
尾斜杠的 root，断言两者最终目标都是单斜杠的 `<root>/docker/data`。

### 2.5 一致性核对（helper / install / migrate）

- **目标**：`migrate --root X` → `X/docker/data`；helper `merge/ensure --root X` →
  `X/docker/data`；install.sh 同。新增断言直接对比 migrate plan 与 helper merge 的
  实际目标。
- **合并逻辑**：只有一个实现。`docker-data-root.sh` 通过 source `install.sh`
  调用 `daemon_json_merge`，本次未复制/改写合并代码。
- **权限**：`docker_layout_perms` 仍由 install.sh 提供，helper 的 `ensure` 复用；
  migrate 不直接 chmod/chown。
- **备份**：migrate 的迁移前副本在 `<root>/docker/backups/daemon-json-pre-migration.<ts>.json`，
  helper 再写 daemon.json 旁的 `.bak.<ts>`；两者路径不同但都保留，属于有意设计。
- **purge 保护**：仍检查 `DOCKER_DATA_DIR`，没有被本次改动影响。
- 未发现第二处“写入目标 ≠ 迁移目标”的路径；除上述尾斜杠外，派生链一致。

### 2.6 测试

`tests/docker-data-root-test.sh` 新增能力：

- `assert_not_contains` 辅助函数。
- `--help` 不再宣传 `--data-root <dir>`。
- 带尾斜杠 `--root` 的 plan 输出目标为 `<root>/docker/data`。
- helper `merge` 的 daemon.json 目标与 runbook plan 目标相同。
- `--data-root <v>` 与 `--data-root=<v>` 都非零退出、给出明确原因、输出中没有
  `steps:` / `systemctl stop`，且没有创建自定义目标目录（证明失败在停/复制之前）。
- 原来的 `source == data-root`、嵌套目标检查改为通过 `--source` 触发（目标现在
  固定为 `<root>/docker/data`），并新增“source 在 target 内”的负例。
- “目标非空”负例保留。

## 3. F3：命名卷文案

### 3.1 现状（并发修改，非本次作者）

本次开始后，共享工作树在 **14:36:47–14:37:18 UTC** 被另一个 agent 修改了 F3 涉及的
三个文件（以及 `internal/modules/docker/tools_test.go`）。为避免覆盖并发工作，我没有
再编辑这些文件，只核对并验证当前文本。修改时间与哈希：

```text
14:36:47  pkg/protocol/docker_create.go
14:37:02  internal/modules/docker/tools.go
14:37:18  internal/agentcore/docker_compose_actions.go
```

核对结果（当前文本已符合 P11 语义）：

- `pkg/protocol/docker_create.go:3-11`：明确“bare name 是相对路径，不是命名卷；
  `data:/ctr` 绑定 `<BindRoot>/data`；已有命名卷不能通过该词表挂载”。
- `internal/modules/docker/tools.go:105`（`docker.create` 描述）：改为“只接受面板
  www/data 绝对路径或以 bind_root 为根的相对路径”。
- `internal/modules/docker/tools.go:249`（`binds` schema 描述）：明确 `data:/var/lib/x`
  表示 `<bind_root>/data`，**不是命名卷**。
- `internal/agentcore/docker_compose_actions.go:100-101`：备份目标改为
  `<root>/docker/backups/compose/<project>/`，不再是 `state/backups`。

### 3.2 `bind_root` 进入 AI schema 的评估

并发改动同时把 `bind_root` 加进 AI 工具：`toolArgs.BindRoot`
（`internal/modules/docker/tools.go:25`）、create 映射（`:71`）、schema
（`:250-251,283`），并新增 `TestDockerCreateToolForwardsBindRoot`
（`internal/modules/docker/tools_test.go:85`）。

评估：

- **与 HTTP/BFF 同权**：AI 的 create 请求仍走 `dockerctl.NormalizeManageRequest`，
  与面板/ BFF 的单容器创建使用同一套 `bind_root` 校验：必须是绝对路径、不能是 `/`、
  不能含 `..`、不能是 `/var/run|/proc|/sys|/dev`，创建前后还有符号链接解析与包含检查；
  绝对 bind 仍只允许 www/data，不因 `bind_root` 放宽。
- **审批未变**：`docker.create` 仍是 `RiskWrite`，需审批；AI 仍以登录管理员身份执行。
- **风险增量**：AI 现在可以指定一个宿主绝对目录作为相对 bind 的根，agent 会以 root
  在该根下创建相对源目录（例如 `bind_root=/srv/binds/x` + `data:/data` 创建
  `/srv/binds/x/data`）。这与管理员在 HTTP 创建接口里能做的事相同，但它确实扩大了
  AI 可触达的宿主路径；`/etc`、`/home` 等并不在禁用列表内。控制点是审批 + 现有
  `bind_root` 校验。是否进一步收紧（例如只允许面板自有根）属于产品/安全决策，建议
  由 lead 在 F1 的允许根方案里一并考虑。
- 该行为变更不是本次提交作者所做；本报告只记录现状与验证结果。

## 4. F5：compose 路由说法

`docs/evidence/P11-backend-compose.md` 原第 103-105 行称
`POST /api/v1/compose` / `PUT /api/v1/compose/{project}` 支持
`env/up/pull/project_dir`。已改为：

- `GET /api/v1/compose/storage` 经 `nodes_proxy.go` 的 compose 读路由代理到 agent；
- `GET /api/docker/compose/storage` 是 Docker 模块 BFF 的同一能力（`docker.manage`
  工具通道）。两条都存在且各有测试；
- 创建/更新走 `PUT /api/v1/compose/{project}`；`POST /api/v1/compose` 没有写路由，
  返回 405；模块面另有 `POST /api/docker/compose` 创建、
  `PUT /api/docker/compose/{project}` 更新；
- AI `docker.compose.save` schema 的 `project_dir`/`pull` 说明保留。

代码依据：

| 事实 | 位置 |
|---|---|
| `POST /api/v1/compose`、`POST /api/v1/compose/{p}` 为 405 | `internal/api/nodes_compose_test.go:297-299`（`TestAgentComposeWriteRejects`） |
| 写路由只有 PUT/DELETE 项目与 POST 动词 | `internal/api/nodes_compose.go:143-214` |
| `/api/v1/compose/storage` 走读代理 | `internal/api/nodes_compose_test.go:19`；`internal/api/nodes_proxy.go:61-67` |
| 模块面 `POST/PUT/GET storage` | `internal/modules/docker/module.go:126-129` |
| 模块 storage 测试 | `internal/modules/docker/compose_test.go:81-84` |

无功能缺口；原文档只是把“模块面的 POST 创建”误写成了“面板 v1 的 POST”。

## 5. 验证命令与结果

```bash
# shell 语法
for f in deploy/install.sh deploy/docker-data-root.sh \
         deploy/migrate-docker-data-root.sh tests/docker-data-root-test.sh; do
  bash -n "$f"
done
# -> 全部通过

bash tests/docker-data-root-test.sh
# -> exit 0；91 PASS / 0 FAIL / 1 SKIP（shellcheck 未安装）

export PATH=$PWD/.toolchain/go/bin:$PATH GOROOT=$PWD/.toolchain/go \
  GOPATH=$PWD/.toolchain/gopath GOCACHE=$PWD/.toolchain/gocache \
  GOMODCACHE=$PWD/.toolchain/gopath/pkg/mod GOPROXY=https://goproxy.cn,direct

go build ./...
# -> exit 0

go test ./internal/modules/docker/ ./internal/api/ \
        ./internal/agentcore/ ./internal/dockerctl/ ./pkg/protocol/ \
        -count=1 -timeout 600s
# -> ok  internal/modules/docker  0.056s
#    ok  internal/api            47.608s
#    ok  internal/agentcore      49.994s
#    ok  internal/dockerctl       0.170s
#    ok  pkg/protocol             0.002s
```

定向：

```bash
go test ./internal/api/ -run 'TestAgentCompose' -count=1 -v
# -> PASS TestAgentComposeWriteRejects 等
go test ./internal/modules/docker/ -run 'TestDockerCreateToolForwardsBindRoot|TestDockerToolSetAndRisks' -count=1 -v
# -> PASS 两项
```

说明：

- `rsync`、`shellcheck` 本机未安装；测试退化为 `bash -n` 与 plan 模式，未执行
  `--execute`。
- 未对真实 `/etc/docker/daemon.json` 运行 merge；测试只用临时 fixture。
- F3 相关源码在 14:37 后未再变化（`tools_test.go` 最后写入 14:41）；最终
  `go build ./...` 与定向包测试在 14:48–14:49 复跑通过。

## 6. 未执行 / 未改动

- 未部署、未安装、未启动/停止任何服务或容器。
- 未执行 `migrate-docker-data-root.sh --execute`，未停 Docker，未复制
  `/var/lib/docker`，未写 `/etc/docker/daemon.json`。
- 未改动 `deploy/docker-data-root.sh`、`deploy/install.sh`（核对后认为无需改；
  install.sh 工作树中的既有未提交修改来自 P11 实现 agent，时间早于本任务）。
- 未改动 F1 的 Compose 自定义目录安全逻辑（另一个 agent）。
- 未改动前端。
- 未 `git add` / `git commit`。
- F3 三个源码文件由并发 agent 修改，本次未再编辑（见 §3）。

## 7. 剩余风险

1. **CLI 兼容性**：删除 `--data-root` 对任何仍在用它的运维脚本是硬失败，但该参数
   从未能完成迁移，失败发生在任何破坏性动作之前，属于“把静默白做窗口改成显式报错”。
2. **未来若确实需要自定义 data-root**：必须一次性把目标穿过 install.sh 的派生、
   `internal/paths`、storage 契约、purge 保护与迁移 helper，不能只改迁移脚本；否则
   会再次出现“面板认为的 data-root ≠ dockerd 的实际根”。
3. **AI `bind_root`**：当前允许 AI 指定任意通过校验的宿主绝对根（禁用列表之外），
   与 HTTP 管理员能力同权；如果安全策略要求 AI 只能落在面板自有根，需要另加限制，
   而不是只改文案。
4. **尾斜杠以外的路径等价形式**：`--root /opt/saopanel/.` 之类仍会产生字符串不等；
   本次只修了最常见的尾斜杠。若运维传入非常规路径，建议用 `readlink -f` 归一化，
   但会改变脚本对符号链接根的处理语义，未在本次扩大范围。
