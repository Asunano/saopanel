# P13 防火墙 UI：firewalld / nftables 写入与管理后端

> 2026-12-13。范围：`/security?tab=edge&sub=firewall` 接入 P13 已落地的
> firewalld/nftables 规则/转发写入与 `auto|ufw|iptables|ip6tables|firewalld|nftables`
> 管理后端。仅前端；没有改后端、没有部署、没有执行真实防火墙命令、
> 没有 `git add` / `git commit`。

## 1. 结果

P13-2/P13-3/P13-4 的页面保持原有结构，新后端现在在真实能力范围内可选：

```text
规则后端      ufw | iptables | ip6tables | firewalld | nftables（由 capabilities.backends 决定）
规则组合      入站/出站、IPv4/IPv6/双栈、多端口、多来源，按后端能力过滤
firewalld     专用 policy（s<16hex>，target CONTINUE），不碰 zone；DNAT 不支持
nftables      专用 inet saopanel 表；DNAT 支持（nat prerouting + 可选 forward）
DNAT          仅 iptables / ip6tables / nftables；UFW 与 firewalld 不提供
管理后端      auto|ufw|iptables|ip6tables|firewalld|nftables，仅切换写目标
系统接管      未实现，页面不提供按钮、不伪造 host_changed=true
```

没有能力声明时控件禁用并给出原因；不支持的组合在浏览器端就被拦下，不会把
已知会 422 的请求发出去。写成功后仍以重新读取 inventory 为准。

## 2. 能力模型

### 2.1 契约

`GET /api/v1/firewall/capabilities` 的 `backends[]` 与 `management_modes[]`
现在包含 `firewalld`、`nftables`。前端 `FirewallCapabilities` 的字段未变，
`writes` 保持开放映射，可选读取：

```text
rules.<backend>       例如 rules.firewalld / rules.nftables
forwards.<backend>    例如 forwards.nftables / forwards.firewalld
```

这些键目前由 Agent 的 domain feature 列表公布（`rules.firewalld`、
`rules.nftables`、`forwards.nftables`），`/v1/firewall/capabilities` 尚未逐项
下发时，UI 按已实现后端的语义表回退：

| 后端 | 规则 | 出站 | 地址族 | DNAT | 说明 |
|---|---|---|---|---|---|
| ufw | 是 | **否** | v4/v6/both | **否** | 出站与 DNAT 服务端 422 |
| iptables | 是 | 是 | v4/v6/both | 是（IPv4） | DNAT family 必须 ipv4 |
| ip6tables | 是 | 是 | **仅 v6** | 是（IPv6） | DNAT family 必须 ipv6 |
| firewalld | 是 | 是 | v4/v6/both | **否** | 专用 policy |
| nftables | 是 | 是 | v4/v6/both | **是** | 专用 `inet saopanel` 表 |

- 可用性来源是 capabilities：`ruleBackendOptions()` / `forwardBackendOptions()`
  只返回 `backends[]` 中出现的后端。
- 选项集合也来自 capabilities：地址族、方向、策略、协议分别取
  `families / directions / actions / protocols`，再与后端语义取交集。
- 若后端以后在 `writes` 里发布 `rules.<backend>` / `forwards.<backend>`，
  该布尔值优先于语义表；没有该键时按上表回退，不猜测支持。
- 未识别的后端名不出现在选项里，预览也会拒绝并说明“面板不认识此后端的能力语义”。

### 2.2 为什么需要本地语义表

`/v1/firewall/capabilities` 的固定字段只有后端列表、选项集合与全局 `writes.rules/
forwards`，没有“每个后端是否支持出站/DNAT”的布尔字段。为避免把 firewalld DNAT
写进选项再让服务端 422，前端保留上表的已知事实，并以 capabilities 的
`backends[]` 作为是否展示的门控。上表逐项对应
`docs/evidence/P13-firewalld-nft.md` 与 `internal/firewallrules/{validate,forward}.go`，
不是猜测；新增后端或能力键时以 capabilities 为准。

## 3. 规则对话框

`web/src/views/security/components/FirewallRuleDialog.vue`：

- `后端` 下拉来自 `ruleBackendSelectOptions(capabilities)`，不写死三个后端。
- 选择 firewalld/nftables 时可提交：
  - 入站/出站（`directions` 含 `out`，且该后端 `outbound=true`）；
  - IPv4 / IPv6 / 双栈（`families` 与该后端地址族取交集）；
  - 多端口、范围、多来源（沿用 P13-2 的展开预览与 128 条上限）。
