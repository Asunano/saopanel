# P13 防火墙：面板元数据、规则状态与导入接管

> 2026-12-13。范围：在 P13-1 inventory、P13-2 规则 CRUD、P13-3/P13-4 运维、
> firewalld/nftables 写入之上，补齐：
> 1. 每条受管规则的面板元数据（备注/时间/分组/后端/状态）持久化；
> 2. inventory 的规则状态分类（normal/unused/docker/unknown）；
> 3. DNAT 转发导入、未管理规则预览与“接管为面板规则”、导出元数据往返。
> **没有执行任何真实主机防火墙写命令；全部测试使用 fake host。**
> 没有部署、没有 `git add`/commit、没有前端改动。

## 1. 结论

| 能力 | 状态 | 位置 |
|---|---|---|
| 规则元数据持久化 | 完成 | `internal/firewallstate/rules.go` + `internal/agentcore/firewall_rule_meta.go` |
| 元数据随增/删/导入更新 | 完成 | `internal/firewallrules/{manager.go,meta.go,import*.go}` |
| inventory 合并元数据 | 完成 | `internal/firewallinventory/meta.go` |
| 规则状态分类 | 完成 | `internal/firewallinventory/status.go` |
| 扫描只跑一次 | 完成 | `internal/firewallinventory/{manager.go,scan.go}` |
| DNAT 转发导入 | 完成（iptables/ip6tables/nftables） | `internal/firewallrules/import_forwards.go` |
| 未管理规则预览 + 接管 | 完成（仅 iptables/ip6tables filter INPUT/OUTPUT） | `internal/firewallrules/import_adopt.go` |
| 导出元数据 / 导入恢复 | 完成 | `internal/firewallinventory/export.go`、`import*.go` |
| 回滚 | 完成（规则/转发/接管） | `import_apply.go`、`import_adopt.go` |
| 新路由 | 无（全部复用现有 `/v1/firewall/*`） | — |

## 2. 面板元数据

### 2.1 文件与形状

新增纯数据包部分 `internal/firewallstate/rules.go`，真正的文件写入在
`internal/agentcore/firewall_rule_meta.go`（架构规则允许的 agent state 写入层）：

```text
<agentRoot>/state/firewall/rules.json   0600，临时文件 + fsync + rename
```

```json
{
  "schema_version": 1,
  "updated_at": "2026-12-13T09:00:00Z",
  "rules": [
    {
      "marker": "saopanel:0123456789abcdef",
      "group_id": "0123456789abcdef",
      "backend": "iptables",
      "note": "web",
      "status": "normal",
      "created_at": "2026-12-13T08:00:00Z",
      "updated_at": "2026-12-13T09:00:00Z",
      "status_at": "2026-12-13T09:00:00Z"
    }
  ]
}
```

- 读取时规范化：非法 marker 丢弃、重复 marker 保留最后一条、未知 schema 归一到 1、
  未知状态归一为 `unknown`、备注去控制字符并截断到 200 字符、缺失 `created_at`
  时回退 `updated_at`，两者都没有则丢弃该条（不伪造时间）。
- 文件缺失 = 空文档；文件损坏 = 读取错误。`Upsert` 不会覆盖损坏文件，而是返回错误；
  `Index()`（读路径）把损坏文件当作空表，避免拖垮 inventory。
- 删除不存在的 marker 是幂等的，不报错。
- 更新已有 marker 时，空备注不会清空已存备注；`created_at` 永远保留首次值。

### 2.2 与主机写入的关系

`firewallrules.Options` 新增两个回调（nil 表示不做面板元数据）：

```go
RecordRuleMeta func(firewallstate.RuleMeta) error
DeleteRuleMeta func(marker string) error
```

- `AddRule` 成功写主机后记录：marker、`group_id=id`、backend、note、`status=unknown`、
  `created_at/updated_at=now`。
- `DeleteRule`（规则或转发，按 marker 删完整组）成功后删除记录。
- 导入：每条新建规则/转发记录文档里的 `created_at` 与 `note`（缺失才用 now）；
  `skip_exists` 时也会把文档里的元数据补写回去，避免面板元数据文件丢失后无法恢复。
