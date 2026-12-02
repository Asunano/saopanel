<script setup lang="ts">
import { computed } from 'vue'
import type { NginxAdoptResult } from '../../../api/takeover'
import {
  EmptyState,
  StatusTag,
  UiAlert,
  UiButton,
  UiCard,
  UiInput,
} from '../../../components/ui'
import TakeoverRollbackNote from './TakeoverRollbackNote.vue'

const props = defineProps<{
  plan: NginxAdoptResult | null
  busy: boolean
  error: string
  canApply: boolean
}>()

const emit = defineEmits<{ (e: 'apply'): void }>()
const confirm = defineModel<string>('confirm', { required: true })

const confirmMatches = computed(
  () =>
    !!props.plan &&
    confirm.value.trim().toLowerCase() === props.plan.hostname.toLowerCase(),
)
const failed = computed(() => props.plan?.state === 'failed')
</script>

<template>
  <UiCard :bordered="false">
    <div class="section-head">
      <div>
        <h2 class="section-title">3 应用 / 回滚</h2>
        <p class="hint">只使用预演返回的 plan token；主机名完全一致才会启用应用按钮。</p>
      </div>
      <StatusTag
        v-if="plan?.applied"
        tone="success"
        text="已接管"
        dot
      />
      <StatusTag
        v-else-if="plan?.rolled_back"
        tone="warning"
        text="已自动回滚"
        dot
      />
      <StatusTag
        v-else-if="failed"
        tone="danger"
        text="应用失败"
        dot
      />
      <StatusTag
        v-else-if="plan"
        tone="warning"
        text="待应用"
        dot
      />
    </div>

    <UiAlert v-if="error" type="error" title="应用失败">
      {{ error }}
    </UiAlert>

    <EmptyState
      v-if="!plan"
      kind="empty"
      title="还没有可应用的计划"
      reason="应用阶段只接受由预演生成且仍在有效期内的 plan token。"
      next="先在上一步生成预演计划，再回来输入主机名。"
    />
    <UiAlert v-else-if="!plan.changed" type="info">
      预演没有发现需要变更的配置，无需应用。可以重新预演确认宿主状态。
    </UiAlert>
    <template v-else-if="plan.applied">
      <UiAlert type="success" title="接管已应用">
        Nginx 配置已写入并通过 <code>nginx -t</code>，随后完成 reload。
      </UiAlert>
      <div class="result-grid">
        <div class="fact">
          <span>applied</span>
          <StatusTag :tone="plan.applied ? 'success' : 'neutral'" :text="String(plan.applied)" />
        </div>
        <div class="fact">
          <span>reloaded</span>
          <StatusTag :tone="plan.reloaded ? 'success' : 'warning'" :text="String(plan.reloaded)" />
        </div>
        <div class="fact">
          <span>rolled_back</span>
          <StatusTag :tone="plan.rolled_back ? 'warning' : 'neutral'" :text="String(plan.rolled_back)" />
        </div>
      </div>
      <div v-if="plan.test_output" class="block">
        <strong>nginx -t 输出</strong>
        <pre class="scroll-pre mono">{{ plan.test_output }}</pre>
      </div>
      <div v-if="plan.reload_output" class="block">
        <strong>reload 输出</strong>
        <pre class="scroll-pre mono">{{ plan.reload_output }}</pre>
      </div>
      <TakeoverRollbackNote
        :backup-target="plan.backup_target"
        :rolled-back="plan.rolled_back"
        :failed="failed"
        :applied="plan.applied"
      />
    </template>
    <template v-else-if="plan.rolled_back || failed">
      <UiAlert
        :type="plan.rolled_back ? 'warning' : 'error'"
        :title="plan.rolled_back ? '配置已自动回滚' : '应用失败且未确认回滚'"
      >
        {{
          plan.rolled_back
            ? 'agent 已恢复接管前的配置并重新 reload；请核对下面的输出后再重新预演。'
            : 'agent 未能确认回滚结果，请立即人工检查 Nginx 配置与备份目录。'
        }}
      </UiAlert>
      <div class="result-grid">
        <div class="fact">
          <span>applied</span>
          <StatusTag :tone="plan.applied ? 'success' : 'neutral'" :text="String(plan.applied)" />
        </div>
        <div class="fact">
          <span>reloaded</span>
          <StatusTag :tone="plan.reloaded ? 'success' : 'warning'" :text="String(plan.reloaded)" />
        </div>
        <div class="fact">
          <span>rolled_back</span>
          <StatusTag :tone="plan.rolled_back ? 'success' : 'danger'" :text="String(plan.rolled_back)" />
        </div>
      </div>
      <div v-if="plan.test_output" class="block">
        <strong>nginx -t 输出</strong>
        <pre class="scroll-pre mono">{{ plan.test_output }}</pre>
      </div>
      <div v-if="plan.reload_output" class="block">
        <strong>reload 输出</strong>
        <pre class="scroll-pre mono">{{ plan.reload_output }}</pre>
      </div>
      <TakeoverRollbackNote
        :backup-target="plan.backup_target"
        :rolled-back="plan.rolled_back"
        :failed="failed"
        :applied="false"
      />
    </template>
    <template v-else>
      <UiAlert type="warning" title="确认后写入">
        应用会写入面板 include 与宿主 Nginx 配置、创建软链并 reload。请输入主机名
        <code class="mono">{{ plan.hostname }}</code> 确认。
      </UiAlert>
      <label class="field">
        <span>输入主机名确认</span>
        <UiInput
          v-model="confirm"
          :placeholder="plan.hostname"
          autocomplete="off"
          :disabled="busy"
          @keyup.enter="canApply && emit('apply')"
        />
        <span class="hint">
          {{
            confirmMatches
              ? '主机名一致；仅当 plan token 仍有效时可以应用。'
              : '只有输入与预演结果完全一致的主机名，“应用接管”按钮才会启用。'
          }}
        </span>
      </label>
      <UiAlert v-if="!plan.plan_token" type="warning">
        预演结果缺少 plan token，当前不能应用；请回到上一步重新预演。
      </UiAlert>
      <div class="apply-actions">
        <UiButton
          type="primary"
          status="danger"
          :loading="busy"
          :disabled="!canApply"
          @click="emit('apply')"
        >
          应用接管
        </UiButton>
      </div>
      <TakeoverRollbackNote
        :backup-target="plan.backup_target"
        :failed="failed"
        :applied="false"
      />
    </template>
  </UiCard>
</template>

<style scoped>
.section-head,
.fact,
.apply-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.section-head {
  justify-content: space-between;
}

.section-title {
  margin: 0;
  font-size: var(--fs-section);
  font-weight: 600;
}

.result-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(160px, 1fr));
  gap: var(--sp-8);
  margin: var(--sp-12) 0;
}

.fact {
  justify-content: space-between;
  padding: var(--sp-8) var(--sp-12);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-large);
  background: var(--color-fill-1);
}

.fact > span:first-child {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}

.field {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
  margin: var(--sp-12) 0;
  color: var(--color-text-2);
  font-size: var(--fs-hint);
}

.block {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
  margin-top: var(--sp-12);
}

.scroll-pre {
  box-sizing: border-box;
  width: 100%;
  max-width: 100%;
  max-height: var(--size-220);
  margin: 0;
  padding: var(--sp-12);
  overflow: auto;
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-large);
  background: var(--color-fill-1);
  font-size: var(--fs-hint);
  white-space: pre;
}

.apply-actions {
  margin: var(--sp-12) 0;
}

.mono {
  overflow-wrap: anywhere;
  font-family: var(--font-mono);
}

.hint {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>
