<script setup lang="ts">
// The first screen. It answers three questions in one place: what this thing
// can do (four prompts with a hint each), where to continue (recent threads),
// and what it will never do without asking (the lead line). No giant empty
// card: the transcript area is the page, and the prompt grid is its content.
import { UiButton } from '../../../components/ui'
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

function when(seconds: number): string {
  if (!seconds) return ''
  const diff = Date.now() / 1000 - seconds
  if (diff < 3600) return '刚刚'
  if (diff < 86400) return `${Math.floor(diff / 3600)} 小时前`
  if (diff < 86400 * 7) return `${Math.floor(diff / 86400)} 天前`
  return new Date(seconds * 1000).toLocaleDateString('zh-CN')
}
</script>

<template>
  <div class="empty">
    <div class="mark" aria-hidden="true">AI</div>
    <h2 class="title">有什么我能帮你的吗？</h2>
    <p class="lead">
      可以让我巡检服务器、查日志或定位异常；写操作会先请你确认。
    </p>

    <div class="prompts" role="group" aria-label="快捷提示">
      <button
        v-for="prompt in shortcutPrompts"
        :key="prompt.label"
        type="button"
        class="prompt"
        @click="emit('pick', prompt.prompt)"
      >
        <span class="prompt-label">{{ prompt.label }}</span>
        <span class="prompt-hint">{{ prompt.hint }}</span>
      </button>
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
  max-width: 660px;
  margin: auto;
  flex-direction: column;
  align-items: center;
  gap: var(--sp-16);
  padding: var(--sp-24) 0;
  text-align: center;
}

.mark {
  display: grid;
  width: 48px;
  height: 48px;
  place-items: center;
  border-radius: var(--border-radius-circle);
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
}

.lead {
  max-width: 48ch;
  margin: calc(-1 * var(--sp-8)) 0 0;
  color: var(--color-text-3);
  font-size: var(--fs-body);
  line-height: 1.6;
}

.prompts {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  width: 100%;
  gap: var(--sp-8);
}

.prompt {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-4);
  padding: var(--sp-12);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-large);
  background: var(--color-bg-1);
  color: var(--color-text-1);
  font: inherit;
  text-align: left;
  cursor: pointer;
  transition: border-color 0.15s ease, transform 0.15s ease;
}

.prompt:hover {
  border-color: rgba(var(--primary-6), 0.45);
  transform: translateY(-1px);
}

.prompt-label {
  font-size: var(--fs-body);
  font-weight: 600;
}

.prompt-hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  line-height: 1.4;
}

.recent {
  display: flex;
  width: 100%;
  flex-direction: column;
  gap: var(--sp-4);
  padding-top: var(--sp-8);
  border-top: 1px solid var(--color-border-2);
  text-align: left;
}

.recent-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
}

.recent-title {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.recent-item {
  display: flex;
  min-width: 0;
  align-items: baseline;
  justify-content: space-between;
  gap: var(--sp-8);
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

@media (max-width: 520px) {
  .empty {
    justify-content: flex-start;
    gap: var(--sp-12);
    padding: var(--sp-8) 0;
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
  .prompt {
    padding: var(--sp-8);
  }

  .prompt-hint {
    display: none;
  }
}
</style>
