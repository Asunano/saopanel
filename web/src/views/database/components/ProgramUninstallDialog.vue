<script setup lang="ts">
// P9-2 §3.1.1 / M-5: the uninstall confirmation of one database program. The
// operator chooses whether the data directory survives; the typed confirmation
// repeats the program id and the agent deletes data only when keep_data=false.
// Shared UiTypedConfirm owns the typed gate, busy close guard and footer.
import { computed, ref, watch } from 'vue'
import { UiSwitch, UiTypedConfirm, reportError, toast } from '../../../components/ui'
import { act } from '../../../api/appstore'
import type { DatabaseProgram } from '../../../api/database'

const props = defineProps<{ program: DatabaseProgram }>()
const visible = defineModel<boolean>('visible', { required: true })
const emit = defineEmits<{
  (e: 'removed'): void
}>()

const keepData = ref(true)
const busy = ref(false)
const description = computed(
  () =>
    `将卸载「${props.program.name}」，删除服务与程序文件。数据目录 ${props.program.data_dir || '（未登记）'} ` +
    '是否保留由下面的选择决定；删除后无法恢复，请先备份。',
)

watch(visible, (open) => {
  if (open) {
    keepData.value = true
    busy.value = false
  }
})

function close() {
  if (busy.value) return
  keepData.value = true
  visible.value = false
}

async function submit() {
  if (busy.value) return
  busy.value = true
  try {
    // keep_data is the operator's explicit choice; the agent removes the
    // program's data directory only when it is false.
    await act('uninstall', props.program.id, {
      confirm: props.program.id,
      keep_data: keepData.value,
    })
    toast.success(`${props.program.name} 已排队卸载`)
    visible.value = false
    emit('removed')
  } catch (e) {
    reportError(e)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <UiTypedConfirm
    v-model:visible="visible"
    title="卸载数据库程序"
    :expected="program.id"
    :description="description"
    confirm-label="卸载程序"
    danger
    :busy="busy"
    @confirm="submit"
    @cancel="close"
  >
    <div class="choice">
      <UiSwitch v-model="keepData" :disabled="busy" />
      <span>保留数据目录（推荐）</span>
    </div>
    <p class="hint">
      {{
        keepData
          ? '保留：数据库文件与账号留在磁盘，重新安装后可继续使用。'
          : '删除：卸载任务还会移除该程序的数据目录，无法恢复。'
      }}
    </p>
  </UiTypedConfirm>
</template>

<style scoped>
.choice {
  display: flex;
  align-items: center;
  gap: var(--sp-8);
  margin-top: var(--sp-12);
}

.hint {
  margin: var(--sp-8) 0 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  line-height: 1.6;
}
</style>
