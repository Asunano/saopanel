<script setup lang="ts">
// One tool call, from "the model asked" to "here is what came back". The risk
// tag says how dangerous the call is; the status tag says what happened, and
// a failure is red, not grey.
import { computed, ref } from 'vue'
import { StatusTag, UiButton } from '../ui'
import { parseToolFailure } from './toolErrors'

const props = defineProps<{
  name: string
  args: string
  argsBytes?: number
  argsTruncated?: boolean
  risk: string
  status: 'proposed' | 'running' | 'ok' | 'failed' | 'denied'
  result?: string
}>()

const expanded = ref(false)
const ARG_LINES = 6
const RESULT_CHARS = 160

// read is neutral, write asks for attention, destructive is the one that can
// lose data. Colours are Arco's own tag palette, not a custom theme.
const riskTone = computed(() => {
  if (props.risk === 'destructive') return 'danger' as const
  if (props.risk === 'write') return 'warning' as const
  return 'neutral' as const
})

const riskLabel = computed(() => {
  switch (props.risk) {
    case 'destructive':
      return '破坏性'
    case 'write':
      return '写'
    default:
      return '读'
  }
})

const statusTone = computed(() => {
  if (props.status === 'ok') return 'success' as const
  if (props.status === 'failed') return 'danger' as const
  if (props.status === 'running') return 'info' as const
  if (props.status === 'proposed') return 'warning' as const
  return 'neutral' as const
})

const statusText = computed(() => {
  switch (props.status) {
    case 'ok':
      return '已执行'
    case 'running':
      return '执行中'
    case 'failed':
      return '失败'
    case 'denied':
      return '已拒绝'
    default:
      return '等待确认'
  }
})

const argsFull = computed(() => {
  try {
    return JSON.stringify(JSON.parse(props.args), null, 2)
  } catch {
    return props.args
  }
})

const argsEmpty = computed(() => {
  const value = argsFull.value.trim()
  return value === '{}' || value === '[]'
})
const argsLong = computed(
  () => argsFull.value.length > RESULT_CHARS || argsFull.value.split('\n').length > ARG_LINES,
)
const argsShown = computed(() => {
  if (expanded.value) return argsFull.value
  try {
    const briefArgs = brief(JSON.parse(props.args))
    if (briefArgs) return clip(briefArgs, 120)
  } catch {
    // Not JSON: keep the first lines rather than swallowing the raw text.
  }
  return argsFull.value.split('\n').slice(0, ARG_LINES).join('\n')
})

const resultFull = computed(() => props.result ?? '')

// A failed call is a first-class state: the card shows a Chinese class and a
// one-line explanation before the raw payload. The raw body stays available
// after expanding, but never occupies the collapsed run summary.
const failure = computed(() =>
  props.status === 'failed' ? parseToolFailure(resultFull.value) : null,
)
// Tool results are JSON from the dispatcher. On a phone a raw dump hides the
// conversation, so the collapsed card shows one human sentence and only the
// expanded card shows the payload.
const parsedResult = computed<{ ok: boolean; value: unknown }>(() => {
  if (!resultFull.value) return { ok: false, value: undefined }
  try {
    return { ok: true, value: JSON.parse(resultFull.value) }
  } catch {
    return { ok: false, value: undefined }
  }
})

function clip(value: string, limit = RESULT_CHARS): string {
  const clean = value.replace(/\s+/g, ' ').trim()
  return clean.length > limit ? `${clean.slice(0, limit)}…` : clean
}

function scalar(value: unknown): string {
  if (typeof value === 'string') return value
  if (typeof value === 'number' || typeof value === 'boolean') return String(value)
  return ''
}

function itemLabel(value: unknown): string {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return scalar(value)
  const row = value as Record<string, unknown>
  return scalar(row.name) || scalar(row.title) || scalar(row.id) || scalar(row.path)
}

function duration(seconds: unknown): string {
  if (typeof seconds !== 'number' || !Number.isFinite(seconds)) return ''
  if (seconds < 3600) return `${Math.round(seconds / 60)} 分钟`
  if (seconds < 86400) return `${Math.round(seconds / 3600)} 小时`
  return `${Math.round(seconds / 86400)} 天`
}

