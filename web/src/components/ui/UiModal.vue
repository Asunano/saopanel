<script setup lang="ts">
// Modal forwards everything to Arco's <a-modal> and adds exactly one thing:
// a viewport cap so the dialog never grows past the window. Arco centers an
// auto-height modal with vertical-align:middle; when the content is taller than
// the viewport the box overflows both ways and the footer becomes unreachable.
// Capping the box and letting only the body scroll keeps the title and the
// footer visible on a short screen; the width cap does the same for a phone.
// New dialogs put their actions in the `footer` slot so the footer is the only
// action row and never scrolls away with the body.
// The classes are ours (`ui-modal*`): lint-web rejects Arco selectors in every
// file, including this one, so the override cannot silently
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
/* Doubled class on purpose: Arco ships its own modal class with the same
   specificity, and which one wins would otherwise depend on stylesheet order. */
.ui-modal.ui-modal {
  display: inline-flex;
  flex-direction: column;
  overflow: hidden;
  max-width: calc(100vw - var(--sp-32));
  max-height: calc(100vh - var(--sp-32));
  max-height: calc(100dvh - var(--sp-32));
}

.ui-modal.ui-modal > * {
  flex-shrink: 0;
}

.ui-modal.ui-modal > .ui-modal-body {
  flex: 1 1 auto;
  min-height: 0;
  overflow: auto;
  overscroll-behavior: contain;
  scrollbar-gutter: stable;
  -webkit-overflow-scrolling: touch;
}

@media (max-width: 720px) {
  .ui-modal.ui-modal {
    max-width: calc(100vw - var(--sp-24));
    max-height: calc(100vh - var(--sp-24));
    max-height: calc(100dvh - var(--sp-24));
  }
}
</style>
