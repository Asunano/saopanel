<script setup lang="ts">
import { StatusTag } from '../../../components/ui'
import type { ChatItem, PendingApproval } from '../../../composables/useChatStream'

defineProps<{
  model: string
  node: string
  pending: PendingApproval | null
  tools: ChatItem[]
}>()

function statusTone(status?: string): 'success' | 'danger' | 'warning' | 'neutral' | 'info' {
  if (status === 'ok') return 'success'
  if (status === 'failed') return 'danger'
  if (status === 'running') return 'info'
  if (status === 'proposed') return 'warning'
  return 'neutral'
}

function statusText(status?: string): string {
  switch (status) {
    case 'ok':
      return '完成'
    case 'failed':
      return '失败'
    case 'running':
      return '执行中'
    case 'denied':
      return '已拒绝'
    default:
      return '等待确认'
  }
}

function riskText(risk?: string): string {
  if (risk === 'destructive') return '破坏性'
  if (risk === 'write') return '写操作'
  return '只读'
}
</script>

<template>
  <aside class="context-pane" aria-label="对话上下文">
    <h2 class="context-title">上下文</h2>
    <dl class="facts">
      <div class="fact">
        <dt>当前模型</dt>
        <dd :title="model">{{ model || '未配置' }}</dd>
      </div>
      <div class="fact">
        <dt>执行节点</dt>
        <dd :title="node">{{ node }}</dd>
      </div>
    </dl>

    <section v-if="pending" class="block">
      <div class="block-head">
        <h3>等待审批</h3>
        <StatusTag tone="warning" text="需人工确认" dot />
      </div>
      <p class="tool-name"><code>{{ pending.tool }}</code></p>
      <p class="meta">风险：{{ riskText(pending.risk) }}</p>
      <p v-if="pending.node" class="meta">节点：{{ pending.node }}</p>
    </section>

    <section v-if="tools.length" class="block">
      <h3>最近工具</h3>
      <ul class="tool-list">
        <li v-for="tool in tools" :key="tool.id" class="tool-row">
          <code class="tool-name" :title="tool.name">{{ tool.name || '工具调用' }}</code>
          <StatusTag :tone="statusTone(tool.status)" :text="statusText(tool.status)" />
        </li>
      </ul>
    </section>
  </aside>
</template>

<style scoped>
.context-pane {
  display: flex;
  min-width: 0;
  min-height: 0;
  flex-direction: column;
  gap: var(--sp-16);
  overflow-y: auto;
  padding: var(--sp-16);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-large);
  background: var(--color-bg-1);
}

.context-title {
  margin: 0;
  color: var(--color-text-1);
  font-size: var(--fs-section);
  font-weight: 600;
}

.facts {
  display: flex;
  flex-direction: column;
  gap: var(--sp-12);
  margin: 0;
}

.fact {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-4);
}

dt {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

dd {
  margin: 0;
  overflow-wrap: anywhere;
  color: var(--color-text-1);
  font-size: var(--fs-body);
  font-weight: 500;
}

.block {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-8);
  padding-top: var(--sp-12);
  border-top: 1px solid var(--color-border-2);
}

.block h3 {
  margin: 0;
  color: var(--color-text-1);
  font-size: var(--fs-body);
  font-weight: 600;
}

.block-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--sp-8);
}

.meta {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.tool-list {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
  margin: 0;
  padding: 0;
  list-style: none;
}

.tool-row {
  display: flex;
  min-width: 0;
  align-items: center;
  justify-content: space-between;
  gap: var(--sp-8);
}

.tool-name {
  min-width: 0;
  overflow: hidden;
  color: var(--color-text-2);
  font-size: var(--fs-hint);
  text-overflow: ellipsis;
  white-space: nowrap;
}
</style>
