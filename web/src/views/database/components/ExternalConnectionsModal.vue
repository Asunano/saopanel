<script setup lang="ts">
// External connections are the only "multiple" databases the panel keeps: rows
// the operator connected from an existing MariaDB/MySQL or PostgreSQL server
// (adopted or readonly), never managed app-store instances. The old footer
// disclosure became this modal; the row operations are DatabaseServers' own.
import { ref } from 'vue'
import { UiAlert, UiButton, UiModal } from '../../../components/ui'
import DatabaseServers from './DatabaseServers.vue'

defineProps<{ visible: boolean }>()
const emit = defineEmits<{
  (e: 'update:visible', value: boolean): void
  (e: 'changed'): void
}>()

const serversRef = ref<InstanceType<typeof DatabaseServers> | null>(null)

function close() {
  emit('update:visible', false)
}

function connect() {
  serversRef.value?.openAdopt()
}
</script>

<template>
  <UiModal
    :visible="visible"
    title="外部数据库连接"
    :width="960"
    :footer="false"
    @cancel="close"
  >
    <div class="external">
      <UiAlert type="info">
        连接已有外部 MariaDB / MySQL 或 PostgreSQL 实例：adopted 可管理，readonly 只读。面板不创建额外托管实例；多个外部实例由你用 Docker 自行管理。连接后可在这里查看数据库、账号与备份，或断开连接。
      </UiAlert>

      <div class="actions">
        <UiButton type="primary" @click="connect">连接外部数据库</UiButton>
      </div>

      <div class="surface">
        <DatabaseServers
          ref="serversRef"
          show-adopt
          hide-adopt-action
          :filter-modes="['adopted', 'readonly']"
          @changed="emit('changed')"
        />
      </div>
    </div>
  </UiModal>
</template>

<style scoped>
.external {
  display: flex;
  flex-direction: column;
  gap: var(--sp-12);
}

.actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.surface {
  display: flex;
  height: 60vh;
  min-width: 0;
  min-height: var(--size-320);
}

.surface > * {
  flex: 1 1 auto;
  min-width: 0;
  min-height: 0;
}
</style>
