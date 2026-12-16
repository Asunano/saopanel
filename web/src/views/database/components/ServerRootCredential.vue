<script setup lang="ts">
// The server's superuser has no ordinary row action (the agent refuses to change
// a protected account), so it gets its own strip above the account table: reveal
// a password the panel set, or deliberately reset it.
import { computed, ref } from 'vue'
import { UiAlert, UiButton } from '../../../components/ui'
import type { DatabaseServer } from '../../../api/database'
import PasswordRevealButton from './PasswordRevealButton.vue'
import ServerRootPasswordDialog from './ServerRootPasswordDialog.vue'

const props = defineProps<{ server: DatabaseServer; manageable: boolean }>()

const resetOpen = ref(false)
const revealKey = ref(0)

const account = computed(() => (props.server.engine === 'postgres' ? 'postgres' : 'root'))
const host = computed(() => (props.server.engine === 'postgres' ? '' : 'localhost'))

function onReset() {
  // Keep the dialog open: its success view carries the DSN-updated warning.
  // Force the reveal cell to re-read the value the panel just stored.
  revealKey.value += 1
}
</script>

<template>
  <div class="root-credential">
    <div class="identity">
      <strong>超级用户</strong>
      <code class="mono">{{ account }}<template v-if="host">@{{ host }}</template></code>
    </div>
    <PasswordRevealButton
      :key="revealKey"
      :server-id="server.id"
      :user="account"
      :host="host"
      :resettable="false"
    />
    <UiButton size="small" status="danger" :disabled="!manageable" @click="resetOpen = true">
      重置 {{ account }} 密码
    </UiButton>
    <UiAlert type="info" class="explain">
      只有面板设置过的密码可以显示；从外部继承的密码无法反推，只能重置。
    </UiAlert>

    <ServerRootPasswordDialog
      v-model:visible="resetOpen"
      :server="server"
      @reset="onReset"
    />
  </div>
</template>

<style scoped>
/* A flat strip: the account table below is already the panel's surface, so the
   superuser line only needs the toolbar rhythm, not a second card. */
.root-credential {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8) var(--sp-12);
}

.identity {
  display: flex;
  align-items: center;
  gap: var(--sp-8);
}

.explain {
  flex: 1 1 100%;
}

.mono {
  font-family: var(--font-mono);
  overflow-wrap: anywhere;
}
</style>
