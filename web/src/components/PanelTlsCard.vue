<script setup lang="ts">
import { computed } from 'vue'
import type { Health } from '../api'
import {
  UiAlert,
  UiCard,
  UiCollapse,
  UiCollapseItem,
  UiDescriptions,
  UiTag,
} from './ui'

const props = withDefaults(
  defineProps<{
    health: Health | null
    loading?: boolean
  }>(),
  { loading: false },
)

const tls = computed(() => props.health?.panel_tls)

const stateText = computed(() => {
  if (!tls.value) return props.loading ? '读取中' : '未知'
  if (tls.value.running) return '已启用'
  return tls.value.enabled ? '启动失败' : '未启用'
})

const stateColour = computed(() => {
  if (!tls.value) return 'gray'
  if (tls.value.running) return 'green'
  return tls.value.enabled ? 'red' : 'gray'
})

const certSource = computed(() => {
  if (!tls.value?.cert_source) return '—'
  if (tls.value.cert_source === 'external') return '外部证书'
  if (tls.value.cert_source === 'self-signed') return '自签名证书'
  return tls.value.cert_source
})

const facts = computed(() => [
  { label: '监听地址', value: tls.value?.listen || '—' },
  { label: '证书来源', value: certSource.value },
  { label: '证书文件', value: tls.value?.cert_file || '—' },
  { label: '生效方式', value: '编辑 panel.yaml 后重启面板，不支持热切换' },
])

const example = `panel_tls:
  enabled: true
  listen: ":8443"
  cert_file: /opt/saopanel/state/certs/panel.crt
  key_file: /opt/saopanel/state/certs/panel.key
  self_signed: false`
</script>

<template>
  <UiCard :bordered="false" title="面板 HTTPS">
    <div class="head">
      <UiTag :color="stateColour" size="small">{{ stateText }}</UiTag>
      <span class="hint">
        HTTPS 是独立的第二个监听；HTTP 入口始终保留，证书或端口失败不会锁死面板。
      </span>
    </div>

    <UiAlert v-if="tls?.error" type="error" title="HTTPS 未启动，HTTP 仍可用">
      {{ tls.error }}。修正配置或端口后重启面板；健康页与日志会保留失败原因。
    </UiAlert>
    <UiAlert v-else-if="tls?.enabled && tls.self_signed" type="warning" title="自签名证书">
      {{ tls.warning || '浏览器会提示证书不受信任。' }}
      生产环境请配置受信任证书，或让反向代理终止 TLS。
    </UiAlert>
    <UiAlert v-else-if="health && tls && !tls.enabled" type="info" title="HTTPS 未启用">
      当前只提供 HTTP。设置 <code>panel_tls.enabled: true</code> 后重启即可增加 HTTPS 监听。
    </UiAlert>
    <UiAlert v-else-if="!health && !loading" type="warning" title="HTTPS 状态不可用">
      面板健康信息读取失败，无法确认 HTTPS 监听状态。
    </UiAlert>

    <UiDescriptions
      :data="facts"
      :column="{ xs: 1, sm: 1, md: 2, lg: 2, xl: 2, xxl: 2 }"
    />

    <p class="hint">
      证书和私钥只从服务器本地文件读取，面板不提供浏览器上传入口。私钥不会通过 API 返回，
      Linux 下私钥文件不应对其他用户可读。
    </p>
    <!-- The example is a disclosure. Arco's collapse replaces the native details element: UiCollapseItem
         gives its header the Enter/Space a native summary answered and ties the header to its region. -->
    <UiCollapse class="config" :bordered="false">
      <UiCollapseItem value="example" header="外部证书配置示例">
        <pre>{{ example }}</pre>
      </UiCollapseItem>
    </UiCollapse>
  </UiCard>
</template>

<style scoped>
.head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
  margin-bottom: var(--sp-12);
}


/* Layout only: the disclosure's surface and type are Arco's. */
.config {
  margin-top: var(--sp-12);
}

.config pre {
  overflow: auto;
  margin: var(--sp-8) 0 0;
  padding: var(--sp-12);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-medium);
  background: var(--color-fill-1);
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
  white-space: pre-wrap;
}
</style>
