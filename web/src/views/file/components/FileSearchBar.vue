<script setup lang="ts">
import { UiButton, UiInput } from '../../../components/ui'

defineProps<{ loading: boolean }>()
const root = defineModel<string>('root', { required: true })
const query = defineModel<string>('query', { required: true })
const emit = defineEmits<{
  (e: 'search'): void
  (e: 'clear'): void
  (e: 'use-current'): void
}>()
</script>

<template>
  <div class="file-search">
    <span class="scope" :title="root ? `搜索起点：${root}` : '搜索起点：当前目录'">含子目录</span>
    <UiInput
      v-model="query"
      class="query"
      allow-clear
      placeholder="搜索文件名"
      autocomplete="off"
      aria-label="搜索文件名"
      @keyup.enter="emit('search')"
      @clear="emit('clear')"
    />
    <UiButton size="small" :loading="loading" @click="emit('search')">搜索</UiButton>
    <UiButton v-if="query" size="small" @click="emit('clear')">清除</UiButton>
  </div>
</template>

<style scoped>
.file-search {
  display: flex;
  min-width: 0;
  align-items: center;
  gap: var(--sp-4);
}

.scope {
  flex: 0 0 auto;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  white-space: nowrap;
}

.query {
  width: var(--size-180);
  max-width: 100%;
}

@media (max-width: 900px) {
  .file-search {
    flex: 1 1 100%;
  }

  .query {
    flex: 1;
    width: auto;
  }
}
</style>
