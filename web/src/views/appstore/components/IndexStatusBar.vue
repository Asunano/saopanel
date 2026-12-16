<script setup lang="ts">
import { computed } from 'vue'
import { UiButton, UiCollapse, UiCollapseItem, UiTag } from '../../../components/ui'
import type { AppIndexStatus } from '../../../api/appstore'

const props = defineProps<{ status: AppIndexStatus; refreshing?: boolean }>()
const emit = defineEmits<{ (e: 'refresh'): void }>()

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

    <!-- Only a configured signed index can be refreshed. When it is not
         configured the bar offers no disabled button: StoreNotices explains
         what to set instead. -->
    <div v-if="status.configured" class="action">
      <UiButton type="primary" size="small" :loading="refreshing" @click="emit('refresh')">
        更新索引
      </UiButton>
    </div>

    <!-- The last error is a disclosure across the whole bar. Arco's collapse
         replaces the native details element: UiCollapseItem gives its header
         the Enter/Space a summary answered, and borderless keeps a second box
         out of the status row. -->
    <UiCollapse v-if="status.last_error" class="error-row" :bordered="false">
      <UiCollapseItem value="error" header="索引错误">
        <p>
          <span v-if="status.last_error_code" class="mono code">{{ status.last_error_code }}</span>
          <span>{{ status.last_error }}</span>
        </p>
      </UiCollapseItem>
    </UiCollapse>
  </section>
</template>

<style scoped>
.index-bar {
  display: grid;
  grid-template-columns: minmax(0, auto) minmax(0, 1fr) auto;
  align-items: center;
  gap: var(--sp-8) var(--sp-24);
  padding: var(--sp-8) var(--store-gutter, var(--sp-16));
  border-bottom: 1px solid var(--color-border-2);
  background: var(--color-fill-1);
  /* The card grid below is a scroll container with the same stable gutter, so
     this fixed row ends on the same right edge as the filter row and cards. */
  overflow: hidden;
  scrollbar-gutter: stable;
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

.action {
  display: flex;
  align-items: center;
  justify-content: flex-end;
}

.source {
  max-width: var(--size-420);
}

.mono {
  font-family: var(--font-mono);
  overflow-wrap: anywhere;
}

.code {
  margin-right: var(--sp-8);
}


/* Layout only: the disclosure's surface and type are Arco's. The message
   itself stays in the danger colour it has always been read in. */
.error-row {
  grid-column: 1 / -1;
}

.error-row p {
  margin: 0;
  color: rgb(var(--danger-6));
  overflow-wrap: anywhere;
}

@media (max-width: 900px) {
  .index-bar {
    grid-template-columns: minmax(0, 1fr);
  }

  .meta,
  .action {
    justify-content: flex-start;
  }

  .source {
    max-width: 100%;
  }
}
</style>
