# P13：1Panel 级防火墙与 SSH 管理计划

> 状态：仅计划，未改代码。
> 参考：用户提供的 1Panel 系统防火墙/修改端口规则截图。
> 目标：在当前 saopanel 上实现同等级的系统防火墙管理，支持 UFW 与 iptables，
> 并保留可回滚、可审计、SSH 防锁死的安全边界。

## 1. 当前实际实现（调研结论）

### 1.1 前端

- `/security?tab=edge&sub=firewall` 当前是只读状态卡：
  - `SecurityFirewall.vue`：显示 ufw/firewalld/nftables/iptables 是否安装/启用/active
  - `SecurityFirewallRules.vue`：一个极简“预演 + 60 秒调度”表单
- 没有：
  - 防火墙开关
  - ping 开关
  - 规则统计卡
  - 端口/IP/转发/地区分栏
  - 带协议/端口/状态/策略/方向/来源/备注/时间的规则表
  - 添加多个端口、端口范围、多个来源
  - 导入/导出、端口扫描、同步规则
  - 修改/删除现有规则
  - Docker 端口提示
- SSH 管理已有独立页面，但防火墙仍走旧的 `sec.firewall` 写入。

### 1.2 后端

- 可写后端只有 **ufw**：
  - `internal/firewall/backend.go` 只执行 `ufw status/status numbered/allow/deny/delete`
  - `internal/firewall/apply.go` 只拼 `ufw` argv
- iptables/firewalld/nft 只做文件检测（`internal/modules/security/firewall.go`），没有写操作
- 规则模型只有：
  - 单端口
  - tcp/udp
  - allow/deny
  - 单一 source
  - ufw 注释 `saopanel:<id>`
  - 没有 direction、备注、创建时间、状态、范围、IPv6 列、Docker 标记
- 规则写入是“预演 + 60 秒后调度”，不是 1Panel 式即时表操作
- 生产 `23.94.128.9`：
  - 无 ufw
  - iptables 有 Docker 链
  - 无 nft
  - 当前只能查看检测结果，不能管理

## 2. 目标功能（1Panel 对齐）

页面：`系统防火墙` / `SSH 管理`

### 2.1 顶部

- 防火墙开关
- ping 开关
- 当前生效后端：UFW / iptables / 未启用 / 冲突
- 后端切换入口

### 2.2 统计

```text
端口规则：N
IP 规则：N
端口转发：N
地区规则：N
```

第一阶段只做端口/IP 规则；转发/地区可后续。

### 2.3 工具条

- 添加端口规则
- 导入规则
- 导出规则
- 端口扫描
- 同步规则
- 搜索端口/来源

### 2.4 规则表

列：

```text
协议
端口
状态（正常 / 未使用 / 容器端口 / 未知）
策略（放行 / 拒绝）
方向（入站 / 出站）
来源（所有 IP / CIDR / IP 列表）
备注
时间
操作（检测 / 修改 / 删除）
```

### 2.5 添加/修改弹窗

字段：

```text
协议       TCP / UDP / TCP+UDP / ICMP / 全部
端口       支持 80,443 / 8000-8010 / 混合
来源       所有 IP / 单 IP / CIDR / 多个来源
策略       放行 / 拒绝
方向       入站 / 出站
备注       可空
```

规则：

- 多端口/范围在服务端展开为受管规则组
- 多来源同样展开
- 支持 IPv4/IPv6 分开显示
- 备注 max 200，存入面板 DB；后端注释只存 marker
- 修改 = 删除旧规则 + 新增新规则，必须原子/可回滚
- 默认仅 `INPUT`/入站；出站需显式选择并风险提示
- Docker 容器端口显示“Docker 发布端口，防火墙可能无法限制”，不声称能管理

## 3. 后端抽象

```go
type Backend interface {
    Status(ctx) (Status, error)
    List(ctx) ([]Rule, error)
    Add(ctx, Rule) (Ref, error)
    Delete(ctx, Ref) error
    Enable(ctx) error
    Disable(ctx) error
    Ping(ctx, enable bool) error
    Save(ctx) error
    Snapshot(ctx) (Snapshot, error)
    Restore(ctx, Snapshot) error
}
```

