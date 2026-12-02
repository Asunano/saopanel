<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, useId, watch } from 'vue'
import PageHeader from './PageHeader.vue'
import PageShell from './PageShell.vue'
import UiCard from './UiCard.vue'
import UiDescriptions from './UiDescriptions.vue'
import UiError from './UiError.vue'

// detail = header + a fact block + sections holding the long form of those facts.
// Sections come from the page as {key,title} pairs; each one is filled through the
// slot named tab-<key>, so a page declares its sections once and cannot restyle
// the nav that switches between them.
//
// The nav is vertical on a desktop and becomes a horizontally scrollable tab
// strip below 768px. The section body has its own scroll container, so the
// header and section list never drift away while a long schema is inspected.
export interface DetailTab {
  key: string
  title: string
}

const props = withDefaults(
  defineProps<{
    title: string
    description?: string
    error?: string
    items?: { label: string; value: string }[]
    column?: number | Record<string, number>
    tabs?: DetailTab[]
    /** Optional controlled section, so a page can move the reader to one. */
    activeKey?: string
  }>(),
  { items: () => [], column: () => ({ xs: 1, sm: 1, md: 2, lg: 2, xl: 3, xxl: 3 }), tabs: () => [] },
)

const emit = defineEmits<{ (e: 'update:activeKey', key: string): void }>()

const uid = useId().replace(/[^a-zA-Z0-9_-]/g, '')
const nav = ref<HTMLElement | null>(null)
const navCanRight = ref(false)
let navResize: ResizeObserver | null = null
const active = ref(props.activeKey ?? props.tabs[0]?.key ?? '')

function tabID(key: string): string {
  return `detail-tab-${uid}-${key.replace(/[^a-zA-Z0-9_-]/g, '-')}`
}

function panelID(key: string): string {
  return `detail-panel-${uid}-${key.replace(/[^a-zA-Z0-9_-]/g, '-')}`
}

watch(
  () => props.tabs,
  (tabs) => {
    if (!tabs.some((t) => t.key === active.value)) active.value = tabs[0]?.key ?? ''
  },
)
// A page that owns the section (it has a button saying "go to users") drives it
// through activeKey; a page that does not ignores the event and keeps the old
// uncontrolled behaviour.
watch(
  () => props.activeKey,
  (key) => {
    if (key && key !== active.value && props.tabs.some((t) => t.key === key)) active.value = key
  },
)
watch(active, (key) => emit('update:activeKey', key))
watch(active, async (key) => {
  await nextTick()
  nav.value
    ?.querySelector<HTMLElement>(`[data-tab-key="${key}"]`)
    ?.scrollIntoView({ block: 'nearest', inline: 'nearest' })
  updateNavScroll()
})

const hasTabs = computed(() => props.tabs.length > 0)
const factColumns = computed(() =>
  typeof props.column === 'number'
    ? { xs: 1, sm: 1, md: props.column, lg: props.column, xl: props.column, xxl: props.column }
    : props.column,
)

function updateNavScroll() {
  const el = nav.value
  if (!el) {
    navCanRight.value = false
    return
  }
  navCanRight.value = el.scrollWidth - el.clientWidth > el.scrollLeft + 2
}

function scrollNav() {
  const el = nav.value
  if (!el) return
  const reduced = window.matchMedia('(prefers-reduced-motion: reduce)').matches
  el.scrollBy({
    left: Math.max(el.clientWidth * 0.6, 120),
    behavior: reduced ? 'auto' : 'smooth',
  })
}

onMounted(() => {
  updateNavScroll()
  if (typeof ResizeObserver === 'undefined') return
  navResize = new ResizeObserver(updateNavScroll)
  if (nav.value) navResize.observe(nav.value)
})

onBeforeUnmount(() => {
  navResize?.disconnect()
  navResize = null
})

function selectSection(key: string) {
  active.value = String(key)
}

function onNavKeydown(event: KeyboardEvent) {
  const keys = ['ArrowLeft', 'ArrowRight', 'ArrowUp', 'ArrowDown', 'Home', 'End']
  if (!keys.includes(event.key)) return
  const buttons = Array.from(
    nav.value?.querySelectorAll<HTMLButtonElement>('[role="tab"]:not([disabled])') ?? [],
  )
  if (buttons.length === 0) return
  event.preventDefault()
  const current = buttons.indexOf(document.activeElement as HTMLButtonElement)
  let next = current
  if (event.key === 'Home') next = 0
  else if (event.key === 'End') next = buttons.length - 1
  else if (event.key === 'ArrowLeft' || event.key === 'ArrowUp') {
    next = current <= 0 ? buttons.length - 1 : current - 1
  } else {
    next = current < 0 || current >= buttons.length - 1 ? 0 : current + 1
  }
  const key = buttons[next]?.dataset.tabKey
  if (!key) return
  active.value = key
  void nextTick(() => buttons[next]?.focus())
}
</script>