function objectBrief(value: Record<string, unknown>): string {
  const sites = value.sites
  if (Array.isArray(sites)) {
    const nginx = value.nginx
    const healthy = nginx && typeof nginx === 'object' && (nginx as Record<string, unknown>).ok === true
    return `站点 ${sites.length} 个${nginx ? ` · nginx ${healthy ? '正常' : '异常'}` : ''}`
  }
  const snapshot = value.snapshot
  if (snapshot && typeof snapshot === 'object') {
    const snap = snapshot as Record<string, unknown>
    const host = scalar(snap.hostname)
    const cpu = snap.cpu && typeof snap.cpu === 'object' ? scalar((snap.cpu as Record<string, unknown>).model) : ''
    const uptime = duration(snap.uptime_sec)
    return [host && `主机 ${host}`, uptime && `运行 ${uptime}`, cpu].filter(Boolean).join(' · ')
  }
  const panel = value.panel
  if (panel && typeof panel === 'object') {
    const row = panel as Record<string, unknown>
    const host = value.host && typeof value.host === 'object' ? (value.host as Record<string, unknown>) : null
    return [
      scalar(row.version) && `面板 ${scalar(row.version)}`,
      scalar(row.commit) && scalar(row.commit),
      host && scalar(host.os),
      host && scalar(host.arch),
    ].filter(Boolean).join(' · ')
  }
  const path = scalar(value.path)
  if (path) {
    const bytes = scalar(value.bytes) || scalar(value.size)
    return `${path}${bytes ? ` · ${bytes} 字节` : ''}`
  }
  const fields = Object.entries(value)
    .map(([key, entry]) => [key, scalar(entry)] as const)
    .filter(([, entry]) => entry)
    .slice(0, 3)
    .map(([key, entry]) => `${key}: ${clip(entry, 40)}`)
  return fields.join(' · ') || `对象（${Object.keys(value).length} 个字段）`
}

function brief(value: unknown): string {
  if (Array.isArray(value)) {
    if (value.length === 0) return '空列表'
    const names = value.slice(0, 3).map(itemLabel).filter(Boolean)
    return `共 ${value.length} 项${names.length ? `：${names.join('、')}` : ''}`
  }
  if (value && typeof value === 'object') return objectBrief(value as Record<string, unknown>)
  return scalar(value) || '没有内容'
}

const prettyResult = computed(() => {
  if (!parsedResult.value.ok) return resultFull.value
  try {
    return JSON.stringify(parsedResult.value.value, null, 2)
  } catch {
    return resultFull.value
  }
})

const resultLong = computed(() => prettyResult.value.length > RESULT_CHARS)
const resultShown = computed(() => {
  if (expanded.value) return prettyResult.value
  if (!resultFull.value) return ''
  if (!parsedResult.value.ok) return clip(resultFull.value)
  return clip(brief(parsedResult.value.value)) || clip(resultFull.value)
})

const collapsed = computed(() => argsLong.value || resultLong.value || Boolean(failure.value))
</script>

<template>
  <div class="tool" :class="{ expanded }">
    <div class="head">
      <code class="name">{{ name }}</code>
      <StatusTag :tone="riskTone" :text="riskLabel" />
      <StatusTag :tone="statusTone" :text="statusText" />
      <StatusTag v-if="argsTruncated" tone="warning" text="参数预览已截断" />
      <UiButton v-if="collapsed" class="toggle" type="text" size="mini" @click="expanded = !expanded">
        {{ expanded ? '收起' : '展开' }}
      </UiButton>
    </div>
    <div v-if="failure" class="failure">
      <StatusTag tone="danger" :text="failure.type" />
      <span class="failure-text">{{ failure.message }}</span>
      <code v-if="failure.code" class="failure-code">{{ failure.code }}</code>
    </div>
    <pre v-if="!argsEmpty" class="args">{{ argsShown }}</pre>
    <pre v-if="resultFull && (!failure || expanded)" class="result">{{ resultShown }}</pre>
  </div>
</template>

<style scoped>
.tool {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
  min-width: 0;
  max-width: 100%;
  padding: var(--sp-12);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-large);
  background: var(--color-bg-2);
}

.head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.toggle {
  margin-left: auto;
}

.name {
  font-size: var(--fs-body);
  color: var(--color-text-1);
}

.failure {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.failure-text {
  color: var(--color-text-2);
  font-size: var(--fs-hint);
  line-height: 1.5;
}

.failure-code {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.args,
.result {
  margin: 0;
  padding: var(--sp-8);
  border-radius: var(--border-radius-medium);
  font-size: var(--fs-hint);
  line-height: 1.5;
  white-space: pre-wrap;
  word-break: break-all;
}

.args {
  background: var(--color-fill-2);
}

.result {
  background: none;
  color: var(--color-text-2);
}

@media (max-width: 720px) {
  .tool {
    max-width: 100%;
  }
}
</style>
