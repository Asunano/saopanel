# Handoff Checkpoint

更新时间: 2026-11-27 21:30
当前目标: AI 助手（M1-C）收尾后，选下一条线：真机验收 / phpMyAdmin Web App / 七个空壳模块
当前阶段: 收尾（代码与单测绿，`make ci` 全绿；真机验收停在 2026-11-19）
完成度: 主线 9/11（M0、M1-A/B/C、M2、M3、M4 数据库已完成；M4 容器与 M5/M6 未开始）

## 已完成
- M1-C AI 助手：provider（BYOK）、工具清单投影、`/api/ai/chat` SSE、loop、历史、前端重建 → commit b98ca6f、45f7f9e、6da2223
- M3 网站 v1.0 与 M4 数据库（只读纳管/管理/用户/备份）→ 证据见 `docs/evidence/M3-*.md`、`M4-*.md`
- 仓库卫生：还原 543 个文件的 CRLF 污染，新增 `.gitattributes`（`text eol=lf`）；lint-arch 3 处违规清零
  （`client_test.go`/`approval_failure_test.go` 拆分，`newHarnessFull` 抽出 `openHarnessStore`）
- `docs/plan/08-交接说明` 与本文档校准到 HEAD `6da2223`

## 未完成
- 真机验收：容器构建 + `install.sh` 12 步全链路，自 2026-11-19 未重跑 → `docs/evidence/M2-release-checklist.md`
- phpMyAdmin Web App 面板侧：manifest 缺 `kind: webapp` / `web:` 字段，`EnsureWebApp` 未实现
  → `docs/design/phpmyadmin-webapp.md`（design only）
- 七个空壳模块：dashboard / monitor / docker / terminal / security / system / settings
- arm64/armv7 实跑、24h 内存浸泡（M6 前）

## 关键决策
- 特权操作在 agent 侧执行，面板不写 /etc/systemd/system（撤销条件：若面板需要自管 unit，先补威胁模型）
- 应用包独立仓库 `saopanel-apps`，面板只读 manifest、不调用发行版包管理器
- 行尾统一 LF 并由 `.gitattributes` 钉死；测试文件同样受 400 行 / 60 行预算约束

## 恢复入口
- 首读文件: `docs/plan/08-交接说明（新助手接力）.md`，然后 `00`（路线）、`01`（架构）
- 关键命令: `export GOPROXY=https://goproxy.cn,direct` + `taskset -c 0-15 make ci`；
  `go run ./internal/tools/lintarch`；`make units-check`
- 验证路径: 先 `make ci` 全绿，再上真机

## 阻塞项
- ssh 到 23.94.128.9 认证阶段被对端关闭（ERR-004，根因未取证）；先建 ControlMaster 复用通道再操作
- 本机到 `proxy.golang.org:443` 不通，Go 依赖必须走 `GOPROXY=https://goproxy.cn,direct`
- 真机上 `systemd` / `ufw` 二进制不在 PATH（旧会话），验收脚本需改用绝对路径或补 PATH
