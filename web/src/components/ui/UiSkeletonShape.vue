<script setup lang="ts">


// SkeletonShape forwards to Arco's <a-skeleton-shape> and adds nothing: no props
// of its own, no styles, no defaults. Attributes, events and slots reach the
// official component unchanged, so this layer cannot drift from the shipped
// look. It exists so a view can compose a placeholder that is not only text
// lines (an avatar, a chart or card block) without naming an Arco tag.
defineOptions({ inheritAttrs: false })
</script>

<template>
  <a-skeleton-shape v-bind="$attrs" />
</template>