- 接管：插入 marker 版本并删除原生规则后记录。
- **一致性边界（如实）**：主机写入与面板文件不在同一个事务里。主机写入成功但元数据
  写入失败时，规则保持生效，响应追加 warning
  “规则已写入主机，但面板元数据保存失败”，不回滚主机规则；删除同理。
  主机 marker 始终是事实来源，元数据只是描述。

### 2.3 备注一致性

- 写入时备注追加到后端注释：`saopanel:<id> <note>`（UFW/iptables/nft 同一语法；
  firewalld 写入 policy description）。
- inventory 合并时以**主机注释尾部**为准；注释没有尾部才回退面板备注。
  两者都非空且不同时追加 warning “备注与主机注释不一致；以主机注释为准”。
- `Export` 同理：注释尾部优先，其次面板备注。

## 3. 规则状态

`GET /v1/firewall/inventory` 现在调用 `InspectStatus`：在原有 inventory 之后执行
**一次** `ss -lntup`（失败回退 `/proc/net/*`，并读 `docker ps` 已有逻辑），然后：

```text
docker  -> 该规则端口与 Docker 已发布端口重叠（沿用 P13-1 的冲突标记）
normal  -> 有同协议/地址族/端口的本地监听
unused  -> 扫描可用且无匹配监听
unknown -> 扫描不可用、icmp 规则，或无可判定的端口范围
```

- 只有 managed 规则会得到状态；无 marker 规则不写状态、不写时间。
- 扫描不可用时**绝不推断 unused**：沿用它上次持久化的状态，没有则 `unknown`，
  并 warning “端口扫描不可用；受管规则状态保持上次记录或未知”。
- 一次扫描同时服务状态列和 `POST /v1/firewall/scan`：`Scan` 复用
  `InspectStatus` 内嵌的 `scan` 快照，不再第二次执行 `ss`（测试断言只跑 1 次）。
- 状态写回 `rules.json`：只在状态变化时写文件（`SetRuleStatus` 变更检测），
  写入失败只 warning。这样重启后仍能看到上次观测状态。
- `Export`/`Sync` 仍走 `Inspect`（不扫描），不额外产生命令，也不写状态。

inventory `Rule` 新增可选字段（全部 omitempty）：

```text
note, group_id, created_at, updated_at, status, status_at
```

`Forward` 同样合并 `note/group_id/created_at/updated_at`。

## 4. 导入

### 4.1 DNAT 转发

`ImportForward` 现在真正写入，不再一律 `unsupported`：

| backend | 结果 |
|---|---|
| iptables / ip6tables | `nat PREROUTING` DNAT + 可选 `filter FORWARD` ACCEPT，同一 marker |
| nftables | 专用 `inet saopanel` 的 `nat prerouting` + 可选 `forward` |
| firewalld | `unsupported`，原因“firewalld 不支持 DNAT 导入” |
| ufw | `unsupported`，原因“ufw 不支持 DNAT 导入” |

- 用 `normalizeForward` 做与 `POST /v1/firewall/forwards` 完全相同的闭合校验：
  tcp/udp、端口 1-65535、destination_ip 地址族匹配、family 与 backend 匹配。
- `forward_rule` 从文档读取；缺失时由同 marker 的 FORWARD accept 行推断。
  该 FORWARD 行本身不再算 invalid，记为 `companion` skip，原因写明由 DNAT 导入一并写入。
- 同一 marker 同时出现在规则和转发中 → invalid，不猜。
- preview 按 marker 检查主机是否已有该转发（iptables 只读 `nat PREROUTING`/`FORWARD`，
  nft 只读本包表），已有则 `skip_exists`。
- apply 失败时回滚本次已写转发（按 marker 删除），并回滚此前已写规则。

### 4.2 未管理规则预览与接管

导出文档 `include_all=true` 才包含无 marker 行。导入请求新增闭合字段：

```json
{"format":"saopanel-firewall/v1","backend":"iptables",
 "include_all":true,"adopt_unmanaged":true,"rules":[...]}
```

preview（dry-run，不写主机）：

