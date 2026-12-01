<script setup lang="ts">
import { computed } from 'vue'
import { UiButton, UiCard, UiProgress, UiTag } from '../../../components/ui'
import type { AppView } from '../../../api/appstore'

const props = defineProps<{ app: AppView; busy: boolean }>()
const emit = defineEmits<{
  (e: 'install', app: AppView): void
  (e: 'upgrade', app: AppView): void
  (e: 'start', app: AppView): void
  (e: 'stop', app: AppView): void
  (e: 'uninstall', app: AppView): void
  (e: 'cancel', app: AppView): void
}>()

const stateText: Record<string, string> = {
  not_installed: '未安装',
  installing: '安装中',
  running: '运行中',
  stopped: '已停止',
  removing: '卸载中',
}
const runtimeText: Record<string, string> = {
  systemd: '系统服务',
  docker: 'Docker 容器',
  files: '静态文件',
}
const containerText: Record<string, string> = {
  running: '容器运行中',
  restarting: '容器重启中',
  paused: '容器已暂停',
  exited: '容器已停止',
  created: '容器已创建',
  dead: '容器异常',
}

const stateColour = computed(() => {
  if (props.app.state === 'running') return 'green'
  if (props.app.state === 'installing' || props.app.state === 'removing') return 'orange'
  return 'gray'
})

const canUpgrade = computed(
  () =>
    !!props.app.update_available &&
    (props.app.state === 'running' || props.app.state === 'stopped'),
)

const capabilityText: Record<string, string> = {
  'web-server': 'Web 服务器',
  php83_fpm: 'PHP-FPM 8.3',
  mysql: 'MySQL / MariaDB',
  redis: 'Redis',
  phpmyadmin: 'phpMyAdmin',
}

function capabilityLabel(value: string): string {
  return capabilityText[value] ?? value
}

const isService = computed(() => props.app.kind !== 'files')
const dockerApp = computed(() => props.app.runtime === 'docker')
const locked = computed(
  () => props.busy || props.app.state === 'installing' || props.app.state === 'removing',
)
</script>

<template>
  <UiCard :bordered="false" class="app-card">
    <div class="head">
      <div class="identity">
        <h2>{{ app.name }}</h2>
        <p>{{ app.summary || '暂无说明' }}</p>
      </div>
      <div class="tags">
        <UiTag :color="stateColour" size="small">{{ stateText[app.state] ?? app.state }}</UiTag>
        <UiTag size="small" :color="dockerApp ? 'arcoblue' : 'gray'">
          {{ runtimeText[app.runtime] ?? app.runtime }}
        </UiTag>
        <UiTag
          v-if="dockerApp && app.container_state"
          size="small"
          :color="app.container_state === 'running' ? 'green' : 'orange'"
        >
          {{ containerText[app.container_state] ?? app.container_state }}
        </UiTag>
        <UiTag v-if="canUpgrade" color="arcoblue" size="small">可升级</UiTag>
      </div>
    </div>

    <div class="facts">
      <span>索引版本 <strong>{{ app.version }}-{{ app.build }}</strong></span>
      <span v-if="app.installed_version">已安装 <strong>{{ app.installed_version }}</strong></span>
      <span v-if="app.ports.length">端口 {{ app.ports.join(' / ') }}</span>
      <span v-if="app.kind === 'files'">无独立服务</span>
      <span v-if="app.image" class="mono">镜像 {{ app.image }}</span>
      <span v-if="app.container_name" class="mono">容器 {{ app.container_name }}</span>
      <span v-if="app.container_health">健康 {{ app.container_health }}</span>
    </div>

    <div v-if="canUpgrade" class="update">
      <span>
        新版本可用：<strong>{{ app.installed_version }}</strong>
        <span aria-hidden="true">→</span>
        <strong>{{ app.version }}-{{ app.build }}</strong>
      </span>
      <span class="hint">升级复用安装 job；失败会保留或回滚旧版本。</span>
    </div>

    <div v-if="app.capabilities.length || app.requires.length" class="tags">
      <UiTag v-for="cap in app.capabilities" :key="`cap-${cap}`" size="small">
        提供 {{ capabilityLabel(cap) }}
      </UiTag>
      <UiTag v-for="need in app.requires" :key="`need-${need}`" size="small" color="orange">
        需要 {{ capabilityLabel(need) }}
      </UiTag>
    </div>

    <div v-if="app.progress" class="progress">
      <div class="progress-text">
        <span>{{ app.progress.step || '处理中' }}</span>
        <span>{{ app.progress.percent }}%</span>
      </div>
      <UiProgress :percent="app.progress.percent / 100" :show-text="false" size="small" />
    </div>

    <p v-if="app.message" class="message">{{ app.message }}</p>
    <p v-if="app.container_error" class="message error">
      容器状态读取失败：{{ app.container_error }}
    </p>

    <div class="actions">
      <UiButton
        v-if="app.state === 'not_installed'"
        type="primary"
        size="small"
        :disabled="locked"
        @click="emit('install', app)"
      >
        安装
      </UiButton>

      <template v-else-if="app.state === 'installing'">
        <UiButton size="small" status="danger" :disabled="busy" @click="emit('cancel', app)">
          取消安装
        </UiButton>
      </template>

      <template v-else-if="app.state === 'removing'">
        <UiButton size="small" disabled>卸载中</UiButton>
      </template>

      <template v-else>
        <UiButton
          v-if="canUpgrade"
          type="primary"
          size="small"
          :disabled="locked"
          @click="emit('upgrade', app)"
        >
          升级
        </UiButton>
        <template v-if="isService">
          <UiButton
            v-if="app.state === 'stopped'"
            size="small"
            :disabled="locked"
            @click="emit('start', app)"
          >
            启动
          </UiButton>
          <UiButton
            v-if="app.state === 'running'"
            size="small"
            :disabled="locked"
            @click="emit('stop', app)"
          >
            停止
          </UiButton>
        </template>
        <UiButton
          size="small"
          status="danger"
          :disabled="locked"
          @click="emit('uninstall', app)"
        >
          卸载
        </UiButton>
      </template>
    </div>
  </UiCard>
</template>

<style scoped>
.app-card {
  height: 100%;
}

.head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: var(--sp-12);
}

.identity {
  min-width: 0;
}

.identity h2 {
  margin: 0;
  font-size: var(--fs-section);
  font-weight: 600;
}

.identity p {
  margin: var(--sp-4) 0 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  line-height: 1.5;
  overflow-wrap: anywhere;
}

.tags,
.facts,
.progress-text {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-4) var(--sp-8);
}

.tags {
  margin-top: var(--sp-12);
}

.facts {
  margin-top: var(--sp-12);
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.facts strong {
  color: var(--color-text-1);
  font-variant-numeric: tabular-nums;
}

.mono {
  font-family: var(--font-family-code);
  overflow-wrap: anywhere;
}

.error {
  color: rgb(var(--danger-6));
}

.update {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
  margin-top: var(--sp-16);
  padding: var(--sp-8) var(--sp-12);
  border-radius: var(--sp-4);
  background: var(--color-primary-light-1);
  color: var(--color-text-1);
  font-size: var(--fs-hint);
}

.progress {
  margin-top: var(--sp-16);
}

.progress-text {
  justify-content: space-between;
  margin-bottom: var(--sp-4);
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.message {
  margin: var(--sp-8) 0 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  overflow-wrap: anywhere;
}

.actions {
  display: flex;
  flex-wrap: wrap;
  justify-content: flex-end;
  gap: var(--sp-8);
  margin-top: var(--sp-16);
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>
