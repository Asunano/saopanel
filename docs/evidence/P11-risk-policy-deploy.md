# Compose 风险提示策略部署 0.4.3-dev

> 2026-12-12。生产 `23.94.128.9`。

## 用户决策

不要让安全策略阻止用户使用 Compose；只显示风险提示。

## 新策略

### 保留硬错误（结构/运维约束）

- YAML 解析失败
- 没有 services / 空文件
- 超过 64 services
- 超过 128 KiB
- 项目名无效
- 项目目录路径越界/受保护目录
- 相对 bind/构建路径穿越项目目录

### 允许并警告

- `privileged: true`
- `cap_add`（所有 capability）
- `devices`
- `network_mode/pid/ipc/userns_mode: host`
- `/var/run/docker.sock` bind
- `www/data` 之外的绝对 bind
- 项目目录外的 build context / 远程 context

警告包含 service + key，例如：

```text
服务 3xui: cap_add（授予容器额外内核能力）
```

## UI/API

- 保存结果新增 `warnings[]`
- 项目列表新增 `warnings[]`
- Compose 表单预览标题改为“风险提示（不会阻止保存）”
- 保存按钮不再因风险配置禁用
- 保存成功后用 warning toast 显示后端 warnings

## 部署

```text
saopanel       0.4.3-dev
saopanel-agent 0.4.3-dev
```

备份：

```text
/root/deploy-risk-backup-20261212-112923/
```

## 验证

```text
go test ./... -count=1        PASS（84 ok）
lintarch                      0 violations
web typecheck/lint             PASS
web tests                     366/366 PASS
web build                     PASS
docker compose v2.24.7        available
```

## 注意

- 这是管理员/root 面板；允许危险 Compose 配置意味着用户可选择接近宿主的权限。
- 生产 UI 点击验收仍受管理员 2FA 限制；前端契约/构建和后端测试已通过。
- 旧 `/var/lib/docker` 仍保留用于回滚。
- 工作区未提交。
