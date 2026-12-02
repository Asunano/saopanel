<script setup lang="ts">
import {
  SettingsRow,
  SettingsSection,
  StatusTag,
  UiAlert,
  UiSwitch,
  UiTextarea,
} from '../../../components/ui'
import type { AccessNetworkForm } from './useAccessNetwork'

defineProps<{
  form: AccessNetworkForm
  dirty: boolean
  saving: boolean
  error: string
}>()

const emit = defineEmits<{
  save: []
  discard: []
  'allow-all': [enabled: boolean]
}>()
</script>

<template>
  <SettingsSection
    class="docker-access-section"
    title="Docker 容器访问"
    description="Docker socket 等同 root 权限；默认关闭，保存后重启生效。"
    :dirty="dirty"
    :saving="saving"
    :error="error"
    save-label="保存 Docker"
    @save="emit('save')"
    @discard="emit('discard')"
  >
    <template #header>
      <StatusTag tone="danger" text="高风险 · 需重启" dot />
    </template>

    <UiAlert v-if="form.docker_allow_all" type="warning" title="Docker 白名单已被绕过">
      任何能登录管理员账号的人都可能操作宿主机上的所有容器。关闭此开关并重启后再恢复白名单。
    </UiAlert>
    <UiAlert v-else type="info" title="权限边界">
      容器管理默认关闭。启用只写入配置，不会立即开放 Docker；重启后仍需通过容器白名单。
    </UiAlert>

    <SettingsRow label="启用容器管理" hint="关闭时 Docker 页面只显示不可用状态。">
      <template #control>
        <UiSwitch v-model="form.docker_enabled" class="setting-switch" />
      </template>
    </SettingsRow>
    <SettingsRow
      label="允许所有容器"
      status="高风险"
      status-tone="danger"
      hint="绕过容器名白名单（docker.allow_all_containers），仅建议专用测试机；开启时必须输入确认。"
    >
      <template #control>
        <UiSwitch
          :model-value="form.docker_allow_all"
          class="setting-switch"
          @change="emit('allow-all', Boolean($event))"
        />
      </template>
    </SettingsRow>
    <SettingsRow
      label="容器白名单"
      hint="每行一个精确名称，或以 * 结尾的前缀（如 web-*）。允许所有容器开启时此项仍会保存。"
      control-id="settings-docker-allow"
    >
      <template #control>
        <UiTextarea
          id="settings-docker-allow"
          v-model="form.docker_allowed_containers"
          :auto-size="{ minRows: 3, maxRows: 8 }"
          placeholder="web-*&#10;db"
        />
      </template>
    </SettingsRow>
  </SettingsSection>
</template>

<style scoped>
.setting-switch {
  align-self: flex-start;
}

.docker-access-section {
  border-color: rgba(var(--danger-6), 0.22);
}

.docker-access-section :deep(.ui-settings-head) {
  background: rgba(var(--danger-6), 0.04);
}
</style>
