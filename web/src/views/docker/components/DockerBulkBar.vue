<script setup lang="ts">
// Bulk lifecycle bar (P10 T8). Only the three non-destructive verbs exist: a
// batch delete would need one confirm per object and would weaken the typed
// confirmation the row actions already enforce. Operations run one at a time so
// the progress is truthful and can be stopped between entries.
import { computed } from 'vue'
import { UiButton, UiTag } from '../../../components/ui'

const props = withDefaults(
  defineProps<{
    total: number
    done?: number
    running?: boolean
    failed?: number
    skipped?: number
    canceled?: boolean
  }>(),
  { done: 0, running: false, failed: 0, skipped: 0, canceled: false },
)
const emit = defineEmits<{
  (e: 'start'): void
  (e: 'stop'): void
  (e: 'restart'): void
  (e: 'cancel'): void
  (e: 'clear'): void
}>()

const label = computed(() => `已选 ${props.total} 个`)
const progress = computed(() => `${props.done ?? 0}/${props.total}`)
</script>

<template>
  <Transition name="bulk-fade">
  <div v-if="total" class="bulk" role="region" aria-label="批量容器操作" aria-live="polite">
    <UiTag size="small" color="arcoblue">{{ label }}</UiTag>
    <span v-if="running" class="progress">进度 {{ progress }}</span>
    <span v-if="skipped" class="hint">已跳过 {{ skipped }}</span>
    <span v-if="failed" class="failed">失败 {{ failed }}</span>
    <span v-if="canceled" class="hint">已停止派发剩余操作</span>
    <span class="spacer" />
    <UiButton size="small" :disabled="running" @click="emit('start')">启动</UiButton>
    <UiButton size="small" :disabled="running" @click="emit('stop')">停止</UiButton>
    <UiButton size="small" :disabled="running" @click="emit('restart')">重启</UiButton>
    <UiButton v-if="running" size="small" status="warning" @click="emit('cancel')">
      停止剩余
    </UiButton>
    <UiButton size="small" :disabled="running" @click="emit('clear')">清除选择</UiButton>
  </div>
  </Transition>
</template>

<style scoped>
.bulk-fade-enter-active,
.bulk-fade-leave-active {
  transition:
    opacity 0.16s ease,
    transform 0.16s ease,
    filter 0.16s ease;
}

.bulk-fade-enter-from,
.bulk-fade-leave-to {
  opacity: 0;
  transform: translateY(calc(-1 * var(--sp-4)));
  filter: blur(2px);
}

@media (prefers-reduced-motion: reduce) {
  .bulk-fade-enter-active,
  .bulk-fade-leave-active {
    transition: none;
  }

  .bulk-fade-enter-from,
  .bulk-fade-leave-to {
    transform: none;
    filter: none;
  }
}

.bulk {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
  padding: var(--sp-8) var(--sp-12);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-medium);
  background: var(--color-fill-1);
}

.spacer {
  flex: 1 1 auto;
}

.progress {
  color: var(--color-text-2);
  font-size: var(--fs-hint);
  font-variant-numeric: tabular-nums;
}

.failed {
  color: rgb(var(--danger-6));
  font-size: var(--fs-hint);
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

@media (max-width: 720px) {
  .bulk {
    width: 100%;
  }
}
</style>
