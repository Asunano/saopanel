# P13-2 防火墙规则 CRUD 核心（UFW + iptables/ip6tables）

> 2026-12-13。范围：Agent 固定 argv 写白名单、Agent `/v1/firewall` 写 API、
> UFW/iptables/ip6tables 增删与持久化、DNAT、Panel BFF 管理/审批/审计、
> 路由清单与 OpenAPI、fake host 测试。
> 不包含：前端、部署、firewalld/nft 写、默认策略、启用/停用、导入导出/扫描。
> 没有执行任何真实主机防火墙写命令；全部测试使用 fake host。

## 1. 新增与修改

新增包 `internal/firewallrules`：

```text
types.go        DTO、错误码、Host 边界、Manager
validate.go     闭合请求校验、端口/来源/备注、展开与 128 上限
argv.go         固定 argv 构造 + 写白名单 AllowedArgv/AllowedBinary
ufw.go          ufw 版本/状态、status numbered 解析、按 marker 删除
iptables.go     -S 解析、标记匹配、-I 头插、-D 逐条删除、token 化
forward.go      DNAT 校验、nat PREROUTING + 可选 FORWARD、ip_forward 只读
persist.go      netfilter-persistent / iptables-save 固定文件持久化
manager.go      AddRule/DeleteRule/DeleteForward/Persist 编排与回滚
fake_test.go    无进程的 ufw/iptables 状态模型
validate_test.go / manager_test.go
```

新增/修改 Agent：

```text
internal/agentcore/firewall_rules_host.go   唯一 exec 写适配器 + 固定持久化文件
internal/agentcore/api_firewall_rules.go    /v1/firewall 写路由与错误映射
internal/agentcore/api_firewall_inventory.go  /v1/firewall 总入口委派
internal/agentcore/api_server.go             注入 firewallRules
internal/agentcore/api_approval.go           5 个工具风险级别
internal/agentcore/api_approval_tools.go     DELETE 的 confirm 校验
internal/agentcore/api_capabilities.go       firewall 域 read/write + features
internal/agentcore/routes_manifest.go        6 条新路由
docs/design/agent-api.openapi.yaml            重新生成
```

Panel BFF：

```text
internal/api/nodes_firewall_write.go         5 条精确写路由 + admin + approval
internal/api/nodes_proxy_read.go             firewall 非 GET 分派
internal/api/nodes_firewall_write_test.go
internal/api/nodes_firewall_inventory_test.go 既有读路由不变
```

## 2. 路由

Agent：

```text
GET    /v1/firewall/inventory             P13-1，不变
GET    /v1/firewall/capabilities          静态写能力信号
POST   /v1/firewall/rules                 新增规则组
DELETE /v1/firewall/rules/{id}            按 marker 删除，?confirm={id}
POST   /v1/firewall/forwards              新增 DNAT
DELETE /v1/firewall/forwards/{id}         按 marker 删除，?confirm={id}
POST   /v1/firewall/persist               显式保存
```

Panel BFF（两种地址形状）：

```text
/api/v1/firewall/{capabilities,rules,forwards,persist}
/api/nodes/{id}/v1/firewall/{capabilities,rules,forwards,persist}
```

- 写路由全部要求管理员角色；浏览器不提供 `X-Approval-Token`，由 BFF 签发。
- `DELETE` 是 destructive 工具：审批 token + `confirm` 双重约束；confirm 不匹配时
  在 token 消费前返回 422 `confirm_required`/`confirm_mismatch`。
- 未知更深的路径 404；已知路径错误方法 405 并带 `Allow`。
- 读能力信号与 inventory 仍走原读代理，不需要审批。
- 写代理预算 60 秒，避免 5 秒默认预算把多规则展开误判成节点超时；单条主机
  命令仍由 `firewallrules` 的 30 秒上限约束。
- 审计由 Agent 的 action chain 记录工具、目标 id、backend、count、persist 结果，
  request id 与面板请求关联；BFF 不另写一份重复记录。

