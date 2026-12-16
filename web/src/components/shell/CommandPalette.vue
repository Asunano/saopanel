<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { menu } from '../../state'
import { useShellOverlay } from '../../composables/useShellOverlay'
import { EmptyState, UiIcon } from '../ui'
import {
  buildPaletteCommands,
  filterCommands,
  type PaletteCommand,
} from './commandCatalog'

const open = defineModel<boolean>('open', { default: false })
const emit = defineEmits<{ refresh: []; theme: []; logout: [] }>()
const router = useRouter()

const query = ref('')
const selected = ref(0)
const panel = ref<HTMLElement | null>(null)
const input = ref<HTMLInputElement | null>(null)
const listId = 'shell-command-list'

const commands = computed(() => buildPaletteCommands(menu.modules))
const results = computed(() => filterCommands(commands.value, query.value))
const groups = computed(() => {
  const grouped: { title: string; items: { command: PaletteCommand; index: number }[] }[] = []
  results.value.forEach((command, index) => {
    let group = grouped.find((item) => item.title === command.group)
    if (!group) {
      group = { title: command.group, items: [] }
      grouped.push(group)
    }
    group.items.push({ command, index })
  })
  return grouped
})
const activeId = computed(() =>
  results.value[selected.value] ? `shell-command-option-${selected.value}` : undefined,
)

useShellOverlay({
  active: () => open.value,
  container: panel,
  onClose: () => {
    open.value = false
  },
  initialFocus: () => input.value,
})

watch(open, (visible) => {
  if (!visible) return
  query.value = ''
  selected.value = 0
})

watch(results, () => {
  if (selected.value >= results.value.length) {
    selected.value = Math.max(0, results.value.length - 1)
  }
})

function scrollSelected(): void {
  const id = activeId.value
  if (!id) return
  void nextTick(() => document.getElementById(id)?.scrollIntoView({ block: 'nearest' }))
}

function move(delta: number): void {
  const count = results.value.length
  if (!count) return
  selected.value = (selected.value + delta + count) % count
  scrollSelected()
}

function onKey(event: KeyboardEvent): void {
  if (event.key === 'ArrowDown') {
    event.preventDefault()
    move(1)
  } else if (event.key === 'ArrowUp') {
    event.preventDefault()
    move(-1)
  } else if (event.key === 'Home') {
    event.preventDefault()
    selected.value = 0
    scrollSelected()
  } else if (event.key === 'End') {
    event.preventDefault()
    selected.value = Math.max(0, results.value.length - 1)
    scrollSelected()
  } else if (event.key === 'Enter') {
    const command = results.value[selected.value]
    if (command) {
      event.preventDefault()
      run(command)
    }
  } else if (event.key === 'Tab') {
    // The options are tabindex="-1", so the input is the only tab stop; without
    // this the shared trap (it wraps from the last focusable node, an option)
    // lets Tab walk out of the modal into the page behind it.
    event.preventDefault()
    event.stopPropagation()
  }
}

function run(command: PaletteCommand): void {
  if (command.kind === 'route' && command.path) void router.push(command.path)
  else if (command.action === 'refresh') emit('refresh')
  else if (command.action === 'theme') emit('theme')
  else if (command.action === 'logout') emit('logout')
  open.value = false
}
</script>

<template>
  <Teleport to="body">
    <Transition name="command-palette">
      <div v-if="open" class="cp-root">
        <div class="cp-scrim" aria-hidden="true" @click="open = false" />
        <section
          ref="panel"
          class="cp-panel"
          role="dialog"
          aria-modal="true"
          aria-label="命令面板"
          @keydown="onKey"
        >
          <div class="cp-search">
            <UiIcon name="search" :size="16" />
            <!-- The listbox is v-if: aria-expanded and aria-controls follow its presence. -->
            <input
              ref="input"
              v-model="query"
              class="cp-input"
              type="text"
              role="combobox"
              aria-label="搜索页面与操作"
              aria-autocomplete="list"
              :aria-expanded="results.length > 0"
              :aria-controls="results.length ? listId : undefined"
              :aria-activedescendant="activeId"
              placeholder="搜索页面、操作…"
              autocomplete="off"
              spellcheck="false"
              @input="selected = 0"
            />
            <kbd class="cp-esc">Esc</kbd>
          </div>

          <div v-if="results.length" :id="listId" class="cp-list" role="listbox" aria-label="搜索结果">
            <div v-for="group in groups" :key="group.title" class="cp-group">
              <p class="cp-group-title">{{ group.title }}</p>
              <button
                v-for="entry in group.items"
                :id="`shell-command-option-${entry.index}`"
                :key="entry.command.id"
                type="button"
                class="cp-option"
                :class="{ active: entry.index === selected }"
                role="option"
                tabindex="-1"
                :aria-selected="entry.index === selected"
                @mousedown.prevent
                @mousemove="selected = entry.index"
                @click="run(entry.command)"
              >
                <span class="cp-option-icon"><UiIcon :name="entry.command.icon" :size="16" /></span>
                <span class="cp-option-text">
                  <span class="cp-option-title">{{ entry.command.title }}</span>
                  <span class="cp-option-desc">{{ entry.command.description }}</span>
                </span>
                <span v-if="entry.command.kind === 'action'" class="cp-option-kind">操作</span>
              </button>
            </div>
          </div>

          <EmptyState
            v-else
            kind="filtered"
            title="没有匹配的命令"
            reason="当前关键词没有匹配的页面或操作。"
            next="换一个关键词，或按 Esc 关闭后直接使用侧栏。"
          />

          <footer class="cp-foot">
            <span><kbd>↑</kbd><kbd>↓</kbd> 选择</span>
            <span><kbd>Enter</kbd> 执行</span>
            <span><kbd>Esc</kbd> 关闭</span>
          </footer>
        </section>
      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
