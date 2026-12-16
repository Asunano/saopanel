<script setup lang="ts">


// ConfigProvider forwards to Arco's <a-config-provider> and adds nothing: no
// props of its own, no styles, no defaults. Attributes, events and slots reach
// the official component unchanged.
//
// The panel uses it for one behaviour switch (update-at-scroll) and nothing
// else: the theme stays Arco's default and dark mode stays the body attribute.
defineOptions({ inheritAttrs: false })
</script>

<template>
  <a-config-provider v-bind="$attrs">
    <template v-for="(_, slotName) in $slots" :key="slotName" #[slotName]="slotProps">
      <slot :name="slotName" v-bind="slotProps ?? {}" />
    </template>
  </a-config-provider>
</template>