- 选择 UFW 时“出站”选项被移除；即使绕过 UI，预览仍以
  `UFW 后端不支持出站规则` 拦截，不会发请求。
- 选择 ip6tables 时地址族收窄到 IPv6；firewalld/nftables 不被额外收窄。
- 后端能力/组合不满足时按钮禁用，并在弹窗里显示原因。
- 端口输入允许换行/逗号/分号，但提交前由 `ruleRequest()` 归一化为后端唯一接受的
  逗号列表（`80,443,8000-8010`）；来源仍按数组发送。
- 提交体就是 `POST /v1/firewall/rules` 的闭合形状，firewalld/nftables 仅 `backend`
  不同：

```json
{
  "backend": "firewalld",
  "family": "both",
  "direction": "out",
  "action": "deny",
  "protocol": "tcp",
  "ports": "80,443,8000-8010",
  "sources": ["10.0.0.0/8", "2001:db8::/32"],
  "note": "edge"
}
```

### 3.1 后端警告（弹窗内固定展示）

- firewalld：专用 policy（`s<16 hex>`、target `CONTINUE`、priority `-1`），
  不修改任何 zone 的默认策略，也不写 `--direct`；**DNAT 不支持**，服务端返回
  `firewall_backend_unsupported`。
- nftables：专用 `inet saopanel` 表（input/output/forward/prerouting，policy
  `accept`），不读取、不 flush 其他表；持久化片段写
  `/etc/nftables.d/99-saopanel.nft`，`/etc/nftables.conf` 未 include 该目录时
  `saved=false`，重启后可能丢失。
- UFW：不支持出站与 DNAT；出站改选 iptables/firewalld/nftables。
- 动态警告保留：出站可能切断面板/SSH/DNS、拒绝规则、Docker 端口重叠、
  `persist.saved=false` 不显示为成功。

## 4. DNAT 对话框

`FirewallForwardDialog.vue`：

- 后端选项来自 `forwardBackendOptions(capabilities)`：iptables、ip6tables、
  nftables；firewalld 与 UFW 不出现。
- 地址族按后端收窄：iptables 仅 IPv4、ip6tables 仅 IPv6、nftables 为
  IPv4/IPv6（DNAT 不接受 `both`）。
- nftables 预览额外说明：DNAT 写 `inet saopanel` 的 `nat prerouting` 与可选
  `forward` 链，需要内核 >= 5.2 的 inet NAT；不支持时服务端返回
  `firewall_apply_failed`；`forward accept` 只在本表生效，其他表的 FORWARD
  DROP 仍可能拦截。
- `POST /v1/firewall/forwards` 体与 iptables 相同，只换 `backend`：

```json
{
  "backend": "nftables",
  "family": "ipv4",
  "protocol": "tcp",
  "public_port": 8080,
  "destination_ip": "10.0.0.5",
  "destination_port": 80,
  "forward_rule": true,
  "note": ""
}
```

- firewalld/UFW 预览直接返回“不支持 DNAT”，不发请求；`ip_forward` 仍只读展示。

## 5. 管理后端切换

`FirewallBackendDialog.vue` + `firewall-ops.ts`：

- `management_modes` 过滤到已知集合
  `auto|ufw|iptables|ip6tables|firewalld|nftables`，选项完全来自 capabilities；
  旧部署只公布四个模式时不会凭空出现新后端。
- 弹窗固定写明“仅切换管理目标；系统接管未实现”，并列出不会发生的事：不启用/
  停用、不 flush、不改默认策略、不迁移规则。
- 选中 firewalld/nftables 时追加模式限制：
  - firewalld：只把写目标改为 `firewall-cmd` 专用 policy，不启动/reload 服务；
    主机缺少 `firewall-cmd` 时写入返回不支持。
  - nftables：只把写目标改为 `inet saopanel` 表，不加载规则集、不 flush/迁移；
    主机缺少 `nft` 时写入返回不支持。
- `POST /v1/firewall/backend/switch` 只写 Agent state；响应 `host_changed=false`
  显示为“主机防火墙未变更”。若后端真的返回 `host_changed=true`，UI 仍是警告
  并要求人工核对，不显示为系统接管成功，也没有系统接管按钮。

## 6. 清单卡片与默认策略

