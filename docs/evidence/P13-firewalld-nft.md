# P13 防火墙写入扩展：firewalld 与 nftables

> 2026-12-13。范围：在 P13-2 规则 CRUD、P13-3/P13-4 运维后端之上，
> 增加 `firewalld` 与 `nftables` 的规则/转发写入、删除、持久化、固定 argv
> 白名单、能力声明、测试与证据。
> **没有执行任何真实主机防火墙写命令；全部测试使用 fake host。**
> 没有部署、没有 `git add`/commit、没有前端改动。

## 1. 结论

两种后端都已实现写入，且都是“无标记不管理、无 flush、不改默认策略”的模型：

| 后端 | 规则 | 出站 | IPv4/IPv6 | DNAT | 持久化 |
|---|---|---|---|---|---|
| firewalld | 专用 policy + rich rule | 支持（`ingress HOST / egress ANY`） | 支持 | **不支持**，返回 `firewall_backend_unsupported` | `--permanent` + `--reload` |
| nftables | 专用 `inet saopanel` 表 | 支持（`output` 链） | 支持（`inet` + `ip`/`ip6`） | 支持（专用 `nat prerouting` + 可选 `forward`） | 固定片段 + include 校验 |

两个后端都先写永久配置/内核规则，再验证；失败时按 marker 回滚。命令不可用、
版本不支持、功能不可表达时返回 coded unsupported/apply failed，不伪造成功。

## 2. firewalld：为什么是 policy，而不是 rich rule 注释

调研结论（2026-12-13）：

- firewalld rich language 没有 `comment` 属性。官方 `firewalld.richlanguage(5)`
  的规则结构只有 source/destination、element、log、audit、action，没有注释字段；
  上游 issue “Add id/name to rich rules” 仍是 open。
- zone 不能过滤本机 `OUTPUT`，因此“zone rich rule + direction=out”无法正确实现
  出站规则。
- firewalld 0.9.0 起提供 policy 对象；policy 支持符号 zone `HOST`/`ANY`：
  - `ingress ANY / egress HOST` → INPUT；
  - `ingress HOST / egress ANY` → OUTPUT。
- policy 的默认 target 是 `CONTINUE`；未匹配报文继续走原 zone 管线。

因此每个受管规则组使用一个专用 policy：

```text
policy 名：s<16hex>                 <-- 主机侧 marker（firewalld 限制 17 字符）
target：CONTINUE                     <-- 不接管默认策略
priority：-1                         <-- 在 zone 规则前，匹配 iptables 头插语义
ingress/egress：ANY/HOST 或 HOST/ANY  <-- 入站/出站
rich rules：每条展开规则一条
description：saopanel:<id> <note>     <-- 人类可读备注，尽力写入
```

为什么不用旧版 `--direct` 回退：

- direct interface 已被 firewalld 标记为 deprecated；
- 它绕过 zone/policy 语义，等于在 firewalld 里再写一套 iptables；
- 任务要求“rich rules with marker/comment if supported”，policy 是 0.9+ 的原生
  承载方式，且 policy 名就是稳定 marker。

版本边界：

```text
firewalld >= 0.9  ：支持 policy 写入
firewalld <  0.9  ：422 firewall_backend_unsupported
                     “rich rule 没有 comment 字段，策略对象才能承载标记”
firewalld 未运行  ：422 firewall_backend_unsupported，不会代启服务
```

安全边界：

- 只创建/删除 `s<16hex>`（17 字符，符合 firewalld policy 名上限）名称的 policy；
- 不修改任何 zone 的 target、默认 zone、接口绑定、service、port；
- policy target 固定 `CONTINUE`，priority 固定 `-1`；不写 zone 的
  `ACCEPT/DROP/REJECT`，也不改默认 zone；
- 不写 `--direct`、不写 `--add-forward-port`、不改 `--set-default-zone`；
- 删除前读取 policy 的 rich rules；若出现本包语法之外的规则，拒绝删除并返回
  `firewall_apply_failed`（防止同名 policy 被误删）；
- 每次写后 `--check-config`，再 `--reload`；reload 失败则删除本次 policy 并再次
  reload 回滚；
