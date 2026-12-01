<script setup lang="ts">
// Card forwards to Arco's <a-card> and marks the surface so the shared
// depth/radius strategy lives in one stylesheet. `hoverable` is opt-in:
// only cards that navigate somewhere should lift under the pointer.
defineOptions({ inheritAttrs: false })
withDefaults(defineProps<{ hoverable?: boolean }>(), { hoverable: false })
</script>

<template>
  <a-card v-bind="$attrs" :class="['ui-card', { 'ui-card-hover': hoverable }]">
    <template v-for="(_, slotName) in $slots" :key="slotName" #[slotName]="slotProps">
      <slot :name="slotName" v-bind="slotProps ?? {}" />
    </template>
  </a-card>
</template>
