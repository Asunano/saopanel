# 项目记忆：saopanel

> 本文件是 L3 项目级记忆（规则 / 约束 / 未决项索引），随项目提交。
> 负样本册：`.ai-memory/errors/`（索引 `error_index.md`，生成物）｜正样本册：`.ai-memory/success/`（索引 `success_index.md`，生成物）｜日迹与主题：`.ai-memory/{YYYYMMDD}/`
> 分工：新坑与判断偏差 → `errors/`；已验证做法 → `success/`；本文件只放规则、已核实的项目事实与未决项指针，禁复述单条记录内容。

## 项目事实（2026-11-19 实测）

- 语言/形态：Go 单仓 + Vue3/Vite 前端；模块通过 `internal/core/registry` 注册（Name/Meta/Routes/HTTP/Tools/Resources）。
- 全量自检：`make ci`（= verify-clean test lint-arch lint-web units-check build verify-version）；单项：`go run ./internal/tools/lintarch`、`make units-check`、`node web/scripts/lint-web.mjs`。
- 架构硬约束（lint-arch，`internal/tools/lintarch/main.go:42`）：函数 ≤60 行、控制块嵌套 ≤4；违反即 `lint-arch: N violation(s)` + exit 1。
- 权限边界（M2-A2）：面板进程不写 `/etc/systemd/system`，unit 由 agent 写；`Makefile:94-101` 的 units-check 双向断言此边界。
- 安装形态：静态 tar.gz 包 + 自管 systemd unit，不调用发行版包管理器。

## 未决条目（指针，不重复内容）

- ERR-003 遗留：`internal/ai/loop/catalog_test.go:62` 测试名 `TestSixtyToolsStayUnderSixKB` 与实际 12KB 断言不一致，未修复。
- ERR-004 未取证：`23.94.128.9` ssh 在认证阶段被对端关闭的根因（需服务端 ssh / fail2ban 日志）。
- 真机验收未完成：容器构建 + `install.sh` 全链路，详见 `.ai-memory/handoff.md`。

## 待确认（AI 外推，未经用户确认，禁当规则执行）

- 是否把 `.ai-memory/*/` 加入 `.gitignore`（本次未改动 `.gitignore`）。
