<script setup lang="ts">
// The composer, arranged like Doubao/DeepSeek: the text field on top, one
// status pill and the model panel on the bottom row, and a round send button
// that becomes a stop button in place. Model, thinking mode and effort all live
// in this box because they apply to the next message, not to the whole page.
import { computed, ref } from 'vue'
import { UiButton, UiCard, UiIcon, UiProgress, UiTextarea, UiTooltip } from '../../../components/ui'
import ModelPanel from './ModelPanel.vue'
import type { Provider } from '../../../api/ai'
import { formatBytes } from '../../../api/aiAttachments'
import type { ComposerAttachment } from '../../../composables/useChatAttachments'
import { ACCESS_MODES, accessModeOption, type AccessMode } from '../../../composables/aiModes'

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
  // P9-6: the files queued for the next message, and the node they are pinned to.
  attachments: ComposerAttachment[]
  attachmentNodeLabel?: string
  canAttach?: boolean
  /** Access mode the next chat request will carry. */
  accessMode: AccessMode
  /** "已自动放行 N 次（计划 …）" once a plan grant has fired; '' otherwise. */
  grantNote?: string
  /** A `pending_approval` restored from history. It never locks the field. */
  restoredApproval?: { approvalId: string; tool: string } | null
}>()

const emit = defineEmits<{
  (e: 'submit'): void
  (e: 'stop'): void
  (e: 'select', provider: Provider): void
  (e: 'thinking', value: 'auto' | 'on' | 'off'): void
  (e: 'effort', value: string): void
  (e: 'more'): void
  (e: 'manage'): void
  (e: 'attach', files: FileList): void
  (e: 'remove-attachment', key: string): void
  (e: 'retry-attachment', key: string): void
  (e: 'access-mode', mode: AccessMode): void
  (e: 'approve-restored'): void
  (e: 'deny-restored'): void
}>()

const input = ref<{ $el?: HTMLTextAreaElement } | null>(null)
const root = ref<HTMLElement | null>(null)
const picker = ref<HTMLInputElement | null>(null)
const uploading = computed(() => props.attachments.some((item) => item.status === 'uploading'))
const modes = ACCESS_MODES
const activeMode = computed(() => accessModeOption(props.accessMode))
const attachmentNode = computed(() => {
  const nodes = new Set<string>()
  for (const item of props.attachments) if (item.nodeId) nodes.add(item.nodeId)
  return nodes.size === 1 ? props.attachmentNodeLabel || [...nodes][0] : ''
})

// A hidden input is the only way a browser reveals a file. It is reset after
// every pick so selecting the same file twice still fires `change`.
function openPicker() {
  if (!props.canAttach || props.busy) return
  picker.value?.click()
}

function onPick(event: Event) {
  const target = event.target as HTMLInputElement
  const files = target.files
  if (files && files.length) emit('attach', files)
  target.value = ''
}
const composing = ref(false)
const canSubmit = computed(
  () => props.ready && props.canSend && !uploading.value && draft.value.trim().length > 0,
)
const thinkingOn = computed(() => props.thinking === 'on')

// iOS keeps the layout viewport behind the keyboard. After the focus animation
// starts, pull the composer to the nearest edge so the caret is not under it.
function onFieldFocus() {
  window.setTimeout(() => root.value?.scrollIntoView({ block: 'nearest', behavior: 'smooth' }), 150)
}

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
  // Arco's Textarea exposes its wrapper <div> as $el, so focusing it does
  // nothing; the real control is the <textarea> inside.
  input.value?.$el?.querySelector('textarea')?.focus()
}

defineExpose({ focus })
</script>

