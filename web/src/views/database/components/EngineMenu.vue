<script setup lang="ts">
// Arco's horizontal menu switches between the three engines. Each item is only
// a status dot, the engine name and (when absent) an "未安装" tag — the panel
// has one instance per engine, so there is no count badge. Arco owns the
// horizontal overflow fold and the keyboard handling.
import { UiMenu, UiMenuItem, UiTag } from '../../../components/ui'
import {
  ENGINE_LABELS,
  ENGINE_ORDER,
  engineStatusLabel,
  type EngineKey,
  type EngineStatus,
} from './databaseEngines'

defineProps<{
  selected: EngineKey
  statuses: Record<EngineKey, EngineStatus>
}>()

const emit = defineEmits<{ (e: 'select', engine: EngineKey): void }>()

function onSelect(key: string | number) {
  const value = String(key)
  if (value === 'mariadb' || value === 'postgresql' || value === 'redis') {
    emit('select', value)
  }
}
</script>

<template>
  <nav class="engine-nav" aria-label="数据库引擎">
    <UiMenu
      class="engine-menu"
      mode="horizontal"
      :selected-keys="[selected]"
      @menu-item-click="onSelect"
    >
      <UiMenuItem
        v-for="engine in ENGINE_ORDER"
        :key="engine"
        class="engine-option"
        :class="{ 'is-selected': selected === engine }"
      >
        <span class="engine-item">
          <span
            class="dot"
            :class="`is-${statuses[engine]}`"
            role="img"
            :aria-label="engineStatusLabel(statuses[engine])"
          />
          <span>{{ ENGINE_LABELS[engine] }}</span>
          <UiTag v-if="statuses[engine] === 'not_installed'" size="small" color="gray">
            未安装
          </UiTag>
        </span>
      </UiMenuItem>
    </UiMenu>
  </nav>
</template>

<style scoped>
.engine-nav {
  flex: 0 0 auto;
  min-width: 0;
  height: 46px;
  padding: 0;
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-medium);
  background: var(--color-bg-2);
  overflow: hidden;
}

.engine-menu {
  width: 100%;
  height: 100%;
}

/* Arco's horizontal menu pads its inner row for a standalone toolbar; this
   strip sits inside the page rhythm, so the row centres the 44px content box
   and the callers' own class handles each item. */
.engine-nav :deep(.engine-menu > div) {
  display: flex;
  height: 100%;
  align-items: center;
  padding: 0 var(--sp-12);
}

.engine-nav :deep(.engine-menu > div > div) {
  display: flex;
  height: 100%;
  align-items: center;
}

.engine-nav .engine-menu .engine-option {
  display: inline-flex;
  height: 100%;
  align-items: center;
  margin-left: 0;
  padding: 0 var(--sp-16);
  border-radius: 0;
  line-height: normal;
}

.engine-nav .engine-menu .engine-option.is-selected {
  font-weight: 600;
}

.engine-nav :deep(.engine-menu .engine-option.is-selected > div) {
  right: var(--sp-12);
  bottom: 0;
  left: var(--sp-12);
  height: 2px;
}

.engine-item {
  display: inline-flex;
  align-items: center;
  gap: var(--sp-8);
}

.dot {
  flex: 0 0 auto;
  width: var(--sp-8);
  height: var(--sp-8);
  border-radius: var(--border-radius-circle);
  background: var(--color-text-4);
}

.dot.is-running {
  background: rgb(var(--success-6));
}

.dot.is-stopped,
.dot.is-not_installed {
  background: var(--color-text-4);
}
</style>
