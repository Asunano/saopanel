<script setup lang="ts">
// P10 T12: the three page-level gates (not admin / module disabled / daemon
// unavailable) live here. The page shell keeps the status read and the access
// dialog, so this component is purely the explanation and the provisioning
// surfaces an operator needs when Docker is not usable yet.
import { describeDockerError, type DockerStatus } from '../../api/docker'
import { localizeApiMessage } from '../../errors'
import { UiAlert, UiButton, UiCard, UiSkeleton, UiTag } from '../../components/ui'

const props = defineProps<{
  status: DockerStatus | null
  error: string
  loading: boolean
  refreshing: boolean
  isAdmin: boolean
}>()
const emit = defineEmits<{ (e: 'retry'): void; (e: 'open-access'): void }>()

const REASON_LABEL: Record<string, string> = {
  node_offline: '节点离线',
  docker_disabled: '未启用',
  docker_unavailable: 'daemon 不可用',
  permission_denied: '权限不足',
  timeout: '请求超时',
}

function reasonMessage(code: string | undefined, message: string | undefined): string {
  if (!message) return 'agent 没有返回可用的 Docker 状态'
  return localizeApiMessage(code || '', message)
}

function reasonTag(code: string | undefined, fallback: string): string {
  const key = code || fallback
  return REASON_LABEL[key] ?? key
}
</script>

<template>
  <UiAlert v-if="!isAdmin" type="warning" title="仅管理员可用">
    Docker 管理会接触宿主机 Docker daemon，只对管理员开放。当前账号不会发起任何
    Docker 请求。
  </UiAlert>

  <template v-else>
    <UiAlert v-if="error" type="error" title="Docker 状态读取失败">
      {{ error }}
      <template #action>
        <UiButton size="small" @click="emit('retry')">重试</UiButton>
      </template>
    </UiAlert>

    <UiSkeleton v-if="loading && !status" :animation="true" />

    <template v-else-if="status">
      <UiCard v-if="!status.enabled" title="Docker 管理默认关闭">
        <UiAlert type="warning" title="需要显式开启">
          模块始终注册，方便说明原因，但关闭时不会发布任何 Docker AI 工具，也不会响应管理请求。
          Docker socket 等价于 root，请只在可信宿主机上开启。
          <div class="tags">
            <UiTag size="small" color="orange">
              {{ reasonTag(status.reason_code, 'docker_disabled') }}
            </UiTag>
          </div>
          <p v-if="status.reason" class="hint">
            {{ reasonMessage(status.reason_code, status.reason) }}
          </p>
        </UiAlert>

        <slot />

        <div class="setup">
          <p class="step-title">1. 打开「访问设置」开启（推荐）</p>
          <p class="hint">
            开启、白名单与“允许所有容器”都在弹窗里保存，无需手改配置；保存后重启面板。
          </p>
          <div class="setup-actions">
            <UiButton type="primary" @click="emit('open-access')">打开访问设置</UiButton>
          </div>
          <p class="step-title">2. 或者直接修改 panel.yaml</p>
          <pre class="code"><code>docker:
  enabled: true
  socket: /var/run/docker.sock
  allowed_containers: ["web-*", "db"]
  allow_all_containers: false</code></pre>
          <p class="step-title">3. 可用环境变量覆盖</p>
          <div class="tags">
            <UiTag size="small">SAOPANEL_DOCKER_ENABLED</UiTag>
            <UiTag size="small">SAOPANEL_DOCKER_SOCKET</UiTag>
            <UiTag size="small">SAOPANEL_DOCKER_ALLOW_ALL</UiTag>
          </div>
          <p class="hint">
            非默认 socket 时，panel.yaml 与 etc/agent/agent.yaml 都要设置，或在两侧设置
            SAOPANEL_DOCKER_SOCKET。enabled 与白名单只在 panel 侧生效；修改后需要重启面板。
          </p>
        </div>
      </UiCard>

      <template v-else-if="!status.available">
        <UiAlert type="error" title="Docker daemon 不可用">
          <p>{{ reasonMessage(status.reason_code, status.reason) }}</p>
          <div class="tags">
            <UiTag size="small" color="red">
              {{ reasonTag(status.reason_code, 'docker_unavailable') }}
            </UiTag>
            <UiTag v-if="status.socket" size="small" color="gray">{{ status.socket }}</UiTag>
          </div>
          <p class="hint">
            在宿主机确认 Docker 服务正在运行且 socket 路径正确；如果使用非默认 socket，
            面板和 agent 两侧都必须配置。
          </p>
          <template #action>
            <UiButton size="small" :loading="refreshing" @click="emit('retry')">重试</UiButton>
          </template>
        </UiAlert>

        <slot />
      </template>
    </template>
  </template>
</template>

<style scoped>
.setup {
  margin-top: var(--sp-16);
}

.setup-actions {
  margin: var(--sp-12) 0 var(--sp-16);
}

.step-title {
  margin: 0 0 var(--sp-8);
  color: var(--color-text-2);
  font-size: var(--fs-body);
  font-weight: 600;
}

.code {
  margin: 0 0 var(--sp-16);
  padding: var(--sp-12);
  overflow-x: auto;
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-large);
  background: var(--color-fill-1);
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
  line-height: 1.6;
}

.tags {
  display: flex;
  flex-wrap: wrap;
  gap: var(--sp-8);
  margin-bottom: var(--sp-12);
}

.hint {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>
