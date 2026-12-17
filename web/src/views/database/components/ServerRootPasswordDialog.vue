<script setup lang="ts">
// P9-2 §3.1.3: root/postgres is a protected account on every ordinary route.
// This dialog is the one deliberate reset: it repeats the engine's account name,
// changes the engine password and lets the agent report whether it also rewrote
// the stored admin DSN. The new value is stored encrypted by the panel after the
// agent accepts it, so the same cell can reveal it again.
import { computed, ref, watch } from 'vue'
import {
  UiAlert,
  UiButton,
  UiInput,
  UiInputPassword,
  UiModal,
  reportError,
  toast,
} from '../../../components/ui'
import {
  resetServerRootPassword,
  type DatabaseRootPasswordResult,
  type DatabaseServer,
} from '../../../api/database'
import { randomPassword } from './password'

const props = defineProps<{ visible: boolean; server: DatabaseServer }>()
const emit = defineEmits<{
  (e: 'update:visible', value: boolean): void
  (e: 'reset'): void
}>()

const password = ref('')
const confirm = ref('')
const busy = ref(false)
const result = ref<DatabaseRootPasswordResult | null>(null)

const account = computed(() => (props.server.engine === 'postgres' ? 'postgres' : 'root'))
const valid = computed(
  () =>
    password.value.length >= 8 &&
    password.value.length <= 256 &&
    confirm.value.trim() === account.value,
)

function reset() {
  password.value = randomPassword()
  confirm.value = ''
  result.value = null
}

async function submit() {
  if (!valid.value || busy.value) return
  busy.value = true
  try {
    result.value = await resetServerRootPassword(props.server.id, account.value, password.value)
    toast.success(`已重置 ${account.value} 密码`)
    emit('reset')
  } catch (e) {
    reportError(e)
  } finally {
    busy.value = false
  }
}

function close() {
  if (busy.value) return
  emit('update:visible', false)
  reset()
}

watch(
  () => props.visible,
  (visible) => {
    if (visible) reset()
  },
)
</script>

<template>
  <UiModal
    :visible="visible"
    :title="`重置 ${account} 密码`"
    :width="560"
    :footer="false"
    :busy="busy"
    @cancel="close"
  >
    <template v-if="result">
      <UiAlert type="success">
        {{ result.account }} 密码已重置。
        {{ result.dsn_updated ? '面板已同步更新管理连接凭据。' : '管理连接凭据未使用该账号，未改动。' }}
      </UiAlert>
      <UiAlert type="info">
        新密码已加密保存在面板，可在账号区反复点击显示；请同时确认依赖该账号的应用已更新。
      </UiAlert>
      <div class="actions">
        <UiButton type="primary" @click="close">完成</UiButton>
      </div>
    </template>

    <template v-else>
      <div class="field">
        <label>新密码</label>
        <div class="row">
          <UiInputPassword v-model="password" autocomplete="new-password" />
          <UiButton size="small" @click="password = randomPassword()">随机生成</UiButton>
        </div>
        <span class="hint">8..256 字节。重置会直接改数据库服务器，不经过 AI 审批。</span>
      </div>
      <div class="field">
        <label>输入 {{ account }} 确认</label>
        <UiInput v-model="confirm" :placeholder="account" autocomplete="off" />
      </div>
      <UiAlert type="warning">
        root/postgres 是数据库的最终恢复账号。改密后，用旧密码连接的应用会立即失去权限；若管理连接使用该账号，面板会让 agent 同步改写的 DSN。
      </UiAlert>
      <div class="actions">
        <UiButton :disabled="busy" @click="close">取消</UiButton>
        <UiButton type="primary" status="danger" :loading="busy" :disabled="!valid" @click="submit">
          重置密码
        </UiButton>
      </div>
    </template>
  </UiModal>
</template>

<style scoped>
.field {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
  margin-top: var(--sp-12);
}

.field label {
  color: var(--color-text-2);
  font-size: var(--fs-hint);
}

.row,
.actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.actions {
  justify-content: flex-end;
  margin-top: var(--sp-16);
}
</style>
