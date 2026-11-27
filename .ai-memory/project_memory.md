# 项目记忆：saopanel

> 本文件是 L3 项目级记忆（规则 / 约束 / 未决项索引），随项目提交。
> 负样本册：`.ai-memory/errors/`（索引 `error_index.md`，生成物）｜正样本册：`.ai-memory/success/`（索引 `success_index.md`，生成物）｜日迹与主题：`.ai-memory/{YYYYMMDD}/`
> 分工：新坑与判断偏差 → `errors/`；已验证做法 → `success/`；本文件只放规则、已核实的项目事实与未决项指针，禁复述单条记录内容。

## 项目事实（2026-11-28 实测）

- 语言/形态：Go 单仓 + Vue3/Vite 前端；模块通过 `internal/core/registry` 注册（Name/Meta/Routes/HTTP/Tools/Resources）。
  14 个模块中 7 个有实现（site/database/ai/logs/cron/appstore/file），7 个仍是 M0-2 空壳。
- 安装布局：**只有一个实根 `/opt/saopanel`**；`internal/paths` 是唯一路径来源（`Layout`/`Under(root)`、槽位表、`.layout` 版本）。
  根外只有三处：`/etc/systemd/system/saopanel-*.service`（软链）、`/etc/nginx/conf.d/saopanel.conf`（软链，仅接管宿主 nginx 时）、`/run/saopanel`。
  规格：`docs/design/path-model.md`。
- 全量自检：`make ci`（= verify-clean test lint-arch lint-web units-check build verify-version）；单项：`go run ./internal/tools/lintarch`、`make units-check`、`node web/scripts/lint-web.mjs`、`./bin/saopanel paths --check`。
- 构建前置：本机到 `proxy.golang.org:443` 不通，必须 `export GOPROXY=https://goproxy.cn,direct`；本机 `cpu0-15` 是 P-core，构建一律 `taskset -c 0-15`。
- 架构硬约束（lint-arch，14 条，`internal/tools/lintarch/main.go`）：文件 ≤400 行、函数 ≤60 行、嵌套 ≤4（测试无豁免）；
  第 14 条：`internal/paths` 之外不得出现根路径字面量（测试豁免）。
- 账号：`saopanel`（面板 + nginx）与 `www-php`（php-fpm 与站点 PHP）分离；`state/` 0750 使 `www-php` 读不到面板 DB/密钥。
  应用用 manifest 的 `runtime.user` 声明自己的账号，安装器只按名字使用、不创建。
- 应用形态：`kind` 为空/systemd ＝ 服务；`kind: files` ＝ 只有文件（phpMyAdmin），无 unit/端口探测/配置测试，
  用 `ports` 声明被服务的端口、`requires` 声明依赖、`install.render` 渲染带密钥的配置。
- 前端产物 `web/dist/` 随仓库提交（`go:embed`）；改前端必须 `pnpm build` 后一起提交。

## 未决条目（指针，不重复内容）

- 包发布：`sao-r4` 的 nginx/php-fpm/phpmyadmin 需在有 Docker 的机器上重建并渲染清单（本机无 daemon）。
- 真机证据：单根迁移尚未在干净机器/容器上跑过 `install.sh`（软链、属主、`www-php` 切换）。
- 远端节点接管：宿主自带的 nginx/PHP/MySQL 目前只对「面板所在主机」生效，远端节点需 agent 上报能力（协议改动）。
- `scripts/accept-*.sh` 记录的是旧布局下的验收，只加了路径映射说明，未改写。
- ERR-004 未取证：`23.94.128.9` ssh 在认证阶段被对端关闭的根因。

## 待确认（AI 外推，未经用户确认，禁当规则执行）

- 是否把 `.ai-memory/*/` 加入 `.gitignore`（至今未改动 `.gitignore`）。
- `saopanel-apps` 是否补 `build-phpmyadmin.yml`。