- 每个无 marker 行给出 `adoptions[]`：`adoptable=true` 以及
  backend/family/direction/action/protocol/ports/source；
- 不能接管的行在 `skipped[].reason` 写明原因（`不能接管：...`）。

接管范围与原因（只做能安全表达和回滚的）：

```text
支持：iptables / ip6tables 的 filter INPUT / OUTPUT
      allow/deny、tcp/udp/icmp/all、单个端口或端口范围、单个 source/destination
不支持（列出原因）：
      firewalld / ufw / nftables 的未管理规则（不在本包“仅拥有自己表/策略”的边界内）
      FORWARD、Docker 链、nat 表、其他表或链
      无端口限制的 tcp/udp 规则（面板 AddRule 语法要求端口）
      icmp/all 带端口、取反来源、多来源、接口绑定、带非 marker 注释、
      无法解析为 IP/CIDR 的来源、策略不是 allow/deny
```

apply：

1. 写入前先按 backend/chain 重新读 `-S`，把每条候选匹配到**唯一**一条无 marker 行；
   0 条或多条都直接失败，不写任何东西（“主机上找不到未管理规则…”/“匹配到 N 条相同规则”）。
2. 先插入带 marker 的面板规则（保持覆盖不中断），再按 `-S` 原始 token 删除原生规则。
3. 任一后续写失败：删除已接管的 marker 规则，并用**原始 token** `-I <chain> 1` 恢复原生规则；
   再回滚本次已创建的规则/转发。恢复失败会写进错误信息，不假装成功。
4. 接管的规则记录面板元数据（note/created/group）。
5. 仅接管 iptables/ip6tables；原生 DNAT 不接管，保持只读。

### 4.3 导出元数据

`ExportRule` 新增 `group_id/created_at/updated_at/status`（`note` 已有）；
`ExportForward` 新增 `note/group_id/created_at/updated_at/forward_rule`。
导入时 `created_at/group_id/note` 会恢复到 `rules.json`（新建或 `skip_exists` 都恢复）。

## 5. 安全边界

新增的第二个、更窄的 argv 白名单 `firewallrules.AdoptArgv`（`argv_adopt.go`），
只用于接管已存在于主机的无 marker 规则：

```text
iptables|ip6tables -D INPUT|OUTPUT <来自 -S 的闭合 spec>
iptables|ip6tables -I INPUT|OUTPUT 1 <来自 -S 的闭合 spec>
spec 只允许：-p tcp|udp|icmp|ipv6-icmp、-s/-d IP|CIDR、--dport/--sport 端口、
--icmp-type、-m tcp|udp|icmp|ipv6-icmp、-j ACCEPT|DROP
```

明确拒绝：nat/FORWARD/Docker 链、`--comment`（接管对象必须无 marker 注释）、
REJECT/LOG/DNAT 等 verdict、任意其他 flag、shell。

`AllowedArgv` 本身没有放宽：带 marker 的正常增删仍然必须带
`saopanel:<16hex>` 注释；`validate_test.go` 中拒绝
`iptables -I INPUT 1 -j ACCEPT` / `-D INPUT -j ACCEPT` 的用例保持通过。
`agentFirewallRulesHost` 只在 `AllowedArgv` 或 `AdoptArgv` 通过时执行。

其他不变：

- 不 flush、不删链、不改默认策略、不碰 Docker 链、不碰 firewalld zone。
- 不修改 `/etc/nftables.conf`；nft 持久化仍是固定片段。
- 所有命令都是 argv，无 shell；无请求字段可传 argv/chain/路径。
- 接管/导入的 typed confirm 仍是 `IMPORT FIREWALL RULES`（导入 apply），
  预览与 scan/sync 不需要审批 token。

## 6. 路由与 API

**没有新增路由**，所以 `routes_manifest.go` 与 `docs/design/agent-api.openapi.yaml`
不需要为本次改动改结构；`scripts/check-openapi` 通过。

复用并扩展的响应：

