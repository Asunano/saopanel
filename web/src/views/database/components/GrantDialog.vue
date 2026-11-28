<script setup lang="ts">
// Grant and revoke are the same call with one flag, so they are one dialog.
// The scope is prefilled from the source: a database name for MySQL (which can
// GRANT across databases) and the public schema for PostgreSQL (which cannot).
import { computed, ref, watch } from 'vue'
import { UiButton, UiInput, UiModal, reportError, toast } from '../../../components/ui'
import {
  applyDatabaseGrant,
  approveDatabaseGrant,
  type DatabaseSource,
  type DatabaseUser,
} from '../../../api/database'

const props = defineProps<{
  visible: boolean
  source: DatabaseSource
  user: DatabaseUser | null
  revoke: boolean
}>()
const emit = defineEmits<{
  (e: 'update:visible', value: boolean): void
  (e: 'saved'): void
}>()

const scope = ref('')
const privileges = ref('SELECT')
const confirm = ref('')
const busy = ref(false)

const label = computed(() =>
  props.user ? `${props.user.name}${props.user.host ? `@${props.user.host}` : ''}` : '',
)

function privilegeList(): string[] {
  return privileges.value
    .split(',')
    .map((p) => p.trim().toUpperCase())
    .filter(Boolean)
}

async function save() {
  const u = props.user
  if (!u || confirm.value.trim() !== u.name) return
  busy.value = true
  try {
    const input = {
      user: u.name,
      host: u.host ?? '',
      scope: scope.value.trim(),
      privileges: privilegeList(),
      confirm: confirm.value.trim(),
    }
    const nonce = await approveDatabaseGrant(props.source.id, input, props.revoke)
    await applyDatabaseGrant(props.source.id, input, nonce, props.revoke)
    toast.success(props.revoke ? '授权已撤销' : '授权已添加')
    emit('saved')
    emit('update:visible', false)
  } catch (e) {
    reportError(e)
  } finally {
    busy.value = false
  }
}

watch(
  () => props.visible,
  (visible) => {
    if (!visible) return
    scope.value =
      props.source.engine === 'postgres' ? 'public.*' : `${props.source.database || 'appdb'}.*`
    privileges.value = 'SELECT'
    confirm.value = ''
  },
)
</script>

<template>
  <UiModal
    :visible="visible"
    :title="revoke ? '撤销授权' : '添加授权'"
    :width="560"
    :footer="false"
    @cancel="emit('update:visible', false)"
  >
    <p class="target">{{ label }}</p>
    <label class="field">Scope</label>
    <UiInput v-model="scope" placeholder="appdb.* / appdb.users / public.*" autocomplete="off" />
    <span class="hint">scope 是「库.表」或「库.*」；PostgreSQL 里它是「schema.表」。</span>
    <label class="field">权限（逗号分隔）</label>
    <UiInput v-model="privileges" placeholder="SELECT, INSERT" autocomplete="off" />
    <label class="field">输入账号名确认</label>
    <UiInput v-model="confirm" :placeholder="user?.name" autocomplete="off" />
    <div class="actions">
      <UiButton @click="emit('update:visible', false)">取消</UiButton>
      <UiButton
        type="primary"
        :loading="busy"
        :disabled="confirm.trim() !== user?.name || !scope.trim() || !privilegeList().length"
        @click="save"
      >审批并{{ revoke ? '撤权' : '授权' }}</UiButton>
    </div>
  </UiModal>
</template>

<style scoped>
.actions {
  display: flex;
  justify-content: flex-end;
  gap: var(--sp-8);
  margin-top: var(--sp-16);
}

.field {
  display: block;
  margin: var(--sp-12) 0 var(--sp-4);
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.target {
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  overflow-wrap: anywhere;
}
</style>
