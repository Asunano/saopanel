<script setup lang="ts">
import { computed } from 'vue'
import type { NginxState } from '../../../api/site'
import { StatusTag } from '../../../components/ui'

const props = defineProps<{
  nginx: NginxState
  confDir: string
  webRoot: string
}>()

const errorText = computed(() => {
  if (props.nginx.ok) return ''
  const code = props.nginx.code ?? 'unknown'
  return `读不到 nginx（${code}）：${props.nginx.msg ?? ''}`
})
</script>

<template>
  <details class="nginx-strip" :open="!nginx.ok">
    <summary>
      <StatusTag
        :tone="nginx.ok ? 'success' : 'danger'"
        :text="nginx.ok ? 'nginx 就绪' : 'nginx 异常'"
        dot
      />
      <span class="strip-text">
        {{ nginx.ok ? `${nginx.bin ?? 'nginx'} · 站点目录 ${confDir}` : errorText }}
      </span>
      <span class="strip-toggle">详情</span>
    </summary>
    <div class="strip-body">
      <span>配置目录 <code>{{ confDir || '—' }}</code></span>
      <span>站点根目录 <code>{{ webRoot }}</code></span>
      <span>
        {{
          nginx.ok
            ? '保存后由 agent 校验并 reload；失败自动回滚。'
            : '站点列表仍可读取；修复 nginx 后再刷新。'
        }}
      </span>
    </div>
  </details>
</template>

<style scoped>
.nginx-strip {
  font-size: var(--fs-hint);
}

.nginx-strip summary {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
  cursor: pointer;
  list-style: none;
}

.nginx-strip summary::-webkit-details-marker {
  display: none;
}

.strip-text {
  min-width: 0;
  flex: 1 1 280px;
}

.strip-toggle {
  margin-left: auto;
  color: rgb(var(--primary-6));
}

.strip-body {
  display: flex;
  flex-wrap: wrap;
  gap: var(--sp-4) var(--sp-16);
  margin-top: var(--sp-8);
  padding-top: var(--sp-8);
  border-top: 1px solid var(--color-border-1);
  color: var(--color-text-3);
}

.strip-body code {
  font-family: var(--font-family-code);
}
</style>
