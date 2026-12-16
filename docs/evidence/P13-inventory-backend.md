# P13-1 防火墙只读清单（后端）

> 2026-12-13。范围：Agent 只读盘点 + Agent/BFF 路由 + DTO + 测试。
> 不包含前端、不部署、不改默认策略、不写 DOCKER/DOCKER-USER。

## 1. 目标

生产节点没有 ufw 时，旧 `/api/security/firewall/status` 只能返回“无法管理/空白”。
本阶段新增独立的只读清单：即使没有 ufw，也能看到 iptables/ip6tables、firewalld、
nftables 的真实状态、默认策略、规则、转发和 Docker 发布端口。

## 2. 新增包 `internal/firewallinventory`

文件：

```text
types.go         版本化 DTO（schema_version=1）
host.go          Host 边界、只读 argv/path 白名单
manager.go       四后端编排、冲突、Docker 碰撞、排序
ufw.go           ufw status verbose/numbered 解析
iptables.go      iptables/ip6tables 检测与持久化判定
iptables_parse.go iptables -S / iptables-save 解析
firewalld.go     firewall-cmd --list-all-zones/--get-default-zone 解析
nft.go           nft -j list ruleset 解析
nft_expr.go      nft JSON match/action 解析
nft_text.go      nft list ruleset -a 文本回退解析
docker.go        docker ps 发布端口解析
```

`Host` 只有三个能力：`LookPath`、`Run(fixed argv)`、`ReadFile(fixed path)`。
所有命令由 `ReadOnlyArgv` 精确匹配；没有 shell、没有用户 argv、没有写命令。

### 2.1 检测命令（全部只读）

```text
ufw --version
ufw status verbose
ufw status numbered
iptables --version
iptables -S
iptables-save
ip6tables --version
ip6tables -S
ip6tables-save
nft --version
nft -j list ruleset          （失败时回退 nft list ruleset -a）
firewall-cmd --version
firewall-cmd --state
firewall-cmd --list-all-zones
firewall-cmd --get-default-zone
systemctl is-active  <ufw|firewalld|nftables|netfilter-persistent|iptables>
systemctl is-enabled <同上>
docker --version
docker ps --no-trunc --format {{json .}}   （失败时回退 docker ps --format {{json .}}）
```

文件读取白名单：

```text
/proc/net/ip_tables_names
/proc/net/ip6_tables_names
/proc/sys/net/ipv4/ip_forward
/etc/ufw/ufw.conf
/etc/iptables/rules.v4 / rules.v6
/etc/sysconfig/iptables / ip6tables
/etc/nftables.conf
```

### 2.2 检测结果

每个后端记录：

```text
installed / version / implementation
service / service_active / service_enabled
persistence / runtime_rules / active / rule_count / reason
```

- 不把“二进制存在”直接当作“生效”。
- ufw 以 `ufw status` 为准；服务状态只作补充。
- iptables 以 INPUT/OUTPUT 运行时规则、INPUT/OUTPUT 非 ACCEPT 默认策略或
  持久化规则文件判定；Docker 链单独标记，不冒充独立防火墙。
- nftables 以服务状态或原生受管表（`inet`/非标准表名）判定，排除
  `firewalld`/`docker` 表，避免把 iptables-nft 兼容视图当成第二个后端。
- firewalld 以 `--state` 或 systemd active 判定，持久化为 native。
- 任何单个后端读取失败都只是 `reason` + warning，不阻断整个清单。

### 2.3 DTO（`schema_version=1`）

```json
{
  "schema_version": 1,
  "generated_at": "2026-12-13T06:00:00Z",
  "hostname": "node",
  "available": true,
  "mode": "auto",
  "selected_backend": "iptables",
  "conflict": false,
  "conflicts": [],
  "backends": [],
  "defaults": [],
  "rules": [],
  "forwards": [],
  "docker_ports": [],
  "warnings": []
}
```

- `rules[]`：`ref/backend/family/table/chain/direction/action/protocol/ports/
  source/destination/in_interface/out_interface/comment/marker/managed/docker/raw`。
