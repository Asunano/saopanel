<script setup lang="ts">
// The block that stands in for the transcript when no model is usable. It says
// the same three things every time, so a first-run operator has a path instead
// of a provider_not_configured string.

import { UiButton, UiSpin } from '../../../components/ui'

defineProps<{
  state:
    | 'loading'
    | 'ready'
    | 'empty'
    | 'invalid'
    | 'unavailable'
    | 'unauthorized'
    | 'forbidden'
    | 'error'
  message?: string
}>()

const emit = defineEmits<{
  (e: 'settings'): void
  (e: 'recheck'): void
  (e: 'login'): void
}>()
</script>

<template>
  <div class="guide">
    <template v-if="state === 'unauthorized'">
      <p class="guide-title">登录已失效，请重新登录</p>
      <p class="hint">重新登录后再读取模型配置；历史消息不需要重配模型。</p>
      <div class="guide-actions">
        <UiButton type="primary" @click="emit('login')">去登录</UiButton>
        <UiButton @click="emit('recheck')">重新检查</UiButton>
      </div>
    </template>
    <template v-else-if="state === 'forbidden'">
      <p class="guide-title">需要管理员权限</p>
      <p class="hint">AI 助手只对管理员开放；当前账号没有访问权限，重试不会改变这一点。</p>
    </template>
    <template v-else-if="state === 'error'">
      <p class="guide-title">读取模型配置失败</p>
      <p class="hint">{{ message || '这次没读到模型列表，不能断言 AI 模块没开。' }}</p>
      <div class="guide-actions">
        <UiButton type="primary" @click="emit('recheck')">重试</UiButton>
        <UiButton @click="emit('settings')">去模型</UiButton>
      </div>
    </template>
    <template v-else-if="state === 'invalid'">
      <p class="guide-title">模型地址不合规，去「模型」修正</p>
      <p class="hint">当前启用的模型 Base URL 不带合法的 /v1，不能对话；停用或删除后在「模型」里重新添加。</p>
      <div class="guide-actions">
        <UiButton type="primary" @click="emit('settings')">去「模型」修正</UiButton>
        <UiButton @click="emit('recheck')">重新检查</UiButton>
      </div>
    </template>
    <template v-else-if="state === 'unavailable'">
      <p class="guide-title">AI 模块未启用或不可用</p>
      <p class="hint">请先在模块配置里启用 AI，本页才能读到模型。</p>
      <div class="guide-actions">
        <UiButton type="primary" @click="emit('settings')">去模型</UiButton>
        <UiButton @click="emit('recheck')">重新检查</UiButton>
      </div>
    </template>
    <!-- The sentence names what is being read, so it stays: it is the tip of Arco's spin. -->
    <UiSpin v-else-if="state === 'loading'" tip="正在读取模型配置…" />
    <template v-else>
      <p class="guide-title">先配一个模型，再开始对话</p>
      <ol class="guide-list">
        <li>
          打开「AI助手 → 模型」，填一个 OpenAI 兼容服务的 Base URL（例如
          <code>https://api.openai.com/v1</code>）。
        </li>
        <li>填模型名与 API Key；Ollama 可以不填 Key。</li>
        <li>同一时间只有一个模型在用；保存后回到本页即可对话。</li>
      </ol>
      <div class="guide-actions">
        <UiButton type="primary" @click="emit('settings')">去配置模型</UiButton>
        <UiButton @click="emit('recheck')">我已配好，重新检查</UiButton>
      </div>
    </template>
  </div>
</template>

<style scoped>
.guide {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
  max-width: 620px;
}

.guide-title {
  margin: 0;
  font-size: var(--fs-section);
  font-weight: 600;
}

.guide-list {
  margin: 0;
  padding-left: var(--sp-24);
  color: var(--color-text-2);
  font-size: var(--fs-body);
  line-height: 1.7;
}

.guide-actions {
  display: flex;
  flex-wrap: wrap;
  gap: var(--sp-8);
}
</style>