- `--reload` 会用永久配置覆盖运行时配置，firewalld 自身语义如此；证据如实记录，
  不声称能保留未纳入永久配置的运行时临时规则。

DNAT：本版本 firewalld 返回 `firewall_backend_unsupported`。原因：policy 的
forward-port 与 HOST/ANY 组合无法在不接管 zone 的前提下表达“公网端口 →
目标地址”的受管 DNAT；nftables/iptables 后端可用。没有用 direct 规则伪造。

## 3. nftables：专用表

固定对象：

```text
table inet saopanel
  chain input     { type filter hook input  priority 0;     policy accept; }
  chain output    { type filter hook output priority 0;     policy accept; }
  chain forward   { type filter hook forward priority 0;    policy accept; }  // 按需
  chain prerouting{ type nat    hook prerouting priority dstnat; policy accept; } // 按需
```

- 表名固定 `saopanel`，family 固定 `inet`；不读取/不 flush/不删除其他表。
- 规则 comment 为 `saopanel:<id>` 或 `saopanel:<id> <note>`，与 iptables/UFW 同一
  标记语义。
- 添加使用 `nft insert rule`（最新规则在前，和 iptables `-I 1` 一致）；删除使用
  `nft delete rule ... handle <N>`，handle 来自 `nft -j list table inet saopanel`。
- 删除只扫描本包的 `input/output`（规则）或 `prerouting/forward`（DNAT），不会
  碰到 Docker 表或其他表。
- 链 policy 固定 `accept`，从不修改；`accept` 在 nftables 中不是终止 verdict，
  其他 base chain 仍会继续看到报文。
- 表/链缺失时按需创建；已存在链不会重建。
- DNAT：
  - `meta nfproto ipv4/ip6` + `tcp/udp dport` + `dnat ip/ip6 to <addr>:<port>`；
  - 可选配套 `forward` accept；
  - `inet` family 的 stateful NAT 需要 Linux >= 5.2；不支持时 nft 命令失败，
    返回 `firewall_apply_failed`，不会假装成功；
  - `ip_forward` 只读 `/proc`，不自动修改。

## 4. 持久化

firewalld：

- 所有写都是 `firewall-cmd --permanent ...`，然后 `--check-config` + `--reload`；
- 持久化结果 `saved=true` 表示永久配置已写入且 reload 成功；
- 不写文件、不调用 `--runtime-to-permanent`（那会把所有未受管 runtime 变更也
  永久化，副作用更大）。

nftables：

- 只导出本包表：`nft list table inet saopanel`；
- 写入固定安全路径：`/etc/nftables.d/99-saopanel.nft`（0644，原子 rename）；
- **绝不覆盖 `/etc/nftables.conf`**；
- 读取 `/etc/nftables.conf`，只有其中 include 了 `/etc/nftables.d/` 时才
  `saved=true`；否则 `saved=false` + warning“重启后规则可能丢失”；
- 片段存在但未 include 时，不显示成功持久化；
- 片段只包含 `table inet saopanel { ... }`，不会导出/覆盖 firewalld、Docker 或
  其他表。

## 5. 固定 argv 白名单

`AllowedBinary` 新增：`firewall-cmd`、`nft`。

firewalld 精确形状：

```text
firewall-cmd --version | --state | --reload | --check-config
firewall-cmd --permanent --list-all-policies
firewall-cmd --permanent --new-policy=s<16hex>
firewall-cmd --permanent --delete-policy=s<16hex>
firewall-cmd --permanent --policy=s<16hex> --list-rich-rules
firewall-cmd             --policy=s<16hex> --list-rich-rules
firewall-cmd --permanent --policy=s<16hex> --set-target=CONTINUE
firewall-cmd --permanent --policy=s<16hex> --set-priority=-1
firewall-cmd --permanent --policy=s<16hex> --add-ingress-zone=HOST|ANY
firewall-cmd --permanent --policy=s<16hex> --add-egress-zone=HOST|ANY
firewall-cmd --permanent --policy=s<16hex> --set-description=saopanel:<id>...
firewall-cmd --permanent --policy=s<16hex> --add-rich-rule=<闭合语法>
firewall-cmd --permanent --policy=s<16hex> --remove-rich-rule=<闭合语法>
```

rich rule 语法校验只接受本包生成的形状：

