# AI 助手：回复中刷新不丢内容（2026-12-10）

## 根因

`web/src/composables/useChatStream.ts` 的 transcript 是模块内 `ref`，整页刷新后模块重新初始化；持久历史只在 `state` 进入 `done/error/idle` 时由 `views/ai/useAiChatPage.ts` 保存。因此流式中刷新时，服务端 SSE 已断开、客户端也没有落盘，已收到的回复直接消失。

## 修复（服务端为主，浏览器兜底）

### 服务端草稿

- 迁移 `0051_ai_conversation_status.sql` 增加 `ai_conversations.status`；
- `internal/modules/ai/transcript.go` 在 SSE 适配层累积 delta/tool 事件，每 500ms upsert 到历史表，状态 `streaming`；
- `done/error` 在发送终态帧前落盘；连接断开/刷新由 `finish("interrupted")` 落盘；
- `/approve` 继续写同一会话草稿（`SessionForApproval`）。

### 浏览器兜底

- 新增 localStorage 草稿 `saopanel.ai.draft.v1`：
  - 消息、增量、工具、审批、状态变化后 350ms 节流保存；
  - `beforeunload` 与 `visibilitychange=hidden` 同步 flush；
  - 保存会话 id、items、pending 审批、模型、最后用户消息、节点/附件；
  - 最多 80 条、正文 100k 字符、参数 40k 字符，24h TTL。
- 页面挂载 `restoreDraft()`：
  - 仅在模块状态为空（真正刷新）时恢复，路由往返不会覆盖正在运行的流；
  - `connecting/streaming` → 状态 error + “回复已中断”提示，保留已收到内容；
  - `waiting_approval` → 恢复审批弹窗；
  - 运行中的工具卡标记 failed，避免一直转圈。
### 审批弹窗

- 审批弹窗修复：
  - `decide()` 的 `run()` 抛异常时回滚 `sentDecisions` 和审批状态，不再出现“点击无反应、只能刷新”；
  - 弹窗允许右上角关闭，关闭等同拒绝。

## 部署

```text
版本   0.2.0-dev（built 2026-12-10T16:06:25Z）
备份   /root/deploy-backup-20261211-000830
验证   healthz 200、nodes_online=1、db=ok、panel/agent active
```

本地：`lint-web` 0、`340/340` frontend tests、Go `internal/ai/history`/`internal/ai/loop`/`internal/modules/ai` 通过、`typecheck` 通过、`pnpm build` 成功。

### 验证草稿

新增 `internal/modules/ai/transcript_test.go`：delta 落盘、done 状态、canceled 状态保留已生成内容。

### UI

AI 对话已按专注方案收窄到 760px，并在聊天头部增加“执行面板”按钮，右侧以 `ChatDrawer` 打开模型/节点/最近工具/待审批。

## 边界

这是“保留已收到的内容”，不是断线续传。SSE 断开后服务端是否继续执行取决于后端；若要真正续传，需要服务端保存事件序号并支持重连回放。

## UI 方案

- 审查：`docs/design/ai-assistant-ui-review.md`
- 提案：`docs/design/proposals/ai-assistant-ui.html`（A 专注 / B 工作台 / C 指挥台，桌面/手机切换）
