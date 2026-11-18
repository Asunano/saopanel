<script setup lang="ts">
import { computed, getCurrentInstance } from 'vue'

// MenuItem is a transparent wrapper with one exception, forced by Arco: a menu
// item reads its identity from the *vnode key* (useMenu → instance.vnode.key),
// and a wrapper sits between the parent's v-for and the real item, so the key
// would never arrive. Re-declaring it on the inner vnode keeps selection and
// the menu-item-click payload equal to the route path.
defineOptions({ inheritAttrs: false })

const instance = getCurrentInstance()
const itemKey = computed(() => instance?.vnode.key ?? undefined)
</script>

<template>
  <a-menu-item :key="itemKey" v-bind="$attrs">
    <template v-for="(_, slotName) in $slots" :key="slotName" #[slotName]="slotProps">
      <slot :name="slotName" v-bind="slotProps ?? {}" />
    </template>
  </a-menu-item>
</template>
