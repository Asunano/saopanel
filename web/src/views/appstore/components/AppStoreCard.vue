<script setup lang="ts">
import { computed, ref } from 'vue'
import {
  StatusTag,
  UiButton,
  UiCard,
  UiProgress,
  UiTag,
  type StatusTone,
} from '../../../components/ui'
import type { AppView } from '../../../api/appstore'

const props = defineProps<{ app: AppView; busy: boolean }>()
const emit = defineEmits<{
  (e: 'install', app: AppView): void
  (e: 'upgrade', app: AppView): void
  (e: 'start', app: AppView): void
  (e: 'stop', app: AppView): void
  (e: 'uninstall', app: AppView): void
  (e: 'cancel', app: AppView): void
  (e: 'details', app: AppView): void
}>()

const stateText: Record<string, string> = {
  not_installed: '未安装',
  installing: '安装中',
  running: '运行中',
  stopped: '已停止',
  removing: '卸载中',
}
const stateToneMap: Record<string, StatusTone> = {
  running: 'success',
  installing: 'warning',
  removing: 'warning',
  not_installed: 'neutral',
  stopped: 'neutral',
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
const capabilityText: Record<string, string> = {
  'web-server': 'Web 服务器',
  php83_fpm: 'PHP-FPM 8.3',
  mysql: 'MySQL / MariaDB',
  redis: 'Redis',
  phpmyadmin: 'phpMyAdmin',
  http_ssl: 'HTTPS',
  http_v2: 'HTTP/2',
  realip: 'Real IP',
  stub_status: '状态页',
  gzip_static: '静态 gzip',
  stream: 'Stream',
  net_bind_service: '绑定低端口',
}

const moreEl = ref<HTMLDetailsElement | null>(null)
const tone = computed(() => stateToneMap[props.app.state] ?? 'neutral')
const installed = computed(() => props.app.state !== 'not_installed')
const canUpgrade = computed(
  () =>
    !!props.app.update_available &&
    (props.app.state === 'running' || props.app.state === 'stopped'),
)
const isService = computed(() => props.app.kind !== 'files' && props.app.runtime !== 'files')
const dockerApp = computed(() => props.app.runtime === 'docker')
const locked = computed(
  () => props.busy || props.app.state === 'installing' || props.app.state === 'removing',
)
const containerTone = computed<StatusTone>(() => {
  if (props.app.container_state === 'running') return 'success'
  if (props.app.container_state === 'dead') return 'danger'
  return 'neutral'
})

function capabilityLabel(value: string): string {
  return capabilityText[value] ?? value
}

function closeMore() {
  if (moreEl.value) moreEl.value.open = false
}

function pick(kind: 'start' | 'stop' | 'uninstall' | 'details') {
  closeMore()
  if (kind === 'start') emit('start', props.app)
  else if (kind === 'stop') emit('stop', props.app)
  else if (kind === 'uninstall') emit('uninstall', props.app)
  else emit('details', props.app)
}
</script>

<template>
  <UiCard :bordered="false" class="app-card">
    <div class="head">
      <div class="identity">
        <h2>{{ app.name }}</h2>
        <p :title="app.summary">{{ app.summary || '暂无说明' }}</p>
      </div>
      <div class="tags">
        <StatusTag :tone="tone" :text="stateText[app.state] ?? app.state" dot />
        <StatusTag v-if="installed" tone="info" text="已安装" />
        <StatusTag v-if="canUpgrade" tone="warning" text="可更新" />
      </div>
    </div>

    <div class="facts">
      <span>{{ runtimeText[app.runtime] ?? app.runtime }}</span>
      <span>索引 <strong>{{ app.version }}-{{ app.build }}</strong></span>
      <span v-if="app.installed_version">已安装 <strong>{{ app.installed_version }}</strong></span>
      <span v-if="app.ports.length">端口 {{ app.ports.join(' / ') }}</span>
      <span v-if="app.kind === 'files'">无独立服务</span>
      <span v-if="app.image" class="mono" :title="app.image">镜像 {{ app.image }}</span>
      <span v-if="app.container_name" class="mono" :title="app.container_name">
        容器 {{ app.container_name }}
      </span>
      <StatusTag
        v-if="dockerApp && app.container_state"
        :tone="containerTone"
        :text="containerText[app.container_state] ?? app.container_state"
      />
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

    <div v-if="app.capabilities.length || app.requires.length" class="capabilities">
      <UiTag v-for="cap in app.capabilities" :key="`cap-${cap}`" size="small">
        {{ capabilityLabel(cap) }}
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
        v-if="canUpgrade"
        type="primary"
        size="small"
        :disabled="locked"
        @click="emit('upgrade', app)"
      >
        升级
      </UiButton>
      <UiButton
        v-else-if="app.state === 'not_installed'"
        type="primary"
        size="small"
        :disabled="locked"
        @click="emit('install', app)"
      >
        安装
      </UiButton>
      <UiButton
        v-else-if="app.state === 'installing'"
        size="small"
        status="danger"
        :disabled="busy"
        @click="emit('cancel', app)"
      >
        取消安装
      </UiButton>
      <UiButton v-else-if="app.state === 'removing'" size="small" disabled>卸载中</UiButton>
      <UiButton
        v-else-if="isService && app.state === 'stopped'"
        size="small"
        :disabled="locked"
        @click="emit('start', app)"
      >
        启动
      </UiButton>
      <UiButton
        v-else-if="isService && app.state === 'running'"
        size="small"
        :disabled="locked"
        @click="emit('stop', app)"
      >
        停止
      </UiButton>

      <details ref="moreEl" class="more">
        <summary class="more-trigger">更多</summary>
        <div class="more-menu" role="menu">
          <button
            v-if="isService && app.state === 'stopped'"
            type="button"
            role="menuitem"
            @click="pick('start')"
          >
            启动
          </button>
          <button
            v-if="isService && app.state === 'running'"
            type="button"
            role="menuitem"
            @click="pick('stop')"
          >
            停止
          </button>
          <button type="button" role="menuitem" @click="pick('details')">详情</button>
          <button
            v-if="installed && app.state !== 'installing' && app.state !== 'removing'"
            type="button"
            class="danger"
            role="menuitem"
            @click="pick('uninstall')"
          >
            卸载
          </button>
        </div>
      </details>
    </div>
  </UiCard>
</template>

<style scoped src="./app-store-card.css"></style>
