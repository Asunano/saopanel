<script setup lang="ts">


// DropdownItem forwards to Arco's <a-doption> and adds one class, like Button:
// `ui-dropdown-item` is the hook styles.css uses for the destructive state
// (`is-danger`), which the library ships no prop for. No props of its own, no
// styles, no defaults; attributes, events and slots reach the official
// component unchanged.
defineOptions({ inheritAttrs: false })
</script>

<template>
  <a-doption v-bind="$attrs" class="ui-dropdown-item">
    <template v-for="(_, slotName) in $slots" :key="slotName" #[slotName]="slotProps">
      <slot :name="slotName" v-bind="slotProps ?? {}" />
    </template>
  </a-doption>
</template>
