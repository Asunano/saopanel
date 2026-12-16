<script setup lang="ts">
import { PageShell } from '../components/ui'
import EntranceGateCard from '../components/EntranceGateCard.vue'

// Standalone module route: keep the page frame. Embedded callers use
// <EntrancePanel embedded /> so the security tab owns the only PageShell.
withDefaults(defineProps<{ embedded?: boolean }>(), { embedded: false })
const emit = defineEmits<{ (e: 'status', enabled: boolean): void }>()
</script>

<template>
  <EntranceGateCard v-if="embedded" @status="emit('status', $event)" />
  <PageShell v-else>
    <EntranceGateCard />
  </PageShell>
</template>
