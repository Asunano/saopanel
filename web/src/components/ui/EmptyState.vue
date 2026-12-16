<script setup lang="ts">
// Empty, filtered-out and failed are different answers. Each gets its own
// default title, but every one shows a reason, the next step and a CTA.
//
// The mark is an icon name for UiIcon, never a font glyph: the filtered mark
// used to be `⌕` (U+2315), which a minimal Linux image has no font coverage for
// and drew as a tofu box. An icon is drawn by the same set as everything else.
import { computed } from 'vue'
import UiButton from './UiButton.vue'
import UiIcon from './UiIcon.vue'

export type EmptyStateKind = 'empty' | 'filtered' | 'error'

const props = withDefaults(
  defineProps<{
    kind?: EmptyStateKind
    title?: string
    reason?: string
    next?: string
    cta?: string
    busy?: boolean
  }>(),
  {
    kind: 'empty',
    title: '',
    reason: '',
    next: '',
    cta: '',
    busy: false,
  },
)

const emit = defineEmits<{ (e: 'action'): void }>()

const defaults = {
  empty: {
    title: '暂无数据',
    reason: '当前还没有可展示的记录。',
    next: '创建第一条记录后，这里会显示实时状态。',
    mark: 'search',
  },
  filtered: {
    title: '没有匹配结果',
    reason: '当前筛选条件下没有记录。',
    next: '调整筛选条件或清除搜索后再试。',
    mark: 'search',
  },
  error: {
    title: '加载失败',
    reason: '暂时无法读取这项数据。',
    next: '检查网络或权限后重试，已有数据不会被清空。',
    mark: 'alert',
  },
} as const

const view = computed(() => defaults[props.kind])
</script>

<template>
  <div
    class="ui-empty-state"
    :class="`is-${kind}`"
    :role="kind === 'error' ? 'alert' : 'status'"
  >
    <!-- 16 is the glyph size the mark had (--fs-section); the badge keeps its
         32px circle and its per-kind colours from the stylesheet. -->
    <span class="ui-empty-mark" aria-hidden="true"><UiIcon :name="view.mark" :size="16" /></span>
    <h3 class="ui-empty-title">
      <slot name="title">{{ title || view.title }}</slot>
    </h3>
    <p class="ui-empty-reason">
      <slot name="reason">{{ reason || view.reason }}</slot>
    </p>
    <p class="ui-empty-next">
      <slot name="next">{{ next || view.next }}</slot>
    </p>
    <div v-if="cta || $slots.actions" class="ui-empty-actions">
      <slot name="actions">
        <UiButton type="primary" :loading="busy" @click="emit('action')">{{ cta }}</UiButton>
      </slot>
    </div>
  </div>
</template>

<style scoped>
.ui-empty-state {
  display: flex;
  flex: 1 1 auto;
  width: 100%;
  min-width: 0;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: var(--sp-8);
  padding: var(--sp-32) var(--sp-16);
  text-align: center;
}

.ui-empty-mark {
  display: grid;
  width: var(--sp-32);
  height: var(--sp-32);
  place-items: center;
  border-radius: var(--border-radius-round);
  background: var(--color-fill-2);
  color: var(--color-text-3);
  font-size: var(--fs-section);
  font-weight: 600;
}

.is-error .ui-empty-mark {
  background: rgba(var(--danger-6), 0.12);
  color: rgb(var(--danger-6));
}

.is-filtered .ui-empty-mark {
  background: rgba(var(--warning-6), 0.12);
  color: rgb(var(--warning-6));
}

.ui-empty-title {
  margin: 0;
  color: var(--color-text-1);
  font-size: var(--fs-section);
  font-weight: 600;
  line-height: 1.4;
}

.ui-empty-reason,
.ui-empty-next {
  max-width: 52ch;
  margin: 0;
  color: var(--color-text-2);
  font-size: var(--fs-body);
  line-height: 1.5;
}

.ui-empty-next {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.ui-empty-actions {
  margin-top: var(--sp-8);
}
</style>
