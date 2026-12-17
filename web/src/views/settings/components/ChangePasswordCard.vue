<script setup lang="ts">
// Account security: the signed-in user changes their own password. The server
// keeps this browser session and revokes the account's other sessions.
import { computed, ref } from 'vue'
import { session } from '../../../state'
import {
  SettingsRow,
  SettingsSection,
  UiButton,
  UiModal,
} from '../../../components/ui'
import ChangePasswordForm from './ChangePasswordForm.vue'

const open = ref(false)
const busying = ref(false)
const account = computed(() => session.user?.username ?? '')

function close() {
  if (!busying.value) open.value = false
}
</script>

<template>
  <SettingsSection
    title="修改密码"
    description="修改当前账号的登录密码；其他设备上的登录会立即退出。"
    :show-footer="false"
  >
    <SettingsRow
      label="当前账号"
      hint="密码按账号独立保存；管理员重置其他账号时也无法查看或找回其旧密码。"
    >
      <strong>{{ account || '—' }}</strong>
    </SettingsRow>

    <SettingsRow
      label="登录密码"
      status="敏感操作"
      status-tone="warning"
      hint="需要当前密码确认；修改后当前设备保持登录，其他设备需重新登录。"
    >
      <template #control>
        <UiButton type="primary" @click="open = true">修改密码</UiButton>
      </template>
    </SettingsRow>
  </SettingsSection>

  <UiModal
    v-model:visible="open"
    title="修改密码"
    :width="480"
    :footer="false"
    :mask-closable="false"
    :busy="busying"
    @cancel="close"
  >
    <ChangePasswordForm
      v-if="open"
      :username="account"
      @cancel="close"
      @done="close"
      @busy="busying = $event"
    />
  </UiModal>
</template>
