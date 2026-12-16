# P13-3/P13-4 防火墙运维后端（UFW + iptables/ip6tables）

> 2026-12-13。范围：管理后端选择、UFW 启用/停用、ping、持久化状态、
> 端口扫描、导出/导入/同步、Agent/BFF 路由、审批与审计、fake host 测试。
> 不包含：前端、部署、firewalld/nftables 写入、转发导入、真实主机写命令。
> 没有执行任何真实防火墙/sysctl 写命令，也没有 `git add`、提交或部署。

## 1. 结论

P13-3/P13-4 的后端在 P13-1 清单和 P13-2 规则 CRUD 上落地：

```text
UFW         启用/停用、SSH/面板 guard、编号快照、失败回滚
iptables    启用/停用明确不支持（422 firewall_backend_unsupported），不改默认策略
ping        net.ipv4/ipv6.icmp_echo_ignore_all + 固定 sysctl drop-in
持久化      读取上次保存结果；netfilter-persistent save 或 rules.v4/v6；不自动装包
端口扫描    ss -lntup，失败回退 /proc/net/{tcp,tcp6,udp,udp6}；不使用 nmap
导出        GET /v1/firewall/export，saopanel-firewall/v1，默认只导出 marker 规则
导入        preview + apply，闭合 JSON、按 marker 重组、跳过已存在、失败回滚
同步        重新读取主机并按 marker 汇总；无 DB 时只做只读对账报告
管理后端    auto|ufw|iptables|ip6tables，持久化在 Agent state
```

firewalld/nftables 没有新增写命令，也没有出现在 capabilities 的写能力里。

## 2. 管理后端选择

### 2.1 持久化位置

新增纯数据包 `internal/firewallstate`，只做模式/保存记录的校验与规范化；
真正的文件写入在 `internal/agentcore`（该目录是架构规则允许的 agent state 写入层）：

```text
<agentRoot>/state/firewall/state.json                 0600
<agentRoot>/state/firewall/snapshots/<kind>-<ts>.txt  0600，最大 256 KiB
```

`state.json`：

```json
{
  "schema_version": 1,
  "mode": "auto",
  "updated_at": "2026-12-13T09:00:00Z",
  "last_save": {
    "backend": "iptables", "attempted": true, "saved": true,
    "tool": "iptables-save", "path": "/etc/iptables/rules.v4",
    "detail": "", "at": "2026-12-13T09:00:00Z"
  }
}
```

- 文件缺失 → 默认 `auto`。
- 文件损坏 → 读取时按 `auto` 处理；`SetMode` 返回错误，不覆盖损坏文件。
- 模式只允许 `auto|ufw|iptables|ip6tables`。`firewalld`/`nftables` 不是可选写后端。
- 该选择只决定**面板写规则的目标**，不执行 `ufw disable`、不切换默认策略、不
  停用/启用任何系统防火墙。响应固定 `host_changed=false`，并在 warnings 中说明。

### 2.2 暴露方式

`GET /v1/firewall/capabilities`（`firewallrules.Capabilities`）新增：

```json
{
  "management_modes": ["auto", "ufw", "iptables", "ip6tables"],
  "configured_mode": "ufw",
  "management_backend": "ufw",
  "reads": {"inventory": true, "capabilities": true, "persist.status": true,
            "export": true, "scan": true, "sync": true, "import.preview": true},
  "writes": {"rules": true, "forwards": true, "persist": true,
             "enable": true, "disable": true, "ping": true,
             "import": true, "backend.switch": true},
  "confirms": {"enable": "ENABLE FIREWALL", "disable": "DISABLE FIREWALL",
               "import": "IMPORT FIREWALL RULES"}
}
```

`GET /v1/firewall/inventory` 保持 P13-1 语义，并新增：

| 字段 | 含义 |
|---|---|
| `mode` | 运行时检测结论：`auto` / `none` / `conflict`，沿用 P13-1 |
| `suggested_backend` | 检测建议；冲突时为空 |
| `configured_mode` | 持久化的管理后端选择 |
| `selected_backend` | 实际写目标：显式模式取配置值，auto 取建议值 |

显式模式即使与检测建议不同也只影响写目标，例如：

