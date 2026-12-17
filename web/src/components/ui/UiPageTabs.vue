<script setup lang="ts">
// Page-level category tabs. Views never spell a tab library themselves; this
// wrapper owns the URL-facing item shape, the lazy mounting and the panel
// chain, and the strip itself is Arco's own tab nav (through UiTabs, which adds
// the roles, the roving tabindex and the arrow/Home/End keys Arco 2.59 does
// not ship). A phone scrolls the categories with Arco's own overflow buttons
// instead of truncating the last one.
//
// The panels stay here rather than in Arco's content area: `fill` pages hang a
// three-level flex chain off `.ui-page-tabs-panel > .ui-tab-panel`, the panels
// are hidden with the `hidden` attribute, and a strip with `panels` off only
// filters a list drawn below it. Arco's panes are neither — they are height:0
// boxes in a sliding list — so this component keeps rendering them and tells
// UiTabs which element each tab controls. Arco's own content is switched off
// (`hide-content`) so no tab points at a pane that is not there.
// `fill` stretches the strip and the active panel; `panels` can be switched off
// for a strip that only filters a list drawn below it.
import { computed, reactive, useId, watch } from 'vue'
import UiTabPane from './UiTabPane.vue'
import UiTabs from './UiTabs.vue'
import UiTag from './UiTag.vue'
import { statusColor, type StatusTone } from './tone'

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
    accent?: 'primary' | 'success'
    /** Strip density; the 52px page rhythm stays the default. */
    size?: 'small' | 'medium' | 'large'
    /** Disables the whole strip without changing which category is selected. */
    disabled?: boolean
    /** Result-region id the strip controls when `panels` is off. */
    panelId?: string
  }>(),
  {
    ariaLabel: '页面分类',
    fill: false,
    panels: true,
    sticky: false,
    accent: 'primary',
    size: 'large',
    disabled: false,
    panelId: undefined,
  },
)
const emit = defineEmits<{ (e: 'update:activeKey', key: string): void }>()

const uid = useId().replace(/[^a-zA-Z0-9_-]/g, '')
const mounted = reactive(new Set<string>())

const enabled = (item: PageTab) => !item.disabled
const firstEnabledKey = () => props.items.find(enabled)?.key ?? ''
const active = computed(() => {
  const item = props.items.find((entry) => entry.key === props.activeKey)
  return item && enabled(item) ? item.key : firstEnabledKey()
})

function tabID(key: string): string {
  return `ui-tab-${uid}-${key.replace(/[^a-zA-Z0-9_-]/g, '-')}`
}

function panelID(key: string): string {
  return `ui-tab-panel-${uid}-${key.replace(/[^a-zA-Z0-9_-]/g, '-')}`
}

// With `panels` off the caller owns the one result region (a grid, a table):
// every tab points at its id instead of at a panel this wrapper does not draw.
const controlledPanelID = (key: string): string | undefined =>
  props.panels ? panelID(key) : props.panelId

// The strip owns the click and the keys now; this is the one place that turns
// a selection into the page's `update:activeKey`, and a disabled or already
// selected tab never gets that far (Arco's tab ignores both).
function select(key: string | number) {
  const wanted = String(key)
  const item = props.items.find((entry) => entry.key === wanted)
  if (!item || item.disabled || props.disabled || wanted === active.value) return
  mounted.add(wanted)
  emit('update:activeKey', wanted)
}

// An initial (or newly invalid) activeKey must be corrected immediately, not
// only when the item list changes later: the strip's selection is the first
// enabled category in that case.
function syncActiveKey() {
  const first = firstEnabledKey()
  if (first && !props.items.some((entry) => entry.key === props.activeKey && enabled(entry))) {
    emit('update:activeKey', first)
  }
}

watch(
  active,
  (key) => {
    if (key) mounted.add(key)
  },
  { immediate: true },
)

watch(
  () => [props.activeKey, props.items.map((item) => `${item.key}:${item.disabled ? '1' : '0'}`).join('|')],
  syncActiveKey,
  { immediate: true },
)
</script>

