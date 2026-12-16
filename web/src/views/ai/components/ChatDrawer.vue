<script setup lang="ts">
import { ref } from 'vue'
import { useShellOverlay } from '../../../composables/useShellOverlay'
import { UiButton } from '../../../components/ui'

const props = defineProps<{ visible: boolean; title: string }>()
const emit = defineEmits<{ close: [] }>()
const panel = ref<HTMLElement | null>(null)

function close() {
  emit('close')
}

// The drawer used to lock the body, listen for Esc and focus the panel itself,
// but it had no focus trap and no focus return: Tab walked into the page behind
// the scrim while aria-modal said otherwise, and closing dropped focus on
// <body>. The shell composable owns all five (lock, Esc, trap, initial focus,
// focus return) and counts its locks, so a palette opened over this drawer
// cannot restore the page's overflow early.
useShellOverlay({
  active: () => props.visible,
  container: panel,
  onClose: close,
  // The panel itself takes the focus (tabindex="-1"), as before: the first
  // control inside it is a row of the list, not the drawer's own close button.
  initialFocus: () => panel.value,
})
</script>

<template>
  <Teleport to="body">
    <div v-if="visible" class="drawer-root">
      <button class="drawer-scrim" type="button" aria-label="关闭抽屉" @click="close" />
      <aside
        ref="panel"
        class="drawer-panel"
        role="dialog"
        aria-modal="true"
        :aria-label="title"
        tabindex="-1"
      >
        <header class="drawer-head">
          <h2>{{ title }}</h2>
          <UiButton size="small" @click="close">关闭</UiButton>
        </header>
        <div class="drawer-body">
          <slot />
        </div>
      </aside>
    </div>
  </Teleport>
</template>

<style scoped>
.drawer-root {
  position: fixed;
  inset: 0;
  z-index: var(--z-drawer);
}

/* Arco ships no drawer wrapper in components/ui, so this keeps its layout and
   adds the one thing the library does not: a short defocus. Both effects are
   decoration and disappear under reduced motion. */
.drawer-scrim {
  position: absolute;
  inset: 0;
  margin: 0;
  padding: 0;
  border: 0;
  background: var(--color-mask-bg);
  cursor: pointer;
  backdrop-filter: blur(2px);
  animation: drawer-scrim-in 0.16s ease-out both;
}

.drawer-panel {
  position: absolute;
  top: 0;
  right: 0;
  bottom: 0;
  display: flex;
  width: min(var(--size-420), 92vw);
  min-width: 0;
  flex-direction: column;
  border-left: 1px solid var(--color-border-2);
  background: var(--color-bg-2);
  box-shadow: var(--shadow-drawer);
  outline: none;
  animation: drawer-panel-in 0.16s ease-out both;
}

@keyframes drawer-scrim-in {
  from { opacity: 0; }
  to { opacity: 1; }
}

@keyframes drawer-panel-in {
  from { opacity: 0; transform: translateX(var(--sp-16)); }
  to { opacity: 1; transform: none; }
}

@media (prefers-reduced-motion: reduce) {
  .drawer-scrim {
    backdrop-filter: none;
    animation: none;
  }

  .drawer-panel {
    animation: none;
  }
}

.drawer-head {
  display: flex;
  flex: 0 0 auto;
  align-items: center;
  justify-content: space-between;
  gap: var(--sp-8);
  padding: var(--sp-12) var(--sp-16);
  border-bottom: 1px solid var(--color-border-2);
}

.drawer-head h2 {
  margin: 0;
  color: var(--color-text-1);
  font-size: var(--fs-section);
  font-weight: 600;
}

.drawer-body {
  flex: 1 1 auto;
  min-height: 0;
  overflow: auto;
  overscroll-behavior: contain;
  padding: var(--sp-16);
  padding-bottom: calc(var(--sp-16) + env(safe-area-inset-bottom));
}
</style>
