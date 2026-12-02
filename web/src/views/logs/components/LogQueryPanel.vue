<script setup lang="ts">
// Bounded query plus error aggregation. Both calls use the same source,
// since and line limit so the buckets explain the lines above them.
import { ref, watch } from 'vue'
import {
  getErrorBuckets,
  queryLogs,
  type LogBucket,
  type LogQuery,
  type LogSource,
} from '../../../api/logs'
import { StatusTag, UiAlert, UiButton, UiCard, UiEmpty, UiInput } from '../../../components/ui'

const props = defineProps<{ source: LogSource | null }>()

const since = ref('')
const linesInput = ref('200')
const loading = ref(false)
const error = ref('')
const result = ref<LogQuery | null>(null)
const buckets = ref<LogBucket[]>([])

function reset() {
  result.value = null
  buckets.value = []
  error.value = ''
}

async function run() {
  if (!props.source) return
  const limit = Number(linesInput.value)
  if (!Number.isInteger(limit) || limit < 1 || limit > 2000) {
    error.value = '行数必须是 1 到 2000 之间的整数'
    result.value = null
    buckets.value = []
    return
  }
  const sinceValue = since.value.trim() || undefined
  loading.value = true
  error.value = ''
  try {
    const [query, errors] = await Promise.all([
      queryLogs(props.source.id, { since: sinceValue, lines: limit }),
      getErrorBuckets(props.source.id, { since: sinceValue, lines: limit }),
    ])
    result.value = query
    buckets.value = [...errors.buckets].sort((a, b) => b.count - a.count)
  } catch (e) {
    error.value = e instanceof Error ? e.message : String(e)
  } finally {
    loading.value = false
  }
}

watch(
  () => props.source?.id,
  () => reset(),
  { immediate: true },
)
</script>

<template>
  <UiCard class="query-card" :bordered="false" title="查询与错误聚合">
    <div class="query-bar">
      <label class="field">
        <span class="hint">起始时间（可选）</span>
        <UiInput
          v-model="since"
          class="since-input"
          placeholder="2026-11-30T00:00:00Z"
          autocomplete="off"
        />
      </label>
      <label class="field">
        <span class="hint">行数</span>
        <UiInput v-model="linesInput" class="lines-input" type="number" :min="1" :max="2000" />
      </label>
      <UiButton type="primary" :loading="loading" :disabled="!source" @click="run">查询</UiButton>
    </div>
    <p class="hint">
      文件源的 since 使用 RFC3339；journal 源使用 journalctl 接受的时间格式。单次最多 2000 行。
    </p>

    <div class="query-scroll">
      <UiAlert v-if="error" type="error" title="查询失败">{{ error }}</UiAlert>

      <section v-if="result" class="section">
        <h4>结果 <span class="hint">{{ result.count }} 行</span></h4>
        <UiEmpty v-if="!result.lines.length" description="没有匹配的日志行" />
        <div v-else class="query-lines">
          <code v-for="(line, index) in result.lines" :key="index">{{ line }}</code>
        </div>
      </section>

      <section v-if="buckets.length" class="section">
        <h4>错误聚合 <span class="hint">{{ buckets.length }} 组</span></h4>
        <div class="buckets">
          <div v-for="bucket in buckets" :key="bucket.fingerprint" class="bucket">
            <StatusTag tone="danger" :text="`${bucket.count} 次`" />
            <div class="bucket-body">
              <code class="sample">{{ bucket.sample }}</code>
              <span class="hint fingerprint">{{ bucket.fingerprint }}</span>
            </div>
          </div>
        </div>
      </section>
    </div>
  </UiCard>
</template>

<style scoped>
.query-card {
  display: flex;
  height: 100%;
  min-height: 0;
  flex-direction: column;
}

.query-card > :deep(*:last-child) {
  display: flex;
  flex: 1 1 auto;
  min-height: 0;
  flex-direction: column;
}

.query-bar {
  flex: 0 0 auto;
  display: flex;
  flex-wrap: wrap;
  align-items: flex-end;
  gap: var(--sp-8);
  margin-bottom: var(--sp-8);
}

.field {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
}

.since-input {
  width: 240px;
}

.lines-input {
  width: 120px;
}

.section {
  min-width: 0;
  margin-top: var(--sp-12);
}

.query-scroll {
  flex: 1 1 auto;
  min-height: 0;
  overflow-y: auto;
}

.section h4 {
  display: flex;
  align-items: center;
  gap: var(--sp-8);
  margin: 0 0 var(--sp-8);
  font-size: var(--fs-hint);
}

.query-lines {
  display: flex;
  flex-direction: column;
  max-height: 360px;
  overflow: auto;
  padding: var(--sp-8);
  background: var(--color-fill-1);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-medium);
  font-family: var(--font-family-code);
  font-size: var(--fs-hint);
}

.query-lines code {
  white-space: pre-wrap;
  word-break: break-all;
}

.buckets {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
}

.bucket {
  display: flex;
  align-items: flex-start;
  gap: var(--sp-8);
  padding: var(--sp-8);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-medium);
}

.bucket-body {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
  min-width: 0;
}

.sample {
  font-family: var(--font-family-code);
  white-space: pre-wrap;
  word-break: break-all;
}

.fingerprint {
  overflow-wrap: anywhere;
  font-family: var(--font-family-code);
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

@media (max-width: 720px) {
  .since-input,
  .lines-input {
    width: 100%;
  }

  .field {
    flex: 1 1 100%;
  }
}
</style>
