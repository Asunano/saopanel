<script setup lang="ts">
// 只读值视图：string/hash/list/set/zset（stream 也按只读最近记录显示）。
// 每个值都带一个复制按钮，页面本身没有任何写入入口。
import type { RedisValue } from '../../../../api/redis'
import { copyText } from '../../../../components/ai/copy'
import { UiAlert, UiButton, UiSpin, UiTag, statusColor, toast } from '../../../../components/ui'

const props = defineProps<{
  value: RedisValue | null
  loading: boolean
  error: string
}>()

async function copy(text: string, label: string) {
  const ok = await copyText(text)
  if (ok) toast.success(`${label}已复制`)
  else toast.error('浏览器不允许写剪贴板，请手动选择复制')
}

function ttlLabel(ttl: number): string {
  if (ttl === -1) return '永久'
  if (ttl === -2) return '已不存在'
  return `${ttl} 秒`
}

function memoryLabel(value: number): string {
  return value < 0 ? '不可用' : `${value} B`
}

function ttlTone(ttl: number): 'success' | 'warning' | 'danger' {
  if (ttl === -2) return 'danger'
  if (ttl === -1) return 'success'
  return 'warning'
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
</script>

<template>
  <div class="detail">
    <!-- The sentence names what is being read, so it stays as the tip of Arco's spin. -->
    <UiSpin v-if="loading" tip="正在读取 key 详情…" />
    <!-- The failure itself is toasted by the workspace; this pane only keeps
         the placeholder so no red alert block persists in the modal. -->
    <div v-else-if="error" class="failed" role="status">
      <strong class="failed-title">读取失败</strong>
      <p class="hint">请关闭后重新打开该 key 重试。</p>
    </div>
    <template v-else-if="value">
      <div class="head">
        <UiTag size="small" color="arcoblue">{{ typeLabel(value.type) }}</UiTag>
        <UiTag size="small" :color="statusColor(ttlTone(value.ttl))">
          {{ `TTL ${ttlLabel(value.ttl)}` }}
        </UiTag>
        <UiTag size="small" color="gray">{{ `大小 ${memoryLabel(value.memory_usage)}` }}</UiTag>
        <UiTag size="small" color="gray">{{ `${value.length} 项` }}</UiTag>
        <UiTag v-if="value.truncated" size="small" color="orange">已截断</UiTag>
      </div>
      <p class="hint">只读视图。内容上限：String 64 KiB，集合 100 项，Stream 最近 20 条；写操作请使用 redis-cli。</p>
      <UiAlert v-if="value.truncated" type="warning" title="只显示部分内容">
        该类型超出读取上限；下方内容不代表完整数据。面板不提供修改入口。
      </UiAlert>

      <section v-if="value.type === 'string'" class="block">
        <header class="block-head">
          <h3>值</h3>
          <UiButton size="small" @click="copy(value.value ?? '', '值')">复制值</UiButton>
        </header>
        <pre class="value mono">{{ value.value ?? '' }}</pre>
      </section>

      <section v-else-if="value.type === 'hash'" class="block">
        <h3>字段</h3>
        <div v-if="value.hash?.length" class="pairs">
          <div v-for="(item, index) in value.hash" :key="index" class="pair">
            <div class="pair-head">
              <span class="mono field">{{ item.field }}</span>
              <UiButton size="small" @click="copy(item.value, '字段值')">复制</UiButton>
            </div>
            <pre class="value mono">{{ item.value }}</pre>
          </div>
        </div>
        <p v-else class="hint">Hash 为空。</p>
      </section>

      <section v-else-if="value.type === 'list'" class="block">
        <h3>元素</h3>
        <ol v-if="value.list?.length" class="items">
          <li v-for="(item, index) in value.list" :key="index">
            <div class="item-row">
              <pre class="value mono">{{ item }}</pre>
              <UiButton size="small" @click="copy(item, '元素')">复制</UiButton>
            </div>
          </li>
        </ol>
        <p v-else class="hint">List 为空。</p>
      </section>

      <section v-else-if="value.type === 'set'" class="block">
        <h3>成员</h3>
        <div v-if="value.set?.length" class="members">
          <div v-for="(item, index) in value.set" :key="index" class="member">
            <pre class="value mono">{{ item }}</pre>
            <UiButton size="small" @click="copy(item, '成员')">复制</UiButton>
          </div>
        </div>
        <p v-else class="hint">Set 为空。</p>
      </section>

      <section v-else-if="value.type === 'zset'" class="block">
        <h3>成员与分数</h3>
        <div v-if="value.zset?.length" class="pairs">
          <div v-for="(item, index) in value.zset" :key="index" class="pair zset">
            <span class="mono field">{{ item.member }}</span>
            <span class="mono score">{{ item.score }}</span>
            <UiButton size="small" @click="copy(item.member, '成员')">复制</UiButton>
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

.failed {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
}

.failed-title {
  color: var(--color-text-2);
  font-size: var(--fs-body);
}

.head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.block-head,
.pair-head,
.item-row {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: var(--sp-8);
  min-width: 0;
}

.block-head {
  margin-bottom: var(--sp-8);
}

.block h3 {
  margin: 0 0 var(--sp-8);
  font-size: var(--fs-body);
}

.block-head h3 {
  margin: 0;
}

.value {
  margin: 0;
  max-height: var(--size-260);
  overflow: auto;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}

.pairs,
.stream,
.items,
.members {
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
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: var(--sp-8);
  min-width: 0;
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
  border-radius: var(--border-radius-medium);
}

.hint {
  margin: 0;
}
</style>
