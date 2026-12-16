# P13 系统接管后端（system takeover）

> 2026-12-13。范围：在 P13-2 规则 CRUD、P13-3/P13-4 运维后端和 P13-1 四后端清单之上，
> 增加显式的“系统接管”工作流：预览、快照、SSH/面板 guard、规则迁移、目标启用、
> 当前后端停用、持久化、验证、失败回滚，以及 Agent API / BFF / 审批 / 审计 / 路由清单。
> 不包含前端；没有部署、没有真实防火墙/sysctl/服务写命令；没有 `git add`/commit。
> 所有测试使用 fake host，未启动任何真实进程。

## 1. 结论

系统接管是独立于“管理后端切换”的高风险操作：

| 操作 | 是否改主机 | 语义 |
|---|---|---|
| `POST /v1/firewall/backend/switch`（既有） | 否 | 只改面板写规则的目标 |
| `POST /v1/firewall/takeover/preview` | 否 | 读清单/冲突/快照大小/迁移计划/guard |
| `POST /v1/firewall/takeover` | 是 | 快照 → guard → 迁移 marker → 持久化 → 启目标 → 停源 → 验证 → 失败回滚 |

目标集合固定为 `ufw`、`iptables`、`ip6tables`、`firewalld`、`nftables`。目标永远不自动
推断；未指定返回 `firewall_target_required`。检测冲突时预览列出冲突，应用仍必须显式
指定目标。`iptables` 目标同时管理 v4/v6（`ip6tables` 也接受单独目标）。

## 2. API

### 2.1 Agent

```text
POST /v1/firewall/takeover/preview   read-semantics POST，无 approval
POST /v1/firewall/takeover           approval firewall.takeover（destructive）
```

请求是闭合对象；未知字段 422：

```json
{
  "target": "iptables",
  "confirm": "TAKE OVER iptables",
  "include_all": false,
  "guard_ports": [22, 8443]
}
```

- preview 忽略 `confirm`；`target` 可省略，此时只报告当前后端/冲突/快照大小，并返回
  `blockers: ["target_required"]`、`supported=false`、`valid=false`。
- apply 要求 `target` 非空、`confirm` 精确等于 `TAKE OVER <target>`。confirm 在审批 token
  被消费前校验（`requireFirewallTakeoverConfirm`），错误目标不会浪费 token。
- `include_all=false`（默认）只迁移带 `saopanel:<16hex>` 的规则。
- `include_all=true` 额外把活跃源后端上的无标记规则复制为目标后端的新标记规则；
  源规则**保持原样**，不做删除或改写。Docker 链规则、无法表达的规则逐条列
  `unsupported`，不静默丢弃。
- `guard_ports` 省略时 Agent 默认 `[22]`；BFF 对 preview 和 apply 都注入
  `[面板端口, 22]`（显式非空列表保留）。

Capabilities 新增：

```json
{
  "reads":  {"takeover.preview": true},
  "writes": {"takeover": true},
  "confirms": {"takeover": "TAKE OVER <target>"},
  "takeover_targets": ["ufw","iptables","ip6tables","firewalld","nftables"]
}
```

### 2.2 Panel BFF

两种节点地址形状都可用：

```text
/api/v1/firewall/takeover[/preview]
/api/nodes/{id}/v1/firewall/takeover[/preview]
```

- apply 要求管理员；BFF 签发 `firewall.takeover` 的 destructive approval token，浏览器
  不提供 `X-Approval-Token`。
- preview 是只读 POST，登录即可，不签发审批 token。
- BFF 注入的 `guard_ports` 与转发字节一致，并参与审批 hash；Agent 验证的就是它收到的 body。
- Agent action audit：`firewall.takeover`，成功记录 `mode/changed/created/snapshots/persisted`，
  失败记录 `ok=false` 与 rollback 结构化结果。

## 3. 预览

`TakeoverPreviewResult`：

| 字段 | 含义 |
|---|---|
| `current.mode/selected/suggested/configured_mode/conflict` | 检测结论，不改写 |
| `current.active_backends` | 实际活跃后端（ip6tables 单独列出） |
| `conflicts` | P13-1 冲突（如 `multiple_active_backends`） |
| `target/target_active` | 显式目标与目标当前是否活跃 |
| `snapshots[]` / `snapshot_total_bytes` | 每个涉及后端的快照种类/大小；preview 不写文件 |
| `groups[]` | 每个 marker 的迁移结果：`migrate/skip_exists/unsupported/invalid` |
| `summary` | 组数、迁移、跳过、unsupported、invalid、展开规则数、unmanaged 数 |
| `forwards[]` | 本版本不迁移的 DNAT 行，逐条列原因 |
| `guard` | 保留端口、是否满足、缺失端口、判断依据 |
| `persistence` | `native`（ufw/firewalld）、`fragment`（nftables）、`save`（iptables） |
| `supported/valid/blockers` | 目标不可用、快照不可读、guard 失败等阻断原因 |

