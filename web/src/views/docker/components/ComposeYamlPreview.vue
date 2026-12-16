<script setup lang="ts">
// P11: a read-only local preview of the YAML being composed. It never gates the
// save: the agent's validator is the authority, and this panel says so.
import { computed } from 'vue'
import { UiAlert } from '../../../components/ui'
import { previewCompose } from '../composeDraft'

const props = defineProps<{ yaml: string; projectDir: string }>()
const preview = computed(() => previewCompose(props.yaml, props.projectDir))
</script>

<template>
  <section class="preview" aria-label="Compose 本地预览">
    <p class="preview-title">
      本地预览 <span>保存仍由 agent 校验；privileged、host 网络、docker.sock 等风险配置只提示，不会阻止保存</span>
    </p>
    <p>
      <span class="label">服务</span>
      <span>{{ preview.services.length ? preview.services.join('、') : '未识别' }}</span>
    </p>
    <p v-if="preview.networks.length">
      <span class="label">顶层网络</span>
      <span>{{ preview.networks.join('、') }}</span>
    </p>
    <div v-if="preview.binds.length" class="binds">
      <p v-for="bind in preview.binds" :key="bind.source + bind.target" class="bind">
        <code>{{ bind.source }}</code>
        <span>→</span>
        <code>{{ bind.resolved }}</code>
        <span v-if="bind.target" class="hint">（容器 {{ bind.target }}）</span>
      </p>
    </div>
    <UiAlert
      v-if="preview.warnings.length"
      type="warning"
      title="风险提示（不会阻止保存）"
    >
      <ul class="warnings">
        <li
          v-for="item in preview.warnings"
          :key="`${item.service}|${item.key}|${item.message}`"
        >
          <span v-if="item.service" class="service">{{ item.service }}</span>
          <code>{{ item.key }}</code>
          <span>{{ item.message }}</span>
        </li>
      </ul>
    </UiAlert>
  </section>
</template>

<style scoped>
.preview {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-4);
  padding: var(--sp-8);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-medium);
  background: var(--color-fill-1);
  font-size: var(--fs-hint);
}

.preview p {
  margin: 0;
}

.preview-title {
  color: var(--color-text-2);
  font-weight: 600;
}

.preview-title span,
.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
  font-weight: 400;
}

.label {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.binds,
.bind {
  display: flex;
  min-width: 0;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-4);
}

.binds {
  flex-direction: column;
  align-items: stretch;
}

.bind code {
  overflow-wrap: anywhere;
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
}

.warnings {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
  margin: 0;
  padding-left: var(--sp-16);
}

.warnings li {
  overflow-wrap: anywhere;
}

.service {
  margin-right: var(--sp-4);
  font-weight: 600;
}

.warnings code {
  margin-right: var(--sp-4);
  font-family: var(--font-mono);
  font-size: var(--fs-hint);
}
</style>
