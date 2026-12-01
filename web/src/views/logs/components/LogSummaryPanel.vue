<script setup lang="ts">
// Access-log summary: one bounded window, status codes, top URLs/IPs and the
// hourly request shape. It is a tail aggregation, not a log index.
import { computed, ref, watch } from 'vue'
import { getLogSummary, type LogSource, type LogSummary } from '../../../api/logs'
import {
  UiAlert,
  UiButton,
  UiCard,
  UiEmpty,
  UiProgress,
  UiSelect,
  UiTag,
} from '../../../components/ui'
import { WINDOW_OPTIONS, formatBytes } from '../format'

const props = defineProps<{ source: LogSource | null }>()

const summary = ref<LogSummary | null>(null)
const loading = ref(false)
const error = ref('')
const windowSize = ref(4 * 1024 * 1024)

const statuses = computed(() =>
  summary.value
    ? Object.entries(summary.value.status).sort((a, b) => b[1] - a[1])
    : [],
)
const topUrls = computed(() => summary.value?.top_urls.slice(0, 10) ?? [])
const topIps = computed(() => summary.value?.top_ips.slice(0, 10) ?? [])
const hours = computed(() => summary.value?.hours.slice(-24) ?? [])
const maxRequests = computed(() => Math.max(0, ...hours.value.map((hour) => hour.requests)))

function statusColor(code: string): string {
  if (code.startsWith('2')) return 'green'
  if (code.startsWith('3')) return 'blue'
  if (code.startsWith('4')) return 'orange'
  if (code.startsWith('5')) return 'red'
  return 'gray'
}

function percent(requests: number): number {
  return maxRequests.value > 0 ? requests / maxRequests.value : 0
}

async function load() {
  if (!props.source || props.source.kind !== 'file' || props.source.stream !== 'access') {
    summary.value = null
    error.value = ''
    return
  }
  loading.value = true
  try {
    summary.value = await getLogSummary(props.source.id, windowSize.value)
    error.value = ''
  } catch (e) {
    summary.value = null
    error.value = e instanceof Error ? e.message : String(e)
  } finally {
    loading.value = false
  }
}

function onWindow(value: unknown) {
  const next = Number(value)
  if (!Number.isFinite(next) || next <= 0) return
  windowSize.value = next
  void load()
}

watch(
  () => props.source?.id,
  () => {
    summary.value = null
    error.value = ''
    void load()
  },
  { immediate: true },
)
</script>

<template>
  <UiCard :bordered="false" title="访问摘要">
    <div class="toolbar">
      <span class="hint">窗口</span>
      <div class="window-select">
        <UiSelect
          :model-value="windowSize"
          :options="WINDOW_OPTIONS"
          size="small"
          @change="onWindow"
        />
      </div>
      <UiButton size="small" :loading="loading" @click="load">刷新</UiButton>
    </div>

    <UiAlert v-if="error" type="error" title="摘要读取失败">{{ error }}</UiAlert>
    <div v-else-if="loading" class="hint">正在读取访问摘要…</div>
    <UiEmpty v-else-if="!summary" description="暂无访问摘要" />
    <div v-else class="summary">
      <div class="stat-grid">
        <div class="stat">
          <span class="hint">窗口</span>
          <b>{{ formatBytes(summary.window) }} · {{ summary.lines }} 行</b>
        </div>
        <div class="stat">
          <span class="hint">状态码</span>
          <b>{{ statuses.length }} 种</b>
        </div>
        <div class="stat">
          <span class="hint">Top URL</span>
          <b class="mono">{{ topUrls[0]?.value ?? '—' }}</b>
        </div>
        <div class="stat">
          <span class="hint">Top IP</span>
          <b class="mono">{{ topIps[0]?.value ?? '—' }}</b>
        </div>
      </div>

      <section class="section">
        <h4>状态码分布</h4>
        <div class="tags">
          <UiTag
            v-for="[code, count] in statuses"
            :key="code"
            size="small"
            :color="statusColor(code)"
          >
            {{ code }} × {{ count }}
          </UiTag>
        </div>
      </section>

      <div class="two-col">
        <section class="section">
          <h4>Top URL</h4>
          <ol class="rank">
            <li v-for="item in topUrls" :key="item.value">
              <code>{{ item.value }}</code>
              <span>{{ item.count }}</span>
            </li>
          </ol>
        </section>
        <section class="section">
          <h4>Top IP</h4>
          <ol class="rank">
            <li v-for="item in topIps" :key="item.value">
              <code>{{ item.value }}</code>
              <span>{{ item.count }}</span>
            </li>
          </ol>
        </section>
      </div>

      <section class="section">
        <h4>按小时请求</h4>
        <div class="hours">
          <div v-for="hour in hours" :key="hour.hour" class="hour">
            <span class="hour-label">{{ hour.hour }}</span>
            <UiProgress :percent="percent(hour.requests)" :show-text="false" size="small" />
            <span class="hour-count">{{ hour.requests }} / {{ formatBytes(hour.bytes) }}</span>
          </div>
        </div>
      </section>
    </div>
  </UiCard>
</template>

<style scoped>
.toolbar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
  margin-bottom: var(--sp-8);
}

.window-select {
  width: 110px;
}

.stat-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(160px, 1fr));
  gap: var(--sp-8);
}

.stat {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
  min-width: 0;
}

.stat b {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.section {
  min-width: 0;
}

.section h4 {
  margin: 0 0 var(--sp-8);
  font-size: var(--fs-hint);
}

.summary {
  display: flex;
  flex-direction: column;
  gap: var(--sp-12);
}

.tags {
  display: flex;
  flex-wrap: wrap;
  gap: var(--sp-4);
}

.two-col {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(220px, 1fr));
  gap: var(--sp-12);
}

.rank {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
  margin: 0;
  padding: 0;
  list-style: none;
}

.rank li {
  display: flex;
  justify-content: space-between;
  gap: var(--sp-8);
  min-width: 0;
  font-size: var(--fs-hint);
}

.rank code {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.hours {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
}

.hour {
  display: grid;
  grid-template-columns: 150px 1fr 150px;
  align-items: center;
  gap: var(--sp-8);
  font-size: var(--fs-hint);
}

.hour-label {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-family: var(--font-family-code);
}

.hour-count {
  text-align: right;
  color: var(--color-text-3);
}

.mono {
  font-family: var(--font-family-code);
  overflow-wrap: anywhere;
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

@media (max-width: 720px) {
  .hour {
    grid-template-columns: 110px 1fr;
  }

  .hour-count {
    grid-column: 1 / -1;
    text-align: left;
  }
}
</style>