```json
{"configured_mode":"ufw","suggested_backend":"iptables",
 "selected_backend":"ufw","conflict":true}
```

`auto` 建议完全沿用 P13-1：单活跃后端给出建议，多活跃为 conflict 且不自动选择。

## 3. 防火墙启用/停用

### 3.1 UFW

路由：

```text
POST /v1/firewall/enable
POST /v1/firewall/disable
```

请求闭合形状：

```json
{"backend":"ufw","confirm":"ENABLE FIREWALL","guard_ports":[22,8443]}
```

- `confirm` 是 typed confirm，由 Agent 审批层在消费 token 前校验，短语来自
  capabilities；错误时 422 `args_invalid` + `details.reason=confirm_required|confirm_mismatch`。
- `guard_ports` 可省略。BFF 对 enable 请求默认注入 `[面板端口, 22]`（去重、范围校验），
  只要求 SSH 和面板端口；不强制 80/443，避免反向代理场景误阻塞启用。
- 启用前先 `ufw status numbered` 快照；快照写入 state/snapshots，响应返回文本与路径。
- UFW 已启用时不重复写主机；未启用时先 guard：
  - 固定读取 `ufw show added`（未启用时唯一能列出已配置规则的 UFW 读命令）；
  - 每个 guard 端口必须有任意来源的 allow 规则（`from any/0.0.0.0/0/::/0`，TCP/any）；
  - 任何读取失败、规则无法解析、端口被 UDP-only 规则覆盖都按失败关闭处理；
  - 缺失端口返回 `firewall_guard_failed`，不执行 enable。
- 执行固定 argv：`ufw --force enable` / `ufw disable`。
- 执行后复查 `ufw status`：
  - enable 后仍 inactive 且原本 inactive → 执行 `ufw disable` 回滚，返回
    `firewall_apply_failed`；
  - 原本已 active 的幂等 enable 失败不会反过来停用 UFW；
  - disable 后仍 active → 返回失败，不假装成功。
- 快照是证据，不是整表恢复：本版本没有 `ufw reset` 或批量 restore，也不会假装
  可以从文本快照恢复全部规则。

### 3.2 iptables / ip6tables

`enable`/`disable` 返回 422：

```json
{"code":"firewall_backend_unsupported",
 "message":"本版本不支持启用/停用 iptables：第一阶段不修改默认策略，避免锁死 SSH 或面板；请只在 UFW 后端操作"}
```

- 不执行 `iptables -P`、`-F`、`-X`、`iptables-restore`，不修改默认策略。
- 不把“iptables 有规则”解释为可安全启用。
- 没有伪造的成功响应。

## 4. Ping 开关

路由：

```text
POST /v1/firewall/ping
{"enabled": false}
```

- `enabled` 是必填指针；缺失 422，避免默认 false 误关。
- 读取：

```text
/proc/sys/net/ipv4/icmp_echo_ignore_all
/proc/sys/net/ipv6/icmp_echo_ignore_all
```

- 值 `1` = 忽略 echo（ping 不可达），`0` = 允许。响应给出 before/after/changed。
- 写命令固定为：

```text
sysctl -w net.ipv4.icmp_echo_ignore_all=0|1
sysctl -w net.ipv6.icmp_echo_ignore_all=0|1
```

- argv 白名单只接受这两个 key 和 0/1，不接受任意 sysctl key/flag。
- 持久化固定写入 `/etc/sysctl.d/99-saopanel.conf`（整文件由面板管理）：
  - 主机没有可读的 IPv6 key 时跳过 IPv6，并 warning；
  - IPv6 写失败时回滚 IPv4 到 before，返回 `firewall_apply_failed`；
  - 文件写失败时在线设置已生效，响应 `persist.saved=false` + warning，不显示成功持久化；
  - 不自动安装 procps，不执行 `sysctl --system`。
- 该操作是 approval write，不要求 typed confirm（风险低于 enable/disable/import）。

## 5. 持久化状态

`POST /v1/firewall/persist` 保持 P13-2 行为并记录结果；新增：

```text
GET /v1/firewall/persist
```

响应包含：

