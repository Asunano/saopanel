<script setup lang="ts">
// The compose master pane (P10 T10): project list, search and the two create
// entries. It owns no Docker action; selecting a row only tells the page which
// detail pane to render.
import { computed } from 'vue'
import type { DockerComposeProject } from '../../../api/docker'
import {
  EmptyState,
  UiAlert,
  UiButton,
  UiCard,
  UiInput,
  UiSkeleton,
  UiTag,
  statusColor,
} from '../../../components/ui'

const props = defineProps<{
  projects: DockerComposeProject[]
  selected: string
  loading: boolean
  error: string
  search: string
}>()
const emit = defineEmits<{
  (e: 'update:search', value: string): void
  (e: 'select', project: DockerComposeProject): void
  (e: 'create'): void
  (e: 'templates'): void
  (e: 'refresh'): void
}>()

// The three counts are independent: a project the panel only stored (or one
// whose containers were removed) has total=0 and stopped=0, which is not
// "running", and a fully stopped project is not "partly stopped".
function statusOf(project: DockerComposeProject): {
  tone: 'success' | 'warning' | 'danger' | 'neutral'
  text: string
} {
  if (project.containers_total === 0) return { tone: 'neutral', text: '无容器' }
  if (project.containers_running === 0) return { tone: 'danger', text: '已停止' }
  if (project.containers_running < project.containers_total) {
    return { tone: 'warning', text: '部分停止' }
  }
  return { tone: 'success', text: '运行中' }
}

const filtered = computed(() => {
  const needle = props.search.trim().toLowerCase()
  if (!needle) return props.projects
  return props.projects.filter((project) =>
    [project.name, ...(project.services ?? []), ...(project.containers ?? []).map((c) => c.name)]
      .some((value) => value.toLowerCase().includes(needle)),
  )
})
</script>

<template>
  <UiCard class="master" fill role="group" aria-label="Compose 项目列表">
    <div class="master-body">
    <div class="master-head">
      <UiButton type="primary" size="small" @click="emit('create')">新建项目</UiButton>
      <UiButton size="small" @click="emit('templates')">编排模板</UiButton>
      <UiButton size="small" :loading="loading" @click="emit('refresh')">刷新</UiButton>
    </div>
    <UiInput
      :model-value="search"
      allow-clear
      placeholder="搜索项目、服务或容器"
      @update:model-value="emit('update:search', $event)"
    />
    <p class="hint">{{ filtered.length }} / {{ projects.length }} 个项目</p>

    <UiAlert v-if="error" type="error" title="读取 Compose 项目失败">
      {{ error }}
      <template #action>
        <UiButton size="small" @click="emit('refresh')">重试</UiButton>
      </template>
    </UiAlert>

    <div class="master-scroll">
      <UiSkeleton v-if="loading && !projects.length" :animation="true" />
      <EmptyState
        v-else-if="!filtered.length"
        :kind="search.trim() ? 'filtered' : 'empty'"
        :title="search.trim() ? '没有匹配的项目' : '还没有 Compose 项目'"
        :reason="search.trim() ? '当前搜索下没有项目。' : '新建项目会保存一份 compose 文件。'"
        :next="search.trim() ? '清除搜索后重试。' : '也可以从编排模板开始。'"
        :cta="search.trim() ? '清除搜索' : '新建项目'"
        @action="search.trim() ? emit('update:search', '') : emit('create')"
      />
      <template v-else>
        <button
          v-for="project in filtered"
          :key="project.name"
          type="button"
          class="project-row"
          :class="{ 'is-selected': project.name === selected }"
          :aria-current="project.name === selected ? 'true' : undefined"
          @click="emit('select', project)"
        >
          <UiTag size="small" :color="statusColor(statusOf(project).tone)">
            {{ statusOf(project).text }}
          </UiTag>
          <span class="project-name" :title="project.name">{{ project.name }}</span>
          <span class="ratio">{{ project.containers_running }}/{{ project.containers_total }}</span>
        </button>
      </template>
    </div>
    </div>
  </UiCard>
</template>

<style scoped>
.master {
  display: flex;
  min-width: 0;
  min-height: 0;
  flex-direction: column;
}

.master-body {
  display: flex;
  min-width: 0;
  min-height: 0;
  flex: 1 1 auto;
  flex-direction: column;
  gap: var(--sp-8);
}

.master-head {
  display: flex;
  flex-wrap: wrap;
  gap: var(--sp-4);
}

.master-scroll {
  display: flex;
  min-height: 0;
  flex: 1 1 auto;
  flex-direction: column;
  gap: var(--sp-4);
  overflow: auto;
}

.project-row {
  display: flex;
  min-width: 0;
  align-items: center;
  gap: var(--sp-8);
  padding: var(--sp-8);
  border: 1px solid transparent;
  border-radius: var(--border-radius-medium);
  background: transparent;
  color: var(--color-text-1);
  cursor: pointer;
  font: inherit;
  text-align: left;
}

.project-row:hover {
  background: var(--color-fill-1);
}

.project-row.is-selected {
  border-color: rgba(var(--primary-6), 0.32);
  background: rgba(var(--primary-6), 0.1);
}

.project-row.is-selected .project-name {
  color: rgb(var(--primary-6));
  font-weight: 600;
}

.project-name {
  min-width: 0;
  flex: 1 1 auto;
  overflow: hidden;
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
  text-overflow: ellipsis;
  white-space: nowrap;
}

.ratio {
  flex: 0 0 auto;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  font-variant-numeric: tabular-nums;
}

.hint {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

@media (max-width: 720px) {
  .master {
    max-height: none;
  }
}
</style>
