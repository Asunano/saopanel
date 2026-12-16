<script setup lang="ts">
// The restore form of one validated bundle: where it lands, what happens to an
// existing volume, how conflicts are resolved (host port rewrites, project
// rename, volume skip), the ownership of restored data, and a typed
// confirmation.
//
// The request fields are the agent's: project, volume_policy, start,
// port_overrides, uid/gid and the two ownership lists. The form never sends a
// field it cannot justify, and the restore button stays disabled until every
// preflight conflict is resolved by one of them (or explicitly left as
// host-side work that needs a fresh upload anyway) — the agent claims the
// session before the preflight, so a refused restore ends it.
import { computed, ref, watch } from 'vue'
import type {
  DockerBackupConflict,
  DockerBackupManifest,
  DockerBackupPortMapping,
  DockerBackupPortOverride,
  DockerBackupVolumePolicy,
} from '../../../api/docker'
import { UiAlert, UiButton, UiCheckbox, UiInput, UiSelect } from '../../../components/ui'
import {
  busyPorts,
  ownershipDraftsFor,
  ownershipPayload,
  planPortOverrides,
  portConflictRows,
  restoreBlockers,
  seedPortDrafts,
  type OwnershipDrafts,
} from '../backupOptions'
import { COMPOSE_PROJECT_RE, COMPOSE_PROJECT_RULE } from '../composeDraft'
import type { BundleRestoreOptions } from '../useBundleImport'
import BackupConflictList from './BackupConflictList.vue'
import BackupOwnershipFields from './BackupOwnershipFields.vue'

const props = withDefaults(
  defineProps<{
    manifest: DockerBackupManifest
    conflicts?: DockerBackupConflict[]
    /** `result.published_ports`: the bundle's own ports before any rewrite. */
    published?: DockerBackupPortMapping[]
    /** The port overrides the previous attempt submitted, to seed a retry. */
    applied?: DockerBackupPortOverride[]
    busy?: boolean
    /** The previous attempt was refused by the preflight, so its session is gone. */
    retry?: boolean
  }>(),
  {
    conflicts: () => [],
    published: () => [],
    applied: () => [],
    busy: false,
    retry: false,
  },
)
const emit = defineEmits<{
  (e: 'restore', opts: BundleRestoreOptions): void
  (e: 'retry', opts: BundleRestoreOptions): void
}>()

const rename = ref('')
const typed = ref('')
const startAfter = ref(false)
// Reject is the backend default; skip is the one policy that leaves an existing
// volume untouched and records the skip in the result.
const volumePolicy = ref<DockerBackupVolumePolicy>('reject')

const VOLUME_OPTIONS = [
  { label: '拒绝覆盖（默认）', value: 'reject' },
  { label: '跳过已存在的卷（保留原数据）', value: 'skip' },
]

const rows = computed(() => portConflictRows(props.conflicts))
const busyAddresses = computed(() => busyPorts(props.conflicts))
const drafts = ref<Record<string, string>>(seedPortDrafts(rows.value, props.applied))
const portPlan = computed(() =>
  planPortOverrides({
    rows: rows.value,
    drafts: drafts.value,
    published: props.published,
    busy: busyAddresses.value,
  }),
)
// A retry re-preflights with the settings already sent: keep those port choices
// instead of asking for them again.
watch(rows, (next) => {
  drafts.value = seedPortDrafts(next, props.applied)
})

const owners = ref<OwnershipDrafts>(ownershipDraftsFor(props.manifest))
const ownerPlan = computed(() => ownershipPayload(owners.value))

const target = computed(() => rename.value.trim() || props.manifest.project)
// A rename creates a brand-new project, so it has to satisfy the CLI's grammar:
// Docker Compose refuses to start `MyApp` or `my.app`, and the restore only
// finds out after every file, image and volume is already in place.
const nameProblem = computed(() => {
  const value = rename.value.trim()
  if (!value) return ''
  if (value.length > 128) return '项目名最多 128 个字符'
  if (!COMPOSE_PROJECT_RE.test(value)) {
    return `项目名需 ${COMPOSE_PROJECT_RULE}`
  }
  return ''
})
// The manifest's own name comes from the exporting host and is used as-is when
// the field is empty. An older bundle may carry a name the CLI rejects: that is
// harmless while the restore does not start, but a failed `up` rolls the whole
// restore back, so it blocks only when "恢复后立即启动" is ticked.
const inheritedProblem = computed(() => {
  if (rename.value.trim()) return ''
  const value = (props.manifest.project ?? '').trim()
  if (!value || COMPOSE_PROJECT_RE.test(value)) return ''
  return `清单里的项目名 ${value} 不符合 Docker Compose 的规则（大写字母或点会被拒绝启动）：在「导入为项目」改一个名字，或取消勾选“恢复后立即启动”`
})
const gateNameProblem = computed(
  () => nameProblem.value || (startAfter.value ? inheritedProblem.value : ''),
)
const blockers = computed(() =>
  restoreBlockers({
    conflicts: props.conflicts,
    rows: rows.value,
    drafts: drafts.value,
    published: props.published,
    busy: busyAddresses.value,
    project: target.value,
    volumePolicy: volumePolicy.value,
    nameProblem: gateNameProblem.value,
    ownershipErrors: ownerPlan.value.errors,
  }),
)
const ready = computed(
  () =>
    !props.busy &&
    blockers.value.length === 0 &&
    !!target.value &&
    typed.value.trim() === target.value,
)

