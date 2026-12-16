<script setup lang="ts">
// Create/edit form for one external SSH target. It is a separate component so
// the manager stays a list: the credential is typed here and never read back.
import { computed, reactive, ref, watch } from 'vue'
import {
  UiAlert,
  UiButton,
  UiForm,
  UiFormItem,
  UiInput,
  UiInputPassword,
  UiModal,
  UiSelect,
  UiTextarea,
  toast,
} from '../../../components/ui'
import {
  createSshTarget,
  updateSshTarget,
  type SshTarget,
  type SshTargetInput,
} from '../../../api/ssh'
import { describeApiError } from '../../../errors'

const props = defineProps<{
  visible: boolean
  target: SshTarget | null
  targets: SshTarget[]
}>()
const emit = defineEmits<{
  (e: 'update:visible', value: boolean): void
  (e: 'saved'): void
}>()

const form = reactive({
  name: '',
  host: '',
  port: 22,
  user: 'root',
  authType: 'password' as 'password' | 'key',
  password: '',
  privateKey: '',
  knownHosts: '',
  proxyJump: '',
})
const saving = ref(false)
const error = ref('')

const authOptions = [
  { label: '密码', value: 'password' },
  { label: '私钥', value: 'key' },
]
const jumpOptions = computed(() => [
  { label: '不使用跳板', value: '' },
  ...props.targets
    .filter((item) => item.id !== props.target?.id)
    .map((item) => ({ label: `${item.name}（${item.user}@${item.host}）`, value: item.id })),
])
const canSave = computed(
  () => form.name.trim() !== '' && form.host.trim() !== '' && form.user.trim() !== '',
)

function fill(target: SshTarget | null) {
  form.name = target?.name ?? ''
  form.host = target?.host ?? ''
  form.port = target?.port ?? 22
  form.user = target?.user ?? 'root'
  form.authType = target?.auth_type ?? 'password'
  form.password = ''
  form.privateKey = ''
  form.knownHosts = target?.known_hosts ?? ''
  form.proxyJump = target?.proxy_jump ?? ''
  error.value = ''
}

watch(
  () => props.visible,
  (open) => {
    if (open) fill(props.target)
  },
  { immediate: true },
)

function inputOf(): SshTargetInput {
  const input: SshTargetInput = {
    name: form.name.trim(),
    host: form.host.trim(),
    port: Number(form.port) || 22,
    user: form.user.trim(),
    auth_type: form.authType,
    known_hosts: form.knownHosts,
    proxy_jump: form.proxyJump,
  }
  if (form.authType === 'password') {
    if (form.password) input.password = form.password
  } else if (form.privateKey) {
    input.private_key = form.privateKey
  }
  return input
}

async function save() {
  if (!canSave.value || saving.value) return
  saving.value = true
  error.value = ''
  try {
    if (props.target) {
      await updateSshTarget(props.target.id, inputOf())
      toast.success('SSH 目标已更新')
    } else {
      await createSshTarget(inputOf())
      toast.success('SSH 目标已添加')
    }
    emit('saved')
    emit('update:visible', false)
  } catch (e) {
    error.value = describeApiError(e)
  } finally {
    saving.value = false
  }
}

function close() {
  if (saving.value) return
  emit('update:visible', false)
}
</script>

<template>
  <UiModal
    :visible="visible"
    :title="target ? '编辑 SSH 目标' : '添加 SSH 目标'"
    :width="600"
    :mask-closable="false"
    @cancel="close"
  >
    <UiAlert v-if="error" type="error" title="保存失败">
      {{ error }}
    </UiAlert>
    <UiForm :model="form" layout="vertical">
      <UiFormItem label="名称" required>
        <UiInput v-model="form.name" placeholder="例如 生产数据库跳板" />
      </UiFormItem>
      <div class="form-grid">
        <UiFormItem label="主机" required>
          <UiInput v-model="form.host" placeholder="10.0.0.12 或 host.example.com" />
        </UiFormItem>
        <UiFormItem label="端口">
          <UiInput v-model="form.port" type="number" />
        </UiFormItem>
        <UiFormItem label="用户" required>
          <UiInput v-model="form.user" placeholder="root" />
        </UiFormItem>
      </div>
      <UiFormItem label="认证方式">
        <UiSelect v-model="form.authType" :options="authOptions" />
      </UiFormItem>
      <UiFormItem
        v-if="form.authType === 'password'"
        label="密码"
        :extra="target ? '留空表示保持已保存的密码。' : undefined"
      >
        <UiInputPassword v-model="form.password" placeholder="SSH 登录密码" />
      </UiFormItem>
      <UiFormItem
        v-else
        label="私钥"
        :extra="target ? '留空表示保持已保存的私钥；不支持带口令的私钥。' : '粘贴未加密的 OpenSSH 私钥。'"
      >
        <UiTextarea
          v-model="form.privateKey"
          :auto-size="{ minRows: 4, maxRows: 10 }"
          placeholder="-----BEGIN OPENSSH PRIVATE KEY-----"
        />
      </UiFormItem>
      <UiFormItem label="跳板目标" extra="可选：先连到另一个已确认的 SSH 目标，再转发到本目标。">
        <UiSelect v-model="form.proxyJump" :options="jumpOptions" />
      </UiFormItem>
      <UiFormItem
        label="known_hosts"
        extra="留空表示稍后探测并确认；粘贴后仍以确认流程保存的指纹为准。"
      >
        <UiTextarea
          v-model="form.knownHosts"
          :auto-size="{ minRows: 2, maxRows: 6 }"
          placeholder="[host]:port ssh-ed25519 AAAA..."
        />
      </UiFormItem>
    </UiForm>
    <template #footer>
      <div class="actions">
        <UiButton :disabled="saving" @click="close">取消</UiButton>
        <UiButton type="primary" :loading="saving" :disabled="!canSave" @click="save">
          保存
        </UiButton>
      </div>
    </template>
  </UiModal>
</template>

<style scoped src="./SshTargetFormDialog.css"></style>
