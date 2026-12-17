<script setup lang="ts">
import { UiAlert, UiButton, UiModal, UiSwitch } from '../../../components/ui'

defineProps<{
  visible: boolean
  busy: boolean
  error: string
}>()

const includeDB = defineModel<boolean>('includeDB', { default: false })
const emit = defineEmits<{
  (e: 'cancel'): void
  (e: 'create'): void
}>()
</script>

<template>
  <UiModal
    :visible="visible"
    title="创建站点备份"
    :width="520"
    :footer="false"
    @cancel="emit('cancel')"
  >
    <div class="dialog">
      <UiAlert type="info">
        备份先抓取站点配置和文件快照；开启“包含数据库”后，会先对每个已绑定数据库执行一次真实 dump。
      </UiAlert>
      <div class="field-row">
        <UiSwitch v-model="includeDB" aria-label="包含关联数据库" />
        <span>包含关联数据库</span>
      </div>
      <p class="hint">
        数据库 dump 会写入备份归档；克隆不会导入这些 dump，也不会覆盖同名数据库。
      </p>
      <UiAlert v-if="error" type="error" role="alert">{{ error }}</UiAlert>
      <div class="actions">
        <UiButton @click="emit('cancel')">取消</UiButton>
        <UiButton type="primary" :loading="busy" @click="emit('create')">开始备份</UiButton>
      </div>
    </div>
  </UiModal>
</template>

<style scoped>
.dialog {
  display: flex;
  flex-direction: column;
  gap: var(--sp-12);
}

.field-row {
  display: flex;
  align-items: center;
  gap: var(--sp-8);
}

.actions {
  display: flex;
  justify-content: flex-end;
  gap: var(--sp-8);
}

.hint {
  color: var(--color-text-3);
}
</style>
