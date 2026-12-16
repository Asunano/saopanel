<script setup lang="ts">
// The database page's single program status bar. A panel node manages at most
// one app-store program per engine, so this is a strip rather than a grid of
// cards: it shows what the program is (version/status/ports/data/uptime) and
// the actions the program owns — lifecycle, initialize admin connection when
// needed, settings (including the MySQL phpMyAdmin entry), and uninstall.
// Core management opens below in DatabaseServers for the same program's linked
// server.
import { computed, ref } from 'vue'
import {
  UiButton,
  UiCard,
  UiTag,
  reportError,
  statusColor,
  toast,
} from '../../../components/ui'
import { act, listApps } from '../../../api/appstore'
import type { DatabaseProgram } from '../../../api/database'
import ProgramAdminConnectionDialog from './ProgramAdminConnectionDialog.vue'
import ProgramSettingsDialog from './ProgramSettingsDialog.vue'
import ProgramUninstallDialog from './ProgramUninstallDialog.vue'
import {
  engineLabel,
  programStateLabel,
  programStateTone,
  size,
} from './databaseFormat'

const props = withDefaults(
  defineProps<{ program: DatabaseProgram; phpMyAdminInstalled?: boolean }>(),
  { phpMyAdminInstalled: false },
)
const emit = defineEmits<{
  (e: 'changed'): void
  (e: 'goto-appstore'): void
}>()

const busy = ref('')
const restarting = ref(false)
const adminTarget = ref<DatabaseProgram | null>(null)
const settingsTarget = ref<DatabaseProgram | null>(null)
const uninstallTarget = ref<DatabaseProgram | null>(null)

const engineMark = computed(() => engineLabel(props.program.engine).slice(0, 1))

function listening(program: DatabaseProgram): string {
  const parts: string[] = []
  if (program.listen?.startsWith('/')) {
    if (program.ports.length) parts.push(`端口 ${program.ports.join(' / ')}`)
    parts.push(`socket ${program.listen}`)
  } else if (program.listen) {
    parts.push(program.listen)
  } else if (program.ports.length) {
    parts.push(`端口 ${program.ports.join(' / ')}`)
  } else if (program.socket) {
    parts.push(`socket ${program.socket}`)
  }
  return parts.length ? parts.join(' · ') : '未报告监听地址'
}

function facts(program: DatabaseProgram): string {
  const data = program.data_dir ? size(program.data_size_bytes) : '未登记数据目录'
  const backups = program.server_id ? `${program.backup_count} 份` : '未登记连接'
  return `监听 ${listening(program)} · 数据 ${data} · 备份 ${backups}`
}

async function start(program: DatabaseProgram) {
  busy.value = 'start'
  try {
    await act('start', program.id)
    toast.success(`${program.name} 已排队启动`)
    emit('changed')
  } catch (e) {
    reportError(e)
  } finally {
    busy.value = ''
  }
}

async function stop(program: DatabaseProgram) {
  busy.value = 'stop'
  try {
    await act('stop', program.id)
    toast.success(`${program.name} 已排队停止`)
    emit('changed')
  } catch (e) {
    reportError(e)
  } finally {
    busy.value = ''
  }
}

async function waitStopped(id: string) {
  for (let i = 0; i < 60; i += 1) {
    const app = (await listApps()).find((row) => row.id === id)
    if (!app) return
    if (app.state === 'stopped') return
    await new Promise((resolve) => setTimeout(resolve, 1000))
  }
  throw new Error('停止任务超时，请稍后手动启动')
}

// restart is stop then start: the agent has no restart action, and one job per
// app is already the rule, so the page waits for the stop to settle instead of
// queueing a start the agent would reject as busy.
async function restart(program: DatabaseProgram) {
  restarting.value = true
  try {
    await act('stop', program.id)
    await waitStopped(program.id)
    await act('start', program.id)
    toast.success(`${program.name} 已重启`)
    emit('changed')
  } catch (e) {
    reportError(e)
    emit('changed')
  } finally {
    restarting.value = false
  }
}

function openAdmin() {
  adminTarget.value = props.program
}

function closeAdmin() {
  adminTarget.value = null
}

function onAdminInitialized() {
  adminTarget.value = null
  emit('changed')
}

function openSettings() {
  settingsTarget.value = props.program
}

