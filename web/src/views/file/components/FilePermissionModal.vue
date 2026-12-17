<script setup lang="ts">
// Permission + ownership editor. Two pipeline operations, one form: the mode
// is applied first, then the owner only when a name was entered. The backend
// re-validates both, so this is convenience, not the security boundary.
import { computed, ref, watch } from 'vue'
import type { FileEntry } from '../../../api/file'
import { UiAlert, UiButton, UiInput, UiModal } from '../../../components/ui'

const props = defineProps<{ entry: FileEntry | null; busy: boolean }>()
const visible = defineModel<boolean>('visible', { required: true })
const emit = defineEmits<{
  (e: 'submit', value: { mode: string; user: string; group: string }): void
}>()

const mode = ref('0644')
const user = ref('')
const group = ref('')
const error = ref('')

const invalidMode = computed(() => !/^[0-7]{1,4}$/.test(mode.value.trim()))
const invalidUser = computed(() => !!user.value && !/^[A-Za-z0-9_][A-Za-z0-9_.-]{0,31}$/.test(user.value))
const invalidGroup = computed(
  () => !!group.value && !/^[A-Za-z0-9_][A-Za-z0-9_.-]{0,31}$/.test(group.value),
)
// The agent's chown needs both names, so a half-filled pair is refused here
// instead of silently changing only the mode.
const halfOwner = computed(() => !!user.value !== !!group.value)

watch(visible, (open) => {
  if (!open) return
  mode.value = props.entry?.perm ?? '0644'
  user.value = ''
  group.value = ''
  error.value = ''
})

function submit() {
  if (props.busy) return
  if (invalidMode.value) {
    error.value = '权限必须是 1-4 位八进制数字（0-7777）'
    return
  }
  if (invalidUser.value || invalidGroup.value) {
    error.value = '用户名/组名只能包含字母、数字、下划线、点和短横线'
    return
  }
  if (halfOwner.value) {
    error.value = '属主与属组必须同时填写，或同时留空'
    return
  }
  error.value = ''
  emit('submit', { mode: mode.value.trim(), user: user.value.trim(), group: group.value.trim() })
}
</script>

<template>
  <UiModal
    :visible="visible"
    :title="entry ? `权限 · ${entry.name}` : '权限'"
    :width="620"
    :footer="false"
    :busy="busy"
    @cancel="visible = false"
  >
    <p v-if="entry" class="mono source">{{ entry.path }}</p>
    <UiAlert type="info" title="修改会写入快照与审计">
      权限使用八进制（例如 755、640、1777）。属主/属组留空表示不修改；填写时必须成对。
    </UiAlert>
    <div class="field">
      <label class="label" for="file-mode">权限位</label>
      <UiInput id="file-mode" v-model="mode" placeholder="0755" autocomplete="off" />
      <span class="hint">当前：{{ entry?.mode ?? '未知' }}</span>
    </div>
    <div class="field">
      <label class="label" for="file-user">属主（可选）</label>
      <UiInput id="file-user" v-model="user" placeholder="例如 www-data" autocomplete="off" />
    </div>
    <div class="field">
      <label class="label" for="file-group">属组（可选）</label>
      <UiInput id="file-group" v-model="group" placeholder="例如 www-data" autocomplete="off" />
    </div>
    <UiAlert v-if="error" type="error">{{ error }}</UiAlert>
    <div class="actions">
      <UiButton :disabled="busy" @click="visible = false">取消</UiButton>
      <UiButton type="primary" :loading="busy" :disabled="busy" @click="submit">保存</UiButton>
    </div>
  </UiModal>
</template>

<style scoped>
.source {
  margin: 0 0 var(--sp-8);
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  word-break: break-all;
}

.field {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
  margin: var(--sp-12) 0;
}

.label {
  color: var(--color-text-2);
  font-size: var(--fs-body);
}


.mono {
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
}

.actions {
  display: flex;
  justify-content: flex-end;
  gap: var(--sp-8);
  margin-top: var(--sp-16);
}
</style>
