# P13-2 防火墙规则 CRUD（前端）

> 2026-12-13。范围：`/security?tab=edge&sub=firewall` 的 1Panel 风格规则 CRUD。
> 不改后端、不部署、不 `git add` / `git commit`。
> 后端并发实现见 `internal/firewallrules`、`internal/agentcore/api_firewall_rules.go`；
> 本记录只描述前端落地与真实/禁用边界。

## 1. 结果

P13-1 的只读清单页现在分成两层：

1. **真实清单**：`GET /api/v1/firewall/inventory`，无 ufw 主机也显示
   iptables/ip6tables、firewalld、nftables、默认策略、全部运行时规则、转发与
   Docker 发布端口。
2. **面板管理写面**：`GET /api/v1/firewall/capabilities` 返回 200 且
   `writes.rules/forwards/persist` 为 true 时，才启用添加、删除、修改、转发和
   立即保存。P13-1 部署返回 404，页面显示
   “P13-2 后端未就绪”，所有写按钮保持禁用，不伪造成功。

写成功后统一重新请求 inventory；页面不把请求参数当成已生效规则。

## 2. 实际 API 契约

前端按并发落地的真实契约接入（不是计划占位）：

```text
GET    /api/v1/firewall/capabilities
POST   /api/v1/firewall/rules
DELETE /api/v1/firewall/rules/{id}?confirm={id}
POST   /api/v1/firewall/forwards
DELETE /api/v1/firewall/forwards/{id}?confirm={id}
POST   /api/v1/firewall/persist
```

请求体：

```json
{
  "backend": "iptables",
  "family": "both",
  "direction": "in",
  "action": "allow",
  "protocol": "tcp",
  "ports": "80,443,8000-8010",
  "sources": ["10.0.0.0/8"],
  "note": "web"
}
```

```json
{
  "backend": "iptables",
  "family": "ipv4",
  "protocol": "tcp",
  "public_port": 8080,
  "destination_ip": "10.0.0.5",
  "destination_port": 80,
  "forward_rule": true,
  "note": "web"
}
```

```json
{ "backend": "iptables" }
```

`confirm` 必须同时出现在 path 和 query；浏览器不发送 `X-Approval-Token`，
审批由面板 BFF 服务端签发。实际 DTO 来自 `internal/firewallrules/types.go`：
`AddRuleResult` / `DeleteResult` / `AddForwardResult` / `PersistResponse`，
其中持久化结果嵌套为 `persist: {attempted,saved,tool,path,detail}`，
添加响应的 `rules[]` 项含 `chain`。
DELETE 响应的 `backend` 可能是 `auto`，并另带 `backends[]`；前端不按该字段
切换行为，只看 `deleted` / `persist` / `warnings`。
前端类型与 Go json tag 的字段/omitempty 由测试逐字段比对。

## 3. 改动文件

```text
web/src/api/security.ts                                      写 DTO + 6 个 API 函数
web/src/views/security/firewall-write.ts                     纯校验/展开/marker 模型
web/src/views/security/useFirewallWrites.ts                  能力探针、弹窗、删除、持久化状态
web/src/views/security/components/SecurityFirewall.vue       页面外壳、工具条、状态、挂载
web/src/views/security/components/FirewallManagedRules.vue   面板规则组表 + 修改/删除
web/src/views/security/components/FirewallRuleDialog.vue     添加/修改弹窗、展开预览、typed confirm
web/src/views/security/components/FirewallManagedForwards.vue 面板 DNAT 表 + 添加/删除
web/src/views/security/components/FirewallForwardDialog.vue  DNAT 添加弹窗
web/scripts/p13-firewall-write-ui.test.mjs                    P13-2 源契约 + 纯函数测试
web/scripts/p13-firewall-inventory-ui.test.mjs                调整 P13-1 只读断言为能力门控
docs/evidence/P13-rules-ui.md
```

`SecurityFirewallRules.vue` 与 `SecurityFirewallChange.vue` 仍不在
`security/index.vue` 中挂载；旧 ufw 预演/调度入口没有回到页面。

## 4. 页面行为

### 4.1 状态与工具条

- 状态头：清单可用/冲突/未启用、模式、**可写/只读**、当前后端。
- 后端切换按钮禁用，标题 `P13-4 才提供管理后端切换`；模式只读展示。
- 统计：面板规则组、面板转发、运行时规则、Docker 发布端口。
- 真实可用：`添加端口规则`、`刷新清单`、`立即保存`。
- 显式禁用并给出原因：
  - `导入` / `导出` / `同步规则` → P13-4 未实现；
  - `端口扫描` → P13-3 未实现；
  - `立即保存` → 非 ufw/iptables/ip6tables 或能力未声明 persist；
  - 添加/修改/删除 → 能力接口 404/503 或 `writes.*` 为 false；
  - `地区规则 0 / 未启用` 只显示状态，没有假按钮。

### 4.2 面板规则表

`FirewallManagedRules.vue` 把 inventory 中同 marker 的展开行重新折叠成一组：

- 列：协议/地址族、端口、策略、方向、来源、备注、展开条数、操作。
- 只显示 `managed=true` 且可解析 16 hex marker 的规则；外部规则仍留在下方
  只读运行时表。
- `修改` 打开同一弹窗并预填；`删除` 打开 `UiTypedConfirm`，expected 为规则 ID。
- `修改` 没有 PUT：弹窗明确提示“删除旧规则组 + 新增，非原子”，并要求输入
  规则 ID 后才允许提交。删除成功但新增失败时，提示
  “旧规则已删除，新规则未写入”，不声称旧规则还在。

### 4.3 添加/修改弹窗

