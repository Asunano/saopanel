<script setup lang="ts">
// The security view owns the source-address allowlist. It reads the same
// panel settings endpoint as the settings page so there is still one schema,
// but this surface only edits the two network lists; every other field is
// echoed back unchanged when saving.
import { computed, onMounted, reactive, ref } from 'vue'
import { ApiError } from '../../../api'
import {
  getPanelSettings,
  savePanelSettings,
  type PanelSettingsResponse,
} from '../../../api/settings'
import {
  UiAlert,
  UiButton,
  UiCard,
  UiForm,
  UiFormItem,
  UiSkeleton,
  UiTag,
  UiTextarea,
  toast,
} from '../../../components/ui'

const loading = ref(true)
const saving = ref(false)
const error = ref('')
const response = ref<PanelSettingsResponse | null>(null)
const form = reactive({ allowed_ips: '', trusted_proxies: '' })

const allowedCount = computed(() => splitLines(form.allowed_ips).length)
const proxyCount = computed(() => splitLines(form.trusted_proxies).length)
const currentIP = computed(() => response.value?.current_client_ip ?? '')
const configPath = computed(() => response.value?.config_path ?? '')

function splitLines(value: string): string[] {
  return value
    .split(/\r?\n/)
    .map((item) => item.trim())
    .filter(Boolean)
}

function apply(view: PanelSettingsResponse) {
  response.value = view
  form.allowed_ips = view.allowed_ips.join('\n')
  form.trusted_proxies = view.trusted_proxies.join('\n')
}

function messageOf(e: unknown): string {
  if (e instanceof ApiError && e.status === 403) return '只有管理员可以修改来源白名单'
  if (e instanceof ApiError && e.status === 422) return e.message
  return e instanceof Error ? e.message : '请求失败'
}

async function load() {
  loading.value = true
  try {
    apply(await getPanelSettings())
    error.value = ''
  } catch (e) {
    error.value = messageOf(e)
  } finally {
    loading.value = false
  }
}

async function save() {
  const view = response.value
  if (!view || saving.value) return
  saving.value = true
  error.value = ''
  try {
    const next = await savePanelSettings({
      log_level: view.log_level,
      http_port: view.http_port,
      allowed_ips: splitLines(form.allowed_ips),
      trusted_proxies: splitLines(form.trusted_proxies),
      require_2fa_on_public: view.require_2fa_on_public,
      panel_tls: view.panel_tls,
      docker: view.docker,
    })
    apply(next)
    toast.success('来源白名单已保存，重启面板后生效')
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
  <UiCard :bordered="false" title="IP 白名单与受信代理">
    <template #extra>
      <UiTag :color="currentIP ? 'blue' : 'gray'" size="small">
        当前 IP：{{ currentIP || '未知' }}
      </UiTag>
    </template>

    <UiAlert v-if="error" type="error" title="读取或保存失败">
      {{ error }}
      <template #action>
        <UiButton size="small" @click="load">重新读取</UiButton>
      </template>
    </UiAlert>

    <UiSkeleton v-if="loading && !response" :animation="true" />

    <template v-else-if="response">
      <p class="hint">
        配置来自 <span class="mono">{{ configPath || 'panel.yaml' }}</span>。
        修改后需要重启面板；本页只改两张列表，其他设置保持原值。
      </p>

      <UiAlert v-if="allowedCount === 0" type="warning" title="白名单为空：不限制来源">
        空列表表示接受所有来源，不是默认拒绝。请至少保留运行面板的管理网络，或依赖入口门禁与两步验证。
      </UiAlert>

      <UiForm :model="form" layout="vertical" :disabled="saving" class="whitelist-form">
        <UiFormItem
          label="允许来源 IP / CIDR"
          extra="每行一项，支持 IPv4 和 IPv6。127.0.0.1 与 ::1 始终放行，作为本机救援路径。"
        >
          <UiTextarea
            v-model="form.allowed_ips"
            :auto-size="{ minRows: 5, maxRows: 12 }"
            placeholder="203.0.113.0/24&#10;2001:db8::/32"
          />
          <p class="hint">当前 {{ allowedCount }} 条规则</p>
        </UiFormItem>

        <UiFormItem
          label="受信反向代理"
          extra="只有这里列出的代理才能提供 X-Forwarded-For。留空表示不信任任何代理头。"
        >
          <UiTextarea
            v-model="form.trusted_proxies"
            :auto-size="{ minRows: 3, maxRows: 10 }"
            placeholder="127.0.0.1/32&#10;::1/128"
          />
          <p class="hint">当前 {{ proxyCount }} 条代理</p>
        </UiFormItem>

        <div class="actions">
          <UiButton :disabled="saving" @click="load">放弃修改</UiButton>
          <UiButton type="primary" :loading="saving" @click="save">保存白名单</UiButton>
        </div>
      </UiForm>
    </template>
  </UiCard>
</template>

<style scoped>
.whitelist-form {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
  margin-top: var(--sp-16);
}

.actions {
  display: flex;
  flex-wrap: wrap;
  justify-content: flex-end;
  gap: var(--sp-8);
  padding-top: var(--sp-8);
}

.hint {
  margin: var(--sp-4) 0 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.mono {
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  overflow-wrap: anywhere;
}
</style>
