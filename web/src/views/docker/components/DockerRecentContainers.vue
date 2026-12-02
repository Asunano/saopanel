<script setup lang="ts">
import { onMounted, ref } from 'vue'
import {
  describeDockerError,
  listContainers,
  type DockerContainer,
} from '../../../api/docker'
import { StatusTag, UiAlert, UiButton } from '../../../components/ui'
import { containerState, formatUnix, stateTone } from '../format'

const emit = defineEmits<{ (e: 'navigate', key: string): void }>()
const recent = ref<DockerContainer[]>([])
const loading = ref(false)
const error = ref('')

async function load() {
  if (loading.value) return
  loading.value = true
  error.value = ''
  try {
    const result = await listContainers(true, { limit: 6 })
    recent.value = result.containers ?? []
  } catch (e) {
    recent.value = []
    error.value = describeDockerError(e)
  } finally {
    loading.value = false
  }
}

onMounted(load)
</script>

<template>
  <section class="panel recent" aria-label="最近容器">
    <header class="panel-head">
      <h2>最近容器</h2>
      <UiButton size="small" @click="emit('navigate', 'containers')">查看全部</UiButton>
    </header>
    <UiAlert v-if="error" type="warning" title="最近容器读取失败">
      {{ error }}
      <template #action>
        <UiButton size="small" :loading="loading" @click="load">重试</UiButton>
      </template>
    </UiAlert>
    <div v-else-if="recent.length" class="recent-list">
      <button
        v-for="item in recent"
        :key="item.id"
        type="button"
        class="recent-row"
        @click="emit('navigate', 'containers')"
      >
        <StatusTag
          :tone="stateTone(item.state)"
          :text="containerState(item.state).label"
          dot
        />
        <span class="recent-name" :title="item.name">{{ item.name }}</span>
        <span class="recent-image mono" :title="item.image">{{ item.image }}</span>
        <span class="recent-time">{{ formatUnix(item.created) }}</span>
      </button>
    </div>
    <p v-else class="hint">
      {{ loading ? '正在读取最近容器…' : '当前没有容器。' }}
    </p>
  </section>
</template>

<style scoped>
.panel {
  display: flex;
  min-height: 0;
  flex: 1 1 auto;
  flex-direction: column;
  gap: var(--sp-12);
  padding: var(--sp-16);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-large);
  background: var(--color-bg-2);
}

.panel-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--sp-8);
}

.panel-head h2 {
  margin: 0;
  font-size: var(--fs-section);
  font-weight: 600;
}

.recent-list {
  display: flex;
  min-height: 0;
  flex: 1 1 auto;
  flex-direction: column;
  overflow: auto;
}

.recent-row {
  display: grid;
  grid-template-columns: auto minmax(0, 1.2fr) minmax(0, 1fr) auto;
  align-items: center;
  gap: var(--sp-8);
  padding: var(--sp-8) 0;
  border: 0;
  border-bottom: 1px solid var(--color-border-1);
  background: transparent;
  color: var(--color-text-1);
  cursor: pointer;
  font: inherit;
  font-size: var(--fs-table);
  text-align: left;
}

.recent-row:hover,
.recent-row:focus-visible {
  background: var(--color-fill-1);
}

.recent-name,
.recent-image,
.recent-time {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.recent-image,
.recent-time {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.mono {
  font-family: var(--font-family-code);
}

.hint {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

@media (max-width: 720px) {
  .recent-row {
    grid-template-columns: auto minmax(0, 1fr);
  }

  .recent-image,
  .recent-time {
    grid-column: 2;
  }
}
</style>