字段：后端、协议、端口、来源（多行/逗号）、策略、方向、地址族、备注。

- 端口支持 `80,443,8000-8010`；范围按一个端口项计。
- `icmp` / `all` 强制空端口；`tcp` / `udp` 至少一个端口项。
- 来源留空 = 所选地址族的所有 IP；逐项校验 IPv4/IPv6/CIDR 并与地址族匹配。
- 实时展开预览：`ports × sources × families`，其中显式来源按地址族过滤
  （只有一个 IPv4 来源时不会伪造 IPv6 行）；上限取 capability 的
  `max_expansion`（当前 128）；超过时禁止提交并显示实际数量。
- 警告：出站规则切断管理通道、拒绝规则误伤、Docker 发布端口可能不受
  INPUT 限制、UFW 不支持出站规则（提交前拦截）。
- 备注：trim 后最多 200 字符且最多 200 UTF-8 字节；拒绝 `saopanel:` 前缀、
  引号、反斜杠和控制字符，与后端 `normalizeNote` 一致。

### 4.4 DNAT / 端口转发

`FirewallManagedForwards.vue` + `FirewallForwardDialog.vue`：

- 仅当 capability `writes.forwards=true` 且后端能力含 iptables/ip6tables 时启用。
- inventory 的 `Forward` DTO 没有 marker 字段，前端从后端 comment 解析
  `saopanel:<16 hex>`；解析不出的 managed 行仍展示，但删除禁用并说明原因。
- 添加字段：后端、地址族、协议、公网端口、目标 IP、目标端口、配套 FORWARD
  勾选框、备注；UFW 不在可选项中。
- 校验 iptables↔IPv4 / ip6tables↔IPv6 与目标 IP 地址族匹配；目标必须是
  单个 IP（拒绝 CIDR）；`forward_rule=false` 时提示目标可能被 FORWARD
  默认策略拒绝。
- 响应 `ip_forward=false` 或 `persist.saved=false` 时只发 warning，不显示成功。

### 4.5 持久化

`立即保存` 调用 `POST /api/v1/firewall/persist`，展示嵌套的
`persist: {saved,tool,path,detail}` 与时间：

- `saved=true`：绿色“已持久化”。
- `saved=false`：红色“未持久化” + `writeNotice` 警告；不显示成功。
- 手写按钮只保存当前 inventory `selected_backend`；ufw/iptables/ip6tables 之外禁用。
  双栈规则组由添加/删除响应自带的 persist 结果覆盖，手动保存不跨后端。

## 5. 测试与验证

```text
node --test web/scripts/p13-firewall-write-ui.test.mjs
  tests 14  pass 14  fail 0

node --test web/scripts/p13-firewall-inventory-ui.test.mjs
  tests 11  pass 11  fail 0

node --test web/scripts/*.test.mjs
  tests 406  pass 406  fail 0

cd web && pnpm typecheck
  vue-tsc --noEmit  PASS

node web/scripts/lint-web.mjs
  lint-web: 0 violation(s)

cd web && pnpm build
  ✓ built（Vite 生产构建通过）
```

新增测试覆盖：

- 6 条真实路径、DELETE `confirm` query、浏览器不带 approval token；
- TypeScript 写 DTO 与 `internal/firewallrules/types.go` 的字段/omitempty 对齐；
- UFW 出站、ip6tables 非 IPv6、DNAT CIDR、备注字节/字符/控制字符均在前端拦截；
- 页面挂载新组件且不再挂载旧 ufw 写表单；
- 导入/导出/扫描/同步/切换按钮的禁用原因；
- 弹窗字段、展开预览、128 上限、UFW 出站拦截；
- typed confirm 删除/替换、部分失败文案；
- `persist.saved=false` 不软化；
- 纯函数：端口/范围、来源族校验、展开计数、Docker/出站/拒绝 warning、
  marker/comment 解析、规则组折叠、DNAT 校验。

构建重写了 `web/dist/`；本次未 `git add` / `git commit`。

## 6. 真实与受限

### 6.1 已真实接入

- `GET /api/v1/firewall/capabilities` 能力探测；旧 P13-1 部署 404 时禁用写面。
- 添加/删除 ufw、iptables、ip6tables 规则；多端口/范围/多来源/双栈展开。
- 修改 = 删除旧组 + 新增；删除和替换均有 typed confirm。
- DNAT 添加/删除（iptables/ip6tables）；`ip_forward` 只展示。
- 立即保存与嵌套 persist 结果；`saved=false` 明确显示未持久化。
- 写后重新读取 inventory；备注从后端 comment 回读。

### 6.2 明确没有 / 受限

- **没有** PUT 更新、启用/停用、ping、端口扫描、同步、导入/导出、后端切换、
  默认策略修改、firewalld/nftables 写入；对应按钮禁用。
- **没有** Docker 链写操作；Docker 发布端口只提示“可能无法限制”。
- **没有** 面板 DB 规则表；当前 id/group 就是 marker，备注写在后端 comment。
- **没有** 逐条规则创建时间列；inventory DTO 没有该字段。
- **没有** 真实主机 E2E / 截图 / 部署；本环境未部署并发后端，未在真实
  ufw/iptables 主机点击验证。前端契约测试和真实 Go DTO 对齐已覆盖。
- **没有** 自动修改 `ip_forward`、默认策略或 `DOCKER`/`DOCKER-USER`。
- 手写“立即保存”只覆盖当前 `selected_backend`；双栈组依赖添加/删除响应里的
  persist，不跨后端自动保存。
- 如果 BFF 尚未部署并发写路由，capability 404 会让页面回到只读；这是设计
  行为，不是静默降级。
