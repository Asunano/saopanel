# 项目记忆：saopanel

> 本文件是 L3 项目级记忆（规则 / 约束 / 未决项索引），随项目提交。
> 负样本册：`.ai-memory/errors/`（索引 `error_index.md`，生成物）｜正样本册：`.ai-memory/success/`（索引 `success_index.md`，生成物）｜日迹与主题：`.ai-memory/{YYYYMMDD}/`
> 分工：新坑与判断偏差 → `errors/`；已验证做法 → `success/`；本文件只放规则、已核实的项目事实与未决项指针，禁复述单条记录内容。

## 项目事实（2026-11-27 实测）

- 语言/形态：Go 单仓 + Vue3/Vite 前端；模块通过 `internal/core/registry` 注册（Name/Meta/Routes/HTTP/Tools/Resources）。
  14 个模块中 7 个有实现（site/database/ai/logs/cron/appstore/file），7 个仍是 M0-2 空壳。
- 全量自检：`make ci`（= verify-clean test lint-arch lint-web units-check build verify-version）；单项：`go run ./internal/tools/lintarch`、`make units-check`、`node web/scripts/lint-web.mjs`。
- 构建前置：本机到 `proxy.golang.org:443` 不通，必须 `export GOPROXY=https://goproxy.cn,direct`；本机 `cpu0-15` 是 P-core，构建一律 `taskset -c 0-15`。
- 架构硬约束（lint-arch，13 条，`internal/tools/lintarch/main.go:41`）：文件 ≤400 行、函数 ≤60 行、控制块嵌套 ≤4；
  **测试文件无豁免**；违反即 `lint-arch: N violation(s)` + exit 1。
- 行尾：`.gitattributes` 钉死 `* text=auto eol=lf`；工作区若出现 500+ 文件的「全量修改」，先查 CRLF 而不是查逻辑。
- 权限边界（M2-A2）：面板进程不写 `/etc/systemd/system`，unit 由 agent 写；`Makefile` 的 units-check 双向断言此边界。
- 安装形态：静态 tar.gz 包 + 自管 systemd unit，不调用发行版包管理器。
- 前端产物 `web/dist/` 随仓库提交（`go:embed`）；改前端源码必须重建 dist 才算改完。

## 未决条目（指针，不重复内容）

- ERR-004 未取证：`23.94.128.9` ssh 在认证阶段被对端关闭的根因（需服务端 ssh / fail2ban 日志）。
- 真机验收未完成：容器构建 + `install.sh` 全链路自 2026-11-19 未重跑，详见 `.ai-memory/handoff.md`。
- phpMyAdmin Web App 面板侧未实现：`internal/appstore/manifest/manifest.go` 无 `Kind`/`Web` 字段，
  `Validate()` 强制 `Runtime`，加载不了 `saopanel-apps` 已渲染的 `kind: webapp` 清单。
- ERR-003 已消解：`catalog_test.go` 已改名为 `TestCatalogueFitsTheTier` 并改用 `loop.CatalogueBudget`，不再是写死阈值。

## 待确认（AI 外推，未经用户确认，禁当规则执行）

- 是否把 `.ai-memory/*/` 加入 `.gitignore`（至今未改动 `.gitignore`）。
- `saopanel-apps` 是否补 `build-phpmyadmin.yml`（当前 CI 只有 `build-app.yml`、`build-php-fpm.yml`）。
