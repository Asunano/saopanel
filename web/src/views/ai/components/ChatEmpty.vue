<script setup lang="ts">
// The first screen. It answers three questions in one place: what this thing
// can do (four prompts with a hint each), where to continue (recent threads),
// and what it will never do without asking (the lead line). No giant empty
// card: the transcript area is the page, and the prompt grid is its content.
import { UiButton, UiCard } from '../../../components/ui'
import type { ConversationSummary } from '../../../api/ai'
import { shortcutPrompts } from '../shortcuts'

defineProps<{
  recent: ConversationSummary[]
  /** False when the history rail already lists them. */
  showRecent: boolean
}>()

const emit = defineEmits<{
  (e: 'pick', text: string): void
  (e: 'open-history', id: string): void
  (e: 'history'): void
}>()

function when(ms: number): string {
  if (!ms) return ''
  const diff = Math.max(0, Date.now() - ms)
  const minute = 60_000
  if (diff < minute) return '刚刚'
  const hour = 60 * minute
  if (diff < hour) return `${Math.floor(diff / minute)} 分钟前`
  const day = 24 * hour
  if (diff < day) return `${Math.floor(diff / hour)} 小时前`
  if (diff < 7 * day) return `${Math.floor(diff / day)} 天前`
  return new Date(ms).toLocaleDateString('zh-CN')
}
</script>

<template>
  <div class="empty">
    <div class="hero">
      <div class="mark" aria-hidden="true">AI</div>
      <div class="hero-copy">
        <h2 class="title">有什么我能帮你的吗？</h2>
        <p class="lead">
          可以让我巡检服务器、查日志或定位异常；写操作会先请你确认。
        </p>
      </div>
    </div>

    <div class="prompts" role="group" aria-label="快捷提示">
      <UiCard
        v-for="prompt in shortcutPrompts"
        :key="prompt.label"
        class="prompt-card"
        hoverable
        flush
      >
        <button type="button" class="prompt" @click="emit('pick', prompt.prompt)">
          <span class="prompt-label">{{ prompt.label }}</span>
          <span class="prompt-hint">{{ prompt.hint }}</span>
        </button>
      </UiCard>
    </div>

    <section v-if="showRecent && recent.length" class="recent" aria-label="最近对话">
      <div class="recent-head">
        <span class="recent-title">最近对话</span>
        <UiButton type="text" size="mini" @click="emit('history')">全部</UiButton>
      </div>
      <button
        v-for="conversation in recent"
        :key="conversation.id"
        type="button"
        class="recent-item"
        @click="emit('open-history', conversation.id)"
      >
        <span class="recent-name">{{ conversation.title || '未命名对话' }}</span>
        <span class="recent-meta">
          {{ conversation.model || '默认模型' }}
          <template v-if="conversation.updated_at">· {{ when(conversation.updated_at) }}</template>
        </span>
      </button>
    </section>
  </div>
</template>

<style scoped>
.empty {
  display: flex;
  width: 100%;
  flex-direction: column;
  align-items: stretch;
  gap: var(--sp-24);
  padding: var(--sp-16) 0;
  text-align: left;
}

.hero {
  display: flex;
  min-width: 0;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-16);
}

.hero-copy {
  display: flex;
  min-width: 0;
  flex: 1 1 var(--size-260);
  flex-direction: column;
  gap: var(--sp-4);
}

.mark {
  display: grid;
  width: var(--sp-48);
  height: var(--sp-48);
  flex: none;
  place-items: center;
  border-radius: var(--border-radius-large);
  background: linear-gradient(135deg, rgba(var(--primary-6), 0.16), rgba(var(--primary-6), 0.04));
  color: rgb(var(--primary-6));
  font-size: var(--fs-section);
  font-weight: 700;
}

.title {
  margin: 0;
  color: var(--color-text-1);
  font-size: var(--fs-hero);
  font-weight: 600;
  line-height: 1.35;
}

.lead {
  max-width: 72em;
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-body);
  line-height: 1.6;
}

.prompts {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  width: 100%;
  gap: var(--sp-12);
}

/* The tile's surface and hover elevation are Arco's (UiCard hoverable); the
   button inside owns only the hit area and the two text lines. */
.prompt-card {
  min-width: 0;
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-large);
  transition: border-color 0.15s ease;
}

.prompt-card:hover {
  border-color: rgba(var(--primary-6), 0.4);
}

.prompt {
  display: flex;
  width: 100%;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-4);
  padding: var(--sp-12);
  border: 0;
  background: transparent;
  color: var(--color-text-1);
  font: inherit;
  text-align: left;
  cursor: pointer;
}

.prompt:focus-visible {
  outline: 2px solid rgb(var(--primary-6));
  outline-offset: -2px;
  border-radius: var(--border-radius-large);
}

.prompt-label {
  font-size: var(--fs-body);
  font-weight: 600;
}

.prompt-hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  line-height: 1.5;
}

.recent {
  display: flex;
  width: 100%;
  flex-direction: column;
  gap: var(--sp-4);
  padding: var(--sp-12) var(--sp-16);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-large);
  background: var(--color-bg-2);
  text-align: left;
}

.recent-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--sp-8);
}

.recent-title {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  font-weight: 500;
}

.recent-item {
  display: flex;
  min-width: 0;
  align-items: baseline;
  justify-content: space-between;
  gap: var(--sp-12);
  padding: var(--sp-8);
  border: 0;
  border-radius: var(--border-radius-medium);
  background: transparent;
  font: inherit;
  text-align: left;
  cursor: pointer;
}

.recent-item:hover {
  background: var(--color-fill-2);
}

.recent-name {
  min-width: 0;
  overflow: hidden;
  color: var(--color-text-1);
  font-size: var(--fs-body);
  text-overflow: ellipsis;
  white-space: nowrap;
}

.recent-meta {
  flex: none;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

@media (min-width: 1280px) {
  .prompts {
    grid-template-columns: repeat(4, minmax(0, 1fr));
  }
}

@media (max-width: 520px) {
  .empty {
    gap: var(--sp-16);
    padding: var(--sp-8) 0;
  }

  .hero {
    gap: var(--sp-12);
  }

  .mark {
    width: var(--sp-32);
    height: var(--sp-32);
    font-size: var(--fs-hint);
  }

  .title {
    font-size: var(--fs-page);
  }

  /* Two compact cards keep all four prompts above the fold; the hint line is
     the first thing to go when width is the constraint. */
  .prompt-hint {
    display: none;
  }
}
</style>
