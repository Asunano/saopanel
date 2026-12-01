<script setup lang="ts">
import {
  SettingsRow,
  SettingsSection,
  UiAlert,
  UiButton,
  UiInput,
  UiSelect,
  UiSkeleton,
  UiSwitch,
  UiTextarea,
  UiTypedConfirm,
} from '../../../components/ui'
import { logLevelOptions, useAccessNetwork } from './useAccessNetwork'

const {
  form, loading, loadError, currentIP, configPath, saving, errors, dirty,
  allowAllConfirm, allowedEmpty, anySaved, load, discard, onAllowAll, confirmAllowAll, save,
} = useAccessNetwork()</script>

<template>
  <div class="access-stack">
    <UiAlert v-if="loadError" type="error" title="读取或保存失败">
      {{ loadError }}
      <template #action><UiButton size="small" @click="load">重新读取</UiButton></template>
    </UiAlert>

    <UiSkeleton v-else-if="loading" :animation="true" />

    <template v-else>
      <UiAlert v-if="anySaved" type="warning" title="已保存，重启面板后生效">
        本次保存不会自动重启，也不会立即锁死当前会话。请确认新地址可访问后再重启
        <code>saopanel</code> 服务。
      </UiAlert>

      <SettingsSection
        title="访问来源"
        description="这里编辑 panel.yaml 的非敏感字段。环境变量（SAOPANEL_*）仍可能覆盖这里的值。"
        :dirty="dirty.access"
        :saving="saving.access"
        :error="errors.access"
        save-label="保存访问设置"
        @save="save('access')"
        @discard="discard('access')"
      >
        <template #state>
          配置文件：{{ configPath || '未配置' }} · 当前 IP：{{ currentIP || '未知' }}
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
        <SettingsRow label="日志级别" hint="重启后改变新日志的详细程度。" control-id="settings-log-level">
          <template #control>
            <UiSelect id="settings-log-level" v-model="form.log_level" :options="logLevelOptions" />
          </template>
        </SettingsRow>
        <SettingsRow
          label="HTTP 端口"
          hint="1–65535；若 panel.yaml 同时设置了 listen，listen 优先。修改后需要重启。"
          control-id="settings-http-port"
        >
          <template #control>
            <UiInput id="settings-http-port" v-model="form.http_port" type="number" inputmode="numeric" />
          </template>
        </SettingsRow>
        <SettingsRow
          label="公网强制两步验证"
          hint="监听非回环地址时，管理员不启用 TOTP 将只能访问两步验证设置。"
        >
          <template #control><UiSwitch v-model="form.require_2fa_on_public" class="setting-switch" /></template>
        </SettingsRow>
      </SettingsSection>

      <SettingsSection
        title="面板 HTTPS"
        description="HTTP 入口始终保留；HTTPS 只增加一个监听，证书只保存路径，不上传私钥。"
        :dirty="dirty.tls"
        :saving="saving.tls"
        :error="errors.tls"
        save-label="保存 HTTPS"
        @save="save('tls')"
        @discard="discard('tls')"
      >
        <SettingsRow label="启用 HTTPS">
          <template #control><UiSwitch v-model="form.tls_enabled" class="setting-switch" /></template>
        </SettingsRow>
        <SettingsRow label="监听地址" hint="例如 :8443 或 127.0.0.1:8443。" control-id="settings-tls-listen">
          <template #control><UiInput id="settings-tls-listen" v-model="form.tls_listen" /></template>
        </SettingsRow>
        <SettingsRow
          label="无证书时使用自签名"
          hint="生产环境建议提供受信任证书；自签名会触发浏览器警告。"
        >
          <template #control><UiSwitch v-model="form.tls_self_signed" class="setting-switch" /></template>
        </SettingsRow>
        <SettingsRow label="证书文件路径" hint="只保存路径，不上传文件。" control-id="settings-tls-cert">
          <template #control>
            <UiInput id="settings-tls-cert" v-model="form.tls_cert_file" placeholder="/etc/ssl/panel.crt" />
          </template>
        </SettingsRow>
        <SettingsRow label="私钥文件路径" hint="只保存路径，API 不返回私钥内容。" control-id="settings-tls-key">
          <template #control>
            <UiInput id="settings-tls-key" v-model="form.tls_key_file" placeholder="/etc/ssl/panel.key" />
          </template>
        </SettingsRow>
      </SettingsSection>

      <div class="danger-zone">
        <SettingsSection
          title="Docker（高风险）"
          description="Docker socket 等同于 root 权限；默认关闭，开启后仍需容器白名单。"
          :dirty="dirty.docker"
          :saving="saving.docker"
          :error="errors.docker"
          save-label="保存 Docker"
          @save="save('docker')"
          @discard="discard('docker')"
        >
          <UiAlert v-if="form.docker_allow_all" type="warning" title="Docker 白名单已被绕过">
            任何能登录管理员账号的人都可能操作宿主机上的所有容器。关闭此开关并重启后再恢复白名单。
          </UiAlert>
          <SettingsRow label="启用容器管理" hint="关闭时 Docker 页面只显示不可用状态。">
            <template #control><UiSwitch v-model="form.docker_enabled" class="setting-switch" /></template>
          </SettingsRow>
          <SettingsRow
            label="允许所有容器"
            status="高风险"
            status-tone="danger"
            hint="绕过容器名白名单（docker.allow_all_containers），仅建议专用测试机；开启时必须输入确认。"
          >
            <template #control>
              <UiSwitch :model-value="form.docker_allow_all" class="setting-switch" @change="onAllowAll" />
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
      </div>
    </template>

    <UiTypedConfirm
      v-model:visible="allowAllConfirm"
      title="允许所有 Docker 容器"
      expected="允许所有容器"
      description="开启后容器白名单会被绕过，任何管理员都能操作宿主机上的所有容器。确认仍要开启？"
      confirm-label="确认开启"
      danger
      @confirm="confirmAllowAll"
    />
  </div>
</template>

<style scoped src="./AccessNetworkCard.css"></style>
