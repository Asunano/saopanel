# P5 实施总览（进行中）

> 2026-12-06。P5 尚未完成。2026-12-06 用户决策：**保留 legacy 功能，P5c 部分收口，P5d 不把
> 「legacy 删除」当作 P5 完成条件**。本文件汇总已落地事实与剩余项，不替代 P5a/P5b/P5c 细节。

## 1. 阶段状态

| 阶段 | 状态 | 证据 |
|---|---|---|
| P5a 身份/凭据 | 基础完成 | `P5a-implementation.md`、`P5a-enroll.md`、`P5a-nct.md` |
| P5b 多客户端只读 | 基础完成 | `P5b-implementation.md`、`P5b-jwt.md`、`P5b-second-panel.md` |
| P5c 旧模块/表删除 → **按用户决策部分收口** | site/appstore/redis/system 四域开关已接；旧模块/表保留 | `P5c-implementation.md`、`P5c-appstore.md` |
| P5d 收尾/验收 | 未开始（范围已调整，见 §3） | — |

## 2. 决策（2026-12-06）

1. **保留 legacy 功能**：Docker build/load/host-install、cron root、database trash/schema/query、
   file chown、logs lifecycle/panel-backups 的旧模块与旧表全部保留。
2. **P5c 不删旧模块/表**：只交付已接线的 `migrate.<module>` 四域单源开关；其余 legacy 不再追删。
3. **P5d 不以「legacy 删除」为 P5 完成条件**：P5d 范围＝fixture/reset、OpenAPI 对齐、
   双节点/多 panel E2E、安全/回滚、测试矩阵、P5 报告。
4. **口径**：P5c 为「按用户决策收口」；不写「P5c 完成」「P5 完成」。

## 3. 已落地

### P5a

- `enr_`/`nct_` 仓储，SHA-256 存储、一次性消费、60s retiring。
- panel API：enroll/rotate/revoke/retire；审计不含 secret。
- `/agent` 三路：global/nct/enr；enrollment 发 Welcome nct；agent 原子写 token；重连 nct。
- enrollment 新节点 `mode=native`。
- E2E：enr -> nct -> 重连；重放 4401。

### P5b

- `panel_client_keys` 仓储、`pkg/clientjwt`。
- agent `client_keys.json` + 只读 JWT；非 GET/HEAD 403。
- BFF `SetReadOnly`、全 `ProxyRequest.NodeID`、ErrReadOnly 403。
- 第二 panel E2E：共享 DB/panel key，B inventory/apps 200、refresh 403；无 `client_keys` 日志泄露。

### P5c（按决策收口）

- 四域单源开关：`site`、`appstore`、`redis`、`system`（`migrate.<module>`；`migrate.appstore`/
  `migrate.site` 分别压过旧写法 `appstore.source`/`site.source`，冲突启动失败）。
- agent 模式旧 `/api/<module>` 一律 410 `deprecated_endpoint` 并给 replacement；panel 模式
  v1 只读面 503 `module_source_panel`（`internal/api/router.go:262-277`、
  `internal/api/nodes_proxy.go:58`）。
- appstore 三态 E2E：`scripts/accept-p5c-appstore.sh`（agent -> panel -> agent）。
- 其余 legacy（Docker/cron/database/file/logs 等）**保留**，不加 flag、不删代码、不删表。

## 4. 剩余（P5d 及 P6 输入）

1. **P5d-1** fixture/reset CLI（panel + agent，`--reset/--seed`），数据清单按保留旧表的实际 schema 写。
2. **P5d-2** OpenAPI 对齐（agent 路径/认证/错误码、route/spec 漂移测试）。
3. **P5d-3** Docker + 双节点 + 多 panel E2E（两容器独立 node id、enrollment、A 写 B 读、吊销、重启）。
4. **P5d-4** 安全/回滚演练（token 不进日志/ps/审计、文件模式、重放/过期、全局 token 截止、1C1G）；
   删除恢复演练取消，改为 legacy 保留下的备份恢复。
5. **P5d-5** 自动化测试矩阵 + `scripts/accept-p5.sh`。
6. **P5d-6** P5 总验收报告（完成定义逐条证据 + 偏差 + P6 门禁）。
7. `client_keys.json` 自动部署/热加载。
8. 跨主机 transport（P6）。
9. 长任务 job 化、nginx TLS/ACME。

**不在 P5 完成判据内**（本次决策明确）：旧模块删除、旧 `/api/<module>` 路由删除、旧 panel
领域表 DROP、`internal/jobs` 拆分、AI 工具目录脱旧 registry。对应计划 §6.1：第 8 条「九域两态」
缩为四域，第 9 条「删除」作废，第 10 条「AI capabilities」不再是完成条件。site/redis/system
目前只有单测、没有 E2E 脚本，是否补容器级两态验证由 P5d-3 决定。

## 5. 口径

- 不得表述为「P5 完成」或「P4 全部完成」。
- P5c 只写「按用户决策部分收口」；「旧模块/旧表仍在」不是 P5 未完成的理由。
