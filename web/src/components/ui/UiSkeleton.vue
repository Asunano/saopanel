<script setup lang="ts">
// Skeleton forwards to Arco's <a-skeleton> and adds exactly one thing: a default
// placeholder. Arco's Skeleton renders only its default slot while loading
// (`loading ? renderSlot($slots, 'default') : renderSlot($slots, 'content')`),
// so the self-closing `<UiSkeleton :animation="true" />` this project uses
// everywhere rendered an empty <div class="arco-skeleton"> and showed nothing.
// Callers also asked for a number of text lines with `rows`, which
// <a-skeleton> does not declare, so the value fell through as a stray HTML
// attribute. `rows` is therefore a real prop here (default 3): without a
// default slot the wrapper renders <a-skeleton-line :rows="rows" />, with one it
// renders that slot unchanged. No styles: the shipped Arco look stays the only
// one.

const props = withDefaults(defineProps<{ rows?: number }>(), { rows: 3 })
defineOptions({ inheritAttrs: false })
</script>

<template>
  <a-skeleton v-bind="$attrs">
    <template v-for="(_, slotName) in $slots" :key="slotName" #[slotName]="slotProps">
      <slot :name="slotName" v-bind="slotProps ?? {}" />
    </template>
    <a-skeleton-line v-if="!$slots.default" :rows="rows" />
  </a-skeleton>
</template>