## 3. 请求/响应

新增规则：

```json
{
  "backend": "iptables",
  "family": "both",
  "direction": "in",
  "action": "allow",
  "protocol": "tcp",
  "ports": "80,443,8000-8010",
  "sources": ["0.0.0.0/0"],
  "note": "web"
}
```

- 闭合形状，未知字段拒绝；没有 chain、argv、shell、规则编号字段。
- `tcp/udp` 必须有端口；`icmp/all` 必须无端口。
- `sources` 留空表示所选 family 的任意地址；显式来源必须是 IP/CIDR，并按 family 过滤。
- `family=both` 在 iptables 后端展开为 `iptables` + `ip6tables`；UFW 按 v4/v6 来源展开。
- `backend=ip6tables` 只接受 `family=ipv6`。
- UFW `direction=out` 明确不支持；UFW DNAT 明确不支持。
- 展开上限 128（端口 × 来源 × family）；超限 422。

响应：

```json
{
  "schema_version": 1,
  "id": "0123456789abcdef",
  "marker": "saopanel:0123456789abcdef",
  "backend": "iptables",
  "family": "both",
  "direction": "in",
  "action": "allow",
  "protocol": "tcp",
  "ports": "80,443",
  "sources": ["0.0.0.0/0", "::/0"],
  "note": "web",
  "count": 4,
  "rules": [
    {"family":"ipv4","direction":"in","action":"allow","protocol":"tcp",
     "port":"80","source":"0.0.0.0/0","chain":"INPUT"}
  ],
  "persist": {"attempted":true,"saved":true,"tool":"iptables-save",
              "path":"/etc/iptables/rules.v4","detail":""},
  "warnings": []
}
```

- 一次 POST 一个 marker/id；同组展开规则共享 marker，DELETE 删除整组。
- DELETE 响应：`id/marker/backend="auto"/backends/deleted/persist/warnings`。
  因为 DELETE 路径不带 backend，服务会在主机上存在的后端中查找该 marker。

DNAT：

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

- 只接受 iptables/ip6tables，`destination_ip` 地址族必须匹配 backend/family。
- `forward_rule=true` 时额外写 `filter FORWARD` 的 ACCEPT，同一 marker。
- `ip_forward` 只读取 `/proc/sys/net/ipv4/ip_forward` 或
  `/proc/sys/net/ipv6/conf/all/forwarding`；为 0 时返回 warning，不自动修改。
- 不显示/不修改 FORWARD 默认策略。

持久化：

```json
{"backend": "iptables"}
```

响应 `persist.saved=false` 表示规则已生效但保存失败/无工具，必须按失败提示，
不能显示成功。

## 4. 安全边界

固定 argv 白名单（`firewallrules.AllowedArgv`，由 `agentFirewallRulesHost` 在 exec 前强制）：

```text
ufw status | status numbered | status verbose | --version
ufw allow|deny proto|from|to any|port|comment ...
ufw --force delete <正整数>
iptables/ip6tables -S [CHAIN]；-t nat -S PREROUTING
iptables/ip6tables -I INPUT|OUTPUT|FORWARD 1 ... -m comment --comment saopanel:<id> -j ACCEPT|DROP
iptables/ip6tables -t nat -I PREROUTING 1 ... -j DNAT --to-destination ...
iptables/ip6tables -D <允许链> <来自 -S 的 token>
iptables-save / ip6tables-save（无参数，捕获输出）
netfilter-persistent save
systemctl is-active <固定 unit>
```

明确拒绝：

```text
ufw reset / enable / disable / reload / default / delete <N>
iptables -F / -X / -P / -A / -R / -N / DOCKER / DOCKER-USER
nft flush / firewall-cmd --add-*
sh -c / 任何 shell
iptables-restore / ip6tables-restore（本切片拒绝整表恢复；见 §7）
```

其他边界：

