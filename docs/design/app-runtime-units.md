# Manifest-driven app runtime units

状态：S4.0 设计，配合 `feat/app-runtime-units`。只改 app installer，不改
site runtime / S4 PHP 站点集成。

## 1. 目标

`internal/jobs/appinstall` 不再假设每个 app 都是 nginx。unit、pre-install
config test、`current` 可用性检查和 Start 检查都从 manifest 的 `runtime`
块读取。

## 2. manifest 形状

```yaml
runtime:
  kind: systemd
  executable: sbin/nginx
  args: ["-c", "{prefix}/conf/nginx.conf", "-p", "{prefix}"]
  test_args: ["-t", "-c", "{prefix}/conf/nginx.conf", "-p", "{prefix}"]
  reload_signal: HUP
  capabilities: [net_bind_service]
```

- `executable` 是相对 app version prefix 的干净路径。
- `{prefix}` 在 `args` / `test_args` 中展开为绝对 version prefix。
- `reload_signal` 只允许 `HUP`、`USR1`、`USR2`、`QUIT`、`TERM`。
- `capabilities` 目前只开放 `net_bind_service`，映射为
  `CAP_NET_BIND_SERVICE`。
- 不允许绝对 executable、`..`、空 segment、反斜杠、冒号或未知 placeholder。

## 3. unit 生成

`unitBody` 生成：

- `ExecStart=<prefix>/<executable> <args>`
- `ExecStartPre=<prefix>/<executable> <test_args>`（有 test_args 时）
- `ExecReload=/bin/kill -<signal> $MAINPID`（有 reload_signal 时）
- `RuntimeDirectory=<path>`（有 runtime_directory 时；systemd 创建 `/run/<path>` 并交给服务账号）
- `WorkingDirectory=<prefix>`
- `AmbientCapabilities` / `CapabilityBoundingSet` 只来自 runtime capabilities
- `User=saopanel`、`Group=saopanel`、`Type=simple`、无 PIDFile

## 4. 旧 manifest 兼容策略

旧的标量形式：

```yaml
runtime: systemd
```

仍能被 store 加载，避免升级面板后 manifest 目录整体不可读。它没有
`runtime.executable`，所以 install/upgrade 会在下载前返回
`runtime_missing`；已安装的 app 继续运行。需要安装或升级时，app manifest
必须重新渲染为 mapping 形式。

`saopanel-apps` 的 nginx manifest 已迁移到新字段；这不是靠
`if m.ID == "nginx"` 的兼容分支。

## 5. 测试

- nginx unit：ExecStartPre/ExecStart/ExecReload/capability。
- 假 php-fpm unit：不同 executable、args、USR2、无 capability，且没有 nginx。
- 非法 executable：绝对路径、`..`、内部 `..`、空。
- 未知 reload signal、未知 capability、未知 arg placeholder。
- 旧 scalar runtime：Load 成功，Install 返回 `runtime_missing`，且不下载。

## 6. 不做

- 不安装 PHP-FPM，不创建 PHP pool。
- 不接 site runtime，不碰 S3 证书、不碰 S5 备份。
- 不把 app 专属逻辑写回 installer。
