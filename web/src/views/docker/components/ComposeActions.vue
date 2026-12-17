<script setup lang="ts">
// One compose project's action row. Rebuild and pull replace running
// containers, so they use the typed gate; up / down / restart are ordinary
// actions and ask once through the lightweight popconfirm (the wire still
// carries the confirm token the agent requires). Export lives in its dialog;
// 更多 holds the low-frequency verbs.
import { computed, ref } from 'vue'
import { backupComposeProject, composeAction, describeDockerError, pullComposeProject, rebuildComposeProject, restartComposeProject, type DockerComposeActionResult, type DockerComposeProject, type DockerComposeSaveResult } from '../../../api/docker'
import { RowActions, UiButton, UiPopconfirm, UiTag, toast, type RowActionItem } from '../../../components/ui'
import BackupExportModal from './BackupExportModal.vue'
import DockerConfirmModal from './DockerConfirmModal.vue'

const props = defineProps<{ project: DockerComposeProject; disabled?: boolean }>()
const emit = defineEmits<{ (e: 'changed'): void }>()

type ConfirmKind = 'up' | 'down' | 'pull' | 'rebuild'
const busy = ref(false)
const confirmVisible = ref(false)
const confirmKind = ref<ConfirmKind>('up')
const confirmError = ref('')
const lastResult = ref<DockerComposeActionResult | null>(null)
const exportVisible = ref(false)

// up and down are label-level member actions. A discovered project with no
// member container has nothing to start or stop, so the pair is hidden; a
// panel-managed one keeps them because the agent's up then applies the stored
// file (and answers the save shape, which the member handler reads).
const showMemberActions = computed(
  () => props.project.panel_managed || props.project.containers_total > 0,
)

// The agent answers up on a project with no member container by applying the
// stored file: that is the save shape (services plus started as a boolean), not
// the member list (started as names).
function appliedFile(result: DockerComposeActionResult): result is DockerComposeSaveResult {
  return Array.isArray((result as DockerComposeSaveResult).services) && !Array.isArray(result.started)
}

const LABELS: Record<ConfirmKind, string> = {
  up: '启动 Compose 项目', down: '停止 Compose 项目', pull: '更新镜像并重建', rebuild: '重建 Compose 项目',
}
function labelFor(kind: ConfirmKind): string {
  return LABELS[kind]
}

function describe(kind: ConfirmKind): string {
  const name = props.project.name
  if (kind === 'up') {
    return props.project.panel_managed && props.project.containers_total === 0
      ? `${name} 现在没有成员容器：agent 会按面板保存的 compose 文件执行 up -d --remove-orphans，创建并启动服务。确认启动？`
      : `启动 ${name} 内已停止的成员；不创建、不重建、不删除容器，也不改动网络和卷。确认启动？`
  }
  if (kind === 'down') return `停止 ${name} 内运行中的成员；不删除容器、网络或卷，也不重建。确认停止？`
  if (kind === 'pull') return `先对 ${name} 执行 compose pull，成功后再 up -d --remove-orphans。拉取失败时不会启动任何新容器；命名卷和容器数据不动。本地自建镜像（如 image: local-only）拉取会失败，请改用“重建”。请输入项目名确认。`
  return `对 ${name} 执行 up -d --force-recreate --remove-orphans：所有服务都会被重建（包括未变化的），命名卷数据保留。请输入项目名确认。`
}

const label = computed(() => labelFor(confirmKind.value))
const description = computed(() => describe(confirmKind.value))

function ask(kind: ConfirmKind) {
  if (busy.value || props.disabled) return
  confirmKind.value = kind
  confirmError.value = ''
  confirmVisible.value = true
}

async function runMember(kind: 'up' | 'down') {
  if (busy.value || props.disabled) return
  confirmKind.value = kind
  busy.value = true
  confirmError.value = ''
  try {
    // The wire requires the project name as its confirmation even though the
    // operator only confirmed through the lightweight popconfirm.
    const result = await composeAction(props.project.name, kind, props.project.name)
    lastResult.value = result
    if (appliedFile(result)) {
      toast.success(`已应用存储的编排文件并启动（${result.services.length} 个服务）`)
    } else {
      const changed = (result.started?.length ?? 0) + (result.stopped?.length ?? 0)
      if (result.failed?.length) {
        toast.warning(`Compose 操作完成 ${changed} 个，失败 ${result.failed.length} 个`)
      } else if (confirmKind.value === 'down' && changed === 0) {
        toast.info('没有需要停止的成员')
      } else {
        toast.success(`Compose 操作完成，共变更 ${changed} 个成员`)
      }
    }
    emit('changed')
  } catch (e) {
    // A remembered row action has no dialog to keep open, so its failure is a
    // single toast (never a second inline copy).
    toast.error(`${labelFor(kind)}失败：${describeDockerError(e)}`)
  } finally {
    busy.value = false
  }
}

