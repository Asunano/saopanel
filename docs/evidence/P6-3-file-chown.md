# P6-3 file chown 迁移（部分）

> 2026-12-06。用户要求操作逻辑归 agent。

## 已完成

- agent `POST /v1/files/chown`
  - body `{path,user,group}`
  - 节点侧 `os/user` 解析 UID/GID
  - pipeline `OpChown`（快照/verify/rollback）
  - approval tool `files.chown`
  - 路径 policy 与 Lstat 前置
- BFF 写路由 `/v1/files/chown` -> `files.chown`
- 前端 `chownPath` 从旧 `/api/file/chown` 切到 `/api/v1/files/chown`
- OpenAPI 重新生成（153 routes? 实际 153）
- `web/dist` 重建

## 验证

```text
go test ./... -count=1        PASS
scripts/gen-openapi / check   PASS
go build / lintarch           PASS
web typecheck/lint/build      PASS
```

## 未完成

- 旧 panel `/api/file` 默认 410；file owner=agent 时 AI 工具列表为空（`DisableTools`），不再本地读写。
- file move 仍 panel rename 别名。
- panel file 模块 Start/trash purge 仍在 panel。
- legacy file 表/模块未删。

## 口径

P6-3 未完成；不写“P5/P6 完成”。

## 2026-12-06 file 默认 agent

- `migrate.file` 默认 `agent`；`Config.FileSource()`。
- 默认 `/api/file` -> 410 `deprecated_endpoint`，replacement `/api/v1/files`。
- `panel` 模式才保留旧 module，v1 files -> 503 `module_source_panel`。
- panel `startModules` 在 file owner=agent 时跳过 legacy `Start`（trash purge）。
- 前端文件页与 chown 已全部 v1。
- 测试：`file_source_test.go`，agent 旧 module 410、panel 旧 200/v1 503。

验证：全量 `go test ./...`、build、lintarch 通过。
