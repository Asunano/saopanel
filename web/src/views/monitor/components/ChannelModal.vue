<script setup lang="ts">
import { computed, nextTick, reactive, ref, watch } from 'vue'
import type { ChannelInput, NotificationChannel } from '../../../api/monitor'
import {
  UiAlert,
  UiButton,
  UiForm,
  UiFormItem,
  UiInput,
  UiModal,
  UiSwitch,
} from '../../../components/ui'
import { validateWebhookUrl } from '../channelUrl'

const props = defineProps<{
  channel?: NotificationChannel | null
  busy?: boolean
  error?: string
}>()
const visible = defineModel<boolean>('visible', { required: true })
const emit = defineEmits<{ (e: 'submit', input: ChannelInput): void }>()
const name = ref('')
const url = ref('')
const enabled = ref(true)
const formRef = ref<InstanceType<typeof UiForm> | null>(null)

// a-form requires a model. The fields are bound one by one, so the model is the object holding the
// same refs; each form item names its field so Arco can read and validate the matching value.
const form = reactive({ name, url, enabled })
const rules = computed(() => ({
  name: [
    {
      validator: (value: unknown, callback: (error?: string) => void) => {
        const name = typeof value === 'string' ? value.trim() : ''
        if (!name) return callback('请填写渠道名称')
        if ([...name].length > 80) return callback('渠道名称最多 80 个字符')
        callback(undefined)
      },
    },
  ],
  url: [
    {
      validator: (value: unknown, callback: (error?: string) => void) => {
        const raw = typeof value === 'string' ? value.trim() : ''
        if (!raw && props.channel) return callback(undefined)
        if (!raw) return callback('请输入 Webhook URL')
        callback(validateWebhookUrl(raw) || undefined)
      },
    },
  ],
}))

watch([visible, () => props.channel], ([open]) => {
  if (!open) return
  name.value = props.channel?.name ?? ''
  // The list/detail API only returns a masked URL; never round-trip the mask
  // into an update. An empty field asks the backend to keep the stored URL.
  url.value = ''
  enabled.value = props.channel?.enabled ?? true
  void nextTick(() => formRef.value?.clearValidate())
})

async function submit() {
  if (await formRef.value?.validate()) return
  emit('submit', {
    name: name.value.trim(),
    kind: 'webhook',
    url: url.value.trim(),
    enabled: enabled.value,
  })
}
</script>

<template>
  <UiModal
    :visible="visible"
    :title="channel ? '编辑通知渠道' : '新建通知渠道'"
    :width="560"
    :busy="busy"
    @cancel="!busy && (visible = false)"
  >
    <UiAlert v-if="error" type="error" title="渠道无法保存">
      {{ error }}
    </UiAlert>
    <UiAlert type="info">
      Webhook 接收 JSON：kind=alert、event、channel、sent_at。HTTP 只允许 loopback，公网必须 HTTPS。
      <template v-if="channel">
        当前地址：<code>{{ channel.url }}</code>；留空保存将保留当前 Webhook URL。
      </template>
    </UiAlert>
    <UiForm ref="formRef" :model="form" :rules="rules" layout="vertical" @submit.prevent>
      <UiFormItem field="name" label="名称" required>
        <UiInput v-model="name" placeholder="例如：运维群机器人" :max-length="80" />
      </UiFormItem>
      <UiFormItem field="url" label="Webhook URL" :required="!channel">
        <UiInput
          v-model="url"
          :placeholder="channel ? '留空保留当前 Webhook URL' : 'https://hooks.example.com/saop'"
        />
      </UiFormItem>
      <UiFormItem field="enabled" label="启用">
        <UiSwitch v-model="enabled" />
      </UiFormItem>
    </UiForm>
    <template #footer>
      <div class="actions">
        <UiButton :disabled="busy" @click="visible = false">取消</UiButton>
        <UiButton type="primary" :loading="busy" @click="submit">保存渠道</UiButton>
      </div>
    </template>
  </UiModal>
</template>

<style scoped>
.actions {
  display: flex;
  justify-content: flex-end;
  gap: var(--sp-8);
  margin-top: var(--sp-16);
}
</style>
