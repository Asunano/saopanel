# Handoff Checkpoint

更新时间: 2026-11-19 21:05
当前目标: saopanel M2-A2 真机验收（应用商店安装全链路）
当前阶段: 验证
完成度: 主线 4/5（代码与单测绿；真机验收未完成）

## 已完成
- 面板与 agent 的 unit 权限分离，units-check 双向断言通过 → `make units-check` / commit a671110
- appstore 安装改为 jobs 队列 + 懒回收，单测通过 → `go test ./internal/...` / commit 61398e9、0d979e1

## 未完成
- 真机安装验收：容器构建 + install.sh 全链路 → 见 docs/plan 里的验收清单
- catalog_test.go 测试名与 12KB 断言不一致 → internal/ai/loop/catalog_test.go:62,77-78

## 关键决策
- 特权操作在 agent 侧执行，面板不写 /etc/systemd/system（撤销条件：若面板需要自管 unit，先补威胁模型）

## 恢复入口
- 首读文件: docs/plan/（00-08）、cmd/saopanel/services.go
- 关键命令: `make ci`、`go run ./internal/tools/lintarch`、`make units-check`
- 验证路径: 先 `make ci` 全绿，再上真机

## 阻塞项
- ssh 到 23.94.128.9 认证阶段被对端关闭（根因未取证）；先建 ControlMaster 复用通道再操作
- 真机上 `systemd` / `ufw` 二进制不在 PATH（会话 1445），验收脚本需改用绝对路径或补 PATH