```json
{
  "schema_version": 1,
  "last_save": {"backend":"iptables","attempted":true,"saved":true,
                "tool":"iptables-save","path":"/etc/iptables/rules.v4",
                "detail":"","at":"..."},
  "backends": [
    {"backend":"iptables","installed":true,"available":true,
     "tool":"iptables-save","path":"/etc/iptables/rules.v4"},
    {"backend":"ip6tables","installed":true,"available":true,
     "tool":"ip6tables-save","path":"/etc/iptables/rules.v6"}
  ]
}
```

- 保存顺序仍是：优先 `netfilter-persistent save`，没有时 `iptables-save` →
  `/etc/iptables/rules.v4`、`ip6tables-save` → `rules.v6`；不自动安装。
- 每次规则增删、导入和显式 persist 都更新 last_save；`saved=false` 明确表示
  “已生效但未持久化”，不能显示为成功。
- UFW 使用自身持久化，记录 `tool=ufw`。
- 状态只记录面板发起的最近一次保存；不冒充系统重启后的真实恢复结果。

## 6. 端口扫描

路由：

```text
POST /v1/firewall/scan
```

- 唯一命令：`ss -lntup`；失败/缺失时回退读取：

```text
/proc/net/tcp  /proc/net/tcp6  /proc/net/udp  /proc/net/udp6
```

- 不使用 nmap，不发起远程探测，不发送数据包。
- 返回每个监听 socket 的协议、地址族、地址、端口、进程名（ss 可读时），以及：
  - 是否与 Docker 发布端口重叠（只提示）；
  - 哪些**受管**规则的端口范围覆盖该监听端口（ref/marker/backend/chain/direction/action）。
- 支持 IPv4/IPv6；`*:port` 标记为 `both`。`/proc` 回退不解析进程 inode（不做
  `/proc/*/fd` 遍历）。
- 扫描是只读 POST（read-semantics），无审批 token；BFF 登录即可，不要求管理员。

## 7. 导出/导入/同步

### 7.1 导出

```text
GET /v1/firewall/export
GET /v1/firewall/export?include_all=true
```

格式：

```json
{
  "format": "saopanel-firewall/v1",
  "schema_version": 1,
  "backend": "iptables",
  "configured_mode": "auto",
  "exported_at": "2026-12-13T09:00:00Z",
  "include_all": false,
  "rules": [
    {"marker":"saopanel:0123456789abcdef","managed":true,
     "backend":"iptables","family":"ipv4","table":"filter","chain":"INPUT",
     "direction":"in","action":"allow","protocol":"tcp","ports":"80",
     "source":"0.0.0.0/0","comment":"saopanel:0123456789abcdef",
     "note":"web","ref":"iptables:filter:INPUT:1"}
  ],
  "forwards": [],
  "settings": {"ping": true, "ping_ipv6": false},
  "warnings": []
}
```

- 默认 `include_all=false`：只导出 `managed=true` 的 marker 规则/转发。
- `include_all=true` 额外导出无 marker 规则，供导入预览识别为只读/跳过；不会因此
  变成可写规则。
- 出站 iptables 规则的远端地址在导出时写入 `source`（来自 inventory 的
  `destination`），避免往返后语义丢失。
- 不导出密钥、环境变量、argv 或任意文件路径。

### 7.2 导入

```text
POST /v1/firewall/import/preview   只读预览，无审批
POST /v1/firewall/import           应用，approval + typed confirm
```

- 请求格式就是导出文档；严格 JSON，未知字段 422。
- 仅接受带合法 `saopanel:<16hex>` marker 的规则；无 marker / `managed=false` 只读跳过。
- 同一个 marker 的多行按 backend/family/direction/action/protocol/note 重组为一个
  `AddRuleRequest`，再复用 P13-2 的闭合校验/展开；不引入第二套语法。
- 只允许 `filter`（UFW 显示表为 `ufw`）和 `INPUT`/`OUTPUT`；`nat`、`FORWARD`、
  Docker 链、任意链名、argv、shell 都不可表达。
- 出站规则允许 `source` 或 `destination` 指定远端；两者冲突或入站带 destination 时
  422。