function closeSettings() {
  settingsTarget.value = null
}

function onGotoAppstore() {
  settingsTarget.value = null
  emit('goto-appstore')
}

function openUninstall() {
  uninstallTarget.value = props.program
}

function closeUninstall() {
  uninstallTarget.value = null
}

function onUninstallQueued() {
  uninstallTarget.value = null
  emit('changed')
}

defineExpose({ openAdmin })
</script>

<template>
  <UiCard class="program-bar" flush>
    <div class="bar">
      <span class="engine-mark" aria-hidden="true">{{ engineMark }}</span>
      <div class="body">
        <div class="main">
          <div class="identity">
            <strong>{{ program.name || engineLabel(program.engine) }}</strong>
            <UiTag size="small" :color="statusColor(programStateTone(program.state))">
              {{ programStateLabel(program.state) }}
            </UiTag>
            <span class="meta">
              <template v-if="program.version">v{{ program.version }} · </template>本机托管
            </span>
          </div>
          <p class="facts">{{ facts(program) }}</p>
          <p v-if="program.message" class="hint">{{ program.message }}</p>
          <p v-if="program.server_id && program.admin_connection === 'required'" class="hint">
            已登记数据库服务器，但还没有可用的管理凭据；初始化后即可管理库与账号。
          </p>
        </div>
        <div class="actions">
          <UiButton
            v-if="program.state === 'running' || program.state === 'stopped'"
            size="small"
            :loading="restarting"
            @click="restart(program)"
          >
            重启
          </UiButton>
          <UiButton
            v-if="program.state === 'running'"
            size="small"
            :loading="busy === 'stop'"
            @click="stop(program)"
          >
            停止
          </UiButton>
          <UiButton
            v-else-if="program.state === 'stopped'"
            type="primary"
            size="small"
            :loading="busy === 'start'"
            @click="start(program)"
          >
            启动
          </UiButton>
          <UiButton
            v-if="!program.server_id || program.admin_connection === 'required'"
            size="small"
            @click="openAdmin"
          >
            初始化管理连接
          </UiButton>
          <UiButton size="small" @click="openSettings">设置</UiButton>
          <UiButton size="small" @click="openUninstall">卸载</UiButton>
        </div>
      </div>
    </div>

    <ProgramAdminConnectionDialog
      v-if="adminTarget"
      :visible="!!adminTarget"
      :program="adminTarget"
      @update:visible="closeAdmin"
      @initialized="onAdminInitialized"
    />

    <ProgramSettingsDialog
      v-if="settingsTarget"
      :visible="!!settingsTarget"
      :program="settingsTarget"
      :php-my-admin-installed="phpMyAdminInstalled"
      @update:visible="closeSettings"
      @goto-appstore="onGotoAppstore"
    />

    <ProgramUninstallDialog
      v-if="uninstallTarget"
      :visible="!!uninstallTarget"
      :program="uninstallTarget"
      @update:visible="closeUninstall"
      @removed="onUninstallQueued"
    />
  </UiCard>
</template>
<style scoped>
.program-bar {
  flex: 0 0 auto;
  min-width: 0;
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-medium);
  background: var(--color-bg-2);
  overflow: hidden;
}

.bar {
  display: flex;
  min-width: 0;
  align-items: center;
  gap: var(--sp-12);
  padding: var(--sp-12) var(--sp-16);
}

.engine-mark {
  display: grid;
  flex: 0 0 auto;
  width: 34px;
  height: 34px;
  place-items: center;
  border-radius: var(--border-radius-large);
  background: rgba(var(--primary-6), 0.1);
  color: rgb(var(--primary-6));
  font-weight: 600;
}

.body {
  display: flex;
  flex: 1 1 auto;
  min-width: 0;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--sp-8) var(--sp-12);
}

.main {
  display: flex;
  flex: 1 1 240px;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-4);
}

.identity,
.actions {
  display: flex;
  min-width: 0;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.identity .meta {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  font-weight: 400;
}

.facts,
.hint {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  overflow-wrap: anywhere;
}

.actions {
  flex: 0 0 auto;
  justify-content: flex-end;
}

@media (max-width: 720px) {
  .bar {
    align-items: flex-start;
  }

  .engine-mark {
    margin-top: var(--sp-4);
  }

  .actions {
    justify-content: flex-start;
  }
}
</style>
