<script setup lang="ts">
// The history sidebar. It owns no data: the page passes the list, the active
// id and the three actions. A compact row is enough for an operator to
// recognise a conversation; the full transcript lives in the thread.

import { computed, ref } from 'vue'
import { EmptyState, UiButton, UiInput, UiPopconfirm, UiSkeleton } from '../../../components/ui'
import type { ConversationSummary } from '../../../api/ai'

const props = defineProps<{
  conversations: ConversationSummary[]
  activeId?: string
  loading?: boolean
  error?: string
  // The mobile modal already has a title; hiding the inner one avoids two
  // identical headings stacked on a small screen.
  compactHeader?: boolean
}>()

const emit = defineEmits<{
  select: [id: string]
  remove: [id: string]
  'new-chat': []
}>()

// The stored preview is the assistant's raw markdown; a one-line summary reads
// better without the markers.
function plainPreview(text: string): string {
  return text
    .replace(/```[\s\S]*?```/g, ' ')
    .replace(/[*_`#>]+/g, '')
    .replace(/\s+/g, ' ')
    .trim()
}

const query = ref('')
const filtered = computed(() => {
  const keyword = query.value.trim().toLowerCase()
  if (!keyword) return props.conversations
  return props.conversations.filter((item) =>
    `${item.title} ${item.preview} ${item.model}`.toLowerCase().includes(keyword),
  )
})
const countLabel = computed(() => (props.conversations.length ? `${props.conversations.length} 段` : ''))

function relativeTime(ms: number): string {
  const diff = Math.max(0, Date.now() - ms)
  const minute = 60_000
  if (diff < minute) return '刚刚'
  if (diff < 60 * minute) return `${Math.floor(diff / minute)} 分钟前`
  const hour = 60 * minute
  if (diff < 24 * hour) return `${Math.floor(diff / hour)} 小时前`
  const day = 24 * hour
  if (diff < 7 * day) return `${Math.floor(diff / day)} 天前`
  return new Date(ms).toLocaleDateString('zh-CN', { month: 'numeric', day: 'numeric' })
}
</script>

<template>
  <div class="history-list">
    <div class="history-head" :class="{ compact: compactHeader }">
      <span v-if="!compactHeader" class="history-title">历史对话</span>
      <UiButton size="mini" type="text" aria-label="开始新对话" @click="emit('new-chat')">
        新对话
      </UiButton>
    </div>
    <p v-if="!compactHeader && countLabel" class="history-count">{{ countLabel }}</p>
    <UiInput
      v-if="conversations.length"
      v-model="query"
      class="history-search"
      size="small"
      allow-clear
      placeholder="搜索历史对话"
      aria-label="搜索历史对话"
    />

    <!-- A bare "正在读取…" named nothing: the placeholder is the list's own shape, so it is a
         skeleton. -->
    <UiSkeleton v-if="loading" :animation="true" />
    <p v-else-if="error" class="history-note history-error">{{ error }}</p>
    <EmptyState
      v-else-if="!conversations.length"
      title="还没有历史对话"
      reason="完成一轮回答后，对话会保存在这里。"
      next="也可以直接开始新对话。"
      cta="新对话"
      @action="emit('new-chat')"
    />
    <EmptyState
      v-else-if="!filtered.length"
      kind="filtered"
      title="没有匹配的历史"
      reason="当前搜索词没有命中标题、摘要或模型。"
      next="清除搜索后再试。"
      cta="清除搜索"
      @action="query = ''"
    />

    <ul v-else class="history-items">
      <li
        v-for="item in filtered"
        :key="item.id"
        class="history-item"
        :class="{ active: item.id === activeId }"
      >
        <button type="button" class="item-main" @click="emit('select', item.id)">
          <span class="item-title">{{ item.title || '未命名对话' }}</span>
          <span v-if="item.preview" class="item-preview">{{ plainPreview(item.preview) }}</span>
          <span class="item-meta">
            <span class="item-model">{{ item.model || item.provider || '默认模型' }}</span>
            <span>{{ relativeTime(item.updated_at) }}</span>
          </span>
        </button>
        <UiPopconfirm
          content="删除这段历史对话？"
          position="left"
          @ok="emit('remove', item.id)"
        >
          <UiButton
            class="item-delete"
            size="mini"
            type="text"
            status="danger"
            aria-label="删除历史对话"
          >
            删除
          </UiButton>
        </UiPopconfirm>
      </li>
    </ul>
  </div>
</template>

<style scoped>
.history-list {
  display: flex;
  flex: 1;
  flex-direction: column;
  width: 100%;
  min-width: 0;
  height: 100%;
  min-height: 0;
}

.history-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--sp-8);
  padding: 0 var(--sp-4) var(--sp-8);
}

.history-head.compact {
  justify-content: flex-end;
}

.history-title {
  font-size: var(--fs-body);
  font-weight: 600;
  color: var(--color-text-1);
}

.history-count,
.history-note {
  margin: 0;
  padding: 0 var(--sp-4) var(--sp-8);
  font-size: var(--fs-hint);
  color: var(--color-text-3);
}

.history-search {
  margin-bottom: var(--sp-12);
}

.history-error {
  color: rgb(var(--danger-6));
}

.history-items {
  display: flex;
  flex: 1;
  flex-direction: column;
  gap: var(--sp-4);
  min-height: 0;
  margin: 0;
  padding: 0;
  overflow-y: auto;
  list-style: none;
}

.history-item {
  display: flex;
  align-items: flex-start;
  gap: var(--sp-4);
  border-radius: var(--border-radius-medium);
  transition: background-color 0.15s;
}

.history-item:hover {
  background: var(--color-fill-2);
}

.history-item.active {
  background: rgba(var(--primary-6), 0.08);
  box-shadow: inset 2px 0 0 rgb(var(--primary-6));
}

.history-item.active .item-title {
  color: rgb(var(--primary-6));
  font-weight: 600;
}

.item-main {
  display: flex;
  flex: 1;
  flex-direction: column;
  gap: var(--sp-4);
  min-width: 0;
  padding: var(--sp-8);
  border: 0;
  background: transparent;
  color: inherit;
  text-align: left;
  cursor: pointer;
}

.item-title {
  width: 100%;
  overflow: hidden;
  font-size: var(--fs-body);
  color: var(--color-text-1);
  text-overflow: ellipsis;
  white-space: nowrap;
}

.item-preview {
  display: -webkit-box;
  width: 100%;
  overflow: hidden;
  font-size: var(--fs-hint);
  line-height: 1.4;
  color: var(--color-text-3);
  -webkit-box-orient: vertical;
  -webkit-line-clamp: 2;
}

.item-meta {
  display: flex;
  gap: var(--sp-4);
  width: 100%;
  overflow: hidden;
  font-size: var(--fs-hint);
  color: var(--color-text-3);
  white-space: nowrap;
}

.item-model {
  max-width: 70%;
  overflow: hidden;
  text-overflow: ellipsis;
}

.item-delete {
  flex: none;
  margin-top: var(--sp-4);
  opacity: 0;
  transition: opacity 0.15s ease;
}

/* A red delete label on every row is noise; reveal it for the row the pointer
   or keyboard is on. Touch devices have no hover, so they keep a quiet copy. */
.history-item:hover .item-delete,
.history-item:focus-within .item-delete,
.history-item.active .item-delete {
  opacity: 1;
}

.item-delete:hover {
  opacity: 1;
}

@media (hover: none) {
  .item-delete {
    opacity: 0.55;
  }
}
</style>
