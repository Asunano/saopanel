<script setup lang="ts">
// The composer, arranged like Doubao/DeepSeek: the text field on top, one
// status pill and the model panel on the bottom row, and a round send button
// that becomes a stop button in place. Model, thinking mode and effort all live
// in this box because they apply to the next message, not to the whole page.
import { computed, ref } from 'vue'
import { UiTextarea } from '../../../components/ui'
import ModelPanel from './ModelPanel.vue'
import type { Provider } from '../../../api/ai'

const draft = defineModel<string>({ required: true })

const props = defineProps<{
  ready: boolean
  busy: boolean
  canSend: boolean
  placeholder: string
  approvalTool: string
  providers: Provider[]
  currentId: string
  modelLabel: string
  thinking: 'auto' | 'on' | 'off'
  effort: string
}>()

const emit = defineEmits<{
  (e: 'submit'): void
  (e: 'stop'): void
  (e: 'select', provider: Provider): void
  (e: 'thinking', value: 'auto' | 'on' | 'off'): void
  (e: 'effort', value: string): void
  (e: 'more'): void
  (e: 'manage'): void
}>()

const input = ref<{ $el?: HTMLTextAreaElement } | null>(null)
const composing = ref(false)
const canSubmit = computed(() => props.ready && props.canSend && draft.value.trim().length > 0)
const thinkingOn = computed(() => props.thinking === 'on')

function onKeydown(event: KeyboardEvent) {
  if (event.key !== 'Enter' || event.shiftKey) return
  if (event.isComposing || composing.value) return
  event.preventDefault()
  if (props.busy || !canSubmit.value) return
  emit('submit')
}

// One click is the DeepSeek gesture: off -> on. "Follow the model" stays
// reachable from the model panel, which also explains the three states.
function toggleThinking() {
  emit('thinking', thinkingOn.value ? 'off' : 'on')
}

function sendOrStop() {
  if (props.busy) emit('stop')
  else if (canSubmit.value) emit('submit')
}

function focus() {
  const el = input.value?.$el
  if (el instanceof HTMLElement) el.focus()
}

defineExpose({ focus })
</script>

<template>
  <div class="composer" :class="{ 'is-busy': busy }">
    <p v-if="approvalTool" class="approval">
      AI 正在等待你批准 <code>{{ approvalTool }}</code>
    </p>
    <UiTextarea
      ref="input"
      v-model="draft"
      class="field"
      aria-label="消息内容"
      allow-clear
      :placeholder="placeholder"
      :disabled="!ready || approvalTool !== ''"
      :auto-size="{ minRows: 1, maxRows: 8 }"
      @keydown="onKeydown"
      @compositionstart="composing = true"
      @compositionend="composing = false"
    />
    <div class="bar">
      <button
        type="button"
        class="pill"
        :class="{ on: thinkingOn, auto: thinking === 'auto' }"
        :aria-pressed="thinkingOn"
        :title="
          thinking === 'auto'
            ? '深度思考：跟随模型（点击开启）'
            : thinkingOn
              ? '深度思考：已开启（点击关闭）'
              : '深度思考：已关闭（点击开启）'
        "
        @click="toggleThinking"
      >
        <span class="pill-dot" aria-hidden="true" />
        深度思考
        <span v-if="thinking === 'auto'" class="pill-state">自动</span>
      </button>

      <div class="right">
        <ModelPanel
          :providers="providers"
          :current-id="currentId"
          :label="modelLabel"
          :ready="ready"
          :thinking="thinking"
          :effort="effort"
          @select="emit('select', $event)"
          @thinking="emit('thinking', $event)"
          @effort="emit('effort', $event)"
          @more="emit('more')"
          @manage="emit('manage')"
        />
        <button
          type="button"
          class="send"
          :class="{ stop: busy }"
          :disabled="!busy && !canSubmit"
          :aria-label="busy ? '停止回答' : '发送消息'"
          :title="busy ? '停止回答' : '发送（Enter）'"
          @click="sendOrStop"
        >
          <span v-if="busy" class="stop-mark" aria-hidden="true" />
          <span v-else aria-hidden="true">↑</span>
        </button>
      </div>
    </div>
  </div>
</template>

<style scoped>
.composer {
  display: flex;
  flex: 0 0 auto;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-4);
  padding: var(--sp-12) var(--sp-12) var(--sp-8);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-large);
  background: var(--color-bg-1);
  box-shadow: var(--shadow-card);
  transition: border-color 0.15s ease;
}

.composer:focus-within {
  border-color: rgba(var(--primary-6), 0.45);
}

.field {
  min-width: 0;
}

.bar {
  display: flex;
  min-width: 0;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--sp-8);
}

.pill {
  display: inline-flex;
  flex: none;
  align-items: center;
  gap: var(--sp-4);
  padding: var(--sp-4) var(--sp-8);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-round);
  background: transparent;
  color: var(--color-text-2);
  font: inherit;
  font-size: var(--fs-hint);
  cursor: pointer;
}

.pill:hover {
  border-color: rgba(var(--primary-6), 0.45);
  color: var(--color-text-1);
}

.pill.on {
  border-color: rgb(var(--primary-6));
  background: rgba(var(--primary-6), 0.1);
  color: rgb(var(--primary-6));
}

.pill-dot {
  width: var(--sp-8);
  height: var(--sp-8);
  flex: none;
  border-radius: var(--border-radius-circle);
  background: var(--color-text-3);
}

.pill.on .pill-dot {
  background: rgb(var(--primary-6));
}

.pill-state {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.pill.on .pill-state {
  color: rgb(var(--primary-6));
}

.right {
  display: flex;
  min-width: 0;
  align-items: center;
  gap: var(--sp-4);
}

.send {
  display: grid;
  width: var(--control-height);
  height: var(--control-height);
  flex: none;
  place-items: center;
  border: 0;
  border-radius: var(--border-radius-circle);
  background: rgb(var(--primary-6));
  color: #fff;
  font-size: var(--fs-section);
  line-height: 1;
  cursor: pointer;
}

.send:hover:not(:disabled) {
  background: rgb(var(--primary-5));
}

.send:disabled {
  background: var(--color-fill-3);
  color: var(--color-text-3);
  cursor: default;
}

.send.stop {
  background: rgb(var(--danger-6));
}

.stop-mark {
  width: var(--sp-8);
  height: var(--sp-8);
  border-radius: var(--border-radius-small);
  background: #fff;
}

.approval {
  margin: 0;
  padding: var(--sp-4) var(--sp-8);
  color: var(--color-text-2);
  font-size: var(--fs-hint);
}

.approval code {
  font-family: var(--font-mono);
}

@media (max-width: 720px) {
  .composer {
    padding: var(--sp-8);
  }

  .pill {
    padding: var(--sp-4) var(--sp-8);
  }

  .send {
    width: var(--control-height);
    height: var(--control-height);
  }
}
</style>
