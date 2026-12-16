<script setup lang="ts">


// BreadcrumbItem forwards to Arco's <a-breadcrumb-item> and adds nothing: no
// props of its own, no styles, no defaults. Arco already marks the item
// role="listitem" and its separator aria-hidden; the trail's current page and
// its landmark are marked by UiBreadcrumb.vue.
//
// The index <a-breadcrumb> gives every child arrives through $attrs, which is
// how the item knows whether it is last and still shows a separator.
defineOptions({ inheritAttrs: false })
</script>

<template>
  <a-breadcrumb-item v-bind="$attrs">
    <template v-for="(_, slotName) in $slots" :key="slotName" #[slotName]="slotProps">
      <slot :name="slotName" v-bind="slotProps ?? {}" />
    </template>
  </a-breadcrumb-item>
</template>
