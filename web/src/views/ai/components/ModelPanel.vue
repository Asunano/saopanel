<script setup lang="ts">
// The model panel inside the composer, modelled on Doubao's picker: models
// grouped by channel, and the two settings that belong to a message — thinking
// mode and reasoning effort — as rows at the bottom that open a small submenu.
// The panel opens upward because the composer sits at the bottom of the pane.
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import type { Provider } from '../../../api/ai'

const props = defineProps<{
  providers: Provider[]
  currentId: string
  label: string
  ready: boolean
  thinking: 'auto' | 'on' | 'off'
  effort: string
}>()

const emit = defineEmits<{
  (e: 'select', provider: Provider): void
  (e: 'thinking', value: 'auto' | 'on' | 'off'): void
  (e: 'effort', value: string): void
  (e: 'more'): void
  (e: 'manage'): void
}>()

const open = ref(false)
const sub = ref<'' | 'thinking' | 'effort'>('')
const root = ref<HTMLElement | null>(null)

const THINKING: { value: 'auto' | 'on' | 'off'; label: string; hint: string }[] = [
  { value: 'auto', label: '跟随模型', hint: '不发送开关，由服务商决定' },
  { value: 'on', label: '开启', hint: '请求发送 thinking.type=enabled' },
  { value: 'off', label: '关闭', hint: '不发送思考强度，直接回答' },
]
const EFFORT: { value: string; label: string }[] = [
  { value: '', label: '跟随模型' },
  { value: 'low', label: '低' },
  { value: 'medium', label: '中' },
  { value: 'high', label: '高' },
  { value: 'xhigh', label: '超级（xhigh）' },
  { value: 'max', label: '极高（max）' },
]

const thinkingLabel = computed(
  () => THINKING.find((item) => item.value === props.thinking)?.label ?? '跟随模型',
)
const effortLabel = computed(
  () => EFFORT.find((item) => item.value === props.effort)?.label ?? '跟随模型',
)

function host(url: string): string {
  try {
    return new URL(url).host
  } catch {
    return url
  }
}

const groups = computed(() => {
  const map = new Map<string, { key: string; label: string; items: Provider[] }>()
  for (const provider of props.providers) {
    const key = provider.channel_id || provider.kind
    const label = provider.channel_name || host(provider.base_url)
    const group = map.get(key) ?? { key, label, items: [] }
    group.items.push(provider)
    map.set(key, group)
  }
  return [...map.values()]
})

const usable = computed(
  () =>
    props.providers.filter(
      (p) => (p.kind === 'openai' || p.kind === 'ollama') && p.base_url_valid !== false,
    ).length,
)

function toggle() {
  open.value = !open.value
  if (!open.value) sub.value = ''
}

function close() {
  open.value = false
  sub.value = ''
}

function pick(provider: Provider) {
  close()
  if (provider.id !== props.currentId) emit('select', provider)
}

function openSub(which: 'thinking' | 'effort') {
  sub.value = which
}

function chooseThinking(value: 'auto' | 'on' | 'off') {
  close()
  if (value !== props.thinking) emit('thinking', value)
}

function chooseEffort(value: string) {
  close()
  if (value !== props.effort) emit('effort', value)
}

function onDocumentClick(event: MouseEvent) {
  if (!root.value?.contains(event.target as Node)) close()
}

function onKey(event: KeyboardEvent) {
  if (event.key !== 'Escape') return
  if (sub.value) {
    sub.value = ''
    return
  }
  close()
}

onMounted(() => {
  document.addEventListener('click', onDocumentClick)
  document.addEventListener('keydown', onKey)
})
onBeforeUnmount(() => {
  document.removeEventListener('click', onDocumentClick)
  document.removeEventListener('keydown', onKey)
})
</script>

<template>
  <div ref="root" class="model-wrap">
    <button
      type="button"
      class="model-chip"
      :aria-expanded="open"
      aria-haspopup="dialog"
      :title="ready ? `当前模型：${label}` : '还没有可用模型'"
      @click="toggle"
    >
      <span class="dot" :class="{ ok: ready }" aria-hidden="true" />
      <span class="name">{{ label }}</span>
      <span class="chev" aria-hidden="true">▾</span>
    </button>

    <div v-if="open" class="panel" role="dialog" aria-label="模型设置" @click.stop>
      <template v-if="sub === 'thinking'">
        <button type="button" class="back" @click="sub = ''">‹ 思考模式</button>
        <button
          v-for="item in THINKING"
          :key="item.value"
          type="button"
          class="option"
          :class="{ active: item.value === thinking }"
          @click="chooseThinking(item.value)"
        >
          <span class="option-main">
            <span class="option-label">{{ item.label }}</span>
            <span class="option-hint">{{ item.hint }}</span>
          </span>
          <span v-if="item.value === thinking" class="check" aria-hidden="true">✓</span>
        </button>
      </template>

      <template v-else-if="sub === 'effort'">
        <button type="button" class="back" @click="sub = ''">‹ 思考强度</button>
        <button
          v-for="item in EFFORT"
          :key="item.value || 'auto'"
          type="button"
          class="option"
          :class="{ active: item.value === effort }"
          :disabled="thinking === 'off'"
          @click="chooseEffort(item.value)"
        >
          <span class="option-label">{{ item.label }}</span>
          <span v-if="item.value === effort" class="check" aria-hidden="true">✓</span>
        </button>
        <p v-if="thinking === 'off'" class="note">思考模式为“关闭”，强度不会发送。</p>
      </template>

      <template v-else>
        <p class="panel-title">
          切换模型
          <span class="panel-hint">{{ usable }} 个可用</span>
        </p>
        <div v-if="groups.length" class="groups">
          <section v-for="group in groups" :key="group.key" class="group">
            <p class="group-label" :title="group.label">{{ group.label }}</p>
            <button
              v-for="provider in group.items"
              :key="provider.id"
              type="button"
              role="option"
              class="item"
              :class="{ active: provider.id === currentId }"
              :aria-selected="provider.id === currentId"
              @click="pick(provider)"
            >
              <span class="item-main">
                <span class="item-model">{{ provider.model }}</span>
                <span class="item-sub">{{ provider.key ? 'Key ' + provider.key : '无 Key' }}</span>
              </span>
              <span v-if="provider.id === currentId" class="check" aria-hidden="true">✓</span>
              <span v-else-if="!provider.enabled" class="switch-hint">切换</span>
            </button>
          </section>
        </div>
        <p v-else class="panel-empty">还没有可用模型。</p>

        <div class="footer">
          <button type="button" class="row" @click="openSub('thinking')">
            <span class="row-label">思考模式</span>
            <span class="row-value">{{ thinkingLabel }} <span class="row-chev">›</span></span>
          </button>
          <button
            type="button"
            class="row"
            :disabled="thinking === 'off'"
            @click="openSub('effort')"
          >
            <span class="row-label">思考强度</span>
            <span class="row-value">{{ effortLabel }} <span class="row-chev">›</span></span>
          </button>
          <button type="button" class="row" @click="emit('more'); close()">
            <span class="row-label">上下文与输出</span>
            <span class="row-value">更多参数 <span class="row-chev">›</span></span>
          </button>
          <button type="button" class="manage" @click="emit('manage'); close()">
            管理模型与渠道
          </button>
        </div>
      </template>
    </div>
  </div>
</template>

<style scoped src="./ModelPanel.css"></style>
