<script setup lang="ts">
// Header entry for panel updates. The version chip is clickable on desktop; a
// download icon covers the widths where the version text is hidden. All state
// lives here so AppShell stays layout-only.
import { onMounted, ref } from 'vue'
import { getUpdateSettings, type UpdateStatus } from '../../api/settings'
import { session } from '../../state'
import { UiButton, UiIcon } from '../ui'
import UpdateDialog from '../../views/settings/components/UpdateDialog.vue'

defineProps<{ version: string }>()

const open = ref(false)
const available = ref(false)

function isAdmin(): boolean {
  return session.user?.role === 'admin'
}

async function loadBadge() {
  if (!isAdmin()) return
  try {
    const status = await getUpdateSettings()
    available.value = !!status.available
    if (status.available && !status.auto_install && status.latest) {
      const key = `saopanel-update-prompt:${status.latest}`
      if (!sessionStorage.getItem(key)) {
        sessionStorage.setItem(key, '1')
        open.value = true
      }
    }
  } catch {
    available.value = false
  }
}

function show() {
  if (isAdmin()) open.value = true
}

function checked(status: UpdateStatus) {
  available.value = !!status.available
}

onMounted(() => {
  void loadBadge()
})
</script>

<template>
  <button
    v-if="version"
    type="button"
    class="update-version"
    :class="{ 'has-update': available }"
    :title="available ? '发现新版本，查看更新' : '面板版本，检查更新'"
    @click="show"
  >
    v{{ version }}
    <UiIcon name="download" :size="12" />
    <span v-if="available" class="update-dot" aria-hidden="true" />
  </button>
  <UiButton
    v-if="isAdmin()"
    class="update-trigger"
    type="text"
    size="small"
    aria-label="检查更新"
    title="检查更新"
    @click="show"
  >
    <template #icon>
      <UiIcon name="download" :size="16" />
    </template>
    <span v-if="available" class="update-dot" aria-hidden="true" />
  </UiButton>

  <UpdateDialog v-model:open="open" @checked="checked" />
</template>

<style scoped>
.update-version {
  display: inline-flex;
  align-items: center;
  gap: var(--sp-4);
  padding: var(--sp-4) var(--sp-8);
  border: 1px solid transparent;
  border-radius: var(--border-radius-round);
  background: transparent;
  color: var(--color-text-3);
  font: inherit;
  font-size: var(--fs-hint);
  cursor: pointer;
}

.update-version:hover {
  border-color: var(--color-border-2);
  background: var(--color-fill-2);
  color: var(--color-text-1);
}

.update-version.has-update {
  border-color: rgba(var(--primary-6), 0.3);
  background: rgba(var(--primary-6), 0.08);
  color: rgb(var(--primary-6));
}

.update-trigger {
  position: relative;
  display: none;
}

.update-dot {
  width: var(--sp-8);
  height: var(--sp-8);
  flex: none;
  border-radius: var(--border-radius-circle);
  background: rgb(var(--danger-6));
}

@media (max-width: 720px) {
  .update-version {
    display: none;
  }

  .update-trigger {
    display: inline-flex;
  }
}
</style>