<template>
  <div
    class="ui-page-tabs"
    :class="{ 'is-fill': fill, 'is-sticky': sticky, 'is-success': accent === 'success' }"
  >
    <div class="ui-page-tabs-head">
      <!-- header-padding=false drops Arco's own first-tab inset, so the first
           category still lines up with the page grid. size=large is the default
           and the closest of Arco's strips to the 52px page rhythm; a compact
           filter strip opts into small. -->
      <UiTabs
        class="ui-page-tabs-strip"
        :active-key="active"
        :aria-label="ariaLabel"
        :tab-id="tabID"
        :panel-id="controlledPanelID"
        :size="size"
        :header-padding="false"
        hide-content
        @update:active-key="select"
      >
        <UiTabPane
          v-for="item in items"
          :key="item.key"
          :title="item.title"
          :disabled="disabled || item.disabled"
        >
          <!-- Arco's tab has no title attribute, so the hint travels on the
               title this component renders. The badge is an Arco tag (UiTag);
               tone.ts maps the status vocabulary onto Arco's colour names. -->
          <template #title>
            <span class="ui-page-tab-title" :title="item.hint">
              <span>{{ item.title }}</span>
              <UiTag
                v-if="item.badge !== undefined && item.badge !== ''"
                class="ui-page-tab-badge"
                size="small"
                :color="statusColor(item.tone ?? 'neutral')"
              >
                {{ String(item.badge) }}
              </UiTag>
            </span>
          </template>
        </UiTabPane>
        <template v-if="$slots.extra" #extra><slot name="extra" /></template>
      </UiTabs>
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
      <div v-if="mounted.has(item.key)" class="ui-tab-panel" :class="{ 'is-entering': item.key === active }">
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

/* The strip is Arco's nav: it draws the separator, owns the overflow buttons
   and never wraps. The head only keeps the page rhythm (the 52px token) and
   puts the nav on its bottom edge, so the line under the tabs is the bottom of
   the strip exactly as it was before. min-width:0 lets Arco's own arrows appear
   instead of the strip pushing the page wide. */
.ui-page-tabs-head {
  display: flex;
  align-items: flex-end;
  min-height: var(--page-tabs-height);
}

.ui-page-tabs-head > .ui-page-tabs-strip {
  flex: 1 1 auto;
  min-width: 0;
}

.ui-page-tab-title {
  display: inline-flex;
  align-items: center;
  gap: var(--sp-8);
}

/* The badge is an Arco tag now, so its height and padding are the library's;
   the class stays as the hook for a page that wants to reach it. */

.ui-page-tabs-panel {
  display: flex; flex: 1 1 auto; flex-direction: column; min-width: 0; min-height: 0; outline: none;
}
.ui-tab-panel { display: flex; flex: 1 1 auto; flex-direction: column; gap: var(--sp-16); min-width: 0; min-height: 0; }
.ui-tab-panel.is-entering { animation: tab-panel-in 0.18s ease both; }
@keyframes tab-panel-in { from { opacity: 0; transform: translateY(var(--sp-4)); } to { opacity: 1; transform: none; } }
@media (prefers-reduced-motion: reduce) { .ui-tab-panel.is-entering { animation: none; } }
/* 页签位于页面自己的头部之下时，styles.css 的 .page-shell > .ui-page-tabs 粘性规则命中不了，
   由组件代为声明，页面因此不必 :deep 进来。 */
.ui-page-tabs.is-sticky > .ui-page-tabs-head { position: sticky; top: 0; z-index: var(--z-tabs); background: var(--color-bg-2); }

.ui-page-tabs > .ui-page-tabs-panel[hidden] { display: none; }

/* fill: 页签条/面板/插槽内容成为一条 flex 链条，页面用 fill 而不是 :deep 复述三级。 */
.ui-page-tabs.is-fill { display: flex; flex-direction: column; flex: 1 1 auto; min-height: 0; }
.ui-page-tabs.is-fill > .ui-page-tabs-panel { display: flex; flex: 1 1 auto; min-height: 0; }
.ui-page-tabs.is-fill > .ui-page-tabs-panel > .ui-tab-panel { flex: 1 1 auto; min-width: 0; min-height: 0; }
/* `accent` 仍被接受并留在根节点的 is-success 上，但 Arco 的 ink bar 是 Arco 自己的外观，
   包装层不得改色（lint-web 同样禁止 .arco- 选择器）；当前没有页面传它。 */
</style>
