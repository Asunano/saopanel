# P6-4 site/appstore 收口（部分）

> 2026-12-06。site/appstore 默认 agent；panel 后台循环与 AI 工具不再写 `sp_*`。

## 已完成

- `startModules` 在 owner=agent 时跳过 site/appstore `Start`
- `handOverQueue` 在 appstore owner=agent 时跳过 `StartBoot`
- `site.Deps.DisableTools` / `appstore.Deps.DisableTools`
- `cmd` 按 `SiteSource` / `AppstoreSource` 设置
- agent 模式下 AI 工具列表不再包含 site/appstore 的本地工具

## 验证

```text
go test ./... -count=1        PASS
go build / go vet / lintarch  PASS
```

## 未完成

- panel site/appstore legacy 代码/表未删除。
- agent 侧 appstore index/boot 与 site reconciler 的正式 E2E 未跑。
- agent-backed AI tools（通过 BFF/agent API 执行）尚未提供。
