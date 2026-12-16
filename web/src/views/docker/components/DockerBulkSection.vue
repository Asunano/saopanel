<script setup lang="ts">
// The bulk selection summary and its error details (P10 T8). Split from the
// container tab so the page stays inside the .vue line budget.
import { UiAlert } from '../../../components/ui'
import DockerBulkBar from './DockerBulkBar.vue'

defineProps<{
  selected: number
  done: number
  running: boolean
  failed: number
  skipped: number
  canceled: boolean
  errors: string[]
}>()
const emit = defineEmits<{
  (e: 'start'): void
  (e: 'stop'): void
  (e: 'restart'): void
  (e: 'cancel'): void
  (e: 'clear'): void
  (e: 'dismiss-errors'): void
}>()
</script>

<template>
  <UiAlert
    v-if="errors.length"
    type="error"
    title="部分容器操作失败"
    closable
    @close="emit('dismiss-errors')"
  >
    <ul class="bulk-errors">
      <li v-for="line in errors" :key="line">{{ line }}</li>
    </ul>
  </UiAlert>
  <DockerBulkBar
    :total="selected"
    :done="done"
    :running="running"
    :failed="failed"
    :skipped="skipped"
    :canceled="canceled"
    @start="emit('start')"
    @stop="emit('stop')"
    @restart="emit('restart')"
    @cancel="emit('cancel')"
    @clear="emit('clear')"
  />
</template>

<style scoped>
.bulk-errors {
  margin: 0;
  padding-left: var(--sp-16);
  font-size: var(--fs-hint);
}
</style>
