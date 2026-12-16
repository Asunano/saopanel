<script setup lang="ts">
// The model panel inside the composer, modelled on Doubao's picker: models
// grouped by channel, and the two settings that belong to a message — thinking
// mode and reasoning effort — as rows at the bottom that open a small submenu.
// The panel opens upward because the composer sits at the bottom of the pane.
import { computed, nextTick, onBeforeUnmount, onMounted, ref, type ComponentPublicInstance } from 'vue'
import { UiButton } from '../../../components/ui'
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
// Inline placement used below 720px only (see placePanel).
const panelStyle = ref<Record<string, string>>({})
// A template ref on UiButton is the wrapper's instance, not the DOM node: the
// instance's root element is the <button> Arco renders.
const chip = ref<ComponentPublicInstance | null>(null)
const panel = ref<HTMLElement | null>(null)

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

// The panel is a role="dialog" popup, so focus has to follow the DOM: opening
// moves it to the first control, a sub-view takes it to its back row, going back
// returns it to the row that opened the sub-view, and closing returns it to the
// chip. Otherwise each of those steps unmounts the focused button and leaves the
// keyboard user on <body>.
function focusInPanel(selector: string) {
  void nextTick(() => panel.value?.querySelector<HTMLElement>(selector)?.focus())
}

// placePanel pins the popup to the viewport gutters on a phone. The panel is
// anchored to the chip's right edge, but at 390px the composer bar wraps and the
// chip no longer ends at the viewport edge, so a 358px panel would start off
// screen (x = -97 before this). Measuring the chip's wrapper is the only way to
// keep the panel inside the viewport without guessing the wrapped layout.
function placePanel() {
  const el = root.value
  if (typeof window === 'undefined' || !el || window.innerWidth > 720) {
    panelStyle.value = {}
    return
  }
  const rect = el.getBoundingClientRect()
  const gutter = 16 // --sp-16
  panelStyle.value = {
    left: `${Math.round(gutter - rect.left)}px`,
    right: 'auto',
    width: `${Math.round(window.innerWidth - gutter * 2)}px`,
  }
}

function onResize() {
  if (open.value) placePanel()
}

function toggle() {
  if (open.value) {
    close()
    return
  }
  placePanel()
  open.value = true
  focusInPanel('button:not(:disabled)')
}

function close() {
  // Only focus that is inside the panel is pulled back: a click outside has
  // already moved focus to whatever the user clicked.
  if (panel.value?.contains(document.activeElement)) (chip.value?.$el as HTMLElement | undefined)?.focus()
  open.value = false
  sub.value = ''
}

function back() {
  const from = sub.value
  sub.value = ''
  focusInPanel(`[data-sub="${from}"]`)
}

function pick(provider: Provider) {
  close()
  if (provider.id !== props.currentId) emit('select', provider)
}

function openSub(which: 'thinking' | 'effort') {
  sub.value = which
  focusInPanel('.back')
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
  // defaultPrevented: an overlay opened above the panel (the command palette)
  // already consumed this Escape, and only the topmost layer may close.
  if (event.key !== 'Escape' || event.defaultPrevented) return
  if (sub.value) back()
  else close()
}

onMounted(() => {
  document.addEventListener('click', onDocumentClick)
  document.addEventListener('keydown', onKey)
  window.addEventListener('resize', onResize)
})
onBeforeUnmount(() => {
  document.removeEventListener('click', onDocumentClick)
  document.removeEventListener('keydown', onKey)
  window.removeEventListener('resize', onResize)
})
</script>

<template>
  <div ref="root" class="model-wrap">
    <UiButton
      ref="chip"
      class="model-chip"
      type="text"
      size="small"
      :aria-expanded="open"
      aria-haspopup="dialog"
      :title="ready ? `当前模型：${label}` : '还没有可用模型'"
      @click="toggle"
    >
      <span class="dot" :class="{ ok: ready }" aria-hidden="true" />
      <span class="name">{{ label }}</span>
      <span class="chev" aria-hidden="true">▾</span>
    </UiButton>

    <div
      ref="panel"
      v-if="open"
      class="panel"
      :style="panelStyle"
      role="dialog"
      aria-label="模型设置"
      @click.stop
    >
      <!-- The current item of each set (model, thinking, effort) is exposed with
           aria-current: its ✓ is aria-hidden, and role="option" would need a
           role="listbox" owner the panel does not have. -->
      <template v-if="sub === 'thinking'">
        <button type="button" class="back" @click="back()">‹ 思考模式</button>
        <button
          v-for="item in THINKING"
          :key="item.value"
          type="button"
          class="option"
          :class="{ active: item.value === thinking }"
          :aria-current="item.value === thinking ? 'true' : undefined"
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
        <button type="button" class="back" @click="back()">‹ 思考强度</button>
        <button
          v-for="item in EFFORT"
          :key="item.value || 'auto'"
          type="button"
          class="option"
          :class="{ active: item.value === effort }"
          :aria-current="item.value === effort ? 'true' : undefined"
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
              class="item"
              :class="{ active: provider.id === currentId }"
              :aria-current="provider.id === currentId ? 'true' : undefined"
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
          <!-- data-sub is read back by focusInPanel; a native element cannot declare it,
               so it rides along in a bound object. -->
          <button type="button" class="row" v-bind="{ 'data-sub': 'thinking' }" @click="openSub('thinking')">
            <span class="row-label">思考模式</span>
            <span class="row-value">{{ thinkingLabel }} <span class="row-chev">›</span></span>
          </button>
          <button
            type="button"
            class="row"
            v-bind="{ 'data-sub': 'effort' }"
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