迁移使用现有 `AddRuleRequest` 作为中间表示：源规则按 marker 重组，再走同一套闭合校验
和展开；没有第二套规则语法。

## 4. 应用顺序

```text
1. 重新读清单（不信任 preview）
2. 快照所有涉及后端；任一必需后端读失败 → firewall_snapshot_failed，零写入
3. 目标可用性预检（二进制/版本/systemd）
4. SSH/面板 guard 预检
5. firewalld 目标未运行：systemctl enable --now firewalld（guard 已检查永久 zone）
6. 迁移 marker 组：目标已有同 marker 则 skip；每个新组写前再查重
7. 持久化目标；未确认 saved → 中止并回滚（不让重启后失守）
8. 启用目标：
   - ufw: guardUFW → ufw --force enable
   - firewalld: systemctl enable --now firewalld + --state
   - nftables: systemctl enable --now nftables + marker 复查
   - iptables/ip6tables: 无守护进程，保留现有规则与默认策略
9. 停用当前活跃源后端：
   - ufw: ufw disable
   - firewalld/nftables: systemctl disable --now <unit>
   - iptables/ip6tables: 无守护进程，保留规则（不执行 -P/-F）
10. 验证目标活跃、marker 存在、源已停用
11. 持久化管理后端 = target；失败则回滚主机并返回 state 错误
```

UFW 目标未启用时，P13-2 的正常写入路径拒绝写规则。接管使用专用
`addTakeoverUFW`：允许在 UFW 未启用时预配置带 marker 的规则（这正是“启用前先放行
SSH/面板”所需要的），用 `ufw show added` 校验；启用后再用 `ufw status numbered` 校验。
这是接管唯一放宽 P13-2 “未启用不写”的地方，边界记录在 §8。

## 5. Guard

对每个保留端口，目标后端必须满足以下之一：

- 目标后端已有任意来源的入站 allow 规则（TCP/all）；
- 目标默认策略允许（iptables INPUT ACCEPT、firewalld 默认 zone target ACCEPT、
  nftables 所有非 saopanel 的 input base chain 为 accept）；
- 计划迁移的 allow 组覆盖该端口（仅限可先写规则再启用的目标：ufw、已活跃的
  firewalld/nftables、iptables/ip6tables）；
- UFW：`ufw show added` 中的任意来源 allow；
- firewalld 未运行：只信任 `--permanent` 默认 zone 的 target/services/ports
  （ssh/http/https 映射到 22/80/443），不信任“即将迁移”的规则，避免启动窗口；
- nftables 未运行：按 `/etc/nftables.conf` 文本估算；存在 input drop base chain 时，
  每个端口必须有文本级 dport accept，否则拒绝。该检查是 fail-closed heuristic，
  preview 的 `guard.source` 明确写出依据。

guard 不通过返回 `firewall_guard_failed`，在任何主机写命令之前。

## 6. 快照

- 目录/权限沿用 P13-3：`<agentRoot>/state/firewall/snapshots/`，0600，单文件上限 256 KiB。
- 涉及后端 = 当前活跃源 + 目标拥有的规则后端；`iptables` 目标在 ip6tables 存在时同时快照
  v4/v6；`ip6tables` 目标只快照 v6。
- 读取命令：
  - ufw: `ufw status numbered`、`ufw show added`
  - iptables/ip6tables: `iptables-save` / `ip6tables-save`
  - firewalld: `firewall-cmd --permanent --list-all-zones`、`--permanent --list-all-policies`、
    `systemctl is-active firewalld`；firewalld 未运行且存在 `firewall-offline-cmd` 时，
    用它的 `--get-default-zone`/`--list-all-zones`/`--list-all-policies` 读离线永久配置
  - nftables: `nft list ruleset`、`systemctl is-active nftables`
- 同时捕获回滚所需的 daemon 文件：`/etc/nftables.d/99-saopanel.nft`、
  `/etc/iptables/rules.v4|v6` 或 `/etc/sysconfig/iptables|ip6tables`。
- preview 只统计字节数；apply 在第一个写命令前保存所有快照并返回路径。

## 7. 回滚

失败时按以下顺序执行，返回 `rollback.attempted/ok/partial/steps[]`：

1. 删除本次创建的目标 marker（逆序；只删 marker，不碰无标记规则/Docker 链）
2. 若目标是本次启用：停用目标（ufw disable / systemctl disable --now）
3. 重新启用本次停用的源（ufw --force enable / systemctl enable --now）
4. 恢复捕获的 daemon 文件：
   - nft 片段：原来存在则写回；原来不存在且 Host 支持删除则删除，否则报告 partial
   - iptables 持久化文件：原来存在则写回；原来不存在且支持删除则删除
5. metadata 清理；失败步骤逐条记录

已知边界（如实报告，不伪装成功）：

