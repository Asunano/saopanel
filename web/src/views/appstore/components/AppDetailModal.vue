<script setup lang="ts">
import { computed } from 'vue'
import { UiDescriptions, UiModal, UiTag, statusColor } from '../../../components/ui'
import type { AppView } from '../../../api/appstore'
import type { StatusTone } from '../../../components/ui'

const props = defineProps<{ app: AppView | null }>()
const visible = defineModel<boolean>('visible', { required: true })

const stateText: Record<string, string> = {
  not_installed: '未安装',
  installing: '安装中',
  running: '运行中',
  stopped: '已停止',
  removing: '卸载中',
}
const stateTone: Record<string, StatusTone> = {
  running: 'success',
  installing: 'warning',
  removing: 'warning',
}
const runtimeText: Record<string, string> = {
  systemd: '系统服务',
  docker: 'Docker 容器',
  files: '静态文件',
}
const capabilityText: Record<string, string> = {
  'web-server': 'Web 服务器',
  php83_fpm: 'PHP-FPM 8.3',
  mysql: 'MySQL / MariaDB',
  redis: 'Redis',
  phpmyadmin: 'phpMyAdmin',
}

const tone = computed(() => stateTone[props.app?.state ?? ''] ?? 'neutral')
const installed = computed(() => !!props.app && props.app.state !== 'not_installed')

// Facts are a description table, not a page-specific grid: Arco's Descriptions
// owns the label/value rhythm, the responsive column count and the borders.
const facts = computed(() => {
  const app = props.app
  if (!app) return []
  return [
    { label: '运行方式', value: runtimeText[app.runtime] ?? app.runtime },
    { label: '索引版本', value: `${app.version}-${app.build}` },
    { label: '已安装版本', value: app.installed_version || '—' },
    { label: '可更新', value: app.update_available ? '索引中有更新版本' : '已是最新' },
    { label: '监听端口', value: app.ports.length ? app.ports.join(' / ') : '—' },
    { label: '应用标识', value: app.id },
    ...(app.image ? [{ label: '容器镜像', value: app.image }] : []),
    ...(app.container_name ? [{ label: '容器名称', value: app.container_name }] : []),
    ...(app.container_state ? [{ label: '容器状态', value: app.container_state }] : []),
    ...(app.container_health ? [{ label: '健康检查', value: app.container_health }] : []),
  ]
})
</script>

<template>
  <UiModal
    v-model:visible="visible"
    :title="app ? `应用详情 · ${app.name}` : '应用详情'"
    :footer="false"
    :width="640"
  >
    <template v-if="app">
      <div class="summary">
        <p>{{ app.summary || '暂无说明' }}</p>
        <UiTag size="small" :color="statusColor(tone)">
          {{ stateText[app.state] ?? app.state }}
        </UiTag>
      </div>

      <UiDescriptions
        :data="facts"
        :column="{ xs: 1, sm: 2, md: 2, lg: 2, xl: 2, xxl: 2 }"
        class="facts"
      />

      <section v-if="installed && app.installed_version" class="section">
        <h3>版本关系</h3>
        <p class="hint">
          已安装 <span class="mono">{{ app.installed_version }}</span>；索引为
          <span class="mono">{{ app.version }}-{{ app.build }}</span>。
          {{ app.update_available ? '可在卡片上直接升级。' : '当前不需要升级。' }}
        </p>
      </section>

      <section v-if="app.capabilities.length" class="section">
        <h3>提供能力</h3>
        <ul>
          <li v-for="cap in app.capabilities" :key="cap">{{ capabilityText[cap] ?? cap }}</li>
        </ul>
      </section>

      <section v-if="app.requires.length" class="section">
        <h3>安装前依赖</h3>
        <ul>
          <li v-for="need in app.requires" :key="need">{{ capabilityText[need] ?? need }}</li>
        </ul>
      </section>

      <section v-if="app.progress" class="section">
        <h3>当前进度</h3>
        <p class="hint">{{ app.progress.step || app.progress.op }} · {{ app.progress.percent }}%</p>
      </section>

      <section v-if="app.message || app.container_error" class="section">
        <h3>状态信息</h3>
        <p v-if="app.message" class="hint">{{ app.message }}</p>
        <p v-if="app.container_error" class="error">{{ app.container_error }}</p>
      </section>
    </template>
  </UiModal>
</template>

<style scoped>
.summary {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-start;
  justify-content: space-between;
  gap: var(--sp-8) var(--sp-16);
}

.summary p {
  max-width: 68ch;
  margin: 0;
  color: var(--color-text-2);
  line-height: 1.6;
}

.facts {
  margin-top: var(--sp-16);
}

.section {
  margin-top: var(--sp-16);
  padding-top: var(--sp-12);
  border-top: 1px solid var(--color-border-2);
}

.section h3 {
  margin: 0 0 var(--sp-8);
  font-size: var(--fs-body);
}

.section ul {
  display: flex;
  flex-wrap: wrap;
  gap: var(--sp-4) var(--sp-16);
  margin: 0;
  padding-left: var(--sp-16);
  color: var(--color-text-2);
}

.hint {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  line-height: 1.6;
}

.error {
  margin: var(--sp-4) 0 0;
  color: rgb(var(--danger-6));
  font-size: var(--fs-hint);
}

@media (max-width: 720px) {
  .summary {
    flex-direction: column;
  }
}
</style>
