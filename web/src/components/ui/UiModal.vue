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
//
// The mask defocus is the one animation Arco has no equivalent for, and
// `maskStyle` is the library's own hook for it — so it is a prop here rather
// than a rule that would have to name an Arco class. Reduced motion drops it.
// `mask-style` is a modal prop of its own, so an object a caller passes is kept
// and the blur is layered on top of it instead of replacing it.
//
// Focus and the accessible name are the second thing this layer owns, because
// Arco 2.59 ships neither: opening blurs whatever had the focus and leaves it on
// <body>, Tab walks the page behind the mask, closing never gives the focus
// back, and the title element has no id for the dialog to be named by. Both now
// live in useModalFocus, which also pushes the dialog onto the shared overlay
// stack; this file only wires it to the modal's own `visible` prop and to
// Arco's `open` / `close`. Escape, the mask and every other close path stay
// Arco's.
import { computed, useAttrs, useId, type CSSProperties } from 'vue'
import { useModalFocus } from '../../composables/useModalFocus'

defineOptions({ inheritAttrs: false })
// The four props this layer answers itself, plus every prop Arco's modal takes.
const props = defineProps<
  { visible?: boolean; modalClass?: string | string[]; bodyClass?: string | string[]; fullscreen?: boolean }
>()

const attrs = useAttrs()
const reducedMotion = window.matchMedia('(prefers-reduced-motion: reduce)').matches

const maskStyle = computed<CSSProperties | undefined>(() => {
  const own = attrs.maskStyle
  const base = own && typeof own === 'object' ? (own as CSSProperties) : undefined
  if (reducedMotion) return base
  return { backdropFilter: 'blur(4px)', ...base }
})

// The marker is this component's only way to find its own teleported dialog, so
// the composable gets it; the accessible name and every focus rule are its.
const uid = useId()
const { onOpen, onClose } = useModalFocus({ uid, visible: () => !!props.visible })
</script>

<template>
  <a-modal
    v-bind="{ ...$attrs, ...{ role: 'dialog', 'aria-modal': 'true', 'data-ui-modal': uid } }"
    :visible="visible"
    :fullscreen="fullscreen"
    :mask-style="maskStyle"
    :modal-class="fullscreen ? modalClass : ['ui-modal', modalClass]"
    :body-class="['ui-modal-body', bodyClass]"
    @open="onOpen"
    @close="onClose"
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
    /* Leave the home-indicator strip outside the box: a footer 12px from the
       screen edge is still under the gesture bar on an iPhone. The line above
       is the fallback for browsers without env(). */
    max-height: calc(100dvh - var(--sp-24) - env(safe-area-inset-bottom));
    /* Centring splits the free space, so the inset is also added as a bottom
       margin: the footer must clear the gesture bar, not just the viewport. */
    margin-bottom: env(safe-area-inset-bottom);
  }
}
</style>
