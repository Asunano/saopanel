<script setup lang="ts">
import { UiAlert, UiButton } from '../../../components/ui'

defineProps<{
  error: string
  loaded: boolean
  rootCount: number
}>()
const emit = defineEmits<{ (e: 'retry'): void }>()
</script>

<template>
  <div v-if="error || (loaded && rootCount === 0)" class="file-roots-notice">
    <UiAlert v-if="error" type="error" title="无法读取允许访问的目录">
      <div class="roots-error">
        <span>{{ error }}</span>
        <UiButton size="small" @click="emit('retry')">重新读取目录</UiButton>
      </div>
    </UiAlert>
    <UiAlert v-else type="warning">
      <div class="roots-error">
        <span>安全策略没有配置可浏览的目录，请检查 panel.yaml 的 policy 段落。</span>
        <UiButton size="small" @click="emit('retry')">重新读取目录</UiButton>
      </div>
    </UiAlert>
  </div>
</template>

<style scoped>
.file-roots-notice {
  flex: 0 0 auto;
  padding: var(--sp-8) var(--sp-12) 0;
}

.roots-error {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}
</style>
