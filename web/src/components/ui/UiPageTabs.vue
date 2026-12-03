<script setup lang="ts">
// Page-level category tabs. Views never spell a tab library themselves; this
// wrapper owns the roving focus, lazy mounting and the URL-facing item shape.
// The header is a real tablist rather than a shrinking control, so a phone
// scrolls the categories instead of truncating the last one.
// `fill` stretches the strip and the active panel; `panels` can be switched off
// for a strip that only filters a list drawn below it.
import {
  computed,
  nextTick,
  onBeforeUnmount,
  onMounted,
  reactive,
  ref,
  useId,
  watch,
} from 'vue'
import StatusTag from './StatusTag.vue'
import type { StatusTone } from './tone'

export interface PageTab {
  key: string
  title: string
  disabled?: boolean
  badge?: string | number
  tone?: StatusTone
  hint?: string
}

const props = withDefaults(
  defineProps<{
    items: PageTab[]
    activeKey: string
    ariaLabel?: string
    fill?: boolean
    panels?: boolean
    sticky?: boolean
  }>(),
  { ariaLabel: '页面分类', fill: false, panels: true, sticky: false },
)
const emit = defineEmits<{ (e: 'update:activeKey', key: string): void }>()

const uid = useId().replace(/[^a-zA-Z0-9_-]/g, '')
const track = ref<HTMLElement | null>(null)
const mounted = reactive(new Set<string>())
const canLeft = ref(false)
const canRight = ref(false)
let resizeObserver: ResizeObserver | null = null

const active = computed(() => {
  const item = props.items.find((entry) => entry.key === props.activeKey)
  return item && !item.disabled ? item.key : (props.items.find((entry) => !entry.disabled)?.key ?? '')
})

function tabID(key: string): string {
  return `ui-tab-${uid}-${key.replace(/[^a-zA-Z0-9_-]/g, '-')}`
}

function panelID(key: string): string {
  return `ui-tab-panel-${uid}-${key.replace(/[^a-zA-Z0-9_-]/g, '-')}`
}

function select(key: string) {
  const item = props.items.find((entry) => entry.key === key)
  if (!item || item.disabled || key === active.value) return
  mounted.add(key)
  emit('update:activeKey', key)
}

function onKeydown(event: KeyboardEvent) {
  const keys = ['ArrowLeft', 'ArrowRight', 'Home', 'End']
  if (!keys.includes(event.key)) return
  const buttons = Array.from(
    track.value?.querySelectorAll<HTMLButtonElement>('[role="tab"]:not([disabled])') ?? [],
  )
  if (buttons.length === 0) return
  event.preventDefault()
  const current = buttons.indexOf(document.activeElement as HTMLButtonElement)
  let next = current
  if (event.key === 'Home') next = 0
  else if (event.key === 'End') next = buttons.length - 1
  else if (event.key === 'ArrowLeft') next = current <= 0 ? buttons.length - 1 : current - 1
  else next = current < 0 || current >= buttons.length - 1 ? 0 : current + 1
  const key = buttons[next]?.dataset.tabKey
  if (!key) return
  select(key)
  void nextTick(() => buttons[next]?.focus())
}

// The tab strip never wraps. A gradient mask plus arrow buttons make the
// off-screen categories discoverable on a laptop or phone.
function updateScrollHints() {
  const el = track.value
  if (!el) {
    canLeft.value = false
    canRight.value = false
    return
  }
  const max = el.scrollWidth - el.clientWidth
  canLeft.value = el.scrollLeft > 1
  canRight.value = max > 1 && el.scrollLeft < max - 1
}

function scrollBy(direction: -1 | 1) {
  const el = track.value
  if (!el) return
  const reduced = window.matchMedia('(prefers-reduced-motion: reduce)').matches
  el.scrollBy({
    left: direction * Math.max(el.clientWidth * 0.6, 120),
    behavior: reduced ? 'auto' : 'smooth',
  })
}

onMounted(() => {
  updateScrollHints()
  if (typeof ResizeObserver === 'undefined') return
  resizeObserver = new ResizeObserver(updateScrollHints)
  if (track.value) resizeObserver.observe(track.value)
})

