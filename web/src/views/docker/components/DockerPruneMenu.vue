<script setup lang="ts">
// The tab-strip cleanup menu. The five bulk prune actions used to sit in four
// different toolbars; they are page-level actions, so they now hang off the
// right side of the tab strip. Every item still opens the shared
// DockerPruneEntry confirmation, which keeps the wording, the PRUNE token and
// the prune route of the toolbar it came from.
import { ref, useId, watch, type ComponentPublicInstance } from 'vue'
import {
  pruneDockerBuildCache,
  pruneDockerContainers,
  pruneDockerImages,
  pruneDockerNetworks,
  pruneDockerVolumes,
} from '../../../api/docker'
import { useDropdownKeyboard } from '../../../composables/useDropdownKeyboard'
import { UiButton, UiDropdown, UiDropdownItem } from '../../../components/ui'
import DockerPruneEntry from './DockerPruneEntry.vue'

const emit = defineEmits<{ (e: 'pruned'): void }>()

// The menu is Arco's dropdown: it positions, teleports and closes the popup. It
// ships no menu roles and no key handling, so the roles live here and the keys
// in useDropdownKeyboard. The popup stays mounted once opened
// (unmount-on-close=false), because every entry owns the confirmation its click
// opens and closing the menu must not tear that down.
const menuId = `docker-prune-menu-${useId()}`
const trigger = ref<ComponentPublicInstance | null>(null)
const open = ref(false)

function focusTrigger() {
  ;(trigger.value?.$el as HTMLElement | undefined)?.focus()
}

function close(restore = false) {
  if (!open.value) return
  open.value = false
  if (restore) focusTrigger()
}

// Every entry here is always available, so every menuitem is a step.
const { onMenuKeydown, focusFirst, focusAt } = useDropdownKeyboard({
  optionSelector: '[role="menuitem"]',
  isOpen: () => open.value,
  close,
})

function onTriggerKeydown(event: KeyboardEvent) {
  if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
    event.preventDefault()
    if (!open.value) open.value = true
    else focusAt(document.getElementById(menuId), event.key === 'ArrowDown' ? 0 : -1)
  } else if (event.key === 'Escape') {
    close(true)
  }
}

watch(open, () => focusFirst(() => document.getElementById(menuId)))
</script>

<template>
  <UiDropdown
    :id="menuId"
    v-model:popup-visible="open"
    trigger="click"
    position="br"
    :unmount-on-close="false"
    role="menu"
    aria-label="清理"
    @keydown="onMenuKeydown"
  >
    <UiButton
      ref="trigger"
      :aria-controls="menuId"
      aria-haspopup="menu"
      :aria-expanded="open"
      @keydown="onTriggerKeydown"
    >清理 ▾</UiButton>
    <template #content>
      <DockerPruneEntry
        label="清理已停止"
        title="清理已停止容器"
        description="删除所有已停止（exited、created、dead）的容器；运行中的容器不会被停止或删除。命名卷始终保留。容器清理无法按名称白名单过滤，需要 allow_all_containers；否则会返回 permission_denied。请输入 PRUNE 确认。"
        confirm-label="清理已停止容器"
        noun="容器"
        permission-note="Docker prune 无法按容器名白名单过滤，请管理员在 panel.yaml 打开 allow_all_containers 后重试。"
        :prune="pruneDockerContainers"
        @pruned="emit('pruned')"
      >
        <template #trigger="{ open: openConfirm }">
          <UiDropdownItem role="menuitem" tabindex="-1" @click="openConfirm">
            清理已停止容器
          </UiDropdownItem>
        </template>
      </DockerPruneEntry>

      <DockerPruneEntry
        label="清理悬空"
        title="清理悬空镜像"
        description="只删除没有 tag、也没有容器引用的悬空镜像层；不会删除有 tag 的镜像。请输入 PRUNE 确认。"
        confirm-label="清理悬空镜像"
        noun="悬空镜像"
        :prune="pruneDockerImages"
        @pruned="emit('pruned')"
      >
        <template #trigger="{ open: openConfirm }">
          <UiDropdownItem role="menuitem" tabindex="-1" @click="openConfirm">
            清理悬空镜像
          </UiDropdownItem>
        </template>
      </DockerPruneEntry>

      <DockerPruneEntry
        label="清理构建缓存"
        title="清理构建缓存"
        description="删除 Docker builder 的未使用缓存（docker builder prune）；已有镜像和运行中的容器不受影响，下一次构建会重新下载/计算缓存。请输入 PRUNE 确认。"
        confirm-label="清理构建缓存"
        noun="构建缓存"
        :prune="pruneDockerBuildCache"
        @pruned="emit('pruned')"
      >
        <template #trigger="{ open: openConfirm }">
          <UiDropdownItem role="menuitem" tabindex="-1" @click="openConfirm">
            清理构建缓存
          </UiDropdownItem>
        </template>
      </DockerPruneEntry>

      <DockerPruneEntry
        label="清理未使用"
        title="清理未使用网络"
        description="删除没有任何容器连接的 Docker 网络。预置的 bridge / host / none 不会被删除；正在被容器使用的网络会保留。请输入 PRUNE 确认。"
        confirm-label="清理未使用网络"
        noun="网络"
        :prune="pruneDockerNetworks"
        @pruned="emit('pruned')"
      >
        <template #trigger="{ open: openConfirm }">
          <UiDropdownItem role="menuitem" tabindex="-1" @click="openConfirm">
            清理未使用网络
          </UiDropdownItem>
        </template>
      </DockerPruneEntry>

      <DockerPruneEntry
        label="清理未使用"
        title="清理未使用存储卷"
        description="默认只删除没有被容器使用的匿名卷；命名卷通常保存业务数据，只有打开下面的选项才会一并清理。请输入 PRUNE 确认。"
        confirm-label="清理未使用存储卷"
        noun="存储卷"
        allow-all
        all-label="同时删除未使用的命名卷（all=1）"
        all-hint="命名卷可能保存数据库或应用数据；只在确认没有业务需要时打开。"
        :prune="pruneDockerVolumes"
        @pruned="emit('pruned')"
      >
        <template #trigger="{ open: openConfirm }">
          <UiDropdownItem role="menuitem" tabindex="-1" @click="openConfirm">
            清理未使用存储卷
          </UiDropdownItem>
        </template>
      </DockerPruneEntry>
    </template>
  </UiDropdown>
</template>