async function submit(_force: boolean, typed: string) {
  if (busy.value) return
  busy.value = true
  confirmError.value = ''
  try {
    if (confirmKind.value === 'pull') {
      const result = await pullComposeProject(props.project.name)
      toast.success(
        `已更新 ${result.project}：拉取完成并重建 ${result.services?.length ?? 0} 个服务`,
      )
    } else {
      const result = await rebuildComposeProject(props.project.name, typed)
      toast.success(
        `已重建 ${result.project}：${(result.recreated ?? []).join('、') || '全部服务'}`,
      )
    }
    confirmVisible.value = false
    emit('changed')
  } catch (e) {
    // The typed gate stays open and shows confirmError; a toast would repeat it.
    confirmError.value = describeDockerError(e)
  } finally {
    busy.value = false
  }
}

async function restart() {
  if (busy.value || props.disabled) return
  busy.value = true
  try {
    await restartComposeProject(props.project.name)
    toast.success(`已重启 ${props.project.name}（容器未重建）`)
    emit('changed')
  } catch (e) {
    toast.error(`重启失败：${describeDockerError(e)}`)
  } finally {
    busy.value = false
  }
}

async function backup() {
  if (busy.value || props.disabled) return
  busy.value = true
  try {
    const out = await backupComposeProject(props.project.name)
    toast.success(`已备份到 ${out.path}（${out.files.length} 个文件，${out.bytes} 字节）`)
  } catch (e) {
    toast.error(`备份失败：${describeDockerError(e)}`)
  } finally {
    busy.value = false
  }
}

function openExport() {
  if (busy.value || props.disabled) return
  exportVisible.value = true
}

// The menu only decides where a click goes; the verbs, their confirmation
// dialogs and their busy/disabled guards are the ones above, unchanged.
const moreActions = computed<RowActionItem[]>(() => {
  const locked = busy.value || props.disabled === true
  const item = (key: string, label: string): RowActionItem => ({
    key,
    label,
    disabled: locked,
    title: locked ? '正在执行其他操作，请等待完成' : undefined,
  })
  return [
    item('pull', '更新镜像'),
    item('rebuild', '重建'),
    item('backup', '备份文件'),
    item('export', '项目备份'),
  ]
})

function onMore(key: string) {
  if (key === 'pull') ask('pull')
  else if (key === 'rebuild') ask('rebuild')
  else if (key === 'backup') void backup()
  else if (key === 'export') openExport()
}

function resultText(result: DockerComposeActionResult): string {
  if (appliedFile(result)) return `已应用存储的编排文件（${result.services.length} 个服务）`
  const parts: string[] = []
  if (result.started?.length) parts.push(`启动 ${result.started.join('、')}`)
  if (result.stopped?.length) parts.push(`停止 ${result.stopped.join('、')}`)
  if (result.failed?.length) parts.push(`失败 ${result.failed.join('、')}`)
  return parts.join('；') || '没有成员需要变更'
}
</script>

<template>
  <div class="compose-actions">
    <div class="row">
      <UiPopconfirm
        v-if="showMemberActions"
        :content="describe('up')"
        @ok="runMember('up')"
      >
        <UiButton size="small" :loading="busy" :disabled="disabled">
          启动项目（up）
        </UiButton>
      </UiPopconfirm>
      <UiPopconfirm
        v-if="showMemberActions"
        :content="describe('down')"
        @ok="runMember('down')"
      >
        <UiButton size="small" status="danger" :loading="busy" :disabled="disabled">
          停止项目（down）
        </UiButton>
      </UiPopconfirm>
      <template v-if="project.panel_managed">
        <UiPopconfirm content="重启不会重建容器，但服务会短暂中断；确认重启？" @ok="restart">
          <UiButton size="small" :loading="busy" :disabled="disabled">
            重启
          </UiButton>
        </UiPopconfirm>
        <RowActions
          :actions="moreActions"
          :max-visible="0"
          trigger-text="更多"
          menu-label="更多操作"
          @action="onMore"
        />
      </template>
    </div>
    <p v-if="lastResult" class="result">
      <UiTag size="small">上次操作</UiTag>
      {{ resultText(lastResult) }}
    </p>

    <BackupExportModal v-model:visible="exportVisible" :project="project.name" />

    <DockerConfirmModal
      v-model:visible="confirmVisible"
      :title="label"
      :expected="project.name"
      :description="description"
      :confirm-label="label"
      :danger="confirmKind === 'pull' || confirmKind === 'rebuild'"
      :busy="busy"
      :error="confirmError"
      @confirm="submit"
    />
  </div>
</template>

<style scoped>
.compose-actions {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-8);
}

.row {
  display: flex;
  flex-wrap: wrap;
  gap: var(--sp-4);
}

.result {
  display: flex;
  align-items: center;
  gap: var(--sp-4);
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>
