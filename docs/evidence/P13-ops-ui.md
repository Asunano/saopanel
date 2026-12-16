# P13-3/P13-4 防火墙运维 UI

> 2026-12-13。范围：`/security?tab=edge&sub=firewall` 的运维 UI，对接
> `docs/evidence/P13-operations.md` 已落地的 Agent/BFF 路由。
> 不改后端、不部署、不执行真实防火墙/sysctl 写命令、不 `git add` / `git commit`。

## 1. 结果

P13-1 清单与 P13-2 规则 CRUD 之上，页面现在接入 P13-3/P13-4 的运维面：

```text
UFW 启用/停用      typed confirm + SSH/面板 guard 提示 + 快照/回滚结果
ping 开关          读取导出快照里的 ICMP 状态；写 sysctl 双栈
持久化状态          GET /persist；last_save + 每个后端保存工具；“立即保存”
端口扫描            ss -lntup / /proc/net；v4/v6、Docker、匹配的受管规则
导出                GET /export；浏览器下载真实 JSON
导入                JSON 本地解析 → POST preview → typed confirm → POST import
同步                POST /sync；marker 只读对账报告
管理后端切换        auto|ufw|iptables|ip6tables；明确不接管系统防火墙
```

没有 capability 或端点不支持时，控件保持禁用并在 title/alert 里给出原因；
页面不会用请求参数伪造一条已生效规则，也不会把 `saved=false` 显示成成功。

## 2. 实际 API 契约

前端按并发落地的真实路由接入：

```text
GET    /api/v1/firewall/inventory            已有，新增 suggested_backend/configured_mode
GET    /api/v1/firewall/capabilities         已有，新增 reads/writes/management_modes/confirms
POST   /api/v1/firewall/enable                {backend,confirm[,guard_ports]}
POST   /api/v1/firewall/disable               {backend,confirm[,guard_ports]}
POST   /api/v1/firewall/ping                  {enabled:boolean}
GET    /api/v1/firewall/persist               last_save + backends[]
POST   /api/v1/firewall/persist               {backend}
POST   /api/v1/firewall/scan                  只读 POST，无审批
GET    /api/v1/firewall/export?include_all=false|true
POST   /api/v1/firewall/import/preview        只读 POST
POST   /api/v1/firewall/import                approval + confirm=IMPORT FIREWALL RULES
POST   /api/v1/firewall/sync                  只读 POST
POST   /api/v1/firewall/backend/switch        {mode}
```

- 浏览器不携带 `X-Approval-Token`；BFF 负责签发。
- `enabled/disabled` 的 typed confirm 从 capabilities 的 `confirms` 读取；没有公布
  短语时控件禁用，不用前端常量兜底。
- `backend/switch` 只写 Agent state；UI 把 `host_changed=false` 显示为
  “主机防火墙未变更”，不会把它说成启用/停用或系统接管。
- `GET /export` 的 `include_all` 是闭合布尔值；导出下载由浏览器对真实响应做 Blob，
  不重新拼规则。
- `POST /import` 的 Go 解码器是严格模式，而 `ImportRequest` 没有
  `schema_version`/`warnings`。因此 UI 的 `importPayload()` 把下载文档投影为
  `ImportRequest` 字段：保留 `format/backend/configured_mode/exported_at/rules/
  forwards/settings`，并添加 typed confirm；`schema_version` 不下发。
  preview 与 apply 都使用这一投影。
- ping 没有专用状态读端点，当前状态取 `GET /export` 的 `settings.ping/ping_ipv6`；
  读不到就是“未知”并禁用开关，不猜。

## 3. 改动文件

