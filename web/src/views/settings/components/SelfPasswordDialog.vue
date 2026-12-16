<script setup lang="ts">
// The users table also offers a self-service action. It calls the same endpoint
// as the account card, never the admin reset: an admin reset of yourself would
// revoke the browser session doing the reset.
import { UiModal } from '../../../components/ui'
import ChangePasswordForm from './ChangePasswordForm.vue'

defineProps<{
  visible: boolean
  username?: string
}>()

const emit = defineEmits<{
  (e: 'update:visible', value: boolean): void
  (e: 'done'): void
}>()

function close() {
  emit('update:visible', false)
}

function finished() {
  close()
  emit('done')
}
</script>

<template>
  <UiModal
    :visible="visible"
    title="修改我的密码"
    :width="480"
    :footer="false"
    :mask-closable="false"
    @cancel="close"
  >
    <ChangePasswordForm
      v-if="visible"
      :username="username"
      @cancel="close"
      @done="finished"
    />
  </UiModal>
</template>
