<script setup lang="ts">
// Model configuration for the assistant: channels first, models under them.
// One channel owns the key and endpoint, so "fetch the list and add five
// models" asks for the credential once; each model keeps its own knobs.
import { computed, onMounted, ref, watch } from 'vue'
import {
  SettingsSection,
  UiAlert,
  UiButton,
  UiEmpty,
  UiSkeleton,
  reportError,
  toast,
} from '../../../components/ui'
import {
  deleteChannel,
  deleteModel,
  listChannels,
  updateModel,
  type AiChannel,
  type AiModel,
} from '../../../api/ai'
import { session } from '../../../state'
import ChannelCard from './ChannelCard.vue'
import ChannelDialog from './ChannelDialog.vue'
import ModelPickerDialog from './ModelPickerDialog.vue'
import ModelSettingsModal from './ModelSettingsModal.vue'

const channels = ref<AiChannel[]>([])
const activeId = ref('')
const loading = ref(true)
const error = ref('')
const busyId = ref('')

const channelDialog = ref(false)
const editing = ref<AiChannel | null>(null)
const picker = ref(false)
const picking = ref<AiChannel | null>(null)
const paramsVisible = ref(false)
const paramsModel = ref<AiModel | null>(null)

const totalModels = computed(() =>
  channels.value.reduce((sum, channel) => sum + channel.models.length, 0),
)

async function load() {
  loading.value = true
  try {
    const out = await listChannels()
    channels.value = out.channels
    activeId.value = out.active_model_id
    error.value = ''
  } catch (e) {
    channels.value = []
    activeId.value = ''
    error.value = e instanceof Error ? e.message : '读取模型配置失败'
  } finally {
    loading.value = false
  }
}

function openAdd() {
  editing.value = null
  channelDialog.value = true
}

function openEdit(channel: AiChannel) {
  editing.value = channel
  channelDialog.value = true
}

function openPicker(channel: AiChannel) {
  picking.value = channel
  picker.value = true
}

function openParams(model: AiModel) {
  paramsModel.value = model
  paramsVisible.value = true
}

async function onSaved() {
  await load()
}

async function toggle(model: AiModel, enabled: boolean) {
  if (busyId.value) return
  busyId.value = model.id
  try {
    await updateModel(model.id, { enabled })
    await load()
  } catch (e) {
    reportError(e)
  } finally {
    busyId.value = ''
  }
}

async function removeModel(model: AiModel) {
  if (busyId.value) return
  busyId.value = model.id
  try {
    await deleteModel(model.id)
    toast.success('模型已删除')
    await load()
  } catch (e) {
    reportError(e)
  } finally {
    busyId.value = ''
  }
}

async function removeChannel(channel: AiChannel) {
  if (busyId.value) return
  busyId.value = channel.id
  try {
    await deleteChannel(channel.id)
    toast.success('渠道已删除')
    await load()
  } catch (e) {
    reportError(e)
  } finally {
    busyId.value = ''
  }
}

onMounted(async () => {
  if (session.twoFactorSetupRequired || session.user?.role !== 'admin') {
    loading.value = false
    return
  }
  await load()
})

watch(
  () => session.twoFactorSetupRequired,
  (blocked) => {
    if (!blocked && session.user?.role === 'admin') void load()
  },
)
</script>

<template>
  <div class="ai-model-stack">
    <SettingsSection
      id="ai-models"
      title="AI 模型"
      description="按渠道保存 Key 与地址，一个渠道下可以放多个模型；同一时间只有一个模型在用。"
      :show-footer="false"
    >
      <template #header>
        <UiButton type="primary" @click="openAdd">添加模型提供商</UiButton>
      </template>

      <UiAlert v-if="error" type="error" title="读取失败">
        {{ error }}
        <template #action>
          <UiButton size="small" @click="load">重试</UiButton>
        </template>
      </UiAlert>

      <UiSkeleton v-else-if="loading" :animation="true" />

      <div v-else-if="channels.length === 0" class="empty">
        <UiEmpty description="还没有渠道。填一个 OpenAI 兼容服务，就能拉取模型列表并多选添加。" />
        <UiButton type="primary" @click="openAdd">添加模型提供商</UiButton>
      </div>

      <div v-else class="channel-list">
        <p class="summary">
          共 {{ channels.length }} 个渠道、{{ totalModels }} 个模型；开启一个模型会关掉其余模型。
        </p>
        <ChannelCard
          v-for="channel in channels"
          :key="channel.id"
          :channel="channel"
          :active-id="activeId"
          :busy="busyId !== ''"
          @add-models="openPicker(channel)"
          @edit="openEdit(channel)"
          @remove="removeChannel(channel)"
          @params="openParams"
          @toggle="toggle"
          @remove-model="removeModel"
        />
      </div>
    </SettingsSection>

    <ChannelDialog
      v-model:visible="channelDialog"
      :channel="editing"
      @saved="onSaved"
    />

    <ModelPickerDialog
      v-model:visible="picker"
      :channel="picking"
      @saved="onSaved"
    />

    <ModelSettingsModal
      v-model:visible="paramsVisible"
      :model="paramsModel"
      @saved="onSaved"
    />
  </div>
</template>

<style scoped>
.ai-model-stack {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-16);
}

.channel-list {
  display: flex;
  flex-direction: column;
  gap: var(--sp-12);
  margin-top: var(--sp-4);
}

.summary {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.empty {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: var(--sp-8);
}
</style>
