<script setup lang="ts">
// Host provisioning card. It is the one part of the Docker page that works
// before Docker exists: it asks the agent what the machine has, offers the
// fixed install plan when the daemon is missing, and reads the plan's progress
// back from the same endpoint.
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import {
  describeDockerError,
  getDockerHost,
  installDocker,
  type DockerHostStatus,
} from '../../../api/docker'
import { StatusTag, UiAlert, UiButton, UiTag, UiTypedConfirm, toast } from '../../../components/ui'

const emit = defineEmits<{ (e: 'changed'): void }>()

const HOST_CONFIRM = '安装 Docker'

const host = ref<DockerHostStatus | null>(null)
const loading = ref(false)
const starting = ref(false)
const error = ref('')
const confirmOpen = ref(false)
let timer: number | null = null

const install = computed(() => host.value?.install ?? null)
const running = computed(() => install.value?.running === true)
const steps = computed(() => install.value?.steps ?? [])
const canInstall = computed(
  () => !!host.value && !!host.value.package_manager && !running.value && !starting.value,
)
const missing = computed(() => host.value !== null && !host.value.installed)
const daemonDown = computed(
  () => host.value !== null && host.value.installed && !host.value.daemon_running,
)

const stepTone = {
  pending: 'neutral',
  running: 'info',
  done: 'success',
  failed: 'danger',
  skipped: 'warning',
} as const

const PLAN_HINT: Record<string, string> = {
  'apt-get': 'apt-get（Debian/Ubuntu）',
  dnf: 'dnf（RHEL/Fedora）',
  yum: 'yum（CentOS）',
  apk: 'apk（Alpine）',
  pacman: 'pacman（Arch）',
  zypper: 'zypper（openSUSE）',
}

function messageOf(e: unknown): string {
  return describeDockerError(e)
}

async function load() {
  if (loading.value) return
  loading.value = true
  try {
    host.value = await getDockerHost()
    error.value = ''
  } catch (e) {
    error.value = messageOf(e)
  } finally {
    loading.value = false
  }
  syncPolling()
  if (host.value?.daemon_running) emit('changed')
}

function syncPolling() {
  if (running.value && timer === null) {
    timer = window.setInterval(() => {
      void load()
    }, 2000)
  }
  if (!running.value && timer !== null) {
    window.clearInterval(timer)
    timer = null
  }
}

async function start() {
  if (!canInstall.value) return
  starting.value = true
  error.value = ''
  try {
    host.value = await installDocker(HOST_CONFIRM)
    confirmOpen.value = false
    toast.success('已开始安装 Docker；安装期间页面会显示每一步')
    syncPolling()
  } catch (e) {
    error.value = messageOf(e)
    toast.error(`安装失败：${error.value}`)
  } finally {
    starting.value = false
  }
}

onMounted(load)
onBeforeUnmount(() => {
  if (timer !== null) window.clearInterval(timer)
})
</script>

