# P13 防火墙完整部署 0.7.0-dev

> 2026-12-13。生产 `23.94.128.9`。

## 版本

```text
saopanel       0.7.0-dev
saopanel-agent 0.7.0-dev
commit         9d4a759-dirty
```

备份：

```text
/root/deploy-p13f-backup-20261213-210415/
```

## 生产验证

```text
/healthz 200
nodes_online=1
saopanel active
saopanel-agent active
docker active
login 200
```

防火墙 inventory：

```text
mode=none selected=none conflict=false
ufw installed=false
iptables/ip6tables installed=true active=false
rules=17
warnings:
  iptables 运行时规则未检测到持久化配置
  没有检测到已启用的防火墙后端
```

capabilities：

```text
reads: capabilities/inventory/export/import.preview/persist.status/scan/sync/takeover.preview
writes: rules/forwards/persist/import/backend.switch/enable/disable/ping/takeover
backends: ufw/iptables/ip6tables/firewalld/nftables
management_modes: auto/ufw/iptables/ip6tables/firewalld/nftables
```

只读 takeover preview：

```text
POST /v1/firewall/takeover/preview target=iptables -> 200
snapshots iptables 1749B / ip6tables 18B
guard ports [22] ok
blockers []
```

端口扫描：

```text
POST /v1/firewall/scan -> 200
listeners=5 rules=0
```

未执行任何真实防火墙写、启停或接管；生产仍使用现有 iptables/Docker 规则。

## 测试

```text
go test ./... -count=1        PASS（85 ok）
lintarch                      0 violations
check-openapi                 PASS
web typecheck/lint            PASS
web tests                     450/450 PASS
web build                     PASS
```

## 仍有限制

- 真实主机写规则/接管/启停未执行；仅 fake host + 只读生产验证。
- 系统接管不迁移 DNAT；include_all 复制未管理规则但不删除源规则。
- 未管理规则接管只支持 iptables/ip6tables filter INPUT/OUTPUT；其他后端预览只列原因。
- 主机写入与 agent metadata (`rules.json`) 非同一事务，元数据失败只 warning。
- firewalld runtime-only 规则不可恢复；UFW 预启用回滚可能 partial；nft boot guard 是保守文本检查。
- 未提交工作树，未生成 formal 镜像。

## 证据

P13-inventory-backend.md
P13-inventory-ui.md
P13-rules-core.md
P13-rules-ui.md
P13-operations.md
P13-ops-ui.md
P13-firewalld-nft.md
P13-backend-ui.md
P13-metadata-import.md
P13-takeover.md
P13-final-ui.md
P13-final-deploy.md
