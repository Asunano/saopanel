<script setup lang="ts">


// Collapse forwards to Arco's <a-collapse> and adds nothing of its own: no
// props, no styles, no defaults. The half of the disclosure contract Arco 2.59
// leaves unfinished (its header is a role="button" that answers no key) is
// finished where the header lives, in UiCollapseItem.vue.
defineOptions({ inheritAttrs: false })
</script>

<template>
  <a-collapse v-bind="$attrs">
    <template v-for="(_, slotName) in $slots" :key="slotName" #[slotName]="slotProps">
      <slot :name="slotName" v-bind="slotProps ?? {}" />
    </template>
  </a-collapse>
</template>
