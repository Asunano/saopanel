<script setup lang="ts">
import type { Site } from '../../../api/site'
import { UiModal } from '../../../components/ui'
import TrashList from './TrashList.vue'

const visible = defineModel<boolean>('visible', { required: true })
const emit = defineEmits<{
  (e: 'restored', site: Site): void
  (e: 'purged'): void
}>()
</script>

<template>
  <UiModal :visible="visible" title="回收站" :width="900" :footer="false" @cancel="visible = false">
    <TrashList
      v-if="visible"
      @restored="emit('restored', $event)"
      @purged="emit('purged')"
    />
  </UiModal>
</template>
