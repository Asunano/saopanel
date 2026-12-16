# P13 防火墙前端：系统接管、元数据/状态、DNAT 与接管导入

> 2026-12-13。范围：后端已落地 P13 系统接管、规则元数据/状态、DNAT 转发导入与
> `adopt_unmanaged` 接管之后，补齐 `/web` 的 API 类型/调用、规则表、系统接管页签、
> 导入预览/应用。**没有后端改动、没有部署、没有真实主机防火墙命令、没有 `git add`/commit。**

## 1. 结论

| 能力 | 状态 | 位置 |
|---|---|---|
| 接管 API 类型与调用（preview/apply） | 完成 | `web/src/api/security.ts` |
| capabilities 接管字段/确认短语/目标清单 | 完成 | `FirewallCapabilities.reads['takeover.preview']`、`writes.takeover`、`confirms.takeover`、`takeover_targets` |
| inventory 规则元数据/状态字段 | 完成 | `FirewallInventoryRule.{note,group_id,created_at,updated_at,status,status_at}`、`FirewallInventoryForward.{note,group_id,created_at,updated_at}`、`FirewallInventory.scan` |
| 导入 preview/apply 的 `adopt_unmanaged`、DNAT forwards、adoptions | 完成 | `FirewallImportRequest`、`FirewallImportPreviewResult.adoptions`、`FirewallImportGroupPreview.kind/created_at` |
| 规则表状态列/时间列（仅显示真实值） | 完成 | `FirewallRulesTable.vue` + `firewall-format.ts` |
| 规则按 marker 分组 | 完成 | `groupRulesByMarker` |
| 管理后端切换 / 系统接管 分页签 | 完成 | `FirewallBackendDialog.vue` + `FirewallBackendSwitchTab.vue` + `FirewallTakeoverPanel.vue` |
| 接管预览（当前/冲突/快照/marker 迁移/include_all/unsupported/guard/blockers） | 完成 | `FirewallTakeoverPreviewView.vue` |
| 接管应用（精确 typed confirm、破坏性提示、结果展示、刷新清单） | 完成 | `FirewallTakeoverPanel.vue`、`useFirewallOps.takeoverApplied` |
| 导入 DNAT + adopt_unmanaged + 元数据展示 | 完成 | `FirewallImportDialog.vue` + `FirewallImportPreview.vue` |
| firewalld/nft/UFW/iptables 既有接线 | 保持 | 未改动写入模型与既有对话框语义 |

## 2. API 类型与调用

### 2.1 接管

新增 `FirewallTakeoverRequest / Current / Snapshot / Group / Forward / Summary /
Guard / Preview / Step / Rollback / Result`，字段与 `internal/firewallrules/takeover_types.go`
逐一对应（含 `omitempty` → `?` 的可选性），由 `web/scripts/p13-final-ui.test.mjs` 的
DTO 对照测试读取 Go 结构体验证。

```ts
previewFirewallTakeover(input) // POST /api/v1/firewall/takeover/preview，WRITE_TIMEOUT_MS
takeOverFirewall(input)        // POST /api/v1/firewall/takeover，WRITE_TIMEOUT_MS
```

- 请求体由 `firewall-takeover.ts` 生成，闭合字段：`target`（必填）、`confirm`、`include_all`、`guard_ports`。
- **preview 不发 `confirm`**（路由忽略），**任何请求都不发 `guard_ports`**：BFF 注入
  `[面板端口, 22]` 并纳入审批 hash，浏览器不猜端口。
- 浏览器不发 `X-Approval-Token`；测试对 `security.ts` 断言不得出现该 token。
- 目标来自 `capabilities.takeover_targets`，只保留闭合五值；未公布即为空，绝不推断。

capabilities 新增读取/写入/确认模板：

```json
{
  "reads": {"takeover.preview": true},
  "writes": {"takeover": true},
  "confirms": {"takeover": "TAKE OVER <target>"},
  "takeover_targets": ["ufw","iptables","ip6tables","firewalld","nftables"]
}
```

### 2.2 inventory 元数据

规则新增可选 `note/group_id/created_at/updated_at/status/status_at`，转发新增
`note/group_id/created_at/updated_at`，`Inventory` 新增可选 `scan`。所有字段保持
`omitempty` 语义（TS 可选），无标记规则不带这些值。

### 2.3 导入

- `FirewallImportRequest.adopt_unmanaged?`。
- `FirewallImportGroupPreview` 新增 `kind?/group_id?/created_at?/destination_ip?/destination_port?`。
- `FirewallImportSummary` 新增 `forwards?/forwards_out?/adopt?/adopted?/companion?`。
- 新增 `FirewallImportAdoption` 与 `FirewallImportPreviewResult.adoptions`。
- `ExportRule/ExportForward/ImportRule/ImportForward` 补齐后端已发布的元数据字段
  （`group_id/created_at/updated_at/status/note/forward_rule`），否则严格解码会丢字段。

