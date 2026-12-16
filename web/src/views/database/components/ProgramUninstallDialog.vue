<script setup lang="ts">
// P9-2 §3.1.1 / M-5: the uninstall confirmation of one database program. The
// operator chooses whether the data directory survives; the typed confirmation
// repeats the program id and the agent deletes data only when keep_data=false.
// Kept out of ProgramCards.vue so the card file stays inside the line budget.
import { computed, ref } from 'vue'
import { UiAlert, UiButton, UiInput, UiModal, UiSwitch, reportError, toast } from '../../../components/ui'
import { act } from '../../../api/appstore'
import type { DatabaseProgram } from '../../../api/database'

const props = defineProps<{ visible: boolean; program: DatabaseProgram }>()
const emit = defineEmits<{
  (e: 'update:visible', value: boolean): void
  (e: 'removed'): void
}>()

const confirm = ref('')
const keepData = ref(true)
const busy = ref(false)
const valid = computed(() => confirm.value.trim() === props.program.id)

function close() {
  if (busy.value) return
  confirm.value = ''
  keepData.value = true
  emit('update:visible', false)
}

async function submit() {
  if (!valid.value) return
  busy.value = true
  try {
    // keep_data is the operator's explicit choice; the agent removes the
    // program's data directory only when it is false.
    await act('uninstall', props.program.id, {
      confirm: props.program.id,
      keep_data: keepData.value,
    })
    toast.success(`${props.program.name} 已排队卸载`)
    confirm.value = ''
    emit('removed')
  } catch (e) {
    reportError(e)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <UiModal
    :visible="visible"
    title="卸载数据库程序"
    :width="560"
    :footer="false"
    @cancel="close"
  >
    <div class="form">
      <UiAlert type="warning">
        将卸载 <strong>{{ program.name }}</strong>，删除服务与程序文件。数据目录
        <code class="mono">{{ program.data_dir || '（未登记）' }}</code>
        是否保留由下面的选择决定；删除后无法恢复，请先备份。
      </UiAlert>
      <div class="choice">
        <UiSwitch v-model="keepData" />
        <span>保留数据目录（推荐）</span>
      </div>
      <p class="hint">
        {{
          keepData
            ? '保留：数据库文件与账号留在磁盘，重新安装后可继续使用。'
            : '删除：卸载任务还会移除该程序的数据目录，无法恢复。'
        }}
      </p>
      <UiInput v-model="confirm" :placeholder="program.id" autocomplete="off" />
      <span class="hint">输入程序 ID <code>{{ program.id }}</code> 确认卸载。</span>
    </div>
    <div class="actions">
      <UiButton :disabled="busy" @click="close">取消</UiButton>
      <UiButton type="primary" status="danger" :loading="busy" :disabled="!valid" @click="submit">
        卸载程序
      </UiButton>
    </div>
  </UiModal>
</template>

<style scoped>
.form {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
}

.choice {
  display: flex;
  align-items: center;
  gap: var(--sp-8);
}

.mono {
  font-family: var(--font-mono);
  overflow-wrap: anywhere;
}

.actions {
  display: flex;
  justify-content: flex-end;
  gap: var(--sp-8);
  margin-top: var(--sp-16);
}
</style>
