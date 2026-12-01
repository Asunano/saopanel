<script setup lang="ts">
// Filename search: a start directory plus a keyword. The search is a read
// tool (file.search), so it needs no approval; it walks names only.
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
  <div class="search">
    <UiInput
      v-model="root"
      class="root"
      allow-clear
      placeholder="搜索起始目录（绝对路径）"
      autocomplete="off"
      @keyup.enter="emit('search')"
    />
    <UiButton size="small" title="把起始目录设为当前目录" @click="emit('use-current')">当前目录</UiButton>
    <UiInput
      v-model="query"
      class="query"
      allow-clear
      placeholder="文件名关键词"
      autocomplete="off"
      @keyup.enter="emit('search')"
    />
    <UiButton type="primary" :loading="loading" @click="emit('search')">搜索</UiButton>
    <UiButton @click="emit('clear')">清除</UiButton>
  </div>
</template>

<style scoped>
.search {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
  margin-top: var(--sp-8);
}

.root {
  flex: 1 1 240px;
  min-width: 0;
}

.query {
  flex: 1 1 160px;
  min-width: 0;
}
</style>