`firewall-ops.importPayload(doc, confirm, includeUnmanaged, adoptUnmanaged)` 增加第 4 参：
只有勾选 `adopt_unmanaged` 才发送该字段（测试断言默认请求不含它）。

## 3. 规则表

- 新增 **标记组** 列：同一 `saopanel:<16 hex>` 的规则相邻排列，组首显示完整标记与
  「组内 N 条」，后续行显示「↳ 同组」；无标记规则显示「外部规则」。
- 新增 **状态** 列：`normal→正常(success)`、`unused→未使用(warning)`、
  `docker→Docker(warning)`、`unknown→未知(neutral)`；未返回状态时显示 `—`；
  未知值原样显示并标 neutral；有 `status_at` 时附「观测于 …」。
- 新增 **时间** 列：只渲染 `created_at/updated_at` 中实际存在的值（「创建 …」/「更新 …」），
  两者都缺失时显示 `—`。**不存在“当前时间”回退**：`ruleTimeRows({})` 返回空数组，
  `ruleTimeText({})` 返回空串。
- 分组与筛选正交：先 `filterRules`，再 `groupRulesByMarker`；不重写 ref/marker，只改显示顺序。
- `firewall-format.ts` 新增 `ruleStatusView / ruleTimeRows / ruleTimeText / ruleStatusAtText /
  groupRulesByMarker`，全部是纯函数，测试直接执行。

## 4. 系统接管 UI

`FirewallBackendDialog` 现在是两个独立页签（保留同一个入口，但操作与结果文案不共用）：

- **管理后端切换**：原 `FirewallBackendSwitchTab.vue`，只写面板 `mode`，响应
  `host_changed=false`；文案“仅切换管理目标；不接管系统防火墙”。
- **系统接管**：`FirewallTakeoverPanel.vue`，目标必须显式选择，包含：

预览（只读 POST，不写主机）：

- 当前检测（模式/当前生效后端/活跃后端/管理选择）、冲突列表（`current.conflicts` +
  `conflicts`）、目标是否已活跃、持久化方式；
- 快照：逐个后端 kind/字节/是否可读 + 总大小；预览不写文件（文案明示）；
- marker 迁移：组数、展开规则数、`migrate/skip_exists/unsupported/invalid/unmanaged/
  forwards_unsupported` 计数 chips，逐组表格（结果/标记/规则/展开/原因）；
- `include_all` 复选框（只复制未标记规则，不删除/不改写源规则）；
- unsupported：分组表中 `unsupported/invalid` 行原样带原因；DNAT `forwards[]` 逐条列
  “本版本不迁移”原因；
- guard：保留端口、是否满足、缺失端口与依据（`guard.source`）；
- blockers：`target_required`、`guard_failed`、`target_unavailable: …` 映射为中文并保留原文。

应用：

- typed confirm 由 `confirms.takeover` 模板替换 `<target>` 得到，例如 `TAKE OVER iptables`；
  输入必须 **精确匹配**（仅 trim），大小写或目标不符都禁用。
- 破坏性提示在目标选择前就展示（快照→迁移→持久化→启用→停用源→验证→失败回滚）。
- 结果展示：`changed`、`previous_mode→mode`、新建标记组、跳过数、快照大小、持久化结果、
  逐步 `steps[]`（ok/失败）、`rollback`（attempted/ok/partial/detail）与 warnings。
- 成功/失败/部分回滚/未持久化分别以 success/neutral/danger 呈现；`TakeoverResult` 没有
  host-changed 布尔字段，UI 不渲染也不编造。
- 应用成功后清空 preview 与 typed（第二次接管必须重新预览），并通过
  `useFirewallOps.takeoverApplied` 立即 `reload()` 重读 inventory + capabilities。
- 打开页签不自动预览、不自动应用：`FirewallTakeoverPanel` 无 `onMounted`、无 immediate watcher，
  切换目标或 `include_all` 会清空旧 preview（防止拿旧计划直接应用）。

## 5. 导入 UI

`FirewallImportDialog` + `FirewallImportPreview`：

- `adopt_unmanaged` 复选框；切换该选项会清空旧 preview，必须重新预览（审批 hash 覆盖该字段）。
- 预览分区：面板标记规则组、DNAT 转发组（`kind==='forward'`，显示
  `tcp/8080 → 10.0.0.5:80` 与结果）、可接管列表（`adoptions[]`）、跳过/不支持
  （含“不能接管：…”原因）。
- 元数据展示：`note`、`created_at` 仅在文档携带时显示（`importGroupMeta` 返回空数组表示无）。
- 应用仍使用能力公布的 `IMPORT FIREWALL RULES` typed confirm；apply 结果把
  `adopted/forwards` 计入文案与提示（未持久化仍是 danger）。
- 既有导入上限（512 KiB / 256 组 / 1024 条）与客户端闭合解析保持。

## 6. 测试

新增 `web/scripts/p13-final-ui.test.mjs`（16 个用例）：

