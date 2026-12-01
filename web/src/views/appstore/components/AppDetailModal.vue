<script setup lang="ts">
import { computed } from 'vue'
import { StatusTag, UiModal } from '../../../components/ui'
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
        <StatusTag :tone="tone" :text="stateText[app.state] ?? app.state" dot />
      </div>

      <dl class="facts">
        <div>
          <dt>运行方式</dt>
          <dd>{{ runtimeText[app.runtime] ?? app.runtime }}</dd>
        </div>
        <div>
          <dt>索引版本</dt>
          <dd class="mono">{{ app.version }}-{{ app.build }}</dd>
        </div>
        <div>
          <dt>已安装版本</dt>
          <dd class="mono">{{ app.installed_version || '—' }}</dd>
        </div>
        <div>
          <dt>可更新</dt>
          <dd>{{ app.update_available ? '索引中有更新版本' : '已是最新' }}</dd>
        </div>
        <div>
          <dt>监听端口</dt>
          <dd class="mono">{{ app.ports.length ? app.ports.join(' / ') : '—' }}</dd>
        </div>
        <div>
          <dt>应用标识</dt>
          <dd class="mono">{{ app.id }}</dd>
        </div>
        <div v-if="app.image">
          <dt>容器镜像</dt>
          <dd class="mono">{{ app.image }}</dd>
        </div>
        <div v-if="app.container_name">
          <dt>容器名称</dt>
          <dd class="mono">{{ app.container_name }}</dd>
        </div>
        <div v-if="app.container_state">
          <dt>容器状态</dt>
          <dd class="mono">{{ app.container_state }}</dd>
        </div>
        <div v-if="app.container_health">
          <dt>健康检查</dt>
          <dd>{{ app.container_health }}</dd>
        </div>
      </dl>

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
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(220px, 1fr));
  gap: var(--sp-12) var(--sp-16);
  margin: var(--sp-16) 0 0;
}

.facts div {
  min-width: 0;
}

.facts dt {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.facts dd {
  margin: var(--sp-4) 0 0;
  overflow-wrap: anywhere;
  color: var(--color-text-1);
  font-size: var(--fs-body);
}

.mono {
  font-family: var(--font-family-code);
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
