# P13-1 防火墙只读清单（前端）

> 2026-12-13。范围：`/security?tab=edge&sub=firewall` 接入只读防火墙清单。
> 不改后端、不部署、不写规则、不启停防火墙。旧 `/api/v1/firewall/inventory`
> 后端契约见 `docs/evidence/P13-inventory-backend.md`。

## 1. 目标与结果

生产节点没有 ufw 时，旧页面只显示“未确认到可写的 ufw 防火墙”，iptables 规则不可见。
现在页面直接请求 agent 只读清单：

```text
GET /api/v1/firewall/inventory     （面板 BFF，v1 envelope）
```

即使 `ufw` 未安装，页面也会渲染 iptables/ip6tables、firewalld、nftables 的真实状态、
默认策略、规则、DNAT 转发和 Docker 发布端口。没有 ufw 只是 UFW 卡片显示“未安装”，
不再是整页的警告或空白。

## 2. 改动文件

```text
web/src/api/security.ts                                  类型 + getFirewallInventory()
web/src/views/security/index.vue                         只挂载只读清单页
web/src/views/security/firewall-format.ts                状态/动作/策略文案与 tone
web/src/views/security/components/SecurityFirewall.vue   页面外壳、状态头、告警、刷新
web/src/views/security/components/FirewallBackendCards.vue
web/src/views/security/components/FirewallDefaults.vue
web/src/views/security/components/FirewallRulesTable.vue
web/src/views/security/components/FirewallForwards.vue
web/src/views/security/components/FirewallDockerPorts.vue
web/scripts/p13-firewall-inventory-ui.test.mjs
docs/evidence/P13-inventory-ui.md
```

未删除 `SecurityFirewallRules.vue` / `SecurityFirewallChange.vue`，但已不再挂载：
P13-1 是只读阶段，P13-2 做规则 CRUD 时再决定复用或替换。对应的
`getFirewallRules/planFirewallRule/scheduleFirewallRule/undoFirewallChange`
API 客户端保留，未在本页调用。

## 3. 页面内容（真实数据）

### 3.1 状态头

- `available=false` → “清单不可用”（error）。
- `conflict=true` → “后端冲突” + “冲突模式”，当前后端显示“待手动指定”。
- `mode=none` 或无 `selected_backend` → “防火墙未启用”。
- 正常 → “<后端> 生效”，“自动识别”徽标，当前后端名称。
- 同时显示主机名、`generated_at`、规则/转发/Docker 发布端口计数。

### 3.2 后端卡片

后端数组按 `ufw → iptables → ip6tables → firewalld → nftables` 排序，五个都渲染：

```text
installed / active / service_enabled / service / persistence / version /
implementation / rule_count / reason
```

`installed` 与 `active` 分开显示，二进制存在不等于生效；`reason`
（如 `binary_missing`、`ruleset_invalid`）翻成一句可读的 detail。

### 3.3 默认策略

渲染后端返回的全部 `defaults[]`：

- iptables/ip6tables 的 `INPUT/OUTPUT/FORWARD`；
- UFW 的 incoming/outgoing/routed；
- firewalld 每个 zone 的 target，并标出默认 zone；
- nftables 的 chain policy。

策略 token 原样显示（ACCEPT/DROP/deny…），颜色只做辅助。

### 3.4 规则表

列：协议、端口、动作、方向、来源、目标、后端/链、备注、管理。
同格副行显示协议族/表、入/出接口、`saopanel:` 标记、Docker/zone 标签。

筛选：

```text
后端（来自实际规则）
协议族（ipv4/ipv6/both）
管理（全部 / 面板管理 / 外部规则）
Docker（全部 / Docker 相关 / 非 Docker）
```

空结果区分“没有规则”和“筛选无匹配”，后者提供“清除筛选”。

### 3.5 转发与 Docker

- 转发表只读：公网端口、协议、目标、来源、后端/链、备注、管理。
- Docker 发布端口表：容器、主机端口、容器端口、协议、已发布/仅暴露、
  与规则重叠、后端给出的 warning；固定提示
  “Docker 发布端口可能不受 INPUT 规则限制”。
