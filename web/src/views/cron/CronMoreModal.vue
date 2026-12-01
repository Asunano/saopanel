<script setup lang="ts">
import { UiButton, UiModal } from '../../components/ui'
import type { CronTask } from '../../api/cron'

defineProps<{ task: CronTask | null }>()
const emit = defineEmits<{
  (e: 'close'): void
  (e: 'history'): void
  (e: 'edit'): void
  (e: 'remove'): void
}>()
</script>

<template>
  <UiModal
    :visible="!!task"
    :title="task ? `任务操作 · ${task.name || task.id}` : '任务操作'"
    :width="520"
    :footer="false"
    @cancel="emit('close')"
  >
    <div v-if="task" class="task-sheet">
      <p class="hint">
        历史保留每次运行结果；编辑会修改当前调度与参数；删除后计划不再触发。
      </p>
      <UiButton long @click="emit('history')">运行历史</UiButton>
      <UiButton long @click="emit('edit')">编辑任务</UiButton>
      <UiButton long status="danger" @click="emit('remove')">删除任务</UiButton>
    </div>
  </UiModal>
</template>

<style scoped>
.task-sheet {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
}

.hint {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>
