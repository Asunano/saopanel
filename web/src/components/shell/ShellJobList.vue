<script setup lang="ts">
import { UiTag, statusColor } from '../ui'
import {
  jobKindLabel,
  jobStatusLabel,
  jobStatusTone,
  type ShellJob,
} from './notificationModel'

defineProps<{ jobs: ShellJob[]; empty: string }>()
const emit = defineEmits<{ select: [job: ShellJob] }>()

function titleOf(job: ShellJob): string {
  return `${jobKindLabel(job.kind)} · ${job.target || job.from_version || job.node || job.id}`
}

function nodeText(job: ShellJob): string {
  return job.origin === 'panel' ? '面板' : job.node || '未指定节点'
}
</script>

<template>
  <p v-if="!jobs.length" class="nc-empty" role="status">
    {{ empty }}
  </p>
  <ul v-else class="nc-list">
    <li v-for="job in jobs" :key="job.id">
      <button type="button" class="nc-item" @click="emit('select', job)">
        <span class="nc-item-main">
          <span class="nc-item-title">{{ titleOf(job) }}</span>
          <span class="nc-item-meta">
            {{ jobStatusLabel(job.status) }} · {{ job.progress ?? 0 }}% · {{ nodeText(job) }}
          </span>
          <span
            v-if="job.message"
            class="nc-item-msg"
            :class="{ 'is-error': job.status === 'failed' || job.status === 'timeout' }"
          >
            {{ job.message }}
          </span>
        </span>
        <UiTag size="small" :color="statusColor(jobStatusTone(job.status))">
          {{ jobStatusLabel(job.status) }}
        </UiTag>
      </button>
    </li>
  </ul>
</template>

<style scoped>
.nc-empty {
  margin: 0;
  padding: var(--sp-16);
  border: 1px dashed var(--color-border-2);
  border-radius: var(--border-radius-medium);
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  text-align: center;
}

.nc-list {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
  margin: 0;
  padding: 0;
  list-style: none;
}

.nc-item {
  display: flex;
  width: 100%;
  align-items: center;
  gap: var(--sp-12);
  padding: var(--sp-8);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-medium);
  background: var(--color-bg-2);
  color: var(--color-text-1);
  font: inherit;
  text-align: left;
  cursor: pointer;
}

.nc-item:hover {
  border-color: rgba(var(--primary-6), 0.38);
  background: var(--color-fill-1);
}

.nc-item-main {
  display: flex;
  min-width: 0;
  flex: 1;
  flex-direction: column;
  gap: var(--sp-4);
}

.nc-item-title,
.nc-item-meta,
.nc-item-msg {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.nc-item-title {
  font-size: var(--fs-body);
}

.nc-item-meta,
.nc-item-msg {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.nc-item-msg.is-error {
  color: rgb(var(--danger-6));
}
</style>
