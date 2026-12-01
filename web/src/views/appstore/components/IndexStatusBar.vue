<script setup lang="ts">
import { computed } from 'vue'
import { UiAlert, UiTag } from '../../../components/ui'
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

    <div v-if="status.last_error" class="error-row">
      <UiAlert type="error" title="索引读取或刷新失败">
        <span v-if="status.last_error_code" class="mono code">{{ status.last_error_code }}</span>
        <span>{{ status.last_error }}</span>
      </UiAlert>
    </div>
  </section>
</template>

<style scoped>
.index-bar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8) var(--sp-24);
  padding: var(--sp-12) var(--sp-16);
  border: 1px solid var(--color-border-2);
  border-radius: var(--sp-8);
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
}

.source {
  max-width: 420px;
}

.mono {
  font-family: var(--font-family-code);
  overflow-wrap: anywhere;
}

.code {
  display: block;
  margin-bottom: var(--sp-4);
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.error-row {
  flex: 1 1 100%;
}

@media (max-width: 720px) {
  .source {
    max-width: 100%;
  }
}
</style>
