<script setup lang="ts">
import { computed } from 'vue'

const props = defineProps<{ active: number }>()

const steps = [
  { key: 1, title: '检测', desc: '只读探测宿主运行时与配置路径' },
  { key: 2, title: '预演', desc: '生成计划、风险与配置差异' },
  { key: 3, title: '应用 / 回滚', desc: '主机名确认后写入，失败自动回滚' },
]
const current = computed(() => Math.min(3, Math.max(1, props.active || 1)))
</script>

<template>
  <ol class="stepper" aria-label="接管步骤">
    <li
      v-for="step in steps"
      :key="step.key"
      class="step"
      :class="{ done: current > step.key, current: current === step.key }"
      :aria-current="current === step.key ? 'step' : undefined"
    >
      <span class="index">{{ step.key }}</span>
      <span class="text">
        <strong>{{ step.title }}</strong>
        <span>{{ step.desc }}</span>
      </span>
    </li>
  </ol>
</template>

<style scoped>
.stepper {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(200px, 1fr));
  gap: var(--sp-4);
  margin: 0;
  padding: var(--sp-4);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-large);
  background: var(--color-fill-1);
  list-style: none;
}

.step {
  display: flex;
  min-width: 0;
  align-items: flex-start;
  gap: var(--sp-8);
  padding: var(--sp-8) var(--sp-12);
  border-radius: var(--border-radius-large);
  color: var(--color-text-3);
}

.step.current {
  background: rgba(var(--primary-6), 0.06);
  color: var(--color-text-1);
}

.step.done {
  background: var(--color-bg-2);
  color: var(--color-text-2);
}

.index {
  display: grid;
  width: var(--sp-24);
  height: var(--sp-24);
  flex: 0 0 var(--sp-24);
  place-items: center;
  border-radius: var(--border-radius-round);
  background: var(--color-fill-2);
  font-size: var(--fs-hint);
  font-weight: 600;
}

.current .index {
  background: rgb(var(--primary-6));
  color: #fff;
}

.done .index {
  background: rgba(var(--success-6), 0.14);
  color: rgb(var(--success-6));
}

.text {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-4);
  font-size: var(--fs-hint);
  line-height: 1.4;
}

.text strong {
  color: inherit;
  font-size: var(--fs-body);
  font-weight: 600;
}

.text span {
  overflow-wrap: anywhere;
}
</style>