实现：

```text
internal/firewall/ufw_backend.go
internal/firewall/iptables_backend.go
internal/firewall/manager.go       // 统一入口
internal/firewall/backend_policy.go // auto/ufw/iptables
```

### 3.1 UFW

- `ufw status numbered` 读取
- `ufw allow/deny [proto] [port] [from source]`
- 删除按编号 + marker 校验
- 启用：`ufw --force enable`（typed confirm）
- 停用：`ufw disable`（typed confirm）
- ping：`ufw allow/deny proto icmp` 不应作为 ping 开关；ping 用 sysctl
- 持久化由 UFW 自身 `ufw.conf`

### 3.2 iptables

- 只管理 `INPUT` / `OUTPUT`，不碰 `DOCKER`/`DOCKER-USER`/`nat`
- 规则 marker：

```text
-m comment --comment saopanel:<id>
```

- 添加：`iptables -I INPUT 1 ...`
- 删除：`iptables -S INPUT` 找唯一 marker，`-D` 删除；不用编号
- IPv6：`ip6tables` 独立 backend/规则集
- 持久化：
  - `netfilter-persistent save`
  - 或 `iptables-save > /etc/iptables/rules.v4`
  - 无工具时标 “重启后可能丢失”，不自动安装
- 启用/停用：
  - “启用”不能简单 `-P INPUT DROP`，需要先确保 SSH/管理端口放行
  - 默认策略切换必须 typed confirm + SSH guard + 快照
  - 第一阶段可只做规则管理，不做 iptables 全局启用/停用

### 3.3 双后端策略

```text
auto | ufw | iptables
```

auto：

1. UFW installed && enabled/active → ufw 生效，iptables 只读
2. UFW 未启用 && iptables 有持久化/规则 → iptables 生效
3. 两者都活跃 → 冲突；不自动选
4. 两者都不活跃 → 只读；启用需确认

切换：

- UFW → iptables：
  - 快照 `ufw status numbered` + `iptables-save`
  - 只迁移 `saopanel:` 标记规则
  - typed confirm + SSH guard
  - `ufw disable` → 写 iptables → save → 探活
  - 失败恢复快照并重新 enable ufw
- iptables → UFW：
  - 快照 iptables
  - 只导入 marker 规则
  - 写 ufw → `ufw enable` → 探活
  - 失败 `ufw disable` + `iptables-restore`
- 不自动 flush，不删除 Docker 链，不在未知 SSH 端口时切换。

## 4. 规则数据模型

面板/节点 DB 表建议：

```sql
CREATE TABLE firewall_rules (
  id            TEXT PRIMARY KEY,       -- 16 hex
  node_id       TEXT NOT NULL,
  backend       TEXT NOT NULL,          -- ufw|iptables|ip6tables
  direction     TEXT NOT NULL,          -- in|out
  action        TEXT NOT NULL,          -- allow|deny
  protocol      TEXT NOT NULL,          -- tcp|udp|icmp|all
  ports         TEXT NOT NULL,          -- "80,443,8000-8010"
  sources_json  TEXT NOT NULL,
  note          TEXT NOT NULL DEFAULT '',
  enabled       INTEGER NOT NULL DEFAULT 1,
  created_at    INTEGER NOT NULL,
  updated_at    INTEGER NOT NULL,
  ref_json      TEXT NOT NULL,          -- ufw number / iptables spec
  status        TEXT NOT NULL DEFAULT 'unknown',
  group_id      TEXT NOT NULL DEFAULT '',
  raw_json      TEXT NOT NULL DEFAULT ''
);
```

- `group_id` 用于一次添加展开多个端口/来源后统一编辑/删除。
- 备注/时间/状态在面板 DB；系统侧只保留 marker。
- 同步规则时以 marker 为锚点，更新 number/spec；无 marker 规则只读显示。
- 删除面板行前先删后端规则；失败不删 DB 行。

## 5. 状态与检测

规则状态：

```text
normal  -> 端口正在监听，规则匹配
unused  -> 端口未监听
docker  -> 端口由 Docker 发布，UFW/iptables INPUT 可能管不住
unknown -> 无法检测
```

