<script setup lang="ts">
import {
  SettingsRow,
  SettingsSection,
  UiAlert,
  UiInput,
  UiSelect,
  UiSwitch,
  UiTag,
  UiTextarea,
} from '../../../components/ui'
import { logLevelOptions, type AccessNetworkForm } from './useAccessNetwork'

defineProps<{
  form: AccessNetworkForm
  dirty: boolean
  saving: boolean
  error: string
  currentIp: string
  configPath: string
  allowedEmpty: boolean
}>()

const emit = defineEmits<{ save: []; discard: [] }>()
</script>

<template>
  <SettingsSection
    title="访问来源与入口"
    description="白名单、反代信任、日志级别与 HTTP 端口；保存后重启生效。"
    :dirty="dirty"
    :saving="saving"
    :error="error"
    save-label="保存访问设置"
    @save="emit('save')"
    @discard="emit('discard')"
  >
    <template #header>
      <UiTag size="small" color="orange">需重启生效</UiTag>
    </template>
    <template #state>
      配置文件：{{ configPath || '未配置' }} · 当前 IP：{{ currentIp || '未知' }}
    </template>

    <UiAlert v-if="allowedEmpty" type="warning" title="允许来源为空：不限制访问">
      空列表不是“拒绝所有”。面板会接受所有来源；请配合入口门禁、密码和两步验证。
      回环地址始终允许，作为误配置时的本机救援路径。
    </UiAlert>

    <SettingsRow
      label="允许的来源 IP / CIDR"
      hint="每行一项，支持 IPv4 和 IPv6。为空表示不限制；127.0.0.1 与 ::1 永远放行。"
      control-id="settings-allowed-ips"
    >
      <template #control>
        <UiTextarea
          id="settings-allowed-ips"
          v-model="form.allowed_ips"
          :auto-size="{ minRows: 4, maxRows: 10 }"
          placeholder="203.0.113.0/24&#10;2001:db8::/32"
        />
      </template>
    </SettingsRow>
    <SettingsRow
      label="受信反向代理"
      hint="只有这里列出的代理才能提供 X-Forwarded-For。留空表示不信任任何代理头；默认仅回环。"
      control-id="settings-trusted-proxies"
    >
      <template #control>
        <UiTextarea
          id="settings-trusted-proxies"
          v-model="form.trusted_proxies"
          :auto-size="{ minRows: 3, maxRows: 8 }"
          placeholder="127.0.0.1/32&#10;::1/128"
        />
      </template>
    </SettingsRow>
    <SettingsRow
      label="日志级别"
      hint="保存后需要重启面板，新的日志级别才会应用到新写入的日志。"
    >
      <template #control>
        <div role="group" aria-label="日志级别">
          <UiSelect v-model="form.log_level" :options="logLevelOptions" />
        </div>
      </template>
    </SettingsRow>
    <SettingsRow
      label="HTTP 端口"
      hint="1–65535；若 panel.yaml 同时设置了 listen，listen 优先。修改后需要重启。"
      control-id="settings-http-port"
    >
      <template #control>
        <UiInput
          id="settings-http-port"
          v-model="form.http_port"
          type="number"
          :input-attrs="{ inputmode: 'numeric' }"
        />
      </template>
    </SettingsRow>
    <SettingsRow
      label="公网要求两步验证"
      hint="默认关闭；开启后监听非回环地址时，管理员未启用 TOTP 只能访问两步验证设置。"
    >
      <template #control>
        <UiSwitch v-model="form.require_2fa_on_public" class="setting-switch" />
      </template>
    </SettingsRow>
  </SettingsSection>
</template>

<style scoped>
.setting-switch {
  align-self: flex-start;
}
</style>
