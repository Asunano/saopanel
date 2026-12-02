<script setup lang="ts">
import { computed } from 'vue'
import type { NginxAdoptResult } from '../../../api/takeover'
import {
  EmptyState,
  StatusTag,
  UiAlert,
  UiButton,
  UiCard,
  UiDescriptions,
  type StatusTone,
} from '../../../components/ui'

const props = defineProps<{
  plan: NginxAdoptResult | null
  previewing: boolean
  error: string
  canPreview: boolean
  probed: boolean
  nginxAvailable: boolean
  nginxManaged: boolean
  stateText: string
  stateTone: StatusTone
}>()

const emit = defineEmits<{ (e: 'preview'): void }>()

const planRows = computed(() => {
  const plan = props.plan
  if (!plan) return []
  return [
    { label: '主机', value: plan.hostname || '—' },
    { label: '状态', value: props.stateText },
    {
      label: 'Nginx',
      value: [plan.nginx_bin, plan.nginx_version].filter(Boolean).join(' · ') || '—',
    },
    { label: '主配置', value: plan.conf_path || '—' },
    { label: 'Include', value: plan.include_path || '—' },
    {
      label: '软链',
      value: plan.symlink_path
        ? `${plan.symlink_path} → ${plan.symlink_target || '—'}`
        : plan.symlink_ok
          ? '已就绪'
          : '未配置',
    },
    { label: '宿主 include', value: plan.host_include ? '已存在' : '未发现' },
    { label: '面板管理', value: plan.managed_by_panel ? '是' : '否' },
    { label: '计划变更', value: plan.changed ? '需要写入' : '无变更' },
    { label: '备份目标', value: plan.backup_target || '—' },
    { label: '配置校验', value: plan.body_ok ? '正常' : '待处理' },
  ]
})
</script>

<template>
  <UiCard :bordered="false">
    <div class="section-head">
      <div>
        <h2 class="section-title">2 预演接管</h2>
        <p class="hint">只读取宿主配置并生成计划，不写入文件；应用必须在下一步输入主机名。</p>
      </div>
      <StatusTag v-if="plan" :tone="stateTone" :text="stateText" dot />
    </div>

    <EmptyState
      v-if="!probed"
      kind="empty"
      title="等待检测结果"
      reason="检测阶段还没有返回宿主运行时，暂不能生成接管计划。"
      next="完成上一步的只读探测后，这里会显示预演入口。"
    />
    <UiAlert v-else-if="nginxManaged" type="success" title="面板已管理">
      面板已管理，无需接管。重新探测可确认当前状态。
    </UiAlert>
    <EmptyState
      v-else-if="!nginxAvailable"
      kind="empty"
      title="未检测到可用的 Nginx"
      reason="宿主探测没有返回 available 的 Nginx，无法生成接管计划。"
      next="安装或启动 Nginx 后回到上一步点击“重新探测”。"
    />
    <template v-else>
      <UiAlert type="warning" title="应用影响">
        应用会写入宿主 Nginx 配置并 reload，已有连接可能短暂中断；预演阶段不会写入任何文件。
      </UiAlert>

      <div class="preview-actions">
        <span class="hint">
          {{
            plan
              ? '计划可能因宿主配置变化而失效；应用前可重新预演。'
              : '生成预演会读取主配置、include、软链、备份路径与 diff。'
          }}
        </span>
        <UiButton :loading="previewing" :disabled="!canPreview" @click="emit('preview')">
          {{ plan ? '重新预演' : '生成预演' }}
        </UiButton>
      </div>

      <UiAlert v-if="error" type="error" title="预演失败">
        {{ error }}
      </UiAlert>
      <UiAlert v-else-if="!canPreview" type="info">
        当前没有可用的 Nginx 或面板已接管，暂不能生成预演。
      </UiAlert>

      <template v-if="plan">
        <UiDescriptions
          :data="planRows"
          :column="{ xs: 1, sm: 1, md: 2, lg: 2, xl: 2, xxl: 2 }"
        />

        <UiAlert
          v-for="(warning, index) in plan.warnings || []"
          :key="`${index}-${warning}`"
          type="warning"
        >
          {{ warning }}
        </UiAlert>

        <div v-if="plan.steps?.length" class="block">
          <strong>执行步骤</strong>
          <ol class="steps">
            <li v-for="step in plan.steps" :key="step">{{ step }}</li>
          </ol>
        </div>

        <div v-if="plan.diff" class="block">
          <div class="block-head">
            <strong>配置差异</strong>
            <span class="hint">预演 diff 仅供核对。</span>
          </div>
          <pre class="scroll-pre mono">{{ plan.diff }}</pre>
        </div>
        <UiAlert v-else-if="plan.changed" type="warning">
          agent 报告需要变更，但没有返回 diff；请结合主配置与步骤核对后再应用。
        </UiAlert>
        <UiAlert v-else-if="!plan.applied && !plan.rolled_back" type="info">
          预演没有发现需要变更的配置，无需应用。
        </UiAlert>
        <UiAlert
          v-if="plan.changed && !plan.plan_token && !plan.applied && !plan.rolled_back"
          type="warning"
        >
          预演结果缺少 plan token，当前不能应用；请重新预演。
        </UiAlert>
      </template>
    </template>
  </UiCard>
</template>

<style scoped>
.section-head,
.preview-actions,
.block-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
}

.section-head,
.preview-actions,
.block-head {
  justify-content: space-between;
}

.section-title {
  margin: 0;
  font-size: var(--fs-section);
  font-weight: 600;
}

.preview-actions {
  margin: var(--sp-12) 0;
}

.preview-actions .hint {
  flex: 1 1 var(--size-320);
}

.block {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
}

.steps {
  margin: 0;
  padding-left: var(--sp-16);
}

.scroll-pre {
  box-sizing: border-box;
  width: 100%;
  max-width: 100%;
  max-height: var(--size-260);
  margin: 0;
  padding: var(--sp-12);
  overflow: auto;
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-large);
  background: var(--color-fill-1);
  font-size: var(--fs-hint);
  white-space: pre;
}

.mono {
  font-family: var(--font-mono);
}

.hint {
  margin: 0;
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>