<template>
  <PageShell fill>
    <PageHeader :title="title" :description="description">
      <template v-if="$slots.extra" #extra>
        <slot name="extra" />
      </template>
    </PageHeader>

    <UiError v-if="error">{{ error }}</UiError>

    <UiCard v-if="items.length > 0" class="detail-facts" :bordered="false">
      <UiDescriptions :data="items" :column="factColumns" />
    </UiCard>

    <UiCard class="detail-surface" :bordered="false">
      <div v-if="hasTabs" class="detail-split">
        <div class="detail-nav-wrap" :class="{ 'can-right': navCanRight }">
          <nav
            ref="nav"
            class="detail-nav"
            role="tablist"
            :aria-label="`${title}分区`"
            @keydown="onNavKeydown"
            @scroll="updateNavScroll"
          >
            <button
              v-for="tab in tabs"
              :id="tabID(tab.key)"
              :key="tab.key"
              type="button"
              role="tab"
              class="detail-tab"
              :class="{ 'is-active': tab.key === active }"
              :data-tab-key="tab.key"
              :aria-selected="tab.key === active"
              :aria-controls="panelID(tab.key)"
              :tabindex="tab.key === active ? 0 : -1"
              @click="selectSection(tab.key)"
            >
              {{ tab.title }}
            </button>
          </nav>
          <button
            v-if="navCanRight"
            type="button"
            class="detail-nav-more"
            aria-label="查看更多分区"
            @click="scrollNav"
          >
            ›
          </button>
        </div>
        <div
          :id="panelID(active)"
          class="detail-body"
          role="tabpanel"
          :aria-labelledby="tabID(active)"
          tabindex="0"
        >
          <slot :name="`tab-${active}`" />
        </div>
      </div>
      <div v-else class="detail-body" role="region" :aria-label="`${title}内容`" tabindex="0">
        <slot />
      </div>
    </UiCard>
  </PageShell>
</template>

<style scoped>
.detail-facts {
  flex: 0 0 auto;
}

.detail-surface {
  display: flex;
  flex: 1 1 auto;
  flex-direction: column;
  min-height: 0;
  overflow: hidden;
}

.detail-surface > :deep(*) {
  display: flex;
  flex: 1 1 auto;
  flex-direction: column;
  min-height: 0;
  padding: 0;
}

.detail-split {
  display: flex;
  flex: 1 1 auto;
  min-height: 0;
}

.detail-nav-wrap {
  position: relative;
  display: flex;
  flex: 0 0 168px;
  min-height: 0;
}

.detail-nav {
  display: flex;
  flex: 1 1 auto;
  flex-direction: column;
  gap: var(--sp-4);
  width: 100%;
  min-height: 0;
  overflow-y: auto;
  border-right: 1px solid var(--color-border-2);
  padding: var(--sp-8);
}

.detail-nav-wrap.can-right .detail-nav {
  -webkit-mask-image: linear-gradient(to right, #000 calc(100% - var(--sp-24)), transparent);
  mask-image: linear-gradient(to right, #000 calc(100% - var(--sp-24)), transparent);
}

.detail-nav-more {
  position: absolute;
  top: 50%;
  right: var(--sp-4);
  z-index: 1;
  display: grid;
  width: var(--control-height-sm);
  height: var(--control-height-sm);
  place-items: center;
  transform: translateY(-50%);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-round);
  background: var(--color-bg-popup);
  color: var(--color-text-2);
  font: inherit;
  font-size: var(--fs-section);
  line-height: 1;
  cursor: pointer;
  box-shadow: 0 2px 8px rgba(0, 0, 0, 0.12);
}

.detail-nav-more:hover {
  border-color: rgb(var(--primary-6));
  color: rgb(var(--primary-6));
}

.detail-tab {
  display: flex;
  width: 100%;
  min-height: var(--control-height);
  align-items: center;
  padding: 0 var(--sp-12);
  border: 0;
  border-radius: var(--border-radius-small);
  background: transparent;
  color: var(--color-text-2);
  cursor: pointer;
  font: inherit;
  font-size: var(--fs-body);
  line-height: 1.4;
  text-align: left;
}

.detail-tab:hover {
  background: var(--color-fill-1);
  color: var(--color-text-1);
}

.detail-tab.is-active {
  background: rgba(var(--primary-6), 0.1);
  color: rgb(var(--primary-6));
  font-weight: 600;
}

.detail-tab:focus-visible {
  outline-offset: -2px;
}

.detail-body {
  flex: 1 1 auto;
  min-width: 0;
  min-height: 0;
  overflow: auto;
  overscroll-behavior: contain;
  padding: var(--sp-16);
  outline: none;
}

.detail-body:focus-visible {
  outline-offset: -2px;
}

.detail-body:empty {
  display: none;
}

@media (max-width: 768px) {
  .detail-split {
    flex-direction: column;
  }

  .detail-nav {
    flex-direction: row;
    width: 100%;
    overflow-x: auto;
    overflow-y: hidden;
    border-right: 0;
    border-bottom: 1px solid var(--color-border-2);
    padding: var(--sp-8) var(--sp-12);
    white-space: nowrap;
    scrollbar-width: thin;
  }

  .detail-nav-wrap {
    flex: 0 0 auto;
    width: 100%;
  }

  .detail-tab {
    width: auto;
    flex: 0 0 auto;
  }

  .detail-body {
    padding: var(--sp-12);
  }
}
</style>