- Go ↔ TS DTO 对照：全部接管结构体 + `AdoptPreview` + `ImportGroupPreview` + inventory 元数据字段；
- API 路径/方法/`adopt_unmanaged`/无 `X-Approval-Token`；
- 接管 payload：preview 不含 `confirm`/`guard_ports`，apply 的 `confirm === "TAKE OVER <target>"`，
  `include_all` 仅在勾选时发送，非法目标被归一为 `''`；
- typed confirm：精确匹配、大小写/错目标拒绝、空模板不提交、精确短语构建只接受自身目标、
  capabilities 缺 read/write/模板/targets 时分别给出禁用原因；
- 预览视图：当前后端/冲突/快照总字节/guard/unsupported 组/DNAT 未迁移/chips/`canApply`，
  `guard_failed` 与 `target_unavailable` 文案；
- 应用门禁：无 preview、未输短语、错短语、preview 未通过都阻止；正确短语放行；
- 结果文案：success / 未变更 neutral / 部分回滚 danger / 未持久化 danger，且无伪造字段；
- 元数据渲染：四类状态映射、未知状态原样、缺失状态/时间返回 null/空、时间只来自真实字段、
  marker 分组顺序与位置；
- 导入：`adopt_unmanaged` 投影、DNAT/forward_rule 投影、adoptions 行文本、forward 分组标签、
  note/created 元数据、计数 chips、apply 文案含接管/转发；
- 源级约束：规则表分组/状态/时间列，后端对话框两个页签，接管 tab 打开不自动运行，
  接管应用刷新 inventory，导入对话框含 adopt/DNAT 且无审批 token。

同时更新了 3 个既有 P13 UI 契约测试中已被后端落地改变的断言（**基线本就失败**）：

- `p13-firewall-inventory-ui.test.mjs`：原“DTO 没有时间字段、表格不得有 `title: '时间'`”
  改为断言新增状态/时间列与纯函数；表格 `minWidth` 由 520/1220 改为 620/1540。
- `p13-firewall-ops-ui.test.mjs`：`switchFirewallBackend`/`host_changed=false`/“不接管系统防火墙”
  改读新的 `FirewallBackendSwitchTab.vue`；后端对话框断言改为两个页签；导入断言改读
  `FirewallImportPreview.vue` 与 `importPayload(..., adoptUnmanaged)`。
- `p13-backend-ui.test.mjs`：同样的分页签拆分；删除“系统接管未实现”陈旧文案断言。

基线（改动前）全量：`tests 434 / pass 432 / fail 2`，两处失败都是后端已落地的
DTO 字段（inventory 元数据、import/export 元数据）尚未进入 TS 类型。改动后全绿。

## 7. 验证结果（2026-12-13，本工作区）

```text
cd web && pnpm -s typecheck          PASS (vue-tsc --noEmit)
node scripts/lint-web.mjs            PASS (0 violations)
node --test scripts/*.test.mjs       PASS (tests 450 / pass 450 / fail 0)
pnpm -s build                        PASS (vite build, ~14.6s)
```

`web/dist` 由 `vite build` 重写（与既有 P13 UI 证据一致）；没有 `git add`、没有 commit、
没有部署、没有执行任何真实主机防火墙命令。

## 8. 真实 vs 剩余

真实：

- 接管 preview/apply 的完整请求/响应链、typed confirm 模板与精确校验、页签隔离、
  破坏性提示、结果/回滚/持久化如实呈现、应用后刷新清单。
- 规则表的真实元数据状态/时间列与 marker 分组；缺失值显示 `—`，不补时间。
- 导入的 DNAT 转发组、`adopt_unmanaged` 可接管列表、跳过原因、note/created 元数据、
  未持久化 danger 呈现。
- 全部为纯函数/源契约测试，无 mock 成功路径。

剩余/边界（沿用后端证据，未在前端伪装）：

- 无真实主机 E2E：没有在真实 UFW/iptables/firewalld/nftables 上点过接管；全部为 fake host
  的后端测试 + 前端纯函数测试。
- 接管不迁移 DNAT 转发（`forwards[]` 只列原因）；`include_all` 只复制无标记规则，不删除源规则。
- 接管目标固定五个、必须显式选择；iptables 无守护进程，“停用 iptables”不可表达；
  UFW 未启用时预配置规则回滚可能 partial；firewalld runtime-only 规则不可恢复；
  nftables guard 为 `/etc/nftables.conf` 文本级 fail-closed 估算。
- 未管理规则只能接管 iptables/ip6tables filter INPUT/OUTPUT；nftables/firewalld/UFW 的
  未管理规则仅预览原因；原生 DNAT 不接管。
- 无面板 DB：`rules.json` 仍是 agent 自有状态文件；元数据与主机写入非同一事务，
  主机成功/文件失败只以 warning 呈现。
- 规则表的“时间”只有 `created_at/updated_at`；没有 `updated_at` 时不显示，也不派生。