```text
rule family="ipv4|ipv6"
  [source address="CIDR" | destination address="CIDR"]
  [port port="N[-N]" protocol="tcp|udp" | protocol value="icmp|ipv6-icmp"]
  accept|drop
```

拒绝：`log`、`nflog`、`audit`、`limit`、`mark`、`masquerade`、`forward-port`、
`ipset`、`reject`、`priority`、任意 zone 名、任意其他 policy 名。

nftables 精确形状：

```text
nft --version
nft -j list table inet saopanel
nft    list table inet saopanel
nft add table inet saopanel
nft add chain inet saopanel input|output|forward|prerouting <固定链规格>
nft insert rule inet saopanel input|output|forward|prerouting <闭合规则>
nft delete rule inet saopanel input|output|forward|prerouting handle <N>
```

规则 token 校验只接受：可选 `meta nfproto ipv4|ip6`、可选 `ip|ip6 saddr|daddr CIDR`、
可选 `tcp|udp dport N` 或 `meta l4proto icmp|ipv6-icmp`、必须的
`comment "saopanel:<16hex>..."`、以及 `accept|drop` 或
`dnat ip|ip6 to <addr>:<port>`。拒绝 `flush`、`delete table/chain`、任意表名、
无 marker 规则、`masquerade`、`snat`、`redirect`、shell。

## 6. 路由、能力、审批、审计

路由集合不新增；P13-2 的以下路由现在接受新 backend：

```text
POST   /v1/firewall/rules
DELETE /v1/firewall/rules/{id}
POST   /v1/firewall/forwards
DELETE /v1/firewall/forwards/{id}
POST   /v1/firewall/persist
```

- Panel BFF 的写路由/审批/审计逻辑不变：仍是管理员、签发的 approval token、
  DELETE 的 `confirm=<id>`、Agent 固定错误码映射。
- `GET /v1/firewall/capabilities`：
  - `backends` 增加 `firewalld`、`nftables`；
  - `management_modes` 增加 `firewalld`、`nftables`；
  - `writes` 仍为真实存在的路由；新增 features：
    `rules.firewalld`、`rules.nftables`、`forwards.nftables`。
- `firewallstate` 的持久化模式增加 `firewalld|nftables`；切换仍只改面板写目标，
  `host_changed=false`，不启停任何系统防火墙。
- `GET /v1/firewall/persist` 增加 firewalld/nftables 的保存路径与工具说明。
- 路由清单/OpenAPI：更新 4 条防火墙写路由的 summary；重新生成
  `docs/design/agent-api.openapi.yaml`；`scripts/check-openapi` 通过。
- 审计仍由 Agent action chain 记录 `firewall.rule.add/delete`、
  `firewall.forward.add/delete`、`firewall.persist`，含 backend/count/backends/
  persist 结果；本任务没有新增审计字段或前端。

## 7. 代码改动

新增：

```text
internal/firewallrules/values.go            从 validate.go 拆出的值校验
internal/firewallrules/argv_build.go        从 argv.go 拆出的固定 argv 构造
internal/firewallrules/argv_firewalld.go    firewalld argv/rich rule 白名单
internal/firewallrules/argv_nft.go          nft argv/规则白名单
internal/firewallrules/firewalld.go         policy 增删/校验/持久化
internal/firewallrules/firewalld_parse.go   policy 列表/rich rules 解析
internal/firewallrules/nft.go               专用表/链/规则/句柄增删
internal/firewallrules/nft_persist.go       固定片段持久化
internal/firewallrules/nft_forward.go       nft DNAT
internal/firewallrules/delete.go            delete 扫描拆分
internal/firewallrules/fake_native_test.go  fake firewalld/nft
internal/firewallrules/firewalld_test.go
internal/firewallrules/nft_test.go
internal/firewallrules/native_ops_test.go
internal/firewallrules/argv_native_test.go
docs/evidence/P13-firewalld-nft.md
```

修改：