- `defaults[]`：iptables `INPUT/OUTPUT/FORWARD`、nft chain policy、firewalld
  zone target、ufw incoming/outgoing/routed。
- `forwards[]`：只读 DNAT/转发。`/proc/sys/net/ipv4/ip_forward` 非 1 时 warning。
- `docker_ports[]`：容器、host/container port、协议、published、冲突规则 ref、
  warning。发布端口与主机规则端口重叠时标记 `conflict=true`，只提示不改规则。
- 多后端同时活跃：`conflict=true`、`mode=conflict`、`selected_backend` 为空，
  不自动选择。

## 3. 路由

Agent：

```text
GET /v1/firewall/inventory     read / scope firewall:read / no approval
```

- 新增 `apiPathFirewallInventory` 并加入 `routes_manifest.go`。
- `routes_openapi_test` 重新生成 `docs/design/agent-api.openapi.yaml`，包含
  `firewall` tag、`getFirewallInventory`、`scope: firewall:read`、
  `approval: not-required`。
- `api_capabilities.go` 新增 `firewall` 域：read=true、write=false、
  approval=none、features=[inventory]。

Panel BFF：

```text
GET /api/v1/firewall/inventory
GET /api/nodes/{id}/v1/firewall/inventory
```

- `agentReadKinds` 增加 `firewall`，复用现有 read proxy；读操作仍对已登录
  用户可用，和旧 `/api/v1/security/firewall` 一致。
- 旧 `/api/security/firewall/status`、`/api/v1/security/firewall` 路由未改。

## 4. 测试

新增：

```text
internal/firewallinventory/{fake_test.go,inventory_test.go,backends_test.go}
internal/agentcore/api_firewall_inventory_test.go
internal/agentcore/firewall_inventory_host_test.go
internal/api/nodes_firewall_inventory_test.go
```

覆盖：

- UFW active：默认策略、带/不带 marker 规则、IPv6 规则。
- 无 ufw、仅 iptables：`available=true`、`selected=iptables`、默认策略、
  Docker 链标记、DNAT 转发、Docker 8080 冲突。
- firewalld：zone target、ports/services/rich rules、forward-port。
- nftables：JSON 与文本回退、chain policy、IPv4/IPv6 规则、DNAT。
- 多后端活跃：conflict、不自动选择、warning。
- `ip6tables` 默认策略/DROP。
- 无任何后端：available=true、mode=none、空数组非 null。
- 只读白名单：允许列表全部通过；`ufw allow/disable`、`iptables -A/-F/-P`、
  `nft flush`、`firewall-cmd --add-port`、`systemctl restart`、`docker run`、
  `sh -c` 全部拒绝。
- Agent 路由：200、405、deeper 404、503、错误码。
- Agent host adapter：非法 binary/路径/写 argv 在 exec 前拒绝。
- BFF：两种地址形状代理到 `/v1/firewall/inventory`；operator 读可用。

## 5. 验证结果

```text
go test ./internal/firewallinventory -count=1     PASS
go test ./internal/agentcore -count=1             PASS
go test ./internal/api -count=1                   PASS
go test ./internal/firewall ./internal/modules/security -count=1  PASS
go build ./...                                    PASS
make build                                        PASS (bin/saopanel, bin/saopanel-agent)
go run ./internal/tools/lintarch                  0 violations
scripts/check-openapi                             PASS
```

全量 `go test ./... -count=1` 仅有一个与本任务无关的既有失败：

```text
internal/backup TestCreateAndStageRoundTrip: mode = -rw-------, want 0640
```

该失败在 `internal/backup/manifest.go` 的既有工作区改动上复现（diff 仅注释），
与 P13-1 无关；本任务未修改 `internal/backup`。

## 6. 边界与后续

- 本阶段只读：没有 enable/disable、add/delete、save/restore、backend switch。
- 不修改 `DOCKER`/`DOCKER-USER`，不 flush、不改默认策略。
- 无 marker 规则只读展示；有 `saopanel:<16hex>` 的规则标 `managed=true`。
- 前端由另一 agent 接入；本阶段只交付后端 DTO 与路由。
- 未部署、未 `git add`、未 commit。
