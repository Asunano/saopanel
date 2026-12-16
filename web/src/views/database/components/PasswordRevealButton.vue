<script setup lang="ts">
// P9-2 §3.1.3: a saved password can be shown as often as the operator clicks.
// The panel's reveal route is the only reader; it is admin-only and audited, but
// deliberately has no second factor. A 404 means the panel never set this
// account's password (an external account), so the honest offer is a reset.
import { ref, watch } from 'vue'
import { UiButton, toast } from '../../../components/ui'
import { DatabaseError, revealDatabasePassword } from '../../../api/database'

const props = defineProps<{
  serverId: string
  user: string
  host?: string
  /** The account cannot be reset from this cell (protected system account). */
  resettable?: boolean
}>()
const emit = defineEmits<{ (e: 'missing'): void }>()

const loading = ref(false)
const revealed = ref(false)
const password = ref('')
const missing = ref(false)
const error = ref('')

async function load() {
  loading.value = true
  error.value = ''
  try {
    const got = await revealDatabasePassword(props.serverId, props.user, props.host ?? '')
    password.value = got.password
    missing.value = false
    revealed.value = true
  } catch (e) {
    if (e instanceof DatabaseError && e.code === 'database_password_not_saved') {
      missing.value = true
      emit('missing')
    } else {
      error.value = e instanceof Error ? e.message : '读取密码失败'
    }
  } finally {
    loading.value = false
  }
}

function toggle() {
  if (!password.value) {
    void load()
    return
  }
  revealed.value = !revealed.value
}

async function copy() {
  if (!password.value) return
  try {
    await navigator.clipboard.writeText(password.value)
    toast.success('密码已复制')
  } catch {
    toast.error('浏览器不允许写剪贴板，请显示后手动复制')
  }
}

watch(
  () => [props.serverId, props.user, props.host],
  () => {
    password.value = ''
    revealed.value = false
    missing.value = false
    error.value = ''
  },
)
</script>

<template>
  <div class="reveal">
    <span v-if="missing" class="hint">未保存（只能重置）</span>
    <span v-else-if="error" class="hint" :title="error">读取失败</span>
    <template v-else>
      <code v-if="revealed" class="mono">{{ password }}</code>
      <code v-else-if="password" class="mono">••••••••</code>
    </template>
    <UiButton v-if="!missing" size="small" :loading="loading" @click="toggle">
      {{ revealed ? '隐藏' : password ? '显示' : '显示密码' }}
    </UiButton>
    <UiButton v-if="password" size="small" @click="copy">复制</UiButton>
    <UiButton
      v-if="missing && resettable"
      size="small"
      type="text"
      @click="emit('missing')"
    >
      重置密码
    </UiButton>
  </div>
</template>

<style scoped>
.reveal {
  display: flex;
  min-width: 0;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.reveal code {
  overflow-wrap: anywhere;
  font-size: var(--fs-hint);
}
</style>
