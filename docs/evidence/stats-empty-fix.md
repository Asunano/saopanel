# Docker 空容器 stats 报错修复

> 2026-12-11。生产 `23.94.128.9`，版本 `0.3.2-dev`。

## 现象

Docker 总览在容器为 0 时显示：

```text
资源采样失败
后端不支持这个 Docker 操作：不支持的 Docker 操作
```

## 根因

`agentDocker.Do` 的 switch 漏了 `protocol.DockerActionStatsBatch`；
`/v1/docker/stats` 落到 default，返回 422 `docker_unsupported`。
之前 API 测试用了 fake manager，绕过了真实分派。

## 修复

- `internal/agentcore/docker_tool.go`：把 `DockerActionStatsBatch` 加入 container 分派组。
- 空 ids/空容器返回 `samples: []` 200，而不是 422。
- `DockerContainerCards.vue`：只有存在容器卡片时才显示采样错误横幅；空列表显示空态。
- 回归测试：真实 dockerctl.Client + httptest fake engine，走完整 Do 路径；web 空列表无错误横幅断言。

## 验证

```text
GET agent /v1/docker/stats -> 200
{"samples":[],"read_at":"..."}
go test ./... -count=1        PASS
lintarch                      0 violations
web typecheck/lint/build      PASS
web tests                     352/352 PASS
```

## 部署

```text
saopanel       0.3.2-dev
saopanel-agent 0.3.2-dev
commit         9d4a759-dirty
```

备份：

```text
/root/deploy-stats-backup-20261211-141255/
```

## 注意

- 生产 Docker 当前 0 容器/0 镜像，所以页面显示空态而非错误。
- 未用管理员密码+2FA 做浏览器点击验收。
