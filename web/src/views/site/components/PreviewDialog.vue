<script setup lang="ts">
import { UiAlert, UiButton, UiModal } from '../../../components/ui'

withDefaults(
  defineProps<{
    visible: boolean
    title?: string
    conf?: string
    sha?: string
    warnings?: string[]
    error?: string
  }>(),
  { title: '配置预览', conf: '', sha: '', warnings: () => [], error: '' },
)

const emit = defineEmits<{ (e: 'update:visible', value: boolean): void }>()

function close() {
  emit('update:visible', false)
}
</script>

<template>
  <UiModal :visible="visible" :title="title" :width="760" :footer="false" @cancel="close">
    <div class="preview">
      <UiAlert v-if="error" type="error">{{ error }}</UiAlert>
      <UiAlert v-for="warning in warnings" :key="warning" type="warning">{{ warning }}</UiAlert>
      <div v-if="sha" class="sha">sha256 <code>{{ sha }}</code></div>
      <pre v-if="conf">{{ conf }}</pre>
      <div v-else class="hint">没有可显示的配置。</div>
      <div class="actions">
        <UiButton @click="close">关闭</UiButton>
      </div>
    </div>
  </UiModal>
</template>

<style scoped>
.preview {
  display: flex;
  flex-direction: column;
  gap: var(--sp-12);
}

.sha {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.preview pre {
  max-height: 480px;
  overflow: auto;
  margin: 0;
  padding: var(--sp-12);
  border-radius: var(--border-radius-medium);
  background: var(--color-fill-2);
  font-size: var(--fs-hint);
  white-space: pre-wrap;
}

.actions {
  display: flex;
  justify-content: flex-end;
}
</style>