```text
GET  /v1/firewall/inventory      新增 rules[].note/group_id/created_at/updated_at/status/status_at、
                                 forwards[] 的元数据、可选 scan 快照
GET  /v1/firewall/export         规则/转发带元数据
POST /v1/firewall/import/preview 新增 adoptions[]、summary.adopt/forwards/companion
POST /v1/firewall/import         接受 adopt_unmanaged，返回 adopted/forwards 计数
```

Panel BFF 不需要新代码：`/api/v1/firewall/*` 与 `/api/nodes/{id}/v1/firewall/*` 的
GET 走既有读代理，POST import/preview 走既有只读 POST 代理；导入 body 原样转发，
审批 hash 覆盖的正是 `adopt_unmanaged` 字段。

## 7. 测试

新增：

```text
internal/firewallstate/rules_test.go
internal/agentcore/firewall_rule_meta_test.go
internal/firewallrules/metadata_test.go
internal/firewallrules/import_forward_adopt_test.go
internal/firewallinventory/metadata_status_test.go
```

覆盖要点：

- 元数据：非法 marker 丢弃、重复最后一条、备注截断/去控制字符、
  `created_at` 更新时保持不变、状态变更检测、删除幂等、损坏文件不覆盖；
- 重启：同一目录新建 store 读取到原时间/备注（模拟进程重启），文件 0600；
- 增/删/导入：AddRule 记录、DeleteRule 删除、导入恢复 `created_at/group_id/note`、
  `skip_exists` 也恢复元数据、元数据写失败 = warning 且主机规则保留；
- 状态：normal/unused/docker/unknown 四类、Docker 优先级、icmp=unknown、
  扫描不可用不推断 unused、持久化状态在无扫描时保留、`Scan` 只执行一次 `ss`、
  无 marker 规则不写时间/备注/状态、备注与注释不一致 warning；
- DNAT 导入：iptables 写入 DNAT+FORWARD、nft 写入专用表、firewalld/UFW unsupported、
  FORWARD 配套行不算 invalid、第二条转发失败时回滚第一条、规则写成功后继发失败回滚规则；
- 接管：preview 不写主机、支持行替换后只剩带 marker 一条、出站用 destination、
  第二条接管失败时恢复第一条原生规则、找不到原生规则时零写入、不支持行列出原因。

## 8. 验证结果

```text
go test ./internal/firewallstate ./internal/firewallrules ./internal/firewallinventory \
        ./internal/agentcore ./internal/api -count=1          PASS
go build ./...                                                PASS
make build                                                    PASS (bin/saopanel, bin/saopanel-agent)
go run ./internal/tools/lintarch                              PASS (0 violations，含并行 takeover 改动)
scripts/check-openapi                                         PASS
go test ./... -count=1                                        PASS，除既有
                                                              internal/backup
                                                              TestCreateAndStageRoundTrip
```

`internal/backup TestCreateAndStageRoundTrip`（mode -rw------- vs 0640）在 P13-1/P13-2/
P13-3 证据中已记录，本任务未修改 `internal/backup`。

以上为 2026-12-13 并行任务 `p13-takeover` 收敛（其最终共享文件改动完成后）的复跑结果；
`internal/firewallinventory/policies.go`、`argv.go` 的 takeover 读命令等均在该次复跑范围内。

## 9. 未完成 / 下一批

- 接管仅支持 iptables/ip6tables filter INPUT/OUTPUT；nftables、firewalld、UFW 的未管理
  规则只预览列原因，不迁移。原生 DNAT 规则不接管。
- 无端口限制的 tcp/udp 系统规则不可接管（面板语法要求端口），已在 preview 列出。
- 面板元数据与主机写入不是同一事务：主机成功、文件失败时只 warning，不回滚主机。
- 没有面板 DB 表；`rules.json` 是 agent 自有状态文件，随节点备份/迁移策略由后续批次决定。
- inventory 现在会执行一次本地 `ss` 以得到状态列；如果某些部署不希望读路由触发扫描，
  后续可加“只读不扫描”的显式查询参数。
- 真机 E2E / netns：全部 fake host，没有在真实主机执行任何写命令。
- 前端由另一 agent 接入；本切片没有 UI 改动、没有部署、没有 `git add`/commit。
