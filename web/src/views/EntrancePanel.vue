<script setup lang="ts">
import { PageHeader, PageShell } from '../components/ui'
import EntranceSettings from './security/components/EntranceSettings.vue'

// Standalone module route: keep the page frame. Embedded callers use
// <EntrancePanel embedded /> so the security tab owns the only PageShell.
withDefaults(defineProps<{ embedded?: boolean }>(), { embedded: false })
const emit = defineEmits<{ (e: 'status', enabled: boolean): void }>()
</script>

<template>
  <EntranceSettings v-if="embedded" @status="emit('status', $event)" />
  <PageShell v-else>
    <PageHeader
      title="入口门禁"
      description="面板监听随机高位端口，入口路径只用于第一次访问：登录后所有页面与 API 都在根路径。"
      compact
      description-collapsible
    />
    <EntranceSettings />
  </PageShell>
</template>
