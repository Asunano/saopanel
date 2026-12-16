<script setup lang="ts">
// The always-visible detail pane. P9-2: it is read-only — no delete, no editor,
// no command box; the only actions are copying the key name and, inside the
// detail, copying a value.
import { ref } from 'vue'
import type { RedisValue } from '../../../../api/redis'
import { copyText } from '../../../../components/ai/copy'
import { EmptyState, UiButton, toast } from '../../../../components/ui'
import RedisKeyDetail from './RedisKeyDetail.vue'

const props = defineProps<{
  keyName: string
  value: RedisValue | null
  loading: boolean
  error: string
}>()

const copying = ref(false)

async function copyKey() {
  if (!props.keyName) return
  copying.value = true
  try {
    const ok = await copyText(props.keyName)
    if (ok) toast.success('key 名已复制')
    else toast.error('浏览器不允许写剪贴板，请手动选择复制')
  } finally {
    copying.value = false
  }
}
</script>

<template>
  <div class="pane">
    <EmptyState
      v-if="!keyName"
      kind="empty"
      title="选择一个 key"
      reason="扫描结果中的 key 会在这里显示类型、TTL、大小与只读内容。"
      next="SCAN 只读取 key 名，不会自动读取每个 key 的值。"
    />

    <template v-else>
      <header class="pane-head">
        <div class="title">
          <span class="hint">Key 详情（只读）</span>
          <UiButton size="small" :loading="copying" @click="copyKey">复制 key 名</UiButton>
        </div>
        <code class="mono">{{ keyName }}</code>
      </header>

      <RedisKeyDetail :value="value" :loading="loading" :error="error" />
    </template>
  </div>
</template>

<style scoped>
.pane {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-12);
}

.pane-head {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
  padding-bottom: var(--sp-8);
  border-bottom: 1px solid var(--color-border-2);
}

.title {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--sp-8);
}

/* Global .mono supplies the family; this key name may be one unbroken line. */
.mono {
  overflow-wrap: anywhere;
}
</style>
