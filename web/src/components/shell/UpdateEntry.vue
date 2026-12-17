<script setup lang="ts">
// Header entry for panel updates. The version chip is clickable on desktop; a
// download icon covers the widths where the version text is hidden. All state
// lives here so AppShell stays layout-only.
import { onMounted, ref } from 'vue'
import { getUpdateSettings, type UpdateStatus } from '../../api/settings'
import { session } from '../../state'
import { UiBadge, UiButton, UiIcon } from '../ui'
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
  <!-- The version chip is Arco's round button: secondary while the panel is
       current, outline once an update is waiting. It stays a real button, so
       it keeps the focus, Enter and Space a hand-written chip had.
       The red dot is Arco's badge wrapped round the download icon, so it sits
       on the icon's corner instead of entering the button's inline flow.
       `dot` alone draws a count badge in 2.59, so a count selects the dot;
       UiBadge gives that dot the name Arco does not. -->
  <UiButton
    v-if="version"
    class="update-version"
    shape="round"
    size="mini"
    :type="available ? 'outline' : 'secondary'"
    :title="available ? '发现新版本，查看更新' : '面板版本，检查更新'"
    @click="show"
  >
    v{{ version }}
    <UiBadge v-if="available" :count="1" dot label="有新版本可用">
      <UiIcon name="download" :size="12" />
    </UiBadge>
    <UiIcon v-else name="download" :size="12" />
  </UiButton>
  <UiButton
    v-if="isAdmin()"
    class="update-trigger"
    type="text"
    size="small"
    :aria-label="available ? '检查更新，有新版本可用' : '检查更新'"
    title="检查更新"
    @click="show"
  >
    <template #icon>
      <UiBadge v-if="available" :count="1" dot label="有新版本可用">
        <UiIcon name="download" :size="16" />
      </UiBadge>
      <UiIcon v-else name="download" :size="16" />
    </template>
  </UiButton>

  <UpdateDialog v-model:open="open" @checked="checked" />
</template>

<style scoped>
/* Layout only: the chip's surface, type and pill radius are Arco's. */
.update-version {
  gap: var(--sp-4);
}

.update-trigger {
  display: none;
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
