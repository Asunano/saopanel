<script setup lang="ts">
// Modal forwards everything to Arco's <a-modal> and adds exactly one thing:
// a viewport cap so the dialog never grows past the window. Arco centers an
// auto-height modal with vertical-align:middle; when the content is taller than
// the viewport the box overflows both ways and the footer becomes unreachable.
// Capping the box and letting only the body scroll keeps the title and the
// footer visible on a short screen; the width cap does the same for a phone.
// The classes are ours (`ui-modal*`), not `.arco-*`: lint-web rejects Arco
// selectors in every file, including this one, so the override cannot silently
// follow an Arco internal rename. `fullscreen` is forwarded and skips the cap;
// every other prop, event and slot still travels unchanged, so this remains the
// only geometry this layer owns.
defineOptions({ inheritAttrs: false })
defineProps<{
  modalClass?: string | string[]
  bodyClass?: string | string[]
  fullscreen?: boolean
}>()
</script>

<template>
  <a-modal
    v-bind="$attrs"
    :fullscreen="fullscreen"
    :modal-class="fullscreen ? modalClass : ['ui-modal', modalClass]"
    :body-class="['ui-modal-body', bodyClass]"
  >
    <template v-for="(_, slotName) in $slots" :key="slotName" #[slotName]="slotProps">
      <slot :name="slotName" v-bind="slotProps ?? {}" />
    </template>
  </a-modal>
</template>

<style>
/* Doubled class on purpose: Arco ships .arco-modal with the same specificity,
   and which one wins would otherwise depend on stylesheet order in the bundle. */
.ui-modal.ui-modal {
  display: inline-flex;
  flex-direction: column;
  max-width: calc(100vw - var(--sp-32));
  max-height: calc(100vh - var(--sp-32));
  max-height: calc(100dvh - var(--sp-32));
}

.ui-modal-body {
  min-height: 0;
  overflow: auto;
}
</style>