- 冲突与 warning 来自 `conflicts[]` / `warnings[]`，原样展示，不合并、不推断。

### 3.6 只读边界

状态头带“只读”标签；页面只有“刷新清单 / 重试”两个按钮。没有启用、停用、保存、切换后端、
添加/删除规则、修改默认策略或操作 Docker 链的控件。页脚明确：

> 本阶段只读，管理功能下一阶段提供：规则编辑、防火墙开关、后端切换与持久化。

## 4. 测试与验证

### 4.1 新增源契约与纯函数测试（11 项）

`web/scripts/p13-firewall-inventory-ui.test.mjs`：

- 逐字段对比 `internal/firewallinventory/types.go` 的 json tag 与
  `src/api/security.ts` 的 interface，包括 `omitempty` ↔ `?`；
- `getFirewallInventory()` 使用 `GET /api/v1/firewall/inventory`，且不复用
  旧 `/api/security/firewall/status`；
- 安全页仍挂载 SSH 管理与基线，防火墙子页只挂载清单页；
- 页面读取 `available/conflict/mode/selected_backend/rules/forwards/docker_ports/
  warnings/conflicts`，不再依赖 baseline 的 `firewall` prop；
- 五个后端卡片、默认策略、规则列与四个筛选、转发只读、Docker 警告、
  移动端列收敛与滚动宽度；
- 页面/规则/转发/Docker 组件不包含写命令或写 API；
- 用 TypeScript 转译 `firewall-format.ts` 后直接执行：四个筛选组合、
  action/direction/family/persistence 文案、`backendDetail`、Docker 主机端口
  与转发目标格式化。

### 4.2 命令与结果

```text
node web/scripts/p13-firewall-inventory-ui.test.mjs
  tests 11  pass 11  fail 0

node --test web/scripts/*.test.mjs
  tests 392  pass 392  fail 0

cd web && pnpm typecheck
  vue-tsc --noEmit  PASS

node web/scripts/lint-web.mjs
  lint-web: 0 violation(s)

cd web && pnpm build
  ✓ built（Vite 生产构建通过）
```

构建会重写 `web/dist/`（仓库有意提交构建产物），本次未 `git add` / `git commit`。

## 5. 真实与缺失

### 5.1 已实现且由真实 DTO 驱动

- 无 ufw 时的 iptables/ip6tables 状态、默认策略、规则、Docker 链标记。
- 五后端 installed/active/enabled/persistence/version/detail。
- 默认策略、规则筛选、DNAT 转发、Docker 发布端口、冲突与 warning。
- 移动端：卡片/默认策略自动换列，表格切窄列并横向滚动。
- 字段级 DTO 同步测试，后端字段变更会让前端测试失败。

### 5.2 本阶段明确没有 / 受限

- **没有逐条规则时间**：`Rule`/`Forward` DTO 没有创建/更新时间字段，
  所以规则表没有“时间”列；页面只显示清单的 `generated_at`。
  不伪造 `—` 时间值。
- **没有写操作**：无规则增删改、无 enable/disable、无持久化 save、
  无后端切换、无 Docker 链操作（P13-2 / P13-3）。
- **旧 ufw 写入口不再挂载**：`SecurityFirewallRules.vue` 与
  `SecurityFirewallChange.vue` 保留但不可达；这是 P13-1 只读范围的取舍，
  P13-2 需要重新接入或替换。
- **没有真实主机 E2E / 截图**：本次只有源码契约、类型检查、lint、全量前端测试
  和构建；真实 ufw/iptables/firewalld/nft 输出由后端单测覆盖，未在本机部署验证。
- **BFF 未部署**：本次按要求不改后端、不部署。部署前访问该页面会显示
  “防火墙清单读取失败”，不会退回 ufw 旧卡；部署后即读取真实清单。
- **`rule.docker` 语义**：后端会把与 Docker 发布端口重叠的主机规则也标记
  `docker=true`，页面的“Docker 相关”筛选因此包含“Docker 链规则”和
  “与发布端口冲突的规则”两类；这是后端既有语义，前端未再拆分。
