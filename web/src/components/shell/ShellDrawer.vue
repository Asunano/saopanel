<script setup lang="ts">
import { ref, type ComponentPublicInstance } from 'vue'
import { useShellOverlay } from '../../composables/useShellOverlay'
import { UiButton, UiIcon } from '../ui'

const props = withDefaults(
  defineProps<{ open: boolean; title: string; ariaLabel?: string; 'aria-label'?: string }>(),
  { ariaLabel: '' },
)
const emit = defineEmits<{ close: [] }>()

const panel = ref<HTMLElement | null>(null)
// A template ref on UiButton is the wrapper's instance, not the DOM node: the
// instance's root element is the <button> Arco renders.
const closeButton = ref<ComponentPublicInstance | null>(null)

useShellOverlay({
  active: () => props.open,
  container: panel,
  onClose: () => emit('close'),
  initialFocus: () => closeButton.value?.$el as HTMLElement | null,
})
</script>

<template>
  <Teleport to="body">
    <Transition name="shell-drawer">
      <div v-if="open" class="shell-drawer-root">
        <div class="shell-drawer-scrim" aria-hidden="true" @click="emit('close')" />
        <section
          ref="panel"
          class="shell-drawer-panel"
          role="dialog"
          aria-modal="true"
          :aria-label="ariaLabel || title"
        >
          <header class="shell-drawer-head">
            <h2 class="shell-drawer-title">{{ title }}</h2>
            <UiButton
              ref="closeButton"
              type="text"
              size="small"
              aria-label="关闭"
              @click="emit('close')"
            >
              <template #icon>
                <UiIcon name="close" :size="18" />
              </template>
            </UiButton>
          </header>
          <div class="shell-drawer-body">
            <slot />
          </div>
          <footer v-if="$slots.footer" class="shell-drawer-foot">
            <slot name="footer" />
          </footer>
        </section>
      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
.shell-drawer-root {
  position: fixed;
  inset: 0;
  z-index: var(--z-app-drawer);
}

.shell-drawer-scrim {
  position: absolute;
  inset: 0;
  background: var(--color-mask-bg);
}

.shell-drawer-panel {
  position: absolute;
  top: 0;
  right: 0;
  bottom: 0;
  display: flex;
  width: min(var(--size-420), 100vw);
  flex-direction: column;
  border-left: 1px solid var(--color-border-2);
  background: var(--color-bg-popup);
  box-shadow: var(--shadow-drawer);
}

.shell-drawer-head,
.shell-drawer-foot {
  display: flex;
  flex: 0 0 auto;
  align-items: center;
  gap: var(--sp-12);
  padding: var(--sp-16);
  border-bottom: 1px solid var(--color-border-2);
}

.shell-drawer-foot {
  border-top: 1px solid var(--color-border-2);
  border-bottom: 0;
  padding-bottom: calc(var(--sp-16) + env(safe-area-inset-bottom));
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.shell-drawer-title {
  margin: 0;
  flex: 1;
  font-size: var(--fs-section);
  font-weight: 600;
}

.shell-drawer-body {
  min-height: 0;
  flex: 1;
  overflow-y: auto;
  overscroll-behavior: contain;
  padding: var(--sp-16);
}

.shell-drawer-enter-active,
.shell-drawer-leave-active {
  transition: opacity 0.18s ease;
}

.shell-drawer-enter-active .shell-drawer-panel,
.shell-drawer-leave-active .shell-drawer-panel {
  transition: transform 0.18s ease;
}

.shell-drawer-enter-from,
.shell-drawer-leave-to {
  opacity: 0;
}

.shell-drawer-enter-from .shell-drawer-panel,
.shell-drawer-leave-to .shell-drawer-panel {
  transform: translateX(100%);
}

@media (prefers-reduced-motion: reduce) {
  .shell-drawer-enter-active,
  .shell-drawer-leave-active,
  .shell-drawer-enter-active .shell-drawer-panel,
  .shell-drawer-leave-active .shell-drawer-panel {
    transition: none;
  }
}
</style>