- 只操作带 `saopanel:<16hex>` 标记的规则；无标记规则只读，多后端删除时也不会命中。
- 只写 `INPUT`/`OUTPUT`（规则）和 `nat PREROUTING` + 可选 `filter FORWARD`（DNAT）。
- 不 flush、不删链、不改默认策略、不碰 Docker 链。
- 添加失败时按 marker 清理已写入的部分，避免半展开组；清理使用独立于请求
  取消的 20 秒上下文，客户端超时不会留下半组规则。删除失败如实返回。
- 备注追加到注释：`saopanel:<id> <note>`；拒绝引号、反斜杠、控制字符、
  `saopanel:` 前缀、超过 200 字节，避免破坏 marker 解析和内核 256 字节注释上限。
- 所有命令都是 argv，无 shell；所有文件写入都是固定持久化路径。
- 删除按 `-S` 读到的 token 重建 `-D`；规则在读取后被外部改动只会导致删除失败，不会误删无标记规则。
- UFW 写要求版本 >= 0.35 且服务已启用；未启用返回 422，不自动 enable。
  未启用时 `status numbered` 不列规则，因此也不会删到任何规则。
- UFW 删除按编号倒序执行，删除后复查 marker 必须消失。

## 5. 测试

新增：

```text
internal/firewallrules/validate_test.go
internal/firewallrules/manager_test.go
internal/firewallrules/fake_test.go
internal/agentcore/api_firewall_rules_test.go
internal/api/nodes_firewall_write_test.go
```

覆盖：

- 白名单允许/拒绝：flush、reset、enable/disable、default policy、`-P`、`-A`、
  DOCKER、nft flush、`sh -c`、路径形式 binary、restore。
- UFW 多端口/双 family 展开、marker+note、成组删除、二次删除 404、未启用拒绝。
- iptables 双 family、出站用 `-d`、无标记规则保留。
- 128 展开上限、端口/来源/family/备注校验。
- DNAT 增删、FORWARD 配套规则、ip_forward=0 warning。
- 持久化成功、失败不伪装成功、无工具 warning。
- Agent：capabilities、add/delete/forward/persist、未知字段 422、错误码映射、
  错误方法 405+Allow、nil service 503、confirm 单元测试。
- BFF：两种地址形状、审批工具和风险、DELETE query confirm 原样转发、
  非管理员 403 且不触达 BFF、非白名单写路径 405、capabilities 读代理。

## 6. 验证结果

```text
go test ./internal/firewallrules ./internal/firewall ./internal/firewallinventory -count=1   PASS
go test ./internal/agentcore -count=1                                                         PASS
go test ./internal/api -count=1                                                               PASS
go build ./...                                                                                PASS
make build                                                                                    PASS (bin/saopanel, bin/saopanel-agent)
go run ./internal/tools/lintarch                                                              0 violations
scripts/check-openapi                                                                         PASS
```

全量 `go test ./... -count=1` 只有一个与本任务无关的既有失败：

```text
internal/backup TestCreateAndStageRoundTrip: mode = -rw-------, want 0640
```

该失败在 P13-1 证据中已记录，本任务未修改 `internal/backup`。

## 7. 未完成 / 下一批

本切片**不是** P13-2 全部，以下明确未做：

- `PUT /v1/firewall/rules/{id}`（修改=删除+新增的原子编排）。
- firewalld / nftables 写规则。
- UFW enable/disable、ping sysctl、iptables 全局启用。
- 默认策略修改；FORWARD 默认策略只读。
- 同步、端口扫描、导入/导出、管理后端切换/系统接管。
- 面板 DB 表 `firewall_rules`：本切片以 marker 为唯一事实来源；备注在系统注释里，
  时间/状态/分组仍无 DB 持久化。
- 真机 E2E / netns 测试：只做了 fake host；没有在真实主机执行任何写命令。
- `iptables-restore`/`ip6tables-restore` 未接受任何 argv：整表恢复与 marker 模型冲突，
  留到导入/回滚批次设计。
- 前端由另一 agent 接入；本切片只提供后端与 BFF。
