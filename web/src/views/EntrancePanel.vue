<script setup lang="ts">
import { PageHeader, PageShell } from '../components/ui'
import EntranceGateCard from '../components/EntranceGateCard.vue'

// Standalone module route: keep the page frame. Embedded callers use
// <EntrancePanel embedded /> so the security tab owns the only PageShell.
withDefaults(defineProps<{ embedded?: boolean }>(), { embedded: false })
const emit = defineEmits<{ (e: 'status', enabled: boolean): void }>()
</script>

<template>
  <EntranceGateCard v-if="embedded" @status="emit('status', $event)" />
  <PageShell v-else>
    <PageHeader
      title="入口门禁"
      description="为面板设置一个只能首次访问的入口路径；它减少扫描噪音，但不能替代密码与两步验证。"
      compact
      description-collapsible
    />
    <EntranceGateCard />
  </PageShell>
</template>
