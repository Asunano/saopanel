<script setup lang="ts">
import { onMounted, ref, watch } from 'vue'
import {
  createChannel,
  deleteChannel,
  describeMonitorError,
  listChannels,
  testChannel,
  updateChannel,
  type ChannelInput,
  type NotificationChannel,
} from '../../../api/monitor'
import {
  EmptyState,
  RowActions,
  Toolbar,
  UiAlert,
  UiButton,
  UiCard,
  UiSkeleton,
  UiTable,
  UiTag,
  UiTypedConfirm,
  statusColor,
  toast,
  type RowActionItem,
} from '../../../components/ui'
import ChannelModal from './ChannelModal.vue'

const props = defineProps<{ refreshKey: number }>()
// Three roots, so fallthrough attributes need an explicit target (see UiCard).
defineOptions({ inheritAttrs: false })
const channels = ref<NotificationChannel[]>([])
const loading = ref(true)
const refreshing = ref(false)
const error = ref('')
const modalOpen = ref(false)
const editing = ref<NotificationChannel | null>(null)
const saving = ref(false)
const saveError = ref('')
const testing = ref('')
const removeTarget = ref<NotificationChannel | null>(null)
const removeOpen = ref(false)
const removing = ref(false)
const removeError = ref('')

// Channels are a homogeneous list of rows; Arco's table owns the surface,
// dividers and hover, and the URL keeps its own column instead of a stacked
// card body.
const columns = [
  { title: '名称', dataIndex: 'name', slotName: 'name' },
  { title: '类型', dataIndex: 'kind', slotName: 'kind', width: 110 },
  { title: '地址', dataIndex: 'url', slotName: 'url' },
  { title: '状态', dataIndex: 'enabled', slotName: 'enabled', width: 90 },
  { title: '操作', slotName: 'actions', width: 90 },
]

function rowActions(channel: NotificationChannel): RowActionItem[] {
  return [
    {
      key: 'test',
      label: testing.value === channel.id ? '测试中…' : '测试',
      disabled: !channel.enabled || testing.value === channel.id,
    },
    { key: 'edit', label: '编辑' },
    { key: 'delete', label: '删除', danger: true, dividerBefore: true },
  ]
}

function act(channel: NotificationChannel, key: string) {
  if (key === 'test') void test(channel)
  else if (key === 'edit') openEdit(channel)
  else if (key === 'delete') askRemove(channel)
}

async function load() {
  loading.value = !channels.value.length
  refreshing.value = true
  try {
    channels.value = await listChannels()
    error.value = ''
  } catch (e) {
    error.value = describeMonitorError(e)
  } finally {
    loading.value = false
    refreshing.value = false
  }
}

function openCreate() {
  editing.value = null
  saveError.value = ''
  modalOpen.value = true
}

function openEdit(channel: NotificationChannel) {
  editing.value = channel
  saveError.value = ''
  modalOpen.value = true
}

async function submit(input: ChannelInput) {
  saving.value = true
  try {
    if (editing.value) await updateChannel(editing.value.id, input)
    else await createChannel(input)
    toast.success(editing.value ? '通知渠道已更新' : '通知渠道已创建')
    modalOpen.value = false
    await load()
  } catch (e) {
    saveError.value = describeMonitorError(e)
  } finally {
    saving.value = false
  }
}

async function test(channel: NotificationChannel) {
  testing.value = channel.id
  try {
    await testChannel(channel.id)
    toast.success(`测试通知已发送到 ${channel.name}`)
  } catch (e) {
    toast.error(describeMonitorError(e))
  } finally {
    testing.value = ''
  }
}

function askRemove(channel: NotificationChannel) {
  removeTarget.value = channel
  removeError.value = ''
  removeOpen.value = true
}

async function remove(typed: string) {
  if (!removeTarget.value) return
  removing.value = true
  try {
    await deleteChannel(removeTarget.value.id, typed)
    toast.success('通知渠道已删除')
    removeOpen.value = false
    await load()
  } catch (e) {
    removeError.value = describeMonitorError(e)
  } finally {
    removing.value = false
  }
}

onMounted(load)
watch(() => props.refreshKey, load)
</script>

<template>
  <!-- The card, the channel dialog and the typed confirm are three roots, so Vue
       drops fallthrough attributes on a fragment: the tab panel's id, role and
       aria-labelledby (MonitorAlertsTab) used to reach nothing and the tab's
       aria-controls pointed at an element that did not exist. -->
  <UiCard v-bind="$attrs" title="通知渠道">
    <Toolbar>
      <template #start>
        <UiButton type="primary" size="small" @click="openCreate">新建渠道</UiButton>
        <UiButton size="small" :loading="loading || refreshing" @click="load">刷新</UiButton>
      </template>
      <template #context>
        <span class="hint">阈值触发时发送 webhook；站内事件始终保留。</span>
      </template>
      <template #end>
        <span class="hint">支持 HTTPS 和 loopback HTTP</span>
      </template>
    </Toolbar>
    <UiAlert v-if="error" type="error" title="通知渠道读取失败">
      {{ error }}
      <template #action>
        <UiButton size="small" @click="load">重试</UiButton>
      </template>
    </UiAlert>

    <UiSkeleton v-if="loading && !channels.length" :animation="true" />
    <UiTable
      v-else-if="channels.length"
      class="channel-table"
      :data="channels"
      :columns="columns"
      :pagination="false"
      :scroll="{ x: 620 }"
      :loading="loading || refreshing"
      row-key="id"
      stripe
    >
      <template #name="{ record: channel }">
        <strong>{{ channel.name }}</strong>
      </template>
      <template #kind="{ record: channel }">
        <UiTag size="small" color="arcoblue">{{ channel.kind }}</UiTag>
      </template>
      <template #url="{ record: channel }">
        <code class="url">{{ channel.url }}</code>
      </template>
      <template #enabled="{ record: channel }">
        <UiTag size="small" :color="statusColor(channel.enabled ? 'success' : 'neutral')">
          {{ channel.enabled ? '启用' : '停用' }}
        </UiTag>
      </template>
      <template #actions="{ record: channel }">
        <RowActions
          :actions="rowActions(channel)"
          :max-visible="2"
          @action="act(channel, $event)"
        />
      </template>
    </UiTable>
    <EmptyState
      v-else-if="!loading && !error"
      title="还没有通知渠道"
      reason="不配置渠道也可以使用站内告警事件；需要外部提醒时再添加 webhook。"
      next="新建渠道后，可以在规则里选择它。"
      cta="新建渠道"
      @action="openCreate"
    />
  </UiCard>

  <ChannelModal
    v-model:visible="modalOpen"
    :channel="editing"
    :busy="saving"
    :error="saveError"
    @submit="submit"
  />
  <UiTypedConfirm
    v-model:visible="removeOpen"
    title="删除通知渠道"
    :expected="removeTarget?.name ?? ''"
    :description="`删除 ${removeTarget?.name ?? ''} 后，引用它的规则将只保留站内事件。`"
    confirm-label="删除渠道"
    :busy="removing"
    :error="removeError"
    danger
    @confirm="remove"
  />
</template>

<style scoped>
.channel-table {
  min-width: 0;
  margin-top: var(--sp-12);
}

.url {
  display: block;
  overflow: hidden;
  color: var(--color-text-3);
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
  text-overflow: ellipsis;
  white-space: nowrap;
}
</style>
