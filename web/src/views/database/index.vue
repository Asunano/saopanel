<script setup lang="ts">
// Option 1 (single-instance model): one database page with a horizontal engine
// menu and one work area for the selected engine. MariaDB and PostgreSQL are
// app-store programs (one program per engine); Redis is the colocated read-only
// runtime shown in the same work area. Each engine has at most one managed
// instance, so there is no instance picker or count badge. Connecting an
// existing external server lives in the engine row's 外部连接 button / install
// guide, not in the main flow.
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  EmptyState,
  PageShell,
  UiAlert,
  UiButton,
  UiCard,
  UiSkeleton,
} from '../../components/ui'
import { listApps, type AppView } from '../../api/appstore'
import { listDatabasePrograms, type DatabaseProgram } from '../../api/database'
import DatabaseServers from './components/DatabaseServers.vue'
import EngineMenu from './components/EngineMenu.vue'
import ExternalConnectionsModal from './components/ExternalConnectionsModal.vue'
import ProgramCards from './components/ProgramCards.vue'
import RedisWorkspace from './components/RedisWorkspace.vue'
import ServerAdoptDialog from './components/ServerAdoptDialog.vue'
import { useServerCounts } from './components/useServerCounts'
import {
  ENGINE_LABELS,
  ENGINE_ORDER,
  queryEngine,
  type EngineKey,
  type EngineStatus,
} from './components/databaseEngines'

const route = useRoute()
const router = useRouter()

function routeEngine(): EngineKey | null {
  return queryEngine(route.query.engine)
}

const apps = ref<AppView[]>([])
const appsFailed = ref(false)
const phpMyAdminInstalled = ref(false)
const programs = ref<DatabaseProgram[]>([])
const loadingPrograms = ref(true)
const refreshing = ref(false)
const programError = ref('')
const adoptOpen = ref(false)
const externalOpen = ref(false)
const redisReachable = ref<boolean | null>(null)
const selectedEngine = ref<EngineKey>(routeEngine() ?? 'mariadb')

const programRef = ref<InstanceType<typeof ProgramCards> | null>(null)
const serversRef = ref<InstanceType<typeof DatabaseServers> | null>(null)
const redisRef = ref<InstanceType<typeof RedisWorkspace> | null>(null)

function isRedisApp(app: AppView): boolean {
  const id = app.id.toLowerCase()
  const name = app.name.toLowerCase()
  if (id.includes('client') || name.includes('client')) return false
  return id.includes('redis') || name.includes('redis')
}

const redisStatus = computed<EngineStatus>(() => {
  const installed = apps.value.filter((app) => isRedisApp(app) && app.state !== 'not_installed')
  if (installed.some((app) => app.state === 'running')) return 'running'
  if (installed.length) return 'stopped'
  if (appsFailed.value && redisReachable.value) return 'running'
  return 'not_installed'
})

function programFor(engine: EngineKey): DatabaseProgram | null {
  if (engine === 'redis') return null
  return programs.value.find((program) => program.engine === engine) ?? null
}

const engineStatus = computed<Record<EngineKey, EngineStatus>>(() => {
  const statusOf = (engine: EngineKey): EngineStatus => {
    if (engine === 'redis') return redisStatus.value
    const program = programFor(engine)
    if (!program) return 'not_installed'
    return program.state === 'running' ? 'running' : 'stopped'
  }
  return {
    mariadb: statusOf('mariadb'),
    postgresql: statusOf('postgresql'),
    redis: statusOf('redis'),
  }
})

const defaultEngine = computed<EngineKey>(() => {
  for (const engine of ENGINE_ORDER) {
    if (engineStatus.value[engine] !== 'not_installed') return engine
  }
  return 'mariadb'
})

const activeProgram = computed<DatabaseProgram | null>(() =>
  selectedEngine.value === 'redis' ? null : programFor(selectedEngine.value),
)
const activeEngineLabel = computed(() => ENGINE_LABELS[selectedEngine.value])
const { summary: workspaceSummary, load: loadCounts } = useServerCounts(
  () => activeProgram.value?.server_id,
)

watch(
  () => route.query.engine,
  () => {
    selectedEngine.value = routeEngine() ?? defaultEngine.value
  },
)

watch(
  defaultEngine,
  (engine) => {
    if (!routeEngine()) selectedEngine.value = engine
  },
  { immediate: true },
)

function selectEngine(engine: EngineKey) {
  selectedEngine.value = engine
  if (routeEngine() === engine) return
  void router.replace({ query: { ...route.query, engine } })
}

async function loadApps() {
  try {
    const list = await listApps()
    apps.value = list
    appsFailed.value = false
    phpMyAdminInstalled.value = list.some(
      (app) =>
        app.capabilities.includes('phpmyadmin') &&
        (app.state === 'running' || app.state === 'stopped'),
    )
  } catch {
    appsFailed.value = true
    phpMyAdminInstalled.value = false
  }
}

async function loadPrograms() {
  loadingPrograms.value = true
  try {
    programs.value = (await listDatabasePrograms()).items
    programError.value = ''
  } catch (e) {
    programError.value = '读取已安装数据库程序失败，请稍后重试。'
    console.error(e)
  } finally {
    loadingPrograms.value = false
  }
}

async function onProgramChanged() {
  await loadPrograms()
  await Promise.all([loadApps(), serversRef.value?.refresh(), loadCounts()])
}

