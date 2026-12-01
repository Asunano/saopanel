# M4 spike: database inventory and container detection

> **Superseded（2026-11-28）**：本 spike 的"只读纳管 + 容器检测"范围已被
> `docs/plan/09-方向修正-服务器直接接管.md` 取代。当前数据库主路径是 server-first 全生命周期；
> 容器是 M6 独立轨道。本文仅保留为历史设计记录。

状态：设计草案。没有 M4 产品代码，也没有修改 M3 的站点、证书、PHP runtime
或备份语义。

## 1. 范围

M4 首版只做两件事：

1. **database**：发现并只读纳管已有数据库，提供数据契约、只读查询、工具、
   API 和 UI。
2. **container**：检测容器运行时和容器状态，不接管、不重启、不修改现有
   容器。

不包含：

- 数据库写入、迁移、建库、删库；
- 容器编排、docker compose 接管、容器重启/停止；
- 证书、PHP-FPM、备份功能的重新实现；
- 远程 agent、多节点编排。

## 2. Database：已有数据库只读纳管

### 2.1 发现与连接

- 发现来源必须是显式的：操作员输入 socket/DSN 或选择本地已知 socket；
  不扫描密码文件，不读取 shell history。
- 连接使用只读账号或只读连接参数；首版不保存明文密码，不把密码写入日志、
  API 响应或数据库。
- 连接探测有超时和小结果集上限；失败不阻塞面板启动。
- SQLite 只允许打开本地文件，文件必须位于配置允许的目录，不跟随逃逸
  symlink。

### 2.2 数据契约

只读纳管的稳定输出：

```json
{
  "engine": "sqlite|mysql|postgres",
  "database": "name",
  "tables": [
    {"name": "t", "columns": 3, "rows_estimate": 123}
  ],
  "readonly": true
}
```

- 行数、schema、索引和大字段预览都有硬上限。
- 预览只返回脱敏后的样例；密码、token、私钥列按列名和值模式双重脱敏。
- 查询结果最多返回固定行数/字节数；截断必须显式标注。
- 所有查询有超时和取消路径。

### 2.3 工具、API、UI

首版工具只读：

```text
database.list     列出已注册数据库
database.schema   读取表/列/索引摘要
database.preview  读取脱敏样例
database.query    只读 SELECT，限制行数/时间
```

写查询、DDL、事务提交和数据库管理不在首版。未来写操作必须走审批、审计和
明确的目标库/表规则。

API 只暴露已注册数据库 id，不接受任意 DSN；UI 提供数据库列表、schema 树、
只读 SQL 预览和脱敏结果。连接失败在卡片上显示，不把驱动错误原样带回浏览器。

### 2.4 安全边界

- 数据库进程不因面板启动而启动/停止。
- 面板不读取 `~/.my.cnf`、`.pgpass` 等凭据文件。
- 不使用 root/superuser 账号作为默认。
- 查询结果和日志都不包含密码/token/私钥。
- 只读不是“靠 SQL 关键字猜”：连接层和数据库权限都要限制。

## 3. Container：只检测，不接管

- 只读取 Docker/Podman 的只读状态（CLI 或只读 socket），列出容器 id、镜像、
  状态、端口和健康状态。
- 不执行 start/stop/restart/exec/rm，不写 compose，不修改网络或挂载。
- 只展示本机已有容器；不把容器当作 M3 站点、备份或证书的替代管理面。
- 没有 Docker/Podman 时明确显示 unavailable，不影响其他模块。
- 需要的权限、socket 路径和 SELinux/AppArmor 边界在实现前单独评审。

## 4. 与 M3 的边界

- M4 不读取或修改 `sp_sites`、`sp_site_versions`、`sp_site_certificates`、
  `sp_site_backups` 的业务语义。
- M4 的数据库纳管不能复用 M3 备份 provider 去写库；备份仍只处理
  `site-conf` 和 `/www/<id>`。
- M4 的容器检测不操作 M3 的 nginx/php-fpm app unit。
- M3 的站点、证书、备份 evidence 不因 M4 spike 改变。

## 5. 实现前检查清单

- 确定只读连接的错误模型和超时；
- 确定 SQLite 文件路径允许目录；
- 确定脱敏列规则和结果上限；
- 确定 docker socket 只读方案；
- 确定 UI 空状态/不可用状态；
- 用独立模块和独立 migration，避免触碰 M3 表；
- 所有写能力另开设计，不混入 M4.0。

## 6. 验收草案（未来）

```text
database: 已有只读数据库列表、schema、脱敏预览、截断、超时、无写操作
container: 只检测状态，进程/容器未被启停，Docker 不可用时明确 unavailable
```

本文件不改变当前 M3 发布范围。