```text
web/src/api/security.ts                                      P13-3/4 DTO + 9 个 API 函数
web/src/views/security/firewall-ops.ts                       纯校验/展示/导入投影/路径模型
web/src/views/security/useFirewallOps.ts                     能力门控、开关、ping、状态、扫描、同步、导入
web/src/views/security/useFirewallWrites.ts                  能力错误文案；P13-2 DTO 兼容（native/转发 marker）
web/src/views/security/components/SecurityFirewall.vue        页面外壳；保留清单/规则 CRUD/删除确认
web/src/views/security/components/FirewallOperations.vue      运维层：状态条、工具条、持久化、全部运维弹窗
web/src/views/security/components/FirewallStatusBar.vue       状态、统计、UFW 开关、ping 开关、后端切换入口
web/src/views/security/components/FirewallToolbar.vue         添加/导入/导出/扫描/同步工具条
web/src/views/security/components/FirewallToggleDialog.vue    UFW typed confirm + SSH guard 警告
web/src/views/security/components/FirewallPersistencePanel.vue last_save、后端保存工具、立即保存
web/src/views/security/components/FirewallBackendDialog.vue   管理后端切换（不接管系统防火墙）
web/src/views/security/components/FirewallScanPanel.vue       端口扫描 v4/v6 + 匹配规则 + Docker 提示
web/src/views/security/components/FirewallExportDialog.vue    include_all + 真实 JSON 下载
web/src/views/security/components/FirewallImportDialog.vue    文件解析、preview、冲突/unsupported、typed confirm、apply
web/src/views/security/components/FirewallSyncPanel.vue       marker 只读对账报告
web/scripts/p13-firewall-ops-ui.test.mjs                       P13-3/P13-4 源契约 + 纯函数测试
web/scripts/p13-firewall-inventory-ui.test.mjs                 更新 P13-1 断言（新字段/页面结构）
web/scripts/p13-firewall-write-ui.test.mjs                     更新 P13-2 工具栏断言；DTO 兼容 native
docs/evidence/P13-ops-ui.md
```

`SecurityFirewallRules.vue` / `SecurityFirewallChange.vue` 仍未挂载；旧 ufw
预演/调度入口没有回到页面。

## 4. 页面行为

### 4.1 状态与开关

- 状态条：清单可用/冲突/未启用、模式、可写/只读、当前生效后端、管理选择、
  刷新时间、刷新按钮。
- UFW 开关按 inventory 的 ufw `installed/active` 决定“启用/停用”：
  - 启用：服务端先读 UFW 已配置规则做 SSH/面板 guard，再拍编号快照；
    guard 缺失返回 `firewall_guard_failed`，不执行启用；启用后仍 inactive 会回滚。
  - 停用：只执行 `ufw disable`，现有规则保留但不再生效。
  - 两者都必须是 `UiTypedConfirm`，expected 来自 capabilities；浏览器不发送
    guard_ports，BFF 注入 `[面板端口,22]`。
  - 不支持的 iptables/ip6tables 启用/停用不显示成可用：按钮 disabled，原因写明
    “本版本不修改默认策略”。
- ping：`UiSwitch` + 状态文案（IPv4/IPv6 各自允许/禁止/不可读）。请求体始终是显式
  boolean；`persist.saved=false` 显示 danger 提示“在线生效但未持久化”。
- 管理后端切换：独立弹窗，只列 capabilities 的 `management_modes`；
  明确“不执行启用/停用、flush、默认策略修改或规则迁移”，并显示
  `host_changed=false` 的含义。系统接管没有按钮。

### 4.2 持久化

`FirewallPersistencePanel`：

- `last_save` 显示 backend / attempted / saved / tool / path / at / detail。
- `saved=false` 是 danger，文案“未持久化，重启后可能丢失”。
- `backends[]` 显示每个后端是否有保存工具；`installed=false` 明确“本版本不自动安装”。
- “立即保存”调用 `POST /persist`，只保存当前 `selected_backend`；保存后重新读取
  `GET /persist`。
- 没有记录时显示“面板只记录自己发起的保存”，不暗示系统重启恢复结果。

### 4.3 端口扫描

`FirewallScanPanel` 打开即调用 `POST /scan`：

