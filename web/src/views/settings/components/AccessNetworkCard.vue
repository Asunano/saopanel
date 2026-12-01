<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { ApiError } from '../../../api'
import {
  getPanelSettings,
  savePanelSettings,
  type PanelSettingsResponse,
  type PanelSettingsUpdate,
} from '../../../api/settings'
import {
  UiAlert,
  UiButton,
  UiCard,
  UiForm,
  UiFormItem,
  UiInput,
  UiSelect,
  UiSkeleton,
  UiSwitch,
  UiTag,
  UiTextarea,
  toast,
} from '../../../components/ui'

const logLevelOptions = [
  { label: 'debug', value: 'debug' },
  { label: 'info（默认）', value: 'info' },
  { label: 'warn', value: 'warn' },
  { label: 'error', value: 'error' },
]

const form = reactive({
  log_level: 'info',
  http_port: '8080',
  allowed_ips: '',
  trusted_proxies: '',
  require_2fa_on_public: true,
  tls_enabled: false,
  tls_listen: ':8443',
  tls_self_signed: true,
  tls_cert_file: '',
  tls_key_file: '',
  docker_enabled: false,
  docker_allowed_containers: '',
  docker_allow_all: false,
})

const loading = ref(true)
const saving = ref(false)
const error = ref('')
const saved = ref(false)
const currentIP = ref('')
const configPath = ref('')
const allowedEmpty = computed(() => splitLines(form.allowed_ips).length === 0)

function splitLines(value: string): string[] {
  return value
    .split(/\r?\n/)
    .map((item) => item.trim())
    .filter(Boolean)
}

function apply(view: PanelSettingsResponse) {
  form.log_level = view.log_level || 'info'
  form.http_port = String(view.http_port || 8080)
  form.allowed_ips = view.allowed_ips.join('\n')
  form.trusted_proxies = view.trusted_proxies.join('\n')
  form.require_2fa_on_public = view.require_2fa_on_public
  form.tls_enabled = view.panel_tls.enabled
  form.tls_listen = view.panel_tls.listen
  form.tls_self_signed = view.panel_tls.self_signed
  form.tls_cert_file = view.panel_tls.cert_file
  form.tls_key_file = view.panel_tls.key_file
  form.docker_enabled = view.docker.enabled
  form.docker_allowed_containers = view.docker.allowed_containers.join('\n')
  form.docker_allow_all = view.docker.allow_all_containers
  currentIP.value = view.current_client_ip
  configPath.value = view.config_path
}

function messageOf(e: unknown): string {
  if (e instanceof ApiError && e.status === 403) return '只有管理员可以修改面板配置'
  if (e instanceof ApiError && e.status === 422) return e.message
  return e instanceof Error ? e.message : '请求失败'
}

async function load() {
  loading.value = true
  saved.value = false
  try {
    apply(await getPanelSettings())
    error.value = ''
  } catch (e) {
    error.value = messageOf(e)
  } finally {
    loading.value = false
  }
}

function payload(): PanelSettingsUpdate {
  return {
    log_level: form.log_level,
    http_port: Number.parseInt(form.http_port, 10) || 0,
    allowed_ips: splitLines(form.allowed_ips),
    trusted_proxies: splitLines(form.trusted_proxies),
    require_2fa_on_public: form.require_2fa_on_public,
    panel_tls: {
      enabled: form.tls_enabled,
      listen: form.tls_listen.trim(),
      self_signed: form.tls_self_signed,
      cert_file: form.tls_cert_file.trim(),
      key_file: form.tls_key_file.trim(),
    },
    docker: {
      enabled: form.docker_enabled,
      allowed_containers: splitLines(form.docker_allowed_containers),
      allow_all_containers: form.docker_allow_all,
    },
  }
}

async function save() {
  if (saving.value) return
  saving.value = true
  error.value = ''
  try {
    const res = await savePanelSettings(payload())
    apply(res)
    saved.value = true
    toast.success('配置已保存，重启面板后生效')
  } catch (e) {
    error.value = messageOf(e)
    toast.error(error.value)
  } finally {
    saving.value = false
  }
}

onMounted(load)
</script>