```text
internal/firewallrules/types.go             Host.WriteNFTPersistence、Native 字段、能力列表
internal/firewallrules/validate.go          backend=firewalld|nftables、family/chain 映射
internal/firewallrules/manager.go           写/删/持久化分派
internal/firewallrules/forward.go           nft DNAT；firewalld DNAT 明确 unsupported
internal/firewallrules/persist.go           firewalld/nftables persist
internal/firewallrules/persist_status.go    新后端状态
internal/firewallrules/backend.go           模式列表与 binary 映射
internal/firewallrules/import.go            导入写/持久化分派
internal/firewallstate/state.go             持久化模式增加 firewalld/nftables
internal/agentcore/firewall_rules_host.go   nft 片段写入、读文件上限
internal/agentcore/api_capabilities_firewall.go / _test.go
internal/agentcore/firewall_state_test.go
internal/agentcore/routes_manifest.go       路由 summary
internal/agentcore/routes_openapi_test.go
docs/design/agent-api.openapi.yaml          重新生成
```

## 8. 测试覆盖

- firewalld 入站 v4/v6：policy 名、target CONTINUE、ingress ANY/egress HOST、
  两条 rich rule、description；
- firewalld 出站：ingress HOST/egress ANY、destination address、drop；
- firewalld 重复 marker：第二次 `addRuleLocked` 返回 `firewall_rule_exists`；
- firewalld 旧版本/未运行：coded unsupported，零 policy；
- nftables/firewalld 二进制缺失：coded unsupported，零主机命令；
- firewalld reload 失败：删除本次 policy 回滚；
- firewalld 同名 policy 含未知 rich rule：拒绝删除；
- firewalld DNAT：coded unsupported；
- nft 入站 v4/v6：表/链、两条 comment、handle、片段；
- nft 重复 marker、注入添加失败后的 handle 清理；
- nft 命令日志中无 `flush`/`delete table`/`delete chain`；
- nft 持久化失败：`saved=false` + warning，不伪装成功；
- nft `/etc/nftables.conf` 未 include：片段写入但 `saved=false`；
- nft DNAT + forward accept：nat/forward 链、`dnat ip to`、增删；
- nft 转发 family 校验；
- 固定 argv 白名单：firewalld/nft 允许形状 + 拒绝 zone/direct/masquerade/
  forward-port/log/flush/delete table/无 marker 规则/shell；
- `PersistStatus` 包含 firewalld/nftables；
- 管理后端切到 nftables：零主机命令、状态持久化、非法模式拒绝；
- firewalld 策略 active 检查：`--info-policy` 首行必须含 `(active)`。

## 9. 验证结果

```text
go test ./internal/firewallrules ./internal/firewallstate ./internal/firewallinventory \
        ./internal/firewall ./internal/api -count=1        PASS
go test ./internal/agentcore -count=1                       PASS
go test ./... -count=1                                      PASS except existing
                                                            internal/backup
                                                            TestCreateAndStageRoundTrip
go build ./...                                              PASS
make build                                                  PASS (bin/saopanel, bin/saopanel-agent)
go run ./internal/tools/lintarch                            0 violations
scripts/gen-openapi                                         PASS
scripts/check-openapi                                       PASS
```

说明：

- `internal/backup TestCreateAndStageRoundTrip` 的既有失败在 P13-1/P13-2/P13-3
  证据中已记录，本任务未修改 `internal/backup`。
- `make build` 会重建 `web/dist` 产出（仓库原有构建流程），本任务没有改前端源码。
- 所有新后端测试都走 fake host，没有在真实主机执行 `firewall-cmd` 或 `nft` 写命令。

## 10. 明确未做 / 下一批

- firewalld DNAT（policy forward-port 与 HOST/ANY 的安全组合未验证，故返回
  unsupported，不用 direct 规则伪造）。
- firewalld `--runtime-to-permanent` 路径（当前统一 `--permanent` + reload）。
- firewalld/nftables 的 enable/disable、系统接管、默认策略修改。
- nftables 持久化片段的自动 include：不修改 `/etc/nftables.conf`；管理员需让
  主配置 include `/etc/nftables.d/`，否则响应明确 `saved=false`。
- 真机/netns E2E：本任务全部 fake host；firewalld 0.9/2.x 与 Windows 无测试主机。
- 导入 firewalld/nftables 文档行：当前导出可读，导入预览会把非 filter 表行标为
  invalid，不静默丢弃；没有在本批次实现互相转换。
- 面板 DB `firewall_rules`、前端页面、部署、`git add`/commit。
