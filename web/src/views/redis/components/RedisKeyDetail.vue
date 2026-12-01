<script setup lang="ts">
import { computed } from 'vue'
import type { RedisValue } from '../../../api/redis'
import { UiAlert, UiDescriptions, UiTag } from '../../../components/ui'

const props = defineProps<{
  value: RedisValue | null
  loading: boolean
  error: string
}>()

function ttlLabel(ttl: number): string {
  if (ttl === -1) return '永久'
  if (ttl === -2) return '已不存在'
  return `${ttl} 秒`
}

function memoryLabel(value: number): string {
  return value < 0 ? '不可用' : `${value} B`
}

function typeLabel(value: string): string {
  const labels: Record<string, string> = {
    string: 'String',
    hash: 'Hash',
    list: 'List',
    set: 'Set',
    zset: 'Sorted Set',
    stream: 'Stream',
  }
  return labels[value] ?? value
}

const rows = computed(() => {
  const value = props.value
  if (!value) return []
  return [
    { label: '类型', value: typeLabel(value.type) },
    { label: 'TTL', value: ttlLabel(value.ttl) },
    { label: 'MEMORY USAGE', value: memoryLabel(value.memory_usage) },
    { label: '元素/长度', value: String(value.length) },
  ]
})
</script>

<template>
  <div class="detail">
    <div v-if="loading" class="hint">正在读取 key 详情…</div>
    <UiAlert v-else-if="error" type="error" title="读取 key 详情失败">{{ error }}</UiAlert>
    <template v-else-if="value">
      <div class="head">
        <UiTag color="blue">{{ typeLabel(value.type) }}</UiTag>
        <UiTag v-if="value.truncated" color="orange">已截断</UiTag>
        <span class="hint">内容上限：String 64 KiB，集合 100 项，Stream 最近 20 条。</span>
      </div>
      <UiDescriptions :data="rows" :column="{ xs: 1, sm: 2, md: 2, lg: 4, xl: 4, xxl: 4 }" />
      <UiAlert v-if="value.truncated" type="warning" title="只显示部分内容">
        该类型超出 v1 的读取上限；下方内容不代表完整数据。删除操作仍作用于整个 key。
      </UiAlert>

      <section v-if="value.type === 'string'" class="block">
        <h3>值</h3>
        <pre class="value mono">{{ value.value ?? '' }}</pre>
      </section>

      <section v-else-if="value.type === 'hash'" class="block">
        <h3>字段</h3>
        <div v-if="value.hash?.length" class="pairs">
          <div v-for="(item, index) in value.hash" :key="index" class="pair">
            <span class="mono field">{{ item.field }}</span>
            <pre class="value mono">{{ item.value }}</pre>
          </div>
        </div>
        <p v-else class="hint">Hash 为空。</p>
      </section>

      <section v-else-if="value.type === 'list'" class="block">
        <h3>元素</h3>
        <ol v-if="value.list?.length" class="items">
          <li v-for="(item, index) in value.list" :key="index"><pre class="value mono">{{ item }}</pre></li>
        </ol>
        <p v-else class="hint">List 为空。</p>
      </section>

      <section v-else-if="value.type === 'set'" class="block">
        <h3>成员</h3>
        <div v-if="value.set?.length" class="items">
          <span v-for="(item, index) in value.set" :key="index" class="member mono">{{ item }}</span>
        </div>
        <p v-else class="hint">Set 为空。</p>
      </section>

      <section v-else-if="value.type === 'zset'" class="block">
        <h3>成员与分数</h3>
        <div v-if="value.zset?.length" class="pairs">
          <div v-for="(item, index) in value.zset" :key="index" class="pair zset">
            <span class="mono field">{{ item.member }}</span>
            <span class="mono score">{{ item.score }}</span>
          </div>
        </div>
        <p v-else class="hint">Sorted Set 为空。</p>
      </section>

      <section v-else-if="value.type === 'stream'" class="block">
        <h3>最近记录</h3>
        <div v-if="value.stream?.entries?.length" class="stream">
          <article v-for="entry in value.stream.entries" :key="entry.id" class="entry">
            <strong class="mono">{{ entry.id }}</strong>
            <div v-for="(field, index) in entry.fields" :key="index" class="field-row">
              <span class="mono field">{{ field.field }}</span>
              <pre class="value mono">{{ field.value }}</pre>
            </div>
          </article>
        </div>
        <p v-else class="hint">Stream 为空。</p>
      </section>
    </template>
  </div>
</template>

<style scoped>
.detail {
  display: flex;
  flex-direction: column;
  gap: var(--sp-12);
}

.head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.block h3 {
  margin: 0 0 var(--sp-8);
  font-size: var(--fs-body);
}

.value {
  margin: 0;
  max-height: 260px;
  overflow: auto;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}

.pairs,
.stream,
.items {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
}

.pair,
.field-row,
.zset {
  display: flex;
  gap: var(--sp-8);
  min-width: 0;
}

.pair,
.field-row {
  flex-direction: column;
}

.zset {
  align-items: center;
}

.field,
.score {
  color: var(--color-text-2);
}

.member {
  padding: var(--sp-4) var(--sp-8);
  border: 1px solid var(--color-border-1);
  border-radius: var(--sp-4);
  overflow-wrap: anywhere;
}

.items {
  margin: 0;
  padding-left: var(--sp-24);
}

.entry {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
  padding: var(--sp-8);
  border: 1px solid var(--color-border-1);
  border-radius: var(--sp-4);
}

.mono {
  font-family: var(--font-family-code);
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>
