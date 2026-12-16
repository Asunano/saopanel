<script setup lang="ts">
// Ownership of newly restored data. The backend restores the bundle's own
// ownership by default (each bind's recorded uid/gid, each volume entry's tar
// header), so every field here is an optional override and an empty field means
// "按归档原样" — never 0, which is a real owner.
//
// Precedence is the agent's: one bind/volume's own uid/gid wins over the global
// pair, which wins over the manifest. A per-target row is sent only when it
// names an owner, because an empty row is the same as inheriting.
import { computed } from 'vue'
import type { DockerBackupManifest } from '../../../api/docker'
import { UiInput } from '../../../components/ui'
import { ownerIdError, type OwnerDraft, type OwnershipDrafts } from '../backupOptions'

const props = withDefaults(
  defineProps<{
    manifest: DockerBackupManifest
    busy?: boolean
  }>(),
  { busy: false },
)
const drafts = defineModel<OwnershipDrafts>('drafts', { required: true })

// The manifest's own values, so the operator can see what "按归档原样" means.
const bindDefault = (source: string): string => {
  const bind = props.manifest.binds.find((item) => item.source === source)
  return bind ? `${bind.uid}:${bind.gid}` : '—'
}

const hasTargets = computed(
  () => props.manifest.binds.length > 0 || props.manifest.volumes.length > 0,
)

function updateGlobal(field: 'uid' | 'gid', value: string) {
  drafts.value = { ...drafts.value, global: { ...drafts.value.global, [field]: value } }
}

function updateTarget(kind: 'binds' | 'volumes', name: string, field: 'uid' | 'gid', value: string) {
  const current: OwnerDraft = drafts.value[kind][name] ?? { uid: '', gid: '' }
  drafts.value = {
    ...drafts.value,
    [kind]: { ...drafts.value[kind], [name]: { ...current, [field]: value } },
  }
}

function rowError(draft: OwnerDraft | undefined): string {
  if (!draft) return ''
  return ownerIdError(draft.uid) || ownerIdError(draft.gid)
}
</script>

<template>
  <div class="owners">
    <div class="owners-global">
      <p class="label">恢复后属主（可选）</p>
      <div class="pair">
        <UiInput
          :model-value="drafts.global.uid"
          :disabled="busy"
          placeholder="UID（留空 = 按归档原样）"
          aria-label="全局 UID（可选）"
          @update:model-value="(value: string) => updateGlobal('uid', value)"
        />
        <UiInput
          :model-value="drafts.global.gid"
          :disabled="busy"
          placeholder="GID（留空 = 按归档原样）"
          aria-label="全局 GID（可选）"
          @update:model-value="(value: string) => updateGlobal('gid', value)"
        />
      </div>
      <p v-if="rowError(drafts.global)" class="error">{{ rowError(drafts.global) }}</p>
      <p v-else class="hint">
        留空 = 按归档原样：bind 用导出时记录的 <code>uid:gid</code>，卷保留每个条目的属主。
        这里填的值对所有 bind 和卷生效，下面逐项设置的值优先生效。0 表示 root，不是「不设置」。
      </p>
    </div>

    <template v-if="hasTargets">
      <div v-if="manifest.binds.length" class="owners-list">
        <p class="label">逐项 bind 属主（可选）</p>
        <div
          v-for="bind in manifest.binds"
          :key="`bind:${bind.source}`"
          class="owner-row"
        >
          <code class="mono">{{ bind.source }}</code>
          <span class="default">归档 {{ bindDefault(bind.source) }}</span>
          <div class="pair">
            <UiInput
              :model-value="drafts.binds[bind.source]?.uid ?? ''"
              :disabled="busy"
              :placeholder="`UID（${bind.uid}）`"
              :aria-label="`bind ${bind.source} 的 UID（可选）`"
              @update:model-value="(value: string) => updateTarget('binds', bind.source, 'uid', value)"
            />
            <UiInput
              :model-value="drafts.binds[bind.source]?.gid ?? ''"
              :disabled="busy"
              :placeholder="`GID（${bind.gid}）`"
              :aria-label="`bind ${bind.source} 的 GID（可选）`"
              @update:model-value="(value: string) => updateTarget('binds', bind.source, 'gid', value)"
            />
          </div>
          <p v-if="rowError(drafts.binds[bind.source])" class="error">
            {{ rowError(drafts.binds[bind.source]) }}
          </p>
        </div>
      </div>

      <div v-if="manifest.volumes.length" class="owners-list">
        <p class="label">逐项命名卷属主（可选）</p>
        <div
          v-for="volume in manifest.volumes"
          :key="`volume:${volume.name}`"
          class="owner-row"
        >
          <code class="mono">{{ volume.name }}</code>
          <span class="default">归档内逐条目</span>
          <div class="pair">
            <UiInput
              :model-value="drafts.volumes[volume.name]?.uid ?? ''"
              :disabled="busy"
              placeholder="UID"
              :aria-label="`卷 ${volume.name} 的 UID（可选）`"
              @update:model-value="(value: string) => updateTarget('volumes', volume.name, 'uid', value)"
            />
            <UiInput
              :model-value="drafts.volumes[volume.name]?.gid ?? ''"
              :disabled="busy"
              placeholder="GID"
              :aria-label="`卷 ${volume.name} 的 GID（可选）`"
              @update:model-value="(value: string) => updateTarget('volumes', volume.name, 'gid', value)"
            />
          </div>
          <p v-if="rowError(drafts.volumes[volume.name])" class="error">
            {{ rowError(drafts.volumes[volume.name]) }}
          </p>
        </div>
      </div>
    </template>
  </div>
</template>

<style scoped>
.owners {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
}

.owners-global,
.owners-list {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
}

.label {
  margin: 0;
  color: var(--color-text-2);
  font-size: var(--fs-hint);
  font-weight: 600;
}

.pair {
  display: flex;
  flex-wrap: wrap;
  gap: var(--sp-4) var(--sp-8);
}

.pair > * {
  flex: 1 1 var(--size-160);
}

.owner-row {
  display: flex;
  min-width: 0;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-4) var(--sp-8);
}

.owner-row .pair {
  flex: 1 1 var(--size-240);
}

.default {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.mono {
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
}

.hint {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.error {
  flex-basis: 100%;
  margin: 0;
  color: rgb(var(--danger-6));
  font-size: var(--fs-hint);
}
</style>