- 展示 `ss -lntup` 或 `/proc/net` 回退、生成时间、协议/地址族/地址/端口/进程。
- 汇总 IPv4/IPv6/双栈/TCP/UDP/Docker/匹配受管规则数量。
- 匹配规则来自响应中的 `rules[]`，显示 ref/backend/chain/direction/action/marker；
  无匹配时显示“无匹配的受管规则”，不推断为安全。
- Docker 监听明确提示“Docker 发布端口可能绕过 INPUT 规则；面板不接管 DOCKER 链”。
- `available=false` 时不把空列表当成“没有监听”。

### 4.4 导出

`FirewallExportDialog`：

- `include_all` 复选框；关闭时只导出 marker 规则。
- 点击下载才调用 `GET /export`；成功后把真实响应格式化为 Blob，文件名为
  `saopanel-firewall-YYYYMMDD-HHmmss.json`（UTC，取 `exported_at`）。
- 显示规则/受管/未管理/转发数量和 ping 设置；导出失败不产生文件。
- 文案明确：导出不含密钥、环境变量、argv；转发会导出但本版本不支持导入。

### 4.5 导入

`FirewallImportDialog`：

1. 选择 JSON；客户端校验闭合格式 `saopanel-firewall/v1`、`rules` 数组、
   ≤512 KiB、≤256 组 / ≤1024 条（取 capabilities 上限，缺省用后端常量）。
2. 自动调用 `POST /import/preview`；展示 summary（将创建/已存在/无效/未管理/
   不支持）和每个 marker 组的 outcome/reason。
3. 冲突（`skip_exists`）、无效行、无 marker、DNAT 转发都列在表/“跳过/不支持”区，
   不静默丢弃。
4. 只有 preview `valid=true` 且输入 capabilities 公布的
   `IMPORT FIREWALL RULES` 才允许 apply；apply 重新发送完整文档，服务端重新校验。
5. apply 响应中的 `persist.saved=false` 仍是 danger，不显示成功持久化。

### 4.6 同步

`FirewallSyncPanel` 展示：

- 管理后端 / configured mode / 生成时间；
- 每个 marker 的后端、条数、rule_refs、forward_refs；
- `malformed_marker`、`marker_multi_backend` 问题及 detail；
- 后端 warnings（例如显式管理后端之外的 marker 只提示、不删除）。

页面文案明确：sync 是只读对账，不修改/迁移/删除主机规则；没有面板 DB 就不是
DB 同步。

## 5. 测试与验证

```text
cd web
npm run typecheck                                      PASS
npm run lint                                           lint-web: 0 violation(s)
node --test scripts/*.test.mjs                         tests 424 / pass 424 / fail 0
node --test scripts/p13-firewall-ops-ui.test.mjs        tests 15 / pass 15 / fail 0
node --test scripts/p13-firewall-inventory-ui.test.mjs  tests 11 / pass 11 / fail 0
node --test scripts/p13-firewall-write-ui.test.mjs      tests 14 / pass 14 / fail 0
npm run build                                          ✓ built（Vite 生产构建通过）
```

本环境 `go` 不在 PATH，未运行 Go 测试；本任务没有修改后端源码，只做前端契约测试。

新增测试覆盖：

- 9 个 API 路径/方法/body：enable/disable、ping、persist GET、scan、sync、
  export `include_all`、import preview/import、backend switch；浏览器不带审批 token。
- 30 个 P13-3/P13-4 Go DTO（`internal/firewallrules/ops_types.go`、
  `internal/firewallinventory/{types,export,scan,sync}.go`）与 TypeScript 字段/omitempty
  逐字段比对。
