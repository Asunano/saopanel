<script setup lang="ts">
import {
  SettingsRow,
  SettingsSection,
  StatusTag,
  UiAlert,
  UiInput,
  UiSwitch,
} from '../../../components/ui'
import type { AccessNetworkForm } from './useAccessNetwork'

defineProps<{
  form: AccessNetworkForm
  dirty: boolean
  saving: boolean
  error: string
}>()

const emit = defineEmits<{ save: []; discard: [] }>()
</script>

<template>
  <SettingsSection
    title="面板 HTTPS"
    description="HTTP 入口始终保留；HTTPS 只增加一个监听，证书只保存路径，不上传私钥。"
    :dirty="dirty"
    :saving="saving"
    :error="error"
    save-label="保存 HTTPS"
    @save="emit('save')"
    @discard="emit('discard')"
  >
    <template #header>
      <StatusTag tone="warning" text="保存后需重启" dot />
    </template>

    <UiAlert type="info" title="不会热切换">
      保存只会写入配置，不会自动重启或重载监听。确认新端口与证书可用后，再重启
      <code>saopanel</code>；失败时 HTTP 入口仍可用。
    </UiAlert>

    <SettingsRow label="启用 HTTPS">
      <template #control>
        <UiSwitch v-model="form.tls_enabled" class="setting-switch" />
      </template>
    </SettingsRow>
    <SettingsRow
      label="监听地址"
      hint="例如 :8443 或 127.0.0.1:8443。"
      control-id="settings-tls-listen"
    >
      <template #control>
        <UiInput id="settings-tls-listen" v-model="form.tls_listen" />
      </template>
    </SettingsRow>
    <SettingsRow
      label="无证书时使用自签名"
      hint="生产环境建议提供受信任证书；自签名会触发浏览器警告。"
    >
      <template #control>
        <UiSwitch v-model="form.tls_self_signed" class="setting-switch" />
      </template>
    </SettingsRow>
    <SettingsRow
      label="证书文件路径"
      hint="只保存路径，不上传文件，也不通过 API 返回内容。"
      control-id="settings-tls-cert"
    >
      <template #control>
        <UiInput
          id="settings-tls-cert"
          v-model="form.tls_cert_file"
          placeholder="/etc/ssl/panel.crt"
        />
      </template>
    </SettingsRow>
    <SettingsRow
      label="私钥文件路径"
      hint="只保存路径；私钥文件不应对其他用户可读。"
      control-id="settings-tls-key"
    >
      <template #control>
        <UiInput
          id="settings-tls-key"
          v-model="form.tls_key_file"
          placeholder="/etc/ssl/panel.key"
        />
      </template>
    </SettingsRow>
  </SettingsSection>
</template>

<style scoped>
.setting-switch {
  align-self: flex-start;
}

code {
  font-family: var(--font-family-code, ui-monospace, SFMono-Regular, Menlo, monospace);
}
</style>