onBeforeUnmount(() => {
  resizeObserver?.disconnect()
  resizeObserver = null
})

watch(
  active,
  (key) => {
    if (key) mounted.add(key)
  },
  { immediate: true },
)

watch(
  active,
  async (key) => {
    await nextTick()
    const item = Array.from(
      track.value?.querySelectorAll<HTMLElement>('[role="tab"]') ?? [],
    ).find((entry) => entry.dataset.tabKey === key)
    item?.scrollIntoView({ block: 'nearest', inline: 'nearest' })
    updateScrollHints()
  },
  { immediate: true },
)

watch(
  () => props.items.map((item) => `${item.key}:${item.disabled ? '1' : '0'}`).join('|'),
  async () => {
    const first = props.items.find((item) => !item.disabled)
    if (first && !props.items.some((item) => item.key === props.activeKey && !item.disabled)) {
      emit('update:activeKey', first.key)
    }
    await nextTick()
    updateScrollHints()
  },
)
</script>

<template>
  <div class="ui-page-tabs" :class="{ 'is-fill': fill, 'is-sticky': sticky }">
    <div class="ui-page-tabs-head">
      <div
        class="ui-page-tabs-scroll"
        :class="{ 'can-left': canLeft, 'can-right': canRight }"
      >
        <button
          v-if="canLeft"
          type="button"
          class="ui-page-tabs-nav is-left"
          aria-label="向左滚动分类"
          @click="scrollBy(-1)"
        >
          ‹
        </button>
        <div
          ref="track"
          class="ui-page-tabs-track"
          role="tablist"
          aria-orientation="horizontal"
          :aria-label="ariaLabel"
          @scroll="updateScrollHints"
          @keydown="onKeydown"
        >
          <button
            v-for="item in items"
            :id="tabID(item.key)"
            :key="item.key"
            type="button"
            role="tab"
            class="ui-page-tab"
            :class="{ 'is-active': item.key === active }"
            :data-tab-key="item.key"
            :aria-selected="item.key === active"
            :aria-controls="panels ? panelID(item.key) : undefined"
            :tabindex="item.key === active ? 0 : -1"
            :disabled="item.disabled"
            :title="item.hint"
            @click="select(item.key)"
          >
            <span>{{ item.title }}</span>
            <StatusTag
              v-if="item.badge !== undefined && item.badge !== ''"
              class="ui-page-tab-badge"
              :tone="item.tone ?? 'neutral'"
              :text="String(item.badge)"
            />
          </button>
        </div>
        <button
          v-if="canRight"
          type="button"
          class="ui-page-tabs-nav is-right"
          aria-label="向右滚动分类"
          @click="scrollBy(1)"
        >
          ›
        </button>
      </div>
      <div v-if="$slots.extra" class="ui-page-tabs-extra">
        <slot name="extra" />
      </div>
    </div>

    <div
      v-for="item in panels ? items : []"
      v-show="item.key === active"
      :id="panelID(item.key)"
      :key="`panel-${item.key}`"
      class="ui-page-tabs-panel"
      role="tabpanel"
      :aria-labelledby="tabID(item.key)"
      :hidden="item.key !== active"
      :tabindex="0"
    >
      <div v-if="mounted.has(item.key)" class="ui-tab-panel">
        <slot :name="`tab-${item.key}`" />
      </div>
    </div>
  </div>
</template>

<style scoped>
.ui-page-tabs {
  display: flex;
  flex-direction: column;
  gap: var(--sp-16);
  width: 100%;
  min-height: 0;
  min-width: 0;
}

.ui-page-tabs-head {
  display: flex;
  flex-wrap: wrap;
  align-items: stretch;
  justify-content: space-between;
  gap: var(--sp-8) var(--sp-16);
  min-height: var(--page-tabs-height);
  border-bottom: 1px solid var(--color-border-2);
}

.ui-page-tabs-scroll {
  display: flex;
  flex: 1 1 auto;
  min-width: 0;
  align-items: center;
}

