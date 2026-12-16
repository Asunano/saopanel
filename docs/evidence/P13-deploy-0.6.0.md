# P13 防火墙 0.6.0-dev 部署

> 2026-12-13。生产 `23.94.128.9`。

## 版本

```text
saopanel       0.6.0-dev
saopanel-agent 0.6.0-dev
commit         9d4a759-dirty
```

备份：

```text
/root/deploy-p13-backup-20261213-192320/
```

## 已部署能力

- 只读防火墙清单：
  - UFW / iptables / ip6tables / firewalld / nftables
  - 默认策略、规则、DNAT、Docker 端口、冲突
- UFW + iptables/ip6tables 规则 CRUD
- firewalld / nftables 写规则（专用 policy/table）
- DNAT 增删（iptables/ip6tables/nftables；UFW/firewalld 明确不支持）
- 持久化保存/状态
- 端口扫描
- JSON 导出、导入预览/应用
- marker 同步报告
- 管理后端切换（仅面板写目标，不系统接管）
- UFW 启停、ping
- 前端 1Panel 风格页面：状态、默认策略、规则表、DNAT、Docker、工具条、弹窗

## 生产验证

```text
/healthz 200
version=0.6.0-dev
nodes_online=1
saopanel active
saopanel-agent active
docker active

GET /v1/firewall/inventory 200
backends:
  ufw installed=false active=false
  iptables installed=true active=false
  ip6tables installed=true active=false
  firewalld/nftables false
defaults:
  iptables INPUT/OUTPUT/FORWARD ACCEPT
rules 17
warnings:
  iptables 运行时规则未检测到持久化配置
  没有检测到已启用的防火墙后端
GET /v1/firewall/capabilities 200 writes.rules=true
login 200
```

## 未完成/限制

- **系统接管切换**（停用当前防火墙、启用目标）未实现；当前只有“管理后端”切换。
- firewalld/nftables 写路径只做 fake host 测试，未在真实 firewalld/nft 主机验证。
- 面板 DB 规则时间/分组/状态未持久化；备注在系统注释，时间列暂缺。
- 导入未完全支持 DNAT/全量系统规则迁移预览。
- 默认策略修改、iptables 全局启停不支持（按决策）。
- 真实防火墙写 E2E 未执行；生产只有只读 inventory 验证。
- 未提交工作树。

## 测试

```text
go test ./... -count=1        PASS（85 ok）
lintarch                      0 violations
check-openapi                 PASS
web typecheck/lint            PASS
web tests                     431/431 PASS
web build                     PASS
```
