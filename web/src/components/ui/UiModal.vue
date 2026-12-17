<script setup lang="ts">
// Modal forwards everything to Arco's <a-modal> and adds a small, stable set
// of rules for every dialog built on it:
//
// 1. Geometry: a viewport cap so the dialog never grows past the window. Arco
//    centers an auto-height modal with vertical-align:middle; when the content
//    is taller than the viewport the box overflows both ways and the footer
//    becomes unreachable. Capping the box and letting only the body scroll
//    keeps the title and footer visible on a short screen; the width cap does
//    the same for a phone. Actions belong in the `#footer` slot (without
//    `:footer="false"`), never in an `.actions` div inside the body, so they
//    stay reachable while the body scrolls. A `#footer` slot always renders
//    its footer even if a caller also passed `:footer="false"`.
// 2. Async guard: `busy` locks every close path Arco owns — the mask, Escape,
//    the close button, cancel and the default OK button — through Arco's own
//    props. Callers set `:busy` instead of hand-writing `:mask-closable`,
//    `:esc-to-close`, `:on-before-cancel` and `:closable` for the same state.
//    Successful completion still closes by updating `visible`; callers own
//    that.
// 3. Focus: focus enters the dialog, Tab stays inside it, Escape belongs to
//    the top overlay and leaving returns focus to the opener. That lives in
//    useModalFocus; this file only wires it to the modal's `visible` prop and
//    to Arco's `open` / `close`. Dialogs must not add a second focus handler.
//
// The classes are ours (`ui-modal*`): lint-web rejects Arco selectors in every
// file, including this one, so the override cannot silently follow an Arco
// internal rename. `fullscreen` is forwarded and skips the cap; every other
// prop, event and slot still travels unchanged, so this remains the only
// geometry and close-guard policy this layer owns.
//
// The mask defocus is the one animation Arco has no equivalent for, and
// `maskStyle` is the library's own hook for it — so it is a prop here rather
// than a rule that would have to name an Arco class. Reduced motion drops it.
// `mask-style` is a modal prop of its own, so an object a caller passes is kept
// and the blur is layered on top of it instead of replacing it.
import { computed, useAttrs, useId, type CSSProperties } from 'vue'
import { useModalFocus } from '../../composables/useModalFocus'

defineOptions({ inheritAttrs: false })
// The wrapper owns these six props, plus every prop Arco's modal takes.
const props = withDefaults(
  defineProps<{
    visible?: boolean
    modalClass?: string | string[]
    bodyClass?: string | string[]
    fullscreen?: boolean
    busy?: boolean
    footer?: boolean
  }>(),
  { busy: false, footer: true },
)

const attrs = useAttrs()
const reducedMotion = window.matchMedia('(prefers-reduced-motion: reduce)').matches

const maskStyle = computed<CSSProperties | undefined>(() => {
  // Callers write either spelling on the wrapper; both reach Arco's maskStyle.
  const own = attrs.maskStyle ?? attrs['mask-style']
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
    v-bind="{
      ...$attrs,
      ...(busy
        ? {
            maskClosable: false,
            escToClose: false,
            closable: false,
            okLoading: true,
            onBeforeCancel: () => false,
          }
        : {}),
      role: 'dialog',
      'aria-modal': 'true',
      'aria-busy': busy ? 'true' : undefined,
      'data-ui-modal': uid,
    }"
    :visible="visible"
    :fullscreen="fullscreen"
    :footer="footer || !!$slots.footer"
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