.cp-root {
  position: fixed;
  inset: 0;
  z-index: var(--z-palette);
  display: flex;
  align-items: flex-start;
  justify-content: center;
  padding: 12vh var(--sp-16) var(--sp-16);
}

.cp-scrim {
  position: absolute;
  inset: 0;
  background: var(--color-mask-bg);
}

.cp-panel {
  position: relative;
  display: flex;
  width: min(640px, 100%);
  max-height: min(72vh, var(--size-560));
  flex-direction: column;
  overflow: hidden;
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-large);
  background: var(--color-bg-popup);
  box-shadow: var(--shadow-overlay);
}

.cp-search {
  display: flex;
  flex: 0 0 auto;
  align-items: center;
  gap: var(--sp-12);
  padding: var(--sp-12) var(--sp-16);
  border-bottom: 1px solid var(--color-border-2);
  color: var(--color-text-3);
}

.cp-input {
  min-width: 0;
  flex: 1;
  padding: var(--sp-4) 0;
  border: 0;
  outline: 0;
  background: transparent;
  color: var(--color-text-1);
  font: inherit;
  font-size: var(--fs-section);
}

.cp-input::placeholder {
  color: var(--color-text-3);
}

kbd {
  padding: 0 var(--sp-4);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-small);
  background: var(--color-fill-1);
  color: var(--color-text-3);
  font-family: inherit;
  font-size: var(--fs-hint);
  line-height: 1.6;
}

.cp-list {
  min-height: 0;
  flex: 1;
  overflow-y: auto;
  overscroll-behavior: contain;
  padding: var(--sp-8);
}

.cp-group + .cp-group {
  margin-top: var(--sp-8);
  padding-top: var(--sp-8);
  border-top: 1px solid var(--color-border-2);
}

.cp-group-title {
  margin: 0;
  padding: var(--sp-4) var(--sp-8);
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.cp-option {
  display: flex;
  width: 100%;
  align-items: center;
  gap: var(--sp-12);
  padding: var(--sp-8) var(--sp-12);
  border: 0;
  border-radius: var(--border-radius-medium);
  background: transparent;
  color: var(--color-text-1);
  font: inherit;
  text-align: left;
  cursor: pointer;
}

.cp-option.active {
  background: rgba(var(--primary-6), 0.1);
}

.cp-option-icon {
  display: grid;
  width: var(--sp-32);
  height: var(--sp-32);
  flex: 0 0 var(--sp-32);
  place-items: center;
  border-radius: var(--border-radius-small);
  background: var(--color-fill-2);
  color: rgb(var(--primary-6));
}

.cp-option-text {
  display: flex;
  min-width: 0;
  flex: 1;
  flex-direction: column;
  gap: var(--sp-4);
}

.cp-option-title {
  overflow: hidden;
  font-size: var(--fs-body);
  text-overflow: ellipsis;
  white-space: nowrap;
}

.cp-option-desc {
  overflow: hidden;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  text-overflow: ellipsis;
  white-space: nowrap;
}

.cp-option-kind {
  flex: 0 0 auto;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.cp-foot {
  display: flex;
  flex: 0 0 auto;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-12);
  padding: var(--sp-8) var(--sp-16);
  border-top: 1px solid var(--color-border-2);
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.cp-foot span {
  display: inline-flex;
  align-items: center;
  gap: var(--sp-4);
}

.command-palette-enter-active,
.command-palette-leave-active {
  transition: opacity 0.16s ease;
}

.command-palette-enter-active .cp-panel,
.command-palette-leave-active .cp-panel {
  transition: transform 0.16s ease;
}

.command-palette-enter-from,
.command-palette-leave-to {
  opacity: 0;
}

.command-palette-enter-from .cp-panel,
.command-palette-leave-to .cp-panel {
  transform: translateY(-8px);
}

@media (max-width: 720px) {
  .cp-root {
    padding-top: var(--sp-32);
  }

  .cp-esc,
  .cp-option-kind {
    display: none;
  }
}

@media (prefers-reduced-motion: reduce) {
  .command-palette-enter-active,
  .command-palette-leave-active,
  .command-palette-enter-active .cp-panel,
  .command-palette-leave-active .cp-panel {
    transition: none;
  }
}
</style>
