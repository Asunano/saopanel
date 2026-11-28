# Handoff Checkpoint

更新时间: 2026-11-28 00:20
当前目标: 路径模型改造（WP-1～WP-7）已落地，收尾在「发包 + 真机证据」
当前阶段: 收尾（代码、单测、`make ci` 全绿；单根迁移尚未在干净机器上跑过 install.sh）
完成度: WP-1/WP-2/WP-3/WP-4/WP-5/WP-6/WP-7 均已完成；剩发包与真机验收

## 已完成
- 单根 `/opt/saopanel`：`internal/paths`（`Layout`/`Under(root)`、槽位表、`.layout` 版本），
  `--root` 生效、`-data` 为别名；`internal/envpaths` 已删除；lint-arch 第 14 条禁止包外路径字面量
  → commit `d3a86c2`、`357a195`、`a24d09d`
- 部署层：install.sh 建整棵树 + 三处根外软链（units、nginx include、/run），旧布局直接拒绝
  → `840ac57`、`4416496`
- `www-php` 隔离：安装器建号建组、php-fpm 包 `runtime.user`、站点根 `0770|setgid` → `7d546b9`、`e305ec0`、`5eab8b2`
- phpMyAdmin：`kind: files`、`requires` 预检（含宿主接管探测）、`install.render`（blowfish secret）、
  安装前弹窗、数据库页按钮 → `4cd0898`、`29f4531`、`bc4a17d`、`8ca3ea0`、`9e0a457`
- `saopanel paths` / `--check`、启动读 `.layout` → `a24d09d`

## 未完成
- `sao-r4` 的 nginx / php-fpm / phpmyadmin 包要在有 Docker 的机器上重建并渲染清单（本机无 daemon）
- 真机/容器证据：`install.sh` 全链路、三处软链、`www-php` 切换、站点建删回滚
- 远端节点的接管探测（需要 agent 上报能力，协议改动）
- `scripts/accept-*.sh` 只加了路径映射说明，没有改写（它们记录的是旧布局下的验收）

## 关键决策
- 只有一个实根，根外三处由宿主规定的指针（systemd units、host nginx include、/run）
- 不写迁移：0.x 检测到旧布局直接拒绝安装（决策于 2026-11-27）
- 站长账号与执行站点代码的账号分离；面板数据目录 0750 使 `www-php` 读不到
- 测试文件对 lint-arch 第 8/9 条无豁免，对第 14 条豁免（fixture 描述的是它模拟的宿主）

## 恢复入口
- 首读：`docs/design/path-model.md`（布局事实源）→ `docs/plan/08-交接说明（新助手接力）.md`
- 关键命令：`export GOPROXY=https://goproxy.cn,direct` + `taskset -c 0-15 make ci`；
  `./bin/saopanel paths --check`；`go run ./internal/tools/lintarch`
- 验证路径：先 `make ci` 全绿，再在干净机器/容器里跑 `install.sh`

## 阻塞项
- 本机无 Docker：包构建与容器验收都做不了
- 本机到 `proxy.golang.org:443` 不通，Go 依赖必须走 `GOPROXY=https://goproxy.cn,direct`