- 上限：单次最多 256 个 marker 组、1024 条展开规则；body 上限 512 KiB（Agent
  服务端总请求仍受 1 MiB 限制）。
- preview 报告 `create` / `skip_exists` / `invalid` / `unknown`，以及 unmanaged 和
  不支持项；`include_unmanaged`（或导出文档的 `include_all`）控制是否列出未管理行。
- apply 重新校验并重新读取主机；已存在的 marker 默认跳过（不覆盖）。
- 写入从第一个成功组开始记录；任一后续写失败时，按 marker 逆序删除本次新建的规则，
  返回 `firewall_apply_failed`。删除只针对本次 marker，不触碰无标记规则。
- 全部写完后每个后端只持久化一次。
- 转发（DNAT）本版本只导出、不导入；preview 明确列 `unsupported`，不静默丢弃。
- typed confirm 短语：`IMPORT FIREWALL RULES`。

### 7.3 同步

```text
POST /v1/firewall/sync
```

无面板规则 DB 时，marker 是唯一事实来源，因此 sync 是**只读对账报告**：

- 重新 `Inspect` 主机；
- 按 marker 汇总规则/转发、后端、ref；
- 对账问题：
  - `malformed_marker`：注释含 `saopanel:` 但没有合法 16 位 id，按只读处理；
  - `marker_multi_backend`：同一 marker 出现在多个逻辑后端（ip6tables 折叠为
    iptables，family=both 不算冲突）；
- 若管理后端是显式模式，标记不在该后端的规则只 warning，不删除；
- 不修改、不迁移、不删除任何主机规则。

## 8. 路由、权限、审批、审计

### 8.1 Agent 路由

```text
POST /v1/firewall/enable              approval firewall.enable (destructive)
POST /v1/firewall/disable             approval firewall.disable (destructive)
POST /v1/firewall/ping                approval firewall.ping (write)
POST /v1/firewall/backend/switch      approval firewall.backend.switch (write)
GET  /v1/firewall/persist             只读
GET  /v1/firewall/export              只读
POST /v1/firewall/scan                read-semantics，无审批
POST /v1/firewall/sync                read-semantics，无审批
POST /v1/firewall/import/preview      read-semantics，无审批
POST /v1/firewall/import              approval firewall.import (destructive)
```

已有的 `/v1/firewall/{inventory,capabilities,rules,forwards,persist}` 不变；
未知更深路径 404，错误方法 405 + `Allow`。

### 8.2 Panel BFF

两种地址形状都支持：

```text
/api/v1/firewall/...
/api/nodes/{id}/v1/firewall/...
```

- 写路由（enable/disable/ping/backend.switch/import）要求管理员；BFF 签发审批
  token，浏览器不提供 `X-Approval-Token`。
- scan/sync/import preview 是只读 POST，登录即可，BFF 不签发审批 token。
- export/persist 状态走既有 GET 读代理。
- BFF 对 enable body 注入 `guard_ports=[面板端口,22]`，该归一化后的字节同时参与
  审批 hash，Agent 验证的正是它收到的 body。
- 审计由 Agent action chain 产生：`firewall.enable/disable/ping/backend.switch/import`，
  记录目标、guard_ports、snapshot 路径、created/skipped、persist 结果；只读操作不写
  审计。

### 8.3 typed confirm

```text
ENABLE FIREWALL
DISABLE FIREWALL
IMPORT FIREWALL RULES
```

校验在消费审批 token 之前；错误目标不会浪费 token。

## 9. 安全边界

固定 argv 新增/确认（由 `firewallrules.AllowedArgv` 与 `agentFirewallRulesHost`
在 exec 前强制）：

```text
ufw status | status numbered | status verbose | --version | show added
ufw --force enable
ufw disable
ufw allow|deny ...（P13-2）
ufw --force delete <正整数>
sysctl -w net.ipv4.icmp_echo_ignore_all=0|1
sysctl -w net.ipv6.icmp_echo_ignore_all=0|1
ss -lntup（只读 inventory host）
```

明确仍不可表达：