.ui-page-tabs-track {
  display: flex;
  flex: 1 1 auto;
  min-width: 0;
  min-height: var(--page-tabs-height);
  max-width: 100%;
  gap: var(--sp-4);
  overflow-x: auto;
  overflow-y: hidden;
  scrollbar-width: none;
  white-space: nowrap;
  scroll-behavior: smooth;
}

.ui-page-tabs-track::-webkit-scrollbar {
  display: none;
}

.ui-page-tabs-scroll.can-left .ui-page-tabs-track {
  -webkit-mask-image: linear-gradient(to right, transparent, #000 var(--sp-24));
  mask-image: linear-gradient(to right, transparent, #000 var(--sp-24));
}

.ui-page-tabs-scroll.can-right .ui-page-tabs-track {
  -webkit-mask-image: linear-gradient(to left, transparent, #000 var(--sp-24));
  mask-image: linear-gradient(to left, transparent, #000 var(--sp-24));
}

.ui-page-tabs-scroll.can-left.can-right .ui-page-tabs-track {
  -webkit-mask-image: linear-gradient(
    to right,
    transparent,
    #000 var(--sp-24),
    #000 calc(100% - var(--sp-24)),
    transparent
  );
  mask-image: linear-gradient(
    to right,
    transparent,
    #000 var(--sp-24),
    #000 calc(100% - var(--sp-24)),
    transparent
  );
}

.ui-page-tab {
  display: inline-flex;
  flex: 0 0 auto;
  align-items: center;
  gap: var(--sp-8);
  min-height: var(--page-tabs-height);
  padding: 0 var(--sp-16);
  border: 0;
  border-bottom: 2px solid transparent;
  background: transparent;
  color: var(--color-text-3);
  cursor: pointer;
  font: inherit;
  font-size: var(--fs-body);
  line-height: 1.5;
  white-space: nowrap;
  transition:
    color 0.16s ease,
    border-color 0.16s ease,
    background-color 0.16s ease;
}

.ui-page-tab:hover:not(:disabled) {
  background: var(--color-fill-1);
  color: var(--color-text-1);
}

.ui-page-tab.is-active {
  border-bottom-color: rgb(var(--primary-6));
  color: rgb(var(--primary-6));
  font-weight: 600;
}

.ui-page-tab:disabled {
  cursor: not-allowed;
  opacity: 0.5;
}

.ui-page-tab-badge { min-width: var(--size-18); min-height: var(--size-18); padding: 0 var(--sp-4); font-weight: 500; }

.ui-page-tabs-extra {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
  padding-bottom: var(--sp-4);
}

.ui-page-tabs-panel {
  display: flex; flex: 1 1 auto; flex-direction: column; min-width: 0; min-height: 0; outline: none;
}

.ui-tab-panel { display: flex; flex: 1 1 auto; flex-direction: column; gap: var(--sp-16); min-width: 0; min-height: 0; }

/* 页签位于页面自己的头部之下时，styles.css 的 .page-shell > .ui-page-tabs 粘性规则命中不了，
   由组件代为声明，页面因此不必 :deep 进来。 */
.ui-page-tabs.is-sticky > .ui-page-tabs-head { position: sticky; top: 0; z-index: var(--z-tabs); background: var(--color-bg-1); }

.ui-page-tabs > .ui-page-tabs-panel[hidden] { display: none; }

/* fill: 页签条/面板/插槽内容成为一条 flex 链条，页面用 fill 而不是 :deep 复述三级。 */
.ui-page-tabs.is-fill { display: flex; flex-direction: column; flex: 1 1 auto; min-height: 0; }
.ui-page-tabs.is-fill > .ui-page-tabs-panel { display: flex; flex: 1 1 auto; min-height: 0; }
.ui-page-tabs.is-fill > .ui-page-tabs-panel > .ui-tab-panel { flex: 1 1 auto; min-width: 0; min-height: 0; }

@media (max-width: 720px) {
  .ui-page-tabs-head {
    align-items: stretch;
    flex-wrap: wrap;
  }

  .ui-page-tabs-scroll,
  .ui-page-tabs-extra {
    flex-basis: 100%;
  }

  .ui-page-tabs-track {
    flex-wrap: nowrap;
  }

  .ui-page-tab {
    padding-inline: var(--sp-8);
  }
}
</style>