<template>
  <UiCard :bordered="false" title="访问与网络">
    <template #extra>
      <UiTag class="ip-tag" :color="currentIP ? 'blue' : 'gray'" size="small">
        当前 IP：{{ currentIP || '未知' }}
      </UiTag>
    </template>

    <UiAlert v-if="error" type="error" title="读取或保存失败">
      {{ error }}
      <template #action>
        <UiButton size="small" @click="load">重新读取</UiButton>
      </template>
    </UiAlert>

    <UiSkeleton v-else-if="loading" :animation="true" />

    <template v-else>
      <p class="hint">
        这里编辑 <code>panel.yaml</code> 的非敏感字段。配置文件：
        <span class="mono">{{ configPath || '未配置' }}</span>
        。环境变量（<code>SAOPANEL_*</code>）仍可能覆盖这里显示的值。
      </p>

      <UiAlert
        v-if="allowedEmpty"
        type="warning"
        title="允许来源为空：不限制访问"
      >
        空列表不是“拒绝所有”。面板会接受所有来源；请配合入口门禁、密码和两步验证。
        回环地址始终允许，作为误配置时的本机救援路径。
      </UiAlert>

      <UiAlert v-if="saved" type="warning" title="已保存，重启面板后生效">
        本次保存不会自动重启，也不会立即锁死当前会话。请确认新地址可访问后再重启
        <code>saopanel</code> 服务。
      </UiAlert>

      <UiForm :model="form" layout="vertical" :disabled="saving" class="settings-form">
        <UiFormItem
          label="允许的来源 IP / CIDR"
          extra="每行一项，支持 IPv4 和 IPv6。为空表示不限制；127.0.0.1 与 ::1 永远放行。"
        >
          <UiTextarea
            v-model="form.allowed_ips"
            :auto-size="{ minRows: 4, maxRows: 10 }"
            placeholder="203.0.113.0/24&#10;2001:db8::/32"
          />
        </UiFormItem>

        <UiFormItem
          label="受信反向代理"
          extra="只有这里列出的代理才能提供 X-Forwarded-For。留空表示不信任任何代理头；默认仅回环。"
        >
          <UiTextarea
            v-model="form.trusted_proxies"
            :auto-size="{ minRows: 3, maxRows: 8 }"
            placeholder="127.0.0.1/32&#10;::1/128"
          />
        </UiFormItem>

        <div class="grid">
          <UiFormItem label="日志级别" extra="重启后改变新日志的详细程度。">
            <UiSelect v-model="form.log_level" :options="logLevelOptions" />
          </UiFormItem>
          <UiFormItem
            label="HTTP 端口"
            extra="1–65535；若 panel.yaml 同时设置了 listen，listen 优先。修改后需要重启。"
          >
            <UiInput v-model="form.http_port" type="number" inputmode="numeric" />
          </UiFormItem>
        </div>

        <UiFormItem
          label="公网强制两步验证"
          extra="监听非回环地址时，管理员不启用 TOTP 将只能访问两步验证设置。"
        >
          <UiSwitch v-model="form.require_2fa_on_public" />
        </UiFormItem>

        <div class="subsection">
          <h3 class="subtitle">面板 HTTPS</h3>
          <p class="hint">HTTP 入口始终保留；HTTPS 只增加一个监听，证书只保存路径，不上传私钥。</p>
          <div class="grid">
            <UiFormItem label="启用 HTTPS">
              <UiSwitch v-model="form.tls_enabled" />
            </UiFormItem>
            <UiFormItem label="监听地址" extra="例如 :8443 或 127.0.0.1:8443。">
              <UiInput v-model="form.tls_listen" />
            </UiFormItem>
          </div>
          <UiFormItem
            label="无证书时使用自签名"
            extra="生产环境建议提供受信任证书；自签名会触发浏览器警告。"
          >
            <UiSwitch v-model="form.tls_self_signed" />
          </UiFormItem>
          <div class="grid">
            <UiFormItem label="证书文件路径" extra="只保存路径，不上传文件。">
              <UiInput v-model="form.tls_cert_file" placeholder="/etc/ssl/panel.crt" />
            </UiFormItem>
            <UiFormItem label="私钥文件路径" extra="只保存路径，API 不返回私钥内容。">
              <UiInput v-model="form.tls_key_file" placeholder="/etc/ssl/panel.key" />
            </UiFormItem>
          </div>
        </div>

        <div class="subsection">
          <h3 class="subtitle">Docker</h3>
          <p class="hint">Docker socket 等同于 root 权限；默认关闭，开启后仍需容器白名单。</p>
          <div class="grid">
            <UiFormItem label="启用容器管理">
              <UiSwitch v-model="form.docker_enabled" />
            </UiFormItem>
            <UiFormItem label="允许所有容器" extra="高风险：绕过容器名白名单，仅建议专用测试机。">
              <UiSwitch v-model="form.docker_allow_all" />
            </UiFormItem>
          </div>
          <UiFormItem
            label="容器白名单"
            extra="每行一个精确名称，或以 * 结尾的前缀（如 web-*）。允许所有容器开启时此项仍会保存。"
          >
            <UiTextarea
              v-model="form.docker_allowed_containers"
              :auto-size="{ minRows: 3, maxRows: 8 }"
              placeholder="web-*&#10;db"
            />
          </UiFormItem>
          <UiAlert v-if="form.docker_allow_all" type="warning" title="Docker 白名单已被绕过">
            任何能登录管理员账号的人都可能操作宿主机上的所有容器。关闭此开关并重启后再恢复白名单。
          </UiAlert>
        </div>

        <div class="actions">
          <UiButton :disabled="saving" @click="load">放弃修改</UiButton>
          <UiButton type="primary" :loading="saving" @click="save">
            保存配置（需重启）
          </UiButton>
        </div>
      </UiForm>
    </template>
  </UiCard>
</template>

<style scoped>
.hint {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.settings-form {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
  margin-top: var(--sp-16);
}

.grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(280px, 100%), 1fr));
  gap: var(--sp-16);
}

.subsection {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
  margin-top: var(--sp-8);
  padding-top: var(--sp-16);
  border-top: 1px solid var(--color-border-2);
}

.subtitle {
  margin: 0;
  font-size: var(--fs-section);
  font-weight: 600;
}

.mono {
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  overflow-wrap: anywhere;
}

.ip-tag {
  max-width: 100%;
  overflow-wrap: anywhere;
  white-space: normal;
}

.actions {
  display: flex;
  flex-wrap: wrap;
  justify-content: flex-end;
  gap: var(--sp-8);
  padding-top: var(--sp-8);
}
</style>