- 页面挂载运维层，同时保留 P13-1 状态卡/默认策略/运行时表和 P13-2 规则 CRUD。
- UFW 开关在 installed/active/能力/确认短语缺失时的启用/禁用/原因。
- toggle 失败、回滚、快照、未变化等结果色调和文案不软化。
- ping 状态未知、未持久化、IPv6 跳过/回滚提示。
- `last_save` 空/失败/成功；保存工具不可用。
- `backend.switch` 只管理选择；`host_changed=false` 文案；true 时警告人工核对。
- 导出文件名/summary；导入闭合格式/大小/组数/条数上限；payload 去掉
  `schema_version/warnings` 并保留 `managed=false`。
- preview 无效/无受管/unsupported/未持久化结果。
- 扫描汇总、v4/v6/通配 endpoint、匹配规则文本；sync marker/issue 汇总。
- 源契约没有 `firewall-cmd --add`、`nft add/flush`、`iptables -A/-F/-P`、
  `iptables-restore`、`ufw reset/reload/default`、`sysctl --system`。

## 6. 真实与受限

### 6.1 已真实接入

- `GET capabilities/inventory`，并新增 `suggested_backend/configured_mode` 展示。
- UFW 启用/停用：typed confirm、BFF guard_ports 注入提示、快照/回滚结果展示。
- ping 双栈开关；从导出快照读当前值；`saved=false` 不冒充持久化。
- `GET /persist` 状态与“立即保存”（POST `/persist`）。
- 端口扫描（ss/proc，本地只读）。
- 导出真实 JSON 下载。
- 导入 preview/apply；冲突、无效、无标记、DNAT unsupported 均可见。
- 同步只读对账报告。
- 管理后端 auto|ufw|iptables|ip6tables 选择；明确 `host_changed=false`。

### 6.2 明确没有 / 受限

- **firewalld / nftables 写规则、启用/停用、系统接管**：没有 UI 按钮，也没有 API
  调用；能力固定为不可写。`FirewallBackendCards` 只读展示。
- **系统接管切换/全量迁移**：未实现；切换弹窗只改管理选择，不执行服务启停、
  flush 或迁移。
- **DNAT 导入**：只导出；导入 preview 明确列为 unsupported。
- **默认策略修改**：只读展示，没有修改入口。
- **iptables/ip6tables 全局启用/停用**：后端 422；UI 不提供假开关。
- **规则逐条创建时间/备注 DB/分组**：仍无面板 DB；inventory 没有时间字段，
  页面不造时间列；备注仍从后端 comment 解析。
- **firewalld/nftables 能力**：capabilities 不声明，UI 不猜测。
- **真实主机 E2E / 部署**：本环境没有部署并发后端，没有在真实 UFW/iptables 主机
  点击验证；契约测试与 Go DTO 对齐覆盖。没有执行任何真实防火墙/sysctl 写命令。
- **导出未管理行导入为面板规则**：include_all 仅让未管理行可见/跳过，不转换。
- **PUT 更新规则**（P13-2 遗留）仍不存在，修改仍是删除旧组 + 新增。
- **guard_ports 自定义编辑**：UI 不编辑端口列表，由 BFF 注入面板端口 + 22；页面
  只显示警告。
- **后端未部署新路由**：capabilities 404 或 `reads/writes` 缺失时，对应控件禁用并
  显示原因；这是设计行为，不是静默降级。

## 7. 兼容性修正

并发落地的后端 DTO 已比 P13-2 前端前进，本次同步了只读/写入类型，否则旧测试会
与真实 Go tag 漂移：

- `FirewallInventory` 新增 `suggested_backend?`、`configured_mode`。
- `FirewallInventoryForward` 新增 `marker?`。
- `FirewallRuleWriteResult` / `FirewallForwardWriteResult` 新增 `native?`（omitempty）。
- `FirewallCapabilities` 新增可选 `reads`、`management_modes`、`configured_mode`、
  `management_backend?`、`confirms`、`max_import_groups?`、`max_import_rules?`，
  以及 `writes.enable/disable/ping/import/backend.switch`。
  P13-2 旧部署缺少这些字段时，控件按“未声明”禁用，不猜。

`web/dist/` 由构建重写；本次未 `git add`、未 `git commit`、未部署。