```text
ufw reset / reload / default / delete <N>（无 --force）
iptables -F/-X/-P/-A/-R/-N/DOCKER/DOCKER-USER
iptables-restore/ip6tables-restore
nft flush / firewall-cmd --add-*
sh -c / 任意 shell
任意 sysctl key 或文件路径
nmap / 远程扫描
```

其他：

- 只管理带 `saopanel:<16hex>` marker 的规则；无 marker 只读。
- 不 flush、不删链、不改默认策略、不碰 Docker 链。
- UFW 未启用时不做规则写（P13-2 既有边界）；enable 通过 guard 后才启用。
- 所有快照/状态写入都是 Agent 自有目录，0600；命令都无 shell。
- 导出/导入不携带密钥、环境变量或 argv。
- 本切片没有执行任何真实主机写命令；所有测试使用 fake host。

## 10. 测试与验证

新增/修改测试：

```text
internal/firewallstate/state_test.go
internal/firewallrules/operations_test.go
internal/firewallrules/validate_test.go            白名单新增 enable/disable/show added/sysctl
internal/firewallrules/fake_test.go                 enable/disable/show added/sysctl/failure injection
internal/firewallinventory/operations_test.go        export/scan/proc fallback/sync/mode
internal/agentcore/api_firewall_ops_test.go
internal/agentcore/firewall_state_test.go
internal/agentcore/api_firewall_rules_test.go       fake service 扩展
internal/agentcore/api_firewall_inventory_test.go   fake service 扩展
internal/agentcore/api_capabilities_test.go         features 更新
internal/api/nodes_firewall_ops_test.go
internal/api/nodes_firewall_write_test.go           新写路由不再是 405
```

覆盖要点：

- UFW guard 缺失端口拒绝启用；guard 通过后 enable、快照、验证；
- enable 后未 active 的回滚 `ufw disable`；
- disable 快照与状态验证；
- iptables/ip6tables enable/disable 422 且零命令；
- ping 双栈、IPv6 缺失跳过、IPv6 失败回滚 IPv4、sysctl 文件内容；
- 持久化 last_save/backend 路径；
- 管理后端切换零主机命令、状态持久化、损坏状态不覆盖；
- 导入 preview/apply/幂等 skip_exists、未管理跳过、nat 链拒绝、出站 destination、
  失败回滚；
- 导出默认只含 marker、include_all、出站 source 映射、ping settings；
- ss 扫描匹配受管规则、/proc 回退 IPv4/IPv6；
- sync 折叠 ip6tables、malformed marker、显式模式 warning；
- Agent 新路由、方法门、nil service 503、capabilities 模式、typed confirm；
- BFF 新写路由 admin + 审批工具/风险、read POST 无审批、GET 读代理、enable
  guard_ports 注入与显式覆盖。

验证命令与结果：

```text
go test ./internal/firewallstate ./internal/firewallrules ./internal/firewallinventory \
        ./internal/agentcore ./internal/api -count=1                         PASS
go build ./...                                                               PASS
make build                                                                   PASS
go run ./internal/tools/lintarch                                             0 violations
scripts/gen-openapi                                                          PASS
scripts/check-openapi                                                        PASS
go test ./... -count=1                                                       仅既有 internal/backup
                                                                            TestCreateAndStageRoundTrip
                                                                            mode -rw------- 失败
```

`internal/backup` 的失败在 P13-1/P13-2 证据中已记录，本任务未修改该包。

## 11. 未完成 / 下一批

明确未做，未用假实现替代：

- firewalld / nftables 写规则、启用/停用、系统接管；
- UFW ↔ iptables ↔ firewalld ↔ nftables 的系统接管切换与全量迁移预览；
- 转发（DNAT）导入/导出后的写入；本版本只导出，preview 标记 unsupported；
- 面板 DB `firewall_rules` 表：备注/时间/分组/状态仍以 marker 和系统注释为准；
  因此 sync 是只读对账报告，不是 DB 同步；
- 默认策略修改、iptables 全局启用/停用、`iptables-restore` 整表恢复；
- `PUT /v1/firewall/rules/{id}`（P13-2 遗留）；
- 区域/GeoIP 规则、端口转发的完整编辑；
- 真机 E2E / netns：本任务全部 fake host；
- 前端页面、部署、`git add`/commit。