检测：

- `ss -lntup` / `/proc/net/tcp` 只读；不扫描外网
- Docker 端口：解析 `docker ps`/`docker port` 或容器 label
- 地区规则需要 GeoIP 数据库，第一阶段不做
- 端口转发需要 DNAT/防火墙转发，第一阶段只读展示

## 6. API

Agent：

```text
GET  /v1/firewall/status
GET  /v1/firewall/rules
POST /v1/firewall/rules
PUT  /v1/firewall/rules/{id}
DELETE /v1/firewall/rules/{id}
POST /v1/firewall/rules/{id}/move
POST /v1/firewall/enable
POST /v1/firewall/disable
POST /v1/firewall/ping
POST /v1/firewall/scan
POST /v1/firewall/sync
POST /v1/firewall/backend/switch
GET  /v1/firewall/export
POST /v1/firewall/import
```

Panel BFF 对应 `/api/v1/firewall/...`；admin + firewall module，写操作 approval + audit。

请求示例：

```json
{
  "protocol": "tcp",
  "ports": "80,443,8000-8010",
  "sources": ["0.0.0.0/0"],
  "action": "allow",
  "direction": "in",
  "note": "web"
}
```

## 7. 安全设计

- 只管理带 `saopanel:` marker 的规则；无 marker 规则只读
- 绝不 `iptables -F`、`ufw reset`
- 不删除 Docker 链
- 切换/启用/停用/拒绝规则前：
  - 快照
  - SSH 端口/管理端口 guard
  - typed confirm
  - 60 秒可撤销/回滚
- 规则变更失败不删 DB 行
- 端口范围展开上限：例如单次 128 条
- 来源 CIDR 校验；IPv4/IPv6 分离
- 备注不拼进 shell；只用 comment
- 不允许从浏览器传 argv/链名
- 默认仅 INPUT；OUTPUT 需显式风险确认
- Docker 发布端口只提示，不承诺拦截
- 无持久化工具时明确 warning
- 证书/2FA/SSH 现有页面不变

## 8. UI 组件拆分

```text
SecurityFirewall.vue          页面外壳、开关、统计、tabs
FirewallRuleTable.vue         规则表
FirewallRuleDialog.vue        添加/修改
FirewallImportDialog.vue      导入
FirewallScanPanel.vue         端口扫描
FirewallBackendDialog.vue     后端切换
FirewallStatusCards.vue       后端状态
```

保留现有 `SecurityFirewallRules.vue` 仅在迁移期作为高级/预演入口，或直接替换。

## 9. 分阶段

### P13-1 只读完整状态

- UFW/iptables 双后端检测（真实 active）
- 状态卡、规则表只读
- iptables `-S` 读取、Docker 链摘要
- 页面不再因 ufw 缺失而空白

### P13-2 规则 CRUD

- 统一规则模型 + DB
- 多端口/范围/多来源
- UFW 写；iptables INPUT 写
- 删除/编辑/同步
- 单测 + netns E2E

### P13-3 开关/持久化/扫描

- UFW enable/disable
- iptables 持久化 save
- ping sysctl
- 端口扫描/状态
- Docker 端口提示

### P13-4 导入导出/切换

- JSON/CSV 导入导出
- backend switch 快照/回滚
- 冲突处理

### P13-5 UI 对齐 1Panel

- 统计、表、弹窗、工具条、移动端
- 视觉验收

## 10. 验收

- 生产无 ufw、有 iptables/Docker：页面能看状态和规则
- 两者都装：冲突提示，不自动切换
- 添加 80,443 / 8000-8010 / 多来源：展开正确，可编辑删除
- 重启后 iptables 规则按持久化恢复
- 删除/修改失败回滚，不删除 Docker 链
- SSH 端口守卫
- 导入导出往返
- 端口扫描显示监听/未使用
- Docker 端口明确提示“不保证被防火墙限制”
- UFW 原流程不回退

## 11. 需要你决策

1. **后端范围**
   - A. 只做 UFW + iptables（推荐，符合当前需求）
   - B. 还做 firewalld/nftables
   - C. 只做 iptables

