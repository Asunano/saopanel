<script setup lang="ts">
// One server account's password. The panel never asks for the old password and
// never logs the new one; after the agent accepts it the panel stores it
// encrypted, so the account row can reveal it again (P9-2 §3.1.3).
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
  setServerUserPassword,
  type DatabaseServer,
  type DatabaseUser,
} from '../../../api/database'
import { randomPassword } from './password'
import MaskedSecret from './MaskedSecret.vue'

const props = defineProps<{
  visible: boolean
  server: DatabaseServer
  user: DatabaseUser
}>()
const emit = defineEmits<{ (e: 'update:visible', value: boolean): void }>()

const password = ref('')
const confirm = ref('')
const busy = ref(false)
const done = ref(false)

const valid = computed(
  () =>
    password.value.length >= 8 &&
    password.value.length <= 256 &&
    confirm.value.trim() === props.user.name,
)

function reset() {
  password.value = randomPassword()
  confirm.value = ''
  done.value = false
}

async function submit() {
  if (!valid.value || busy.value) return
  busy.value = true
  try {
    await setServerUserPassword(
      props.server.id,
      props.user.name,
      props.user.host ?? '',
      password.value,
      confirm.value.trim(),
    )
    done.value = true
    toast.success(`已更新 ${props.user.name} 的密码`)
  } catch (e) {
    reportError(e)
  } finally {
    busy.value = false
  }
}

function close() {
  if (busy.value) return
  emit('update:visible', false)
  password.value = ''
  confirm.value = ''
  done.value = false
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
    :title="`修改密码 · ${user.name}${user.host ? `@${user.host}` : ''}`"
    :width="520"
    :footer="false"
    :busy="busy"
    @cancel="close"
  >
    <template v-if="done">
      <UiAlert type="success">密码已更新并加密保存在面板，可在账号列表反复点击显示。</UiAlert>
      <MaskedSecret :value="password" />
      <p class="hint">不需要旧密码；新密码不写入审计或日志，只进入面板加密密码库。</p>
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
        <span class="hint">8..256 字节；旧密码不需要，也不会被读取；新密码更新后可反复显示。</span>
      </div>
      <div class="field">
        <label>输入账号名确认</label>
        <UiInput v-model="confirm" :placeholder="user.name" autocomplete="off" />
      </div>
      <UiAlert type="info">
        修改会直接提交给数据库服务器，不经过 AI 审批；成功前不会显示密码。
      </UiAlert>
      <div class="actions">
        <UiButton :disabled="busy" @click="close">取消</UiButton>
        <UiButton type="primary" :loading="busy" :disabled="!valid" @click="submit">
          更新密码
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
