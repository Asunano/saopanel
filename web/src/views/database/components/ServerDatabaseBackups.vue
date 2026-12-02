<script setup lang="ts">
import { UiModal } from '../../../components/ui'
import type { DatabaseServer, ManagedDatabase } from '../../../api/database'
import ServerBackupList from './ServerBackupList.vue'

defineProps<{ server: DatabaseServer; database: ManagedDatabase }>()
const emit = defineEmits<{ close: [] }>()
</script>

<template>
  <UiModal
    :visible="true"
    :title="`备份 / 恢复 · ${database.name}`"
    :width="700"
    :footer="false"
    @cancel="emit('close')"
  >
    <ServerBackupList :server="server" :database="database" @close="emit('close')" />
  </UiModal>
</template>