2. **生效后端**
   - 默认 `auto`，冲突时要求手动选择？
   - 还是默认固定 iptables/ufw？

3. **iptables 全局启用/停用**
   - 是否允许在面板切换默认策略？
   - 还是第一阶段只管理规则，不碰 `-P INPUT DROP`？

4. **出站规则**
   - 只做入站（推荐，安全）
   - 还是入站+出站都做？

5. **IPv6**
   - 支持 IPv4+IPv6（推荐，参考图有 IPv6）
   - 还是先 IPv4？

6. **Docker 端口**
   - 只提示，不管理 DOCKER-USER（推荐）
   - 还是接管 Docker 发布端口（高风险）

7. **端口转发**
   - 第一阶段只读展示
   - 还是支持 DNAT 增删？

8. **地区规则**
   - 第一阶段不做（需要 GeoIP）
   - 还是引入 GeoIP 数据库？

9. **导入格式**
   - 面板 JSON（推荐，稳定）
   - 还是原生 ufw/iptables-save 导入？

10. **规则持久化**
    - 安装 `netfilter-persistent`/写 `/etc/iptables/rules.v4`？
    - 还是只提示用户配置？

11. **切换是否允许自动迁移**
    - 只迁移面板 marker 规则（推荐）
    - 还是尝试导入所有系统规则（高风险）？

12. **现有规则的归属**
    - 无 marker 的系统规则只读
    - 还是允许“导入为面板规则”？

## 12. 当前建议

按这个顺序做：

```text
P13-1 先解决“看不了”
P13-2 再做规则 CRUD
P13-3 再做开关/持久化/扫描
P13-4 再做导入导出/切换
P13-5 UI 最终对齐
```

不要第一步就做“全量 iptables 接管”，否则很容易把 Docker 或 SSH 锁死。

---

# 13. 决策落地（2026-12-13）

以下覆盖前文待决策项。

## 13.1 后端范围：UFW + iptables + firewalld + nftables

确认做四种：

```text
ufw
iptables / ip6tables
firewalld
nftables
```

并提供“管理后端切换”入口。

重要区分：

- **管理后端切换**：只改变面板写规则的目标，不自动停用其他防火墙。
- **系统接管切换**：停用当前防火墙并启用目标防火墙，高风险，必须有快照、预览、typed confirm、SSH guard、回滚。
- 第一版可以先做“管理后端切换”；“系统接管”必须单独对话框，不能混在普通下拉里。

## 13.2 auto 与冲突

默认：

```text
mode = auto
```

检测顺序/优先级：

1. `firewalld` service active
2. `ufw` active（`ufw status` active）
3. `nftables` service active 或 `nft list ruleset` 有非空受管表
4. `iptables` 有非空 INPUT/OUTPUT 或持久化规则

冲突判定：

- 多个“实际 active/有规则”后端同时存在 → `conflict`
- UI 不自动选择，要求管理员手动选“管理后端”
- 选中后只影响面板写入；除非执行“系统接管”，其他后端规则保留
- 冲突时禁止“一键启用/接管”，必须先预览

需要处理：

- `iptables-nft` 与 `nftables` 可能是同一内核规则集的两套视图
- `firewalld` 可能使用 nftables 后端
- UFW 可能使用 iptables-nft
- 不能仅凭二进制存在判断“生效”

检测要记录：

```text
binary / version / service active / persistent / runtime rules / backend implementation
```

## 13.3 默认策略只读展示

第一阶段不修改默认策略，但必须显示：

- iptables/ip6tables：

```text
INPUT policy: ACCEPT/DROP
OUTPUT policy
FORWARD policy
```

- nftables：
  - 受管 table/chain 的 hook/type/policy
- firewalld：
  - 当前 zone、target、默认 zone
- UFW：
  - `ufw status verbose` 的 default incoming/outgoing/routed

UI 显示：

```text
默认策略  INPUT ACCEPT / OUTPUT ACCEPT / FORWARD DROP
```

修改默认策略不在第一阶段；后续如果要支持，单独高风险流程。

## 13.4 入站 + 出站

规则支持：

```text
direction = in | out
```

映射：

