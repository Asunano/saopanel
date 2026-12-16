<script setup lang="ts">
import { reactive, ref, watch } from 'vue'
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
const localError = ref('')

// a-form requires a model. The fields are bound one by one, so the model is the object holding the
// same refs: no form item declares a `field`, so Arco never reads a value from it (it would only
// look one up by path), and the v-model bindings keep writing to the refs they always wrote to.
const form = reactive({ name, url, enabled })

watch([visible, () => props.channel], ([open]) => {
  if (!open) return
  localError.value = ''
  name.value = props.channel?.name ?? ''
  // The list/detail API only returns a masked URL; never round-trip the mask
  // into an update. An empty field asks the backend to keep the stored URL.
  url.value = ''
  enabled.value = props.channel?.enabled ?? true
})

function submit() {
  if (!name.value.trim()) {
    localError.value = '请填写渠道名称'
    return
  }
  const nextURL = url.value.trim()
  if (!props.channel && !/^https?:\/\//.test(nextURL)) {
    localError.value = 'URL 必须以 https:// 开头；HTTP 仅允许 loopback 测试地址'
    return
  }
  if (props.channel && nextURL && !/^https?:\/\//.test(nextURL)) {
    localError.value = 'URL 必须以 https:// 开头；HTTP 仅允许 loopback 测试地址'
    return
  }
  emit('submit', {
    name: name.value.trim(),
    kind: 'webhook',
    url: nextURL,
    enabled: enabled.value,
  })
}
</script>

<template>
  <UiModal
    :visible="visible"
    :title="channel ? '编辑通知渠道' : '新建通知渠道'"
    :width="560"
    :footer="false"
    :mask-closable="!busy"
    @cancel="!busy && (visible = false)"
  >
    <UiAlert v-if="error || localError" type="error" title="渠道无法保存">
      {{ error || localError }}
    </UiAlert>
    <UiAlert type="info">
      Webhook 接收 JSON：kind=alert、event、channel、sent_at。HTTP 只允许 loopback，公网必须 HTTPS。
      <template v-if="channel">
        当前地址：<code>{{ channel.url }}</code>；留空保存将保留当前 Webhook URL。
      </template>
    </UiAlert>
    <UiForm :model="form" layout="vertical">
      <UiFormItem label="名称" required>
        <UiInput v-model="name" placeholder="例如：运维群机器人" :max-length="80" />
      </UiFormItem>
      <UiFormItem label="Webhook URL" :required="!channel">
        <UiInput
          v-model="url"
          :placeholder="channel ? '留空保留当前 Webhook URL' : 'https://hooks.example.com/saop'"
        />
      </UiFormItem>
      <UiFormItem label="启用">
        <UiSwitch v-model="enabled" />
      </UiFormItem>
    </UiForm>
    <div class="actions">
      <UiButton :disabled="busy" @click="visible = false">取消</UiButton>
      <UiButton type="primary" :loading="busy" @click="submit">保存渠道</UiButton>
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
</style>
