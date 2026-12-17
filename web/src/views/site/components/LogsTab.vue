<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { UiAlert, UiButton, UiCard, UiDescriptions, UiFormItem, UiSelect, UiTag } from '../../../components/ui'
import { getLogSummary, listLogSources, tailUrl, type LogSource, type LogSummary } from '../../../api/logs'
import type { Site } from '../../../api/site'

const props = defineProps<{ site: Site }>()

const sources = ref<LogSource[]>([])
const selected = ref('')
const summary = ref<LogSummary | null>(null)
const lines = ref<string[]>([])
const loading = ref(false)
const error = ref('')
const tail = ref<HTMLElement | null>(null)
let stream: EventSource | null = null

const options = computed(() =>
  sources.value.map((source) => ({
    label: source.stream === 'error' ? '错误日志' : source.stream === 'access' ? '访问日志' : source.title,
    value: source.id,
  })),
)
const current = computed(() => sources.value.find((source) => source.id === selected.value))
const isAccess = computed(() => current.value?.stream === 'access')
const statuses = computed(() =>
  summary.value
    ? Object.entries(summary.value.status).sort((a, b) => Number(b[1]) - Number(a[1]))
    : [],
)
const topUrls = computed(() => summary.value?.top_urls.slice(0, 10) ?? [])
const topIPs = computed(() => summary.value?.top_ips.slice(0, 10) ?? [])
const hours = computed(() => summary.value?.hours.slice(-24) ?? [])
const agents = computed(() => summary.value?.user_agents.slice(0, 8) ?? [])

function bytes(value: number): string {
  if (value < 1024) return `${value} B`
  if (value < 1024 * 1024) return `${(value / 1024).toFixed(1)} KiB`
  return `${(value / (1024 * 1024)).toFixed(1)} MiB`
}

function closeStream() {
  stream?.close()
  stream = null
}

async function loadSummary() {
  summary.value = null
  if (!selected.value || !isAccess.value) return
  try {
    summary.value = await getLogSummary(selected.value)
  } catch (e) {
    error.value = e instanceof Error ? e.message : String(e)
  }
}

function startTail() {
  closeStream()
  lines.value = []
  if (!selected.value) return
  stream = new EventSource(tailUrl(selected.value, 0))
  stream.addEventListener('lines', async (event) => {
    try {
      const frame = JSON.parse((event as MessageEvent).data) as { lines?: string[] }
      lines.value.push(...(frame.lines ?? []))
      if (lines.value.length > 400) lines.value = lines.value.slice(-400)
      await nextTick()
      if (tail.value) tail.value.scrollTop = tail.value.scrollHeight
    } catch {
      // A malformed frame is ignored; the next frame still arrives.
    }
  })
  stream.onerror = () => {
    error.value = '日志流已断开，稍后会自动重连'
  }
}

async function chooseSource(value: unknown) {
  selected.value = String(value ?? '')
  error.value = ''
  await loadSummary()
  startTail()
}

async function load() {
  closeStream()
  loading.value = true
  error.value = ''
  try {
    const all = await listLogSources()
    sources.value = all.filter((source) => source.site_id === props.site.id)
    const preferred = sources.value.find((source) => source.stream === 'access') ?? sources.value[0]
    selected.value = preferred?.id ?? ''
    await loadSummary()
    startTail()
  } catch (e) {
    error.value = e instanceof Error ? e.message : String(e)
  } finally {
    loading.value = false
  }
}

onMounted(load)
watch(() => props.site.id, load)
onBeforeUnmount(closeStream)
</script>

<template>
  <div class="logs">
    <UiAlert v-if="error" type="warning">{{ error }}</UiAlert>
    <UiAlert v-if="!loading && sources.length === 0" type="info">
      还没有站点日志。发起请求后，nginx 会写入 {{ site.id }}.access.log / error.log。
    </UiAlert>

    <div class="toolbar">
      <UiFormItem label="日志源" class="source-field">
        <UiSelect
          :model-value="selected"
          :options="options"
          :disabled="loading || !options.length"
          aria-label="日志源"
          @change="chooseSource"
        />
      </UiFormItem>
      <UiButton size="small" :loading="loading" @click="load">刷新</UiButton>
      <UiTag v-if="current?.stream" size="small" color="gray">{{ current.stream }}</UiTag>
      <span class="hint">只读尾部窗口，不下载整份文件；摘要默认 4 MiB。</span>
    </div>

    <template v-if="summary && isAccess">
      <div class="summary">
        <UiDescriptions :column="1" :data="[
          { label: '窗口', value: `${bytes(summary.window)} · ${summary.lines} 行` },
          { label: '状态码', value: statuses.map(([code, count]) => `${code} × ${count}`).join(' · ') || '—' },
          { label: '按小时请求', value: hours.map((h) => `${h.hour} ${h.requests} / ${bytes(h.bytes)}`).join(' · ') || '—' },
        ]" />
        <div class="lists">
          <UiCard size="small">
            <template #title>Top URL</template>
            <p v-for="item in topUrls" :key="item.value"><code>{{ item.value }}</code> <span>{{ item.count }}</span></p>
          </UiCard>
          <UiCard size="small">
            <template #title>Top IP</template>
            <p v-for="item in topIPs" :key="item.value"><code>{{ item.value }}</code> <span>{{ item.count }}</span></p>
          </UiCard>
          <UiCard size="small">
            <template #title>User-Agent</template>
            <p v-for="item in agents" :key="item.value"><span>{{ item.value }}</span> <b>{{ item.count }}</b></p>
          </UiCard>
        </div>
      </div>
    </template>
    <p v-else-if="isAccess && !summary" class="hint">摘要加载中，或日志文件暂不可读。</p>

    <div ref="tail" class="tail">
      <code v-for="(line, index) in lines" :key="index">{{ line }}</code>
      <span v-if="!lines.length" class="empty">等待日志行…</span>
    </div>
  </div>
</template>

<style scoped>
.logs {
  display: flex;
  flex-direction: column;
  gap: var(--sp-12);
}

.toolbar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
  font-size: var(--fs-hint);
}

.source-field {
  margin-bottom: 0;
}

.summary {
  display: flex;
  flex-direction: column;
  gap: var(--sp-12);
  animation: logs-panel-in 0.18s ease both;
}

@keyframes logs-panel-in {
  from {
    opacity: 0;
    transform: translateY(var(--sp-4));
  }

  to {
    opacity: 1;
    transform: none;
  }
}

@media (prefers-reduced-motion: reduce) {
  .summary {
    animation: none;
  }
}

.lists {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(210px, 1fr));
  gap: var(--sp-12);
}

.lists p {
  display: flex;
  justify-content: space-between;
  gap: var(--sp-8);
  margin: 0;
  overflow: hidden;
  font-size: var(--fs-hint);
}

.lists code,
.lists span {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.tail {
  display: flex;
  flex-direction: column;
  min-height: var(--size-220);
  max-height: var(--size-420);
  overflow: auto;
  padding: var(--sp-8);
  background: var(--color-fill-1);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-medium);
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
  white-space: pre-wrap;
}

.tail code {
  white-space: pre-wrap;
  word-break: break-all;
}

.empty {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>