| 后端 | 入站 | 出站 |
|---|---|---|
| UFW | `ufw allow/deny ...`（默认 incoming） | `ufw route` / direction 需明确；UFW 对 outgoing 的按规则语法有限，复杂规则标记 unsupported |
| iptables | `INPUT` | `OUTPUT` |
| firewalld | zone rich rule / service | zone rich rule direction |
| nftables | `input` chain | `output` chain |

出站规则风险提示：

- 错误的 OUTPUT DROP 会切断面板自身、SSH、DNS、更新
- 必须 SSH guard；默认仍只做入站，出站需要用户主动选择方向

## 13.5 IPv4 + IPv6

- 规则字段 `family = ipv4 | ipv6 | both`
- `both` 在支持的后端展开为两条；UFW 本身同时处理，但要显示 v4/v6 状态
- iptables 用 `iptables` + `ip6tables`
- nftables 用 `inet` family，统一 v4/v6；也可 `ip`/`ip6`
- firewalld rich rule 指定 family
- 规则表增加 IPv6 标识/分栏
- 端口扫描要区分 v4/v6 监听

## 13.6 Docker：只提示，不接管 DOCKER-USER

- 不写 `DOCKER`/`DOCKER-USER`
- 解析 `docker ps` / `docker port` / 容器 labels
- 规则表标记：
  - `Docker 发布端口`
  - `防火墙可能无法限制`
- 若用户规则端口与 Docker 发布端口冲突，显示 warning，不自动改规则
- 禁止“接管 Docker 端口”按钮

## 13.7 DNAT / 端口转发

支持增删，但只管理带 marker 的转发：

- iptables:
  - `nat PREROUTING` DNAT
  - 可选 `filter FORWARD` 配套
  - 需要 `net.ipv4.ip_forward=1`，显示当前值；不自动改
- ip6tables 同理
- nftables:
  - `nat prerouting` DNAT + forward
- firewalld:
  - `--add-forward-port`
- UFW:
  - `ufw route allow` 只读/有限，DNAT 标记 unsupported 或通过 iptables 底层
- Docker 端口转发不归面板管理

规则字段：

```text
protocol, public_port, destination_ip, destination_port, family, comment
```

DNAT 冲突：

- 同一 public port/协议已有非面板 DNAT -> 只读冲突
- 修改=删除+新增，预览
- 需要 FORWARD 默认策略显示；不自动改

## 13.8 地区规则

第一阶段不做：

- 需要 GeoIP 数据库、更新源、许可
- UI 保留“地区规则 0 / 未启用”状态，不提供假按钮

## 13.9 导入/导出

格式使用面板 JSON：

```json
{
  "format": "saopanel-firewall/v1",
  "backend": "iptables",
  "exported_at": "...",
  "rules": [],
  "forwards": [],
  "settings": {"ping": true}
}
```

导出：

- 当前后端
- 只导出面板 marker 规则，或“包含未管理规则”可选
- 不带密钥/环境变量
- 下载 `.json`

导入：

- 预览新增/冲突/不支持项
- 默认跳过冲突
- 可选择“导入为面板规则”
- 不直接执行；需要 typed confirm
- 支持 IPv4/IPv6、入站/出站、DNAT

## 13.10 持久化

确认使用：

```text
netfilter-persistent save
或 iptables-save/ip6tables-save -> /etc/iptables/rules.v4|v6
```

规则：

- 每次 iptables/ip6tables/nft 写后显式保存
- 保存失败：规则已生效但标记“未持久化”，UI warning
- 不自动安装包
- 重启恢复状态可检测
- UFW/firewalld 使用自身持久化
- 提供“立即保存”按钮和最后保存时间

## 13.11 规则同步与导入未管理规则

默认：

- 带 `saopanel:<id>` 的规则 = 面板管理
- 无 marker 规则 = 只读系统规则

允许：

- “同步规则”：重新读取系统规则，更新 ref/number/spec
- “导入为面板规则”：用户勾选无 marker 规则，建立面板记录
  - 原规则保持不变；面板记录用 native_ref 指向
  - 首次修改时删除原规则、写入带 marker 的新规则
  - 冲突/依赖/不可表达字段在预览列出
