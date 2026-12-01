<script setup lang="ts">
import { computed } from 'vue'
import { UiTag } from '../../../components/ui'
import type { AppIndexStatus } from '../../../api/appstore'

const props = defineProps<{ status: AppIndexStatus }>()

const label = computed(() => {
  if (props.status.mode === 'signed') return { text: '已签名', color: 'green' }
  if (props.status.mode === 'unconfigured') return { text: '未配置', color: 'orange' }
  return { text: '本地', color: 'gray' }
})

const pendingRefresh = computed(
  () => props.status.configured && !props.status.cached && !props.status.last_error,
)

function dateText(raw: string): string {
  if (!raw) return '—'
  const value = new Date(raw)
  if (Number.isNaN(value.getTime())) return raw
  return value.toLocaleString('zh-CN', { hour12: false })
}
</script>

<template>
  <section class="index-bar" aria-label="应用索引状态">
    <div class="identity">
      <strong>应用索引</strong>
      <UiTag :color="label.color" size="small">{{ label.text }}</UiTag>
      <span v-if="pendingRefresh" class="hint">已配置，等待首次刷新</span>
      <span v-else-if="status.mode === 'local' && !status.configured" class="hint">
        使用面板内置清单
      </span>
    </div>

    <div class="meta">
      <span v-if="status.source && status.source !== 'local'" class="source" :title="status.source">
        来源 <span class="mono">{{ status.source }}</span>
      </span>
      <span v-if="status.generated_at">生成 {{ dateText(status.generated_at) }}</span>
      <span v-if="status.last_refresh_at">刷新 {{ dateText(status.last_refresh_at) }}</span>
      <span v-if="status.cached">{{ status.manifest_count }} 个应用</span>
    </div>

    <details v-if="status.last_error" class="error-row">
      <summary>索引错误</summary>
      <p>
        <span v-if="status.last_error_code" class="mono code">{{ status.last_error_code }}</span>
        <span>{{ status.last_error }}</span>
      </p>
    </details>
  </section>
</template>

<style scoped>
.index-bar {
  display: grid;
  grid-template-columns: minmax(0, auto) minmax(0, 1fr);
  align-items: center;
  gap: var(--sp-8) var(--sp-24);
  padding: var(--sp-8) var(--sp-12);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-medium);
  background: var(--color-bg-2);
}

.identity,
.meta {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-4) var(--sp-12);
}

.identity {
  gap: var(--sp-8);
}

.meta {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  justify-content: flex-end;
}

.source {
  max-width: 420px;
}

.mono {
  font-family: var(--font-family-code);
  overflow-wrap: anywhere;
}

.code {
  margin-right: var(--sp-8);
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.error-row {
  grid-column: 1 / -1;
  color: rgb(var(--danger-6));
  font-size: var(--fs-hint);
}

.error-row summary {
  cursor: pointer;
  font-weight: 500;
}

.error-row p {
  margin: var(--sp-8) 0 0;
  overflow-wrap: anywhere;
}

@media (max-width: 900px) {
  .index-bar {
    grid-template-columns: minmax(0, 1fr);
  }

  .meta {
    justify-content: flex-start;
  }

  .source {
    max-width: 100%;
  }
}
</style>