// One options object for both verbs: "开始恢复" sends it to the (still open)
// session, "用这些设置重新上传并恢复" hands it to the retry, which re-stages the
// file and restores with exactly these values.
function currentOptions(): BundleRestoreOptions {
  return {
    project: rename.value.trim(),
    start: startAfter.value,
    volumePolicy: volumePolicy.value,
    portOverrides: portPlan.value.overrides,
    uid: ownerPlan.value.uid,
    gid: ownerPlan.value.gid,
    bindOwnership: ownerPlan.value.bind_ownership ?? [],
    volumeOwnership: ownerPlan.value.volume_ownership ?? [],
  }
}

function submit() {
  if (!ready.value) return
  emit('restore', currentOptions())
}
</script>

<template>
  <section class="restore" aria-label="恢复设置">
    <UiAlert v-if="conflicts.length" type="warning" title="预检发现冲突，恢复已拒绝">
      下面这些冲突必须先解决。端口、项目名和卷策略可以直接在这里改；bind、镜像、架构冲突只能先
      在目标主机处理。后端在预检失败时已经结束了这次导入会话（一个会话只允许一次恢复），
      所以用新设置重试会重新上传同一个文件。
    </UiAlert>
    <BackupConflictList
      v-if="conflicts.length"
      v-model:drafts="drafts"
      :conflicts="conflicts"
      :published="published"
      :busy="busy"
    />

    <div class="field">
      <span class="label">导入为项目</span>
      <UiInput
        v-model="rename"
        :placeholder="manifest.project"
        :disabled="busy"
        autocomplete="off"
      />
      <p v-if="nameProblem" class="error">{{ nameProblem }}</p>
      <p v-else-if="inheritedProblem" class="warn">{{ inheritedProblem }}</p>
      <p v-else class="hint">
        留空则沿用 <code class="mono">{{ manifest.project }}</code
        >，恢复到节点 Compose 根目录下的同名项目。目标目录已存在会被拒绝，不会覆盖。
      </p>
    </div>

    <div class="field" role="group" aria-labelledby="backup-volume-policy-label">
      <span id="backup-volume-policy-label" class="label">已存在的命名卷</span>
      <UiSelect v-model="volumePolicy" :options="VOLUME_OPTIONS" :disabled="busy" />
      <p class="hint">
        「跳过」不写入也不删除那个卷，并在结果里记下跳过；卷里的旧数据会和新项目混用，请自行确认。
      </p>
    </div>

    <BackupOwnershipFields v-model:drafts="owners" :manifest="manifest" :busy="busy" />

    <UiCheckbox v-model="startAfter" :disabled="busy">
      恢复后立即启动（compose up -d --remove-orphans）
    </UiCheckbox>
    <p class="hint">
      默认不启动：先把文件、镜像、卷、bind 放好，确认 compose 与数据无误后再手动启动。
      启动失败会回滚本次新建的目录与卷（镜像保留）。
    </p>

    <UiAlert v-if="blockers.length" type="warning" title="还不能恢复">
      <ul class="list">
        <li v-for="item in blockers" :key="item">{{ item }}</li>
      </ul>
    </UiAlert>

    <div class="field">
      <span class="label">
        输入 <code class="mono">{{ target }}</code> 确认恢复
      </span>
      <UiInput
        v-model="typed"
        :placeholder="target"
        :disabled="busy"
        autocomplete="off"
        @keyup.enter="submit"
      />
    </div>

    <div class="actions">
      <UiButton
        v-if="retry"
        size="small"
        :disabled="busy"
        @click="emit('retry', currentOptions())"
      >
        用这些设置重新上传并恢复
      </UiButton>
      <UiButton type="primary" :loading="busy" :disabled="!ready" @click="submit">
        {{ busy ? '恢复中…' : '开始恢复' }}
      </UiButton>
    </div>
  </section>
</template>

<style scoped>
.restore {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
}

.field {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
}

.label {
  color: var(--color-text-2);
  font-size: var(--fs-hint);
  font-weight: 600;
}

.actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: flex-end;
  gap: var(--sp-8);
}

.list {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
  margin: 0;
  padding-left: var(--sp-16);
  font-size: var(--fs-hint);
}

.hint {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.error {
  margin: 0;
  color: rgb(var(--danger-6));
  font-size: var(--fs-hint);
}

.warn {
  margin: 0;
  color: rgb(var(--warning-6));
  font-size: var(--fs-hint);
}

.mono {
  font-family: var(--font-mono);
}
</style>