<template>
  <UiCard class="composer" :class="{ 'is-busy': busy }" :bordered="false" flush>
    <div ref="root" class="composer-body">
      <p v-if="approvalTool" class="approval">
        AI 正在等待你批准 <code>{{ approvalTool }}</code>
      </p>
      <!-- A restored approval is an offer, not a lock: the field below stays
           usable, and answering it is always scope=call. -->
      <div v-if="restoredApproval && !approvalTool" class="restored-approval">
        <span class="restored-text">
          待审批：<code>{{ restoredApproval.tool || '写操作' }}</code>
        </span>
        <span class="restored-actions">
          <UiButton size="small" :disabled="busy" @click="emit('deny-restored')">拒绝</UiButton>
          <UiButton size="small" type="primary" :disabled="busy" @click="emit('approve-restored')">
            批准
          </UiButton>
        </span>
      </div>
      <p v-if="grantNote" class="grant-note">{{ grantNote }}</p>
      <div v-if="attachments.length" class="attachments">
        <div v-for="item in attachments" :key="item.key" class="attachment" :class="item.status">
          <UiIcon name="file-text" :size="14" />
          <span class="attachment-name" :title="item.filename">{{ item.filename }}</span>
          <span class="attachment-size">{{ formatBytes(item.size) }}</span>
          <span v-if="item.status === 'uploading'" class="attachment-state">
            {{ item.percent }}%
          </span>
          <span v-else-if="item.status === 'failed'" class="attachment-state failed" :title="item.error">
            失败
          </span>
          <button
            v-if="item.status === 'failed'"
            type="button"
            class="attachment-action"
            @click="emit('retry-attachment', item.key)"
          >
            重试
          </button>
          <button
            type="button"
            class="attachment-action"
            :aria-label="`移除附件 ${item.filename}`"
            @click="emit('remove-attachment', item.key)"
          >
            ×
          </button>
          <!-- Arco's percent is a 0–1 ratio; item.percent is 0–100. -->
          <UiProgress
            v-if="item.status === 'uploading'"
            class="attachment-progress"
            :percent="Math.min(1, Math.max(0, item.percent / 100))"
            :show-text="false"
            size="mini"
          />
        </div>
        <p v-if="attachmentNode" class="attachment-node">
          附件固定在上传节点 {{ attachmentNode }}；切换节点后本轮附件不可用。
        </p>
      </div>
      <UiTextarea
        ref="input"
        v-model="draft"
        class="field"
        aria-label="消息内容"
        allow-clear
        :placeholder="placeholder"
        :disabled="!ready || approvalTool !== ''"
        :auto-size="{ minRows: 1, maxRows: 8 }"
        @focus="onFieldFocus"
        @keydown="onKeydown"
        @compositionstart="composing = true"
        @compositionend="composing = false"
      />
      <div class="bar">
        <div class="left">
          <div class="mode-group" role="group" :aria-label="`权限模式：${activeMode.label}`">
            <UiTooltip
              v-for="mode in modes"
              :key="mode.value"
              :content="mode.detail"
              position="top"
              mini
            >
              <button
                type="button"
                class="mode-btn"
                :class="{ active: mode.value === accessMode }"
                :aria-pressed="mode.value === accessMode"
                :title="mode.summary"
                @click="emit('access-mode', mode.value)"
              >
                {{ mode.label }}
              </button>
            </UiTooltip>
          </div>
          <UiButton
            class="thinking-btn"
            size="small"
            :type="thinkingOn ? 'primary' : 'secondary'"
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
            深度思考
            <span v-if="thinking === 'auto'" class="pill-state">自动</span>
          </UiButton>
        </div>

        <input
          ref="picker"
          class="picker"
          type="file"
          multiple
          tabindex="-1"
          aria-hidden="true"
          @change="onPick"
        />

        <div class="right">
          <UiButton
            class="attach-btn"
            size="small"
            :disabled="!canAttach || busy"
            aria-label="添加附件"
            title="添加附件（任意代码/压缩包，上传到当前节点）"
            @click="openPicker"
          >
            <UiIcon name="file-text" :size="14" />
            <span class="attach-label">附件</span>
          </UiButton>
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
          <UiButton
            class="send-btn"
            shape="circle"
            type="primary"
            :status="busy ? 'danger' : undefined"
            :disabled="!busy && !canSubmit"
            :aria-label="busy ? '停止回答' : '发送消息'"
            :title="busy ? '停止回答' : '发送（Enter）'"
            @click="sendOrStop"
          >
            <span v-if="busy" class="stop-mark" aria-hidden="true" />
            <span v-else aria-hidden="true">↑</span>
          </UiButton>
        </div>
      </div>
    </div>
  </UiCard>
</template>

<style scoped src="./ChatComposer.css"></style>