`FirewallBackendCards.vue` / `FirewallDefaults.vue` / `FirewallRulesTable.vue` 沿用
P13-1 的通用实现：五张后端卡（含 firewalld/nftables）、默认策略行、运行时规则与
转发表都只按 inventory 字段渲染，没有按三个后端写死的过滤。本次未改这些组件。

## 7. 改动文件

```text
web/src/api/security.ts                                     后端联合类型、capabilities 开放 writes 映射、DNAT nftables
web/src/views/security/firewall-write.ts                     能力模型、后端语义/限制、选项构造、规则/DNAT 校验与请求体
web/src/views/security/firewall-ops.ts                       管理模式增加到六个、firewalld/nftables 标签与模式限制
web/src/views/security/useFirewallWrites.ts                  规则/转发/持久化能力门控改为按 capabilities
web/src/views/security/components/FirewallRuleDialog.vue     能力驱动选项、firewalld/nftables 警告、ruleRequest
web/src/views/security/components/FirewallForwardDialog.vue  nftables DNAT、后端/地址族收窄、警告
web/src/views/security/components/FirewallBackendDialog.vue  六模式切换、模式限制、系统接管未实现
web/src/views/security/components/FirewallManagedForwards.vue DNAT 不可用原因更新
web/scripts/p13-backend-ui.test.mjs                          新增 7 个契约/纯函数测试
docs/evidence/P13-backend-ui.md                              本文件
web/dist/                                                    由 npm run build 重写
```

## 8. 测试与验证

```text
cd web
npm run typecheck                                      PASS
npm run lint                                           lint-web: 0 violation(s)
node --test scripts/*.test.mjs                         tests 431 / pass 431 / fail 0
node --test scripts/p13-backend-ui.test.mjs            tests 7 / pass 7 / fail 0
npm run build                                          ✓ built
```

新增测试覆盖：

- API 类型/Dialog 源契约：firewalld/nftables 联合类型、开放 `writes` 映射、
  对话框使用能力构造器、`ruleRequest` / `forwardRequest`、模式限制文案。
- 能力模型：UFW 出站/DNAT false、firewalld DNAT false、nftables forwards true；
  capabilities 未声明后端时不出选项；`writes["forwards.firewalld"]` 等
  开放键可覆盖默认语义。
- 能力门控：后端缺失、方向、地址族、协议、策略、`writes.rules=false` 均在
  预览/请求前拦截。
- firewalld/nftables 规则 payload：多端口、多来源、双栈、出站；端口换行输入
  归一化为逗号列表；ICMP 清空端口。
- DNAT：nftables v4/v6 合法、payload 精确、firewalld/UFW 拒绝、能力缺失/
  `writes.forwards=false` 拒绝。
- 管理后端：六模式选项、未知模式过滤、firewalld/nftables 标签与模式限制、
  `host_changed=false` 与 `true` 的诚实文案。
- 源契约：UI 文件没有 `firewall-cmd --add/--reload/--permanent`、`nft add/flush/
  delete`、`iptables -A/-F/-P`、`iptables-restore`、`ufw reset/reload/default`
  等主机命令，也没有“接管成功”文案。

既有 P13-1/P13-2/P13-3/P13-4 前端测试全部保持通过；本次未修改这些测试。

## 9. 真实与受限

已真实接入：

- `GET /v1/firewall/capabilities` 的 `backends` / `management_modes` / 选项集合；
- 五后端的规则写入、DNAT 后端选择、持久化保存目标；
- firewalld/nftables 的能力限制、错误与 `persist.saved=false` 文案；
- 管理后端切换（只改 Agent state）。

明确未做 / 受限：

- 后端源码、路由、审批、审计未改；
- 没有部署，没有在真实 firewalld/nftables 主机点击验证；本环境没有
  `firewall-cmd`/`nft`/真实 Agent，只能依赖契约与 fake-host 后端的 DTO；
- 系统接管、默认策略修改、`firewall-cmd --reload`、nft flush/迁移没有 UI；
- `/v1/firewall/capabilities` 当前不下发逐后端出站/DNAT 布尔值，前端用
  capabilities 后端列表 + 证据语义表组合；后端若增加 `rules.<backend>` /
  `forwards.<backend>` 键会被优先采用（没有伪造这些键）；
- 导入仍不支持 DNAT 行；firewalld/nftables 规则导出可读、导入按后端校验，
  本切片没有做跨后端转换；
- `web/dist/` 由构建重写；没有 `git add`、`git commit`、没有部署。