- UFW 未启用时写入的预配置规则无法按编号删除。若在 `ufw --force enable` 之前失败，
  回滚会把该步骤标为 partial，规则仍留在 UFW 配置中（UFW 仍是停用状态，不影响当前连通性）。
- 停用 firewalld 会丢失它未写入 permanent 的 runtime 临时规则；`--list-all-zones` 文本
  不能安全回放，本版本不伪造恢复。
- iptables 没有守护进程，接管不会停用它，也不会改默认策略；“停用 iptables”不可表达。
- nftables 服务启动会按 `/etc/nftables.conf` 重新加载；只有片段被 include 时才会
  报告持久化成功。未 include 时在停用源之前中止。

## 8. 固定 argv 与安全边界

新增/确认的 argv（`firewallrules.AllowedArgv` 精确形状，Agent 适配器执行前强制）：

```text
systemctl is-active firewalld|nftables
systemctl enable --now firewalld|nftables
systemctl disable --now firewalld|nftables
firewall-cmd --get-default-zone
firewall-cmd --permanent --get-default-zone
firewall-cmd --permanent --list-all-zones
firewall-cmd --permanent --list-all-policies
firewall-offline-cmd --get-default-zone|--list-all-zones|--list-all-policies（只读）
nft list ruleset
nft -j list ruleset
ufw status numbered / show added / --force enable / disable（既有）
iptables-save / ip6tables-save（既有）
```

明确仍不可表达：

```text
iptables -P / -F / -X / -A / -R、iptables-restore
nft flush / delete table / 任意表写入
firewall-cmd --add-* / --set-default-zone / --direct
systemctl enable/disable ufw|iptables|netfilter-persistent
sh -c / 任意 shell / 任意文件路径
```

约束：

- 不 flush、不删链、不删表、不改默认策略、不碰 Docker 链。
- 默认只迁移 marker 规则；`include_all` 也只复制，不删除源规则。
- 目标不可用、快照不可读、guard 不通过、持久化未确认时都在停用源之前失败。
- 快照/状态写入 Agent 自有目录；没有真实主机写命令被执行。

## 9. 测试与验证

新增测试（全部 fake host）：

```text
internal/firewallrules/takeover_test.go
  - preview：冲突、快照大小、marker 组、guard
  - apply ufw→iptables：迁移、持久化、停用 UFW、写 mode、快照路径
  - guard 缺失：拒绝且零写
  - 迁移中途失败：删除已创建 marker、UFW 未停用、mode 不变
  - 快照失败：零写
  - include_all：无标记规则生成稳定 marker + 目标已有 marker skip
  - iptables→ufw：未启用预配置、guard、启用、验证、iptables 保留
  - ufw→firewalld：启动服务、写 policy、停 UFW
  - ufw→nftables：片段 + include 成功；无 include 时持久化阻断
  - argv 白名单正反例
internal/agentcore/api_firewall_takeover_test.go
  - preview/apply 路由、405、manifest、destructive risk、动态 typed confirm、capabilities
internal/api/nodes_firewall_takeover_test.go
  - BFF apply 注入 guard、tool/risk、preview 无 approval、非法路径/方法
```

验证命令（环境变量同任务说明）：

```bash
export PATH=$PWD/.toolchain/go/bin:$PATH GOROOT=$PWD/.toolchain/go \
  GOPATH=$PWD/.toolchain/gopath GOCACHE=$PWD/.toolchain/gocache \
  GOMODCACHE=$PWD/.toolchain/gopath/pkg/mod GOPROXY=https://goproxy.cn,direct

go test ./internal/firewallrules ./internal/firewallstate ./internal/firewallinventory \
        ./internal/agentcore ./internal/api ./internal/bff -count=1
go build ./...
go run ./internal/tools/lintarch
./scripts/gen-openapi && ./scripts/check-openapi
```

结果（2026-12-13，本工作区）：

- `go test ./internal/firewallrules ./internal/firewallinventory ./internal/firewallstate ./internal/agentcore ./internal/api ./internal/bff -count=1`：通过
- `go build ./...`：通过
- `lintarch`：0 violation
- `check-openapi`：通过
- 全量 `go test ./...`：除既有、与本任务无关的 `internal/backup`
  `TestCreateAndStageRoundTrip`（期望 0640，实际 0600）外全部通过；该失败在
  P13 元数据/接管的改动文件之外，未由本任务引入。

## 10. 未做/边界

- 无前端改动（另一个 agent 负责）。
- 无部署、无真实主机写命令、无 `git add`/commit。
- DNAT/端口转发只列出、不迁移；`ip_forward` 不自动修改。
- firewalld 目标仍不支持 DNAT（沿用 P13 既有边界）。
- nftables 未运行时的 guard 是对 `/etc/nftables.conf` 的文本级保守估算，preview 明示。
- 停用 firewalld 的 runtime-only 规则不可恢复，回滚不能凭空重建。
