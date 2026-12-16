<script setup lang="ts">
// Select forwards to Arco's <a-select>, with one correction: Arco's select is
// `inheritAttrs: false` and binds `$attrs` to its inner view, so a parent's
// class (width, flex, hide rules) never reached the element the scoped CSS can
// match. The wrapper owns class/style; every other attribute and listener still
// goes to the select itself.
import { computed, useAttrs, type StyleValue } from 'vue'

// The Arco props are declared so a mistyped prop fails the build; class and
// style stay behind for this wrapper's own root element.

defineOptions({ inheritAttrs: false })

const attrs = useAttrs()
const rootClass = computed(
  () => attrs.class as string | string[] | Record<string, boolean> | undefined,
)
const rootStyle = computed(() => attrs.style as StyleValue | undefined)
const selectAttrs = computed(() => {
  const rest: Record<string, unknown> = { ...attrs }
  delete rest.class
  delete rest.style
  return rest
})
</script>

<template>
  <span class="ui-select" :class="rootClass" :style="rootStyle">
    <a-select v-bind="selectAttrs">
      <template v-for="(_, slotName) in $slots" :key="slotName" #[slotName]="slotProps">
        <slot :name="slotName" v-bind="slotProps ?? {}" />
      </template>
    </a-select>
  </span>
</template>

<style scoped>
.ui-select {
  display: inline-flex;
  width: 100%;
  min-width: 0;
}

.ui-select > * {
  width: 100%;
  min-width: 0;
}
</style>
