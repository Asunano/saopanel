<script setup lang="ts">
// Docker settings tab (P9-3). It owns the one host read every row shares, so
// saving a mirror and uninstalling the engine both refresh the same snapshot.
//
// The page is one card of five label/value/action rows. The mirror form and the
// uninstall gate live in dialogs the rows open, so nothing here expands into a
// second form and the card stays one screen tall.
import { computed, onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  describeDockerError,
  getDockerHost,
  type DockerHostStatus,
  type DockerMirrorConfig,
} from '../../../api/docker'
import {
  SettingsRow,
  UiAlert,
  UiButton,
  UiCard,
  UiTag,
  statusColor,
  toast,
} from '../../../components/ui'
import DockerDaemonServiceCard from './DockerDaemonServiceCard.vue'
import DockerMirrorSettings from './DockerMirrorSettings.vue'
import DockerUninstallCard from './DockerUninstallCard.vue'

const emit = defineEmits<{
  (e: 'changed'): void
  (e: 'mirrors-saved', config: DockerMirrorConfig): void
}>()

const host = ref<DockerHostStatus | null>(null)
const error = ref('')
const mirrorOpen = ref(false)
const uninstallOpen = ref(false)
const route = useRoute()
const router = useRouter()

const daemonConfig = computed(() => host.value?.daemon_config || '/etc/docker/daemon.json')
const installed = computed(() => !!host.value?.installed)

// The mirror row is a summary, not a second copy of the dialog's five fields:
// counts come from the same host snapshot the dialog edits.
const mirrorTags = computed<string[]>(() => {
  const status = host.value
  if (!status) return ['未配置']
  const proxy = status.proxy
  const proxied = !!(proxy?.http_proxy || proxy?.https_proxy || proxy?.no_proxy)
  return [
    `加速 URL ${(status.mirrors || []).length} 条`,
    `私有仓库 ${(status.insecure_registries || []).length} 条`,
    `代理 ${proxied ? '已配置' : '未配置'}`,
  ]
})

// The registry row is an entry point, not a second copy of the 仓库 tab, so it
// is a real link: the href is the URL the router would navigate to, and a
// plain click takes the same route without a full page load.
const registriesHref = computed(
  () => router.resolve({ query: { ...route.query, tab: 'registries' } }).href,
)

function openRegistries() {
  void router.replace({ query: { ...route.query, tab: 'registries' } })
}

function onRegistriesClick(event: MouseEvent) {
  // New tab / new window clicks keep the browser's own behaviour; everything
  // else is the in-page navigation above.
  if (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return
  event.preventDefault()
  openRegistries()
}

async function copyPath() {
  try {
    await navigator.clipboard.writeText(daemonConfig.value)
    toast.success('已复制配置路径')
  } catch {
    toast.error('浏览器拒绝访问剪贴板；请手动选择路径复制')
  }
}

async function load() {
  error.value = ''
  try {
    host.value = await getDockerHost()
  } catch (e) {
    error.value = describeDockerError(e)
  }
}

async function afterChange() {
  await load()
  emit('changed')
}

function onMirrorsSaved(config: DockerMirrorConfig) {
  // The parent uses this to make the host install card send the mirror that
  // was just saved, instead of its older host snapshot.
  emit('mirrors-saved', config)
  void afterChange()
}

onMounted(load)
</script>

<template>
  <div class="settings">
    <UiAlert v-if="error" type="error" title="读取 Docker 主机设置失败">
      {{ error }}
    </UiAlert>

    <UiCard class="service-card">
      <template #title>Docker 服务</template>
      <div class="rows">
        <DockerDaemonServiceCard
          :host="host"
          :running-containers="host?.containers_running ?? 0"
          @changed="afterChange"
          @refresh="load"
        />

        <SettingsRow label="私有仓库">
          <a class="jump-link" :href="registriesHref" @click="onRegistriesClick">
            前往「仓库」管理凭据
          </a>
          <p class="note">凭据的添加、编辑与删除都在「仓库」tab；这里只保留入口。</p>
        </SettingsRow>

        <SettingsRow label="配置文件">
          <div class="line">
            <code class="mono">{{ daemonConfig }}</code>
            <UiButton size="small" @click="copyPath">复制路径</UiButton>
          </div>
          <p class="note">daemon.json 由宿主机维护；修改后需要重启 Docker。</p>
        </SettingsRow>

        <SettingsRow label="镜像源与代理">
          <div class="line">
            <UiTag v-for="tag in mirrorTags" :key="tag" size="small">{{ tag }}</UiTag>
          </div>
          <p class="note">未配置时拉取镜像走 Docker Hub；保存会重启 Docker，所有容器短暂中断。</p>
          <template #status>
            <UiButton @click="mirrorOpen = true">配置…</UiButton>
          </template>
        </SettingsRow>

        <SettingsRow label="卸载 Docker Engine">
          <div class="line">
            <UiTag size="small" :color="statusColor(installed ? 'success' : 'neutral')">
              {{ installed ? '已安装' : '未安装' }}
            </UiTag>
          </div>
          <p class="note">
            停止所有容器、禁用 docker.socket、卸载发行版包、删除 Docker CLI。这是服务级操作，不等于删除数据。
          </p>
          <template #status>
            <UiButton status="danger" :disabled="!installed" @click="uninstallOpen = true">
              卸载…
            </UiButton>
          </template>
        </SettingsRow>
      </div>
    </UiCard>

    <DockerMirrorSettings
      v-model:visible="mirrorOpen"
      :host="host"
      @saved="onMirrorsSaved"
      @refresh="load"
    />
    <DockerUninstallCard
      v-model:visible="uninstallOpen"
      :host="host"
      @changed="afterChange"
      @refresh="load"
    />
  </div>
</template>

<style scoped>
.mono {
  overflow-wrap: anywhere;
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
}

/* The value column is a column flex, so a row of tags or a lone link keeps its
   own height and the note below it starts a new line. */
.line {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.note {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

/* SettingsRow's control column is a column flex, so a lone child stretches to
   the column width. A one-line link should keep its own width. */
.jump-link {
  align-self: flex-start;
  color: rgb(var(--primary-6));
  font-size: var(--fs-body);
  text-decoration: none;
}

.jump-link:hover,
.jump-link:focus-visible {
  text-decoration: underline;
}

.service-card {
  flex: 0 0 auto;
}

.rows {
  display: flex;
  min-width: 0;
  flex-direction: column;
}

.settings {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-16);
  overflow: auto;
}
</style>
