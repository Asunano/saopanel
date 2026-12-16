<script setup lang="ts">


// SkeletonLine forwards to Arco's <a-skeleton-line> and adds nothing: no props
// of its own, no styles, no defaults. Attributes, events and slots reach the
// official component unchanged, so this layer cannot drift from the shipped
// look. It exists so a view can compose a placeholder that is not only text
// lines without naming an Arco tag; UiSkeleton already renders it for the
// plain "N rows" case.
defineOptions({ inheritAttrs: false })
</script>

<template>
  <a-skeleton-line v-bind="$attrs" />
</template>