<template>
  <section class="host" aria-labelledby="docker-host-title">
    <header class="head">
      <div>
        <h2 id="docker-host-title">Docker 主机</h2>
        <p class="hint">
          面板通过 agent 检查本机 Docker，并在缺少时用发行版包管理器安装。安装命令由 agent 固定，
          页面只能触发，不能改参数。
        </p>
      </div>
      <UiButton size="small" :loading="loading" @click="load">刷新</UiButton>
    </header>

    <UiAlert v-if="error" type="error" title="主机状态读取失败">
      {{ error }}
      <template #action>
        <UiButton size="small" :loading="loading" @click="load">重试</UiButton>
      </template>
    </UiAlert>

    <div v-if="host" class="facts">
      <div class="fact">
        <span class="fact-label">Docker</span>
        <StatusTag
          :tone="host.installed ? 'success' : 'warning'"
          :text="host.installed ? '已安装' : '未安装'"
          dot
        />
      </div>
      <div class="fact">
        <span class="fact-label">守护进程</span>
        <StatusTag
          :tone="host.daemon_running ? 'success' : 'danger'"
          :text="host.daemon_running ? '运行中' : '未响应'"
          dot
        />
      </div>
      <div class="fact">
        <span class="fact-label">版本</span>
        <span class="mono">{{ host.server_version || host.client_version || '—' }}</span>
      </div>
      <div class="fact">
        <span class="fact-label">Compose</span>
        <span class="mono">{{ host.compose_version || '—' }}</span>
      </div>
      <div class="fact">
        <span class="fact-label">socket</span>
        <span class="mono">{{ host.socket || '—' }}</span>
      </div>
      <div class="fact">
        <span class="fact-label">安装方式</span>
        <span class="mono">
          {{ PLAN_HINT[host.package_manager || ''] || host.package_manager || '未识别' }}
          <template v-if="host.init"> · {{ host.init }}</template>
        </span>
      </div>
    </div>

    <UiAlert v-if="missing" type="warning" title="本机还没有安装 Docker">
      面板可以用本机包管理器安装 docker.io 与 compose 插件，然后启用 docker 服务。
      安装需要 root 权限与可用的软件源，通常 1-3 分钟。
      <template #action>
        <UiButton
          type="primary"
          size="small"
          :loading="starting"
          :disabled="!canInstall"
          @click="confirmOpen = true"
        >
          安装 Docker
        </UiButton>
      </template>
    </UiAlert>

    <UiAlert
      v-else-if="daemonDown"
      type="warning"
      title="已安装，但守护进程没有响应"
    >
      socket 存在但连接不上，通常是服务没启动。在宿主机执行
      <code>systemctl enable --now docker</code>（或对应的 init 命令）后刷新。
      <template #action>
        <UiButton size="small" :loading="loading" @click="load">重新检查</UiButton>
      </template>
    </UiAlert>

    <div v-if="steps.length" class="plan" :class="{ failed: install?.failed }">
      <div class="plan-head">
        <strong>安装计划</strong>
        <UiTag v-if="install?.running" size="small" color="arcoblue">进行中</UiTag>
        <UiTag v-else-if="install?.failed" size="small" color="red">失败</UiTag>
        <UiTag v-else size="small" color="green">完成</UiTag>
      </div>
      <ol class="steps">
        <li v-for="(step, index) in steps" :key="`${index}-${step.title}`" class="step">
          <div class="step-head">
            <span class="step-index mono">{{ index + 1 }}</span>
            <span class="step-title">{{ step.title }}</span>
            <UiTag size="small" :color="step.state === 'failed' ? 'red' : 'gray'">
              {{ step.state }}
            </UiTag>
          </div>
          <pre v-if="step.output" class="output"><code>{{ step.output }}</code></pre>
        </li>
      </ol>
      <p v-if="install?.error" class="hint error">{{ install.error }}</p>
    </div>

    <p v-if="missing && !host?.package_manager" class="hint">
      没有识别到 apt-get/dnf/yum/apk/pacman/zypper，无法自动安装。请手工安装 Docker 后刷新。
    </p>
  </section>

  <UiTypedConfirm
    v-model:visible="confirmOpen"
    title="安装 Docker"
    :expected="HOST_CONFIRM"
    description="面板会以 root 身份运行包管理器安装 docker.io、compose 插件，并启用 docker 服务。完成后 Docker socket 等同于 root 权限，请确认只在这台机器上这样操作。"
    confirm-label="开始安装"
    :busy="starting"
    @confirm="start"
  />
</template>

<style scoped>
.host {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-12);
  padding: var(--sp-16);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-large);
  background: var(--color-bg-2);
}

.head {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-start;
  justify-content: space-between;
  gap: var(--sp-8);
}

.head h2 {
  margin: 0;
  font-size: var(--fs-section);
  font-weight: 600;
}

.facts {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(180px, 1fr));
  gap: var(--sp-8);
}

.fact {
  display: flex;
  min-width: 0;
  align-items: center;
  gap: var(--sp-8);
  padding: var(--sp-8) var(--sp-12);
  border: 1px solid var(--color-border-1);
  border-radius: var(--border-radius-medium);
  background: var(--color-bg-1);
}

.fact-label {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.mono {
  overflow: hidden;
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
  text-overflow: ellipsis;
  white-space: nowrap;
}

.plan {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
  padding: var(--sp-12);
  border: 1px solid var(--color-border-1);
  border-radius: var(--border-radius-medium);
  background: var(--color-fill-1);
}

.plan.failed {
  border-color: rgb(var(--danger-6));
}

.plan-head,
.step-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.steps {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
  margin: 0;
  padding: 0;
  list-style: none;
}

.step-index {
  display: inline-flex;
  width: var(--size-20);
  height: var(--size-20);
  align-items: center;
  justify-content: center;
  border-radius: var(--border-radius-round);
  background: var(--color-fill-3);
  color: var(--color-text-2);
}

.step-title {
  flex: 1 1 auto;
  font-size: var(--fs-body);
}

.output {
  margin: 0;
  padding: var(--sp-8);
  max-height: var(--size-160);
  overflow: auto;
  border-radius: var(--border-radius-small);
  background: var(--color-bg-1);
  color: var(--color-text-2);
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}

.hint {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.error {
  color: rgb(var(--danger-6));
}

@media (max-width: 720px) {
  .host {
    padding: var(--sp-12);
  }
}
</style>
