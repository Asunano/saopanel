<script setup lang="ts">
// One server account's password. The panel never asks for the old password and
// never stores or logs the new one; the value shown here is the only copy the
// operator gets after the request succeeds.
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
  if (!valid.value) return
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

async function copyPassword() {
  try {
    await navigator.clipboard.writeText(password.value)
    toast.success('密码已复制')
  } catch {
    toast.error('浏览器不允许写剪贴板，请手动选中复制')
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
    @cancel="close"
  >
    <template v-if="done">
      <UiAlert type="success">密码已更新。面板不会再显示它，请现在复制保存。</UiAlert>
      <div class="secret">
        <code>{{ password }}</code>
        <UiButton size="small" @click="copyPassword">复制</UiButton>
      </div>
      <p class="hint">不需要旧密码；新密码不会写入审计、日志或数据库记录。</p>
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
        <span class="hint">8..256 字节；旧密码不需要，也不会被读取或回显。</span>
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
.actions,
.secret {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.actions {
  justify-content: flex-end;
  margin-top: var(--sp-16);
}

.secret {
  margin-top: var(--sp-12);
  padding: var(--sp-8) var(--sp-12);
  border: 1px solid var(--color-border-1);
  border-radius: var(--sp-4);
}

.secret code {
  flex: 1;
  min-width: 0;
  overflow-wrap: anywhere;
  font-size: var(--fs-body);
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>