- “迁移所有系统规则”勾选：
  - 显示逐条预览：目标规则、转换后规则、unsupported
  - 默认不勾选
  - 只迁移当前后端和当前 family
  - 全部成功才提交；失败回滚

## 13.12 后端切换矩阵

所有切换都要：

1. 快照当前后端
2. 读取/预览规则
3. 目标后端预检
4. 只迁移 marker 规则（默认）
5. 可选“迁移所有系统规则”勾选 + 预览
6. typed confirm
7. 系统接管时停用当前后端/启用目标后端
8. SSH guard
9. 失败回滚

切换表：

| 从 → 到 | 处理 |
|---|---|
| UFW → iptables | 快照 ufw/iptables；只迁移 marker；`ufw disable` |
| iptables → UFW | 快照；导入 marker；`ufw enable` |
| firewalld → iptables | 快照 firewalld/iptables；rich rule → iptables；停 firewalld |
| iptables → firewalld | 快照；iptables → rich rule；启用 firewalld |
| nftables → iptables | 快照；nft 规则 → iptables；停 nftables 服务（如启用） |
| iptables → nftables | 快照；生成受管 nft table；启用 nftables |
| firewalld ↔ nftables | 通过中间 JSON，不直接互转 |
| UFW ↔ firewalld/nftables | 通过中间 JSON，只迁移 marker；全量需预览 |

实现建议：

- 内部统一 `FirewallRule` JSON 作为中间表示
- 每个后端有 `Export()`/`Import()`/`Snapshot()`/`Restore()`
- 切换不直接调用另一个后端命令；先转成中间表示
- “只改管理后端”不做系统停用；只有“系统接管”执行服务启停

## 13.13 新 UI 结构

```text
系统防火墙 / SSH 管理

[防火墙开关] [ping] 当前管理后端: iptables [切换]

卡片：端口规则 N / IP 规则 N / 端口转发 N / 地区 0
默认策略：INPUT ACCEPT / OUTPUT ACCEPT / FORWARD DROP

[添加端口规则] [导入] [导出] [端口扫描] [同步规则]
搜索框

规则表：
协议 | 端口 | 状态 | 策略 | 方向 | 来源 | 备注 | 时间 | 操作
```

新增/修改弹窗：

```text
协议 [TCP/UDP/ICMP/全部]
端口 [80,443,8000-8010]
来源 [所有 IP / CIDR / 多 IP]
策略 [放行/拒绝]
方向 [入站/出站]
地址族 [IPv4/IPv6/两者]
备注
```

提示：

- 多端口/范围会展开为受管规则组
- Docker 端口不受保证
- iptables 保存后重启保留
- 出站规则风险

## 13.14 实施阶段（修订）

### P13-1 只读四后端

- UFW/iptables/ip6tables/firewalld/nft 状态、默认策略、规则表
- 无 marker 规则只读
- Docker 端口标记
- 不再因 ufw 缺失空白

### P13-2 规则 CRUD

- 统一模型 + DB
- 入站/出站、IPv4/IPv6、多端口/来源
- UFW/iptables 先写
- firewalld/nft 写规则
- DNAT 读写

### P13-3 开关/持久化/扫描

- 防火墙开关
- ping
- netfilter-persistent 保存
- 端口扫描、状态
- 默认策略只读展示

### P13-4 导入导出/切换

- JSON 导入导出
- 管理后端切换
- 系统接管切换
- 同步/导入未管理规则
- 全量迁移预览

### P13-5 UI 对齐

- 统计、表、弹窗、工具条、移动端
- 视觉验收

## 13.15 验收补充

- 四种后端中至少 UFW/iptables 真机 E2E；firewalld/nft 用隔离 netns/容器或测试主机
- 同时安装 UFW+iptables：auto 冲突，手动选择后只写目标
- 切换只迁移 marker；勾选全量显示预览，unsupported 不静默丢
- IPv6 规则在 `ip6tables`/`nft inet` 中正确
- 出站规则不误伤面板/SSH（guard）
- DNAT 增删 + ip_forward 显示，不改默认策略
- 保存失败不假装持久化
- Docker 链不被修改
- JSON 导入导出往返
