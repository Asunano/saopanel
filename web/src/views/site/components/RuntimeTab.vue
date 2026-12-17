<script setup lang="ts">
// Runtime facts for one site. The app catalogue is read once and refreshed on
// demand; a failed read is its own state with a retry, never "PHP-FPM not
// running" or "manifest missing", which are claims only the loaded list can
// support.
import { computed, onMounted, ref, watch } from 'vue'
import { UiAlert, UiButton, UiDescriptions, UiTag } from '../../../components/ui'
import { listApps, type AppView } from '../../../api/appstore'
import type { Site } from '../../../api/site'

const props = defineProps<{ site: Site }>()

const apps = ref<AppView[]>([])
const loading = ref(true)
const error = ref('')

const phpApp = computed(() => apps.value.find((app) => app.id === 'php-fpm'))
const socket = computed(() => {
  if (props.site.runtime !== 'php' || !props.site.php_version) return '—'
  return `/run/saopanel/php/php-fpm${props.site.php_version.replace(/\./g, '')}.sock`
})
const stateText: Record<string, string> = {
  not_installed: '未安装',
  installing: '安装中',
  running: '运行中',
  stopped: '已停止',
  removing: '卸载中',
}
const phpState = computed(() => {
  if (loading.value) return '正在检查…'
  if (error.value) return '读取失败'
  if (!phpApp.value) return '清单中未找到'
  return stateText[phpApp.value.state] ?? phpApp.value.state
})
const warningText = computed(() => {
  const app = phpApp.value
  if (!app) return ''
  switch (app.state) {
    case 'not_installed':
      return 'PHP-FPM 未安装。站点配置仍然有效，但请求会返回 502；在应用商店安装并启动 php-fpm 后恢复。'
    case 'stopped':
      return 'PHP-FPM 已停止。站点配置仍然有效，但请求会返回 502；在应用商店启动 php-fpm 后恢复。'
    case 'installing':
      return 'PHP-FPM 正在安装；完成并启动前，PHP 站点请求会返回 502。'
    case 'removing':
      return 'PHP-FPM 正在卸载；完成后 PHP 站点请求会返回 502。'
    default:
      return `PHP-FPM 当前状态为 ${stateText[app.state] ?? app.state}，请求可能返回 502；请稍后刷新。`
  }
})
const facts = computed(() => [
  { label: '站点运行时', value: runtimeLabel(props.site.runtime) },
  { label: 'PHP 版本', value: props.site.php_version || '—' },
  { label: 'FastCGI socket', value: socket.value },
  { label: 'PHP-FPM 应用', value: phpState.value },
  {
    label: '已安装版本',
    value: loading.value
      ? '正在检查…'
      : error.value
        ? '读取失败'
        : phpApp.value?.installed_version || '—',
  },
])

function runtimeLabel(value: Site['runtime']): string {
  return { static: '静态', php: 'PHP-FPM', proxy: '反向代理' }[value]
}

async function load() {
  loading.value = true
  error.value = ''
  try {
    apps.value = await listApps()
  } catch (e) {
    apps.value = []
    error.value = e instanceof Error ? e.message : '读取运行时状态失败'
  } finally {
    loading.value = false
  }
}

onMounted(load)
watch(() => props.site.id, load)
</script>

<template>
  <div class="runtime">
    <UiAlert v-if="loading" type="info" role="status">正在检查运行时状态…</UiAlert>
    <UiAlert v-else-if="error" type="error" title="读取运行时状态失败" role="alert">
      {{ error }}
      <template #action>
        <UiButton size="small" :loading="loading" @click="load">重试</UiButton>
      </template>
    </UiAlert>
    <UiAlert v-else-if="site.runtime === 'php' && !phpApp" type="warning">
      未找到 php-fpm 清单；请检查应用商店的 manifest 目录。
    </UiAlert>
    <UiAlert v-else-if="site.runtime === 'php' && phpApp?.state !== 'running'" type="warning">
      {{ warningText }}
    </UiAlert>
    <UiDescriptions :data="facts" :column="1" />
    <div class="row">
      <UiButton size="small" :loading="loading" @click="load">刷新运行时状态</UiButton>
      <UiTag
        v-if="phpApp && !loading && !error"
        :color="phpApp.state === 'running' ? 'green' : 'gray'"
        size="small"
      >
        {{ phpApp.name }} {{ phpApp.installed_version || phpApp.version }}
      </UiTag>
      <span v-if="site.runtime === 'php'" class="hint">
        PHP 站点使用共享的 PHP {{ site.php_version || '—' }} FPM pool；socket 由 php-fpm 应用创建，面板不写 pool 文件。
      </span>
      <span v-else class="hint">站点运行时由 nginx 直接处理；需要 PHP 或反向代理时在编辑向导中切换。</span>
    </div>
  </div>
</template>

<style scoped>
.runtime {
  display: flex;
  flex-direction: column;
  gap: var(--sp-12);
}

.row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.hint {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>