async function onExternalChanged() {
  await Promise.all([loadPrograms(), loadApps()])
}

async function onAdopted() {
  adoptOpen.value = false
  await onExternalChanged()
}

async function refreshAll() {
  refreshing.value = true
  try {
    await Promise.all([
      loadPrograms(),
      loadApps(),
      serversRef.value?.refresh(),
      redisRef.value?.refresh(),
      loadCounts(),
    ])
  } finally {
    refreshing.value = false
  }
}

onMounted(async () => {
  await Promise.all([loadPrograms(), loadApps()])
})
</script>

<template>
  <PageShell fill class="database-page">
    <div class="engine-row">
      <EngineMenu
        :selected="selectedEngine"
        :statuses="engineStatus"
        @select="selectEngine"
      />
      <div class="engine-actions">
        <UiButton size="small" :loading="refreshing" @click="refreshAll">刷新</UiButton>
        <UiButton size="small" @click="externalOpen = true">外部连接</UiButton>
      </div>
    </div>

    <UiAlert v-if="programError" type="error">{{ programError }}</UiAlert>

    <div class="workspace">
      <template v-if="selectedEngine !== 'redis'">
        <UiSkeleton v-if="loadingPrograms && !programs.length" :animation="true" />

        <template v-else-if="activeProgram">
          <ProgramCards
            ref="programRef"
            :program="activeProgram"
            :php-my-admin-installed="phpMyAdminInstalled"
            @changed="onProgramChanged"
            @goto-appstore="router.push('/appstore')"
          />

          <div v-if="activeProgram.server_id" class="work-card">
            <header class="work-head">
              <strong class="work-title">{{ activeEngineLabel }} 管理</strong>
              <span class="work-meta">{{ workspaceSummary }}</span>
            </header>
            <DatabaseServers
              ref="serversRef"
              embedded
              :filter-ids="[activeProgram.server_id]"
              :show-adopt="false"
            />
          </div>

          <UiCard v-else class="missing-server">
            <div class="missing-body">
              <p class="hint">尚未登记数据库服务器；请先初始化管理连接。</p>
              <UiButton size="small" @click="programRef?.openAdmin()">
                初始化管理连接
              </UiButton>
            </div>
          </UiCard>
        </template>

        <UiCard v-else class="guide-card" fill>
          <EmptyState
            kind="empty"
            :title="`${activeEngineLabel} 尚未安装`"
            reason="面板每个引擎只托管一个应用商店安装的程序；安装后会自动登记数据库服务器，可在此管理数据库、账号与备份。"
            next="已有外部 MariaDB / MySQL 或 PostgreSQL 数据库？也可以直接连接外部数据库。"
          >
            <template #actions>
              <div class="guide-actions">
                <UiButton type="primary" @click="router.push('/appstore')">
                  去应用商店安装
                </UiButton>
                <UiButton @click="adoptOpen = true">连接外部数据库</UiButton>
              </div>
            </template>
          </EmptyState>
        </UiCard>
      </template>

      <RedisWorkspace
        v-show="selectedEngine === 'redis'"
        ref="redisRef"
        :active="selectedEngine === 'redis'" @status="redisReachable = $event"
      />
    </div>

    <ServerAdoptDialog v-model:visible="adoptOpen" @adopted="onAdopted" />
    <ExternalConnectionsModal
      v-model:visible="externalOpen"
      @changed="onExternalChanged"
    />
  </PageShell>
</template>

<style scoped>
.database-page {
  height: 100%;
  min-height: 0;
  overflow: hidden;
}

.engine-row {
  display: flex;
  flex: 0 0 auto;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
  min-width: 0;
}

.engine-row .engine-nav {
  flex: 1 1 var(--size-240);
  min-width: 0;
}

.engine-actions {
  display: flex;
  flex: 0 0 auto;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
  margin-left: auto;
}
.workspace {
  display: flex;
  flex: 1 1 auto;
  min-width: 0;
  min-height: 0;
  flex-direction: column;
  gap: var(--sp-12);
}

.guide-card {
  display: flex;
  flex: 1 1 auto;
  min-height: 0;
}

.work-card {
  display: flex;
  flex: 1 1 auto;
  min-width: 0;
  min-height: 0;
  flex-direction: column;
  overflow: hidden;
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-medium);
  background: var(--color-bg-2);
}

.work-head {
  display: flex;
  flex: 0 0 auto;
  align-items: center;
  justify-content: space-between;
  gap: var(--sp-12);
  padding: var(--sp-12) var(--sp-16);
  border-bottom: 1px solid var(--color-border-2);
}

.work-title {
  font-size: var(--fs-body);
}

.work-meta {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.missing-body {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-12);
}

.missing-body .hint {
  margin: 0;
}

.guide-actions {
  display: flex;
  flex-wrap: wrap;
  justify-content: center;
  gap: var(--sp-8);
}

@media (max-width: 720px) {
  .database-page {
    height: auto;
    min-height: 100%;
    overflow: visible;
  }

  .engine-actions {
    margin-left: 0;
  }

  .workspace {
    flex: 0 0 auto;
  }

  .guide-card {
    min-height: var(--size-320);
  }

  .work-card {
    flex: 0 0 auto;
    overflow: visible;
  }

  .work-head {
    flex-wrap: wrap;
  }
}
</style>
