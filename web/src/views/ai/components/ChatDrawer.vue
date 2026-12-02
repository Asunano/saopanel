<script setup lang="ts">
import { nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { UiButton } from '../../../components/ui'

const props = defineProps<{ visible: boolean; title: string }>()
const emit = defineEmits<{ close: [] }>()
const panel = ref<HTMLElement | null>(null)
let previousOverflow = ''

function close() {
  emit('close')
}

function onKeydown(event: KeyboardEvent) {
  if (event.key !== 'Escape' || !props.visible) return
  event.preventDefault()
  close()
}

watch(
  () => props.visible,
  async (open) => {
    if (open) {
      previousOverflow = document.body.style.overflow
      document.body.style.overflow = 'hidden'
      await nextTick()
      panel.value?.focus()
      return
    }
    document.body.style.overflow = previousOverflow
  },
)

onMounted(() => window.addEventListener('keydown', onKeydown))
onBeforeUnmount(() => {
  window.removeEventListener('keydown', onKeydown)
  document.body.style.overflow = previousOverflow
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

.drawer-scrim {
  position: absolute;
  inset: 0;
  margin: 0;
  padding: 0;
  border: 0;
  background: var(--color-mask-bg);
  cursor: pointer;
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
}
</style>
