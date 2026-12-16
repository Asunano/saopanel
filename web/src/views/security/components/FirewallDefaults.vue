<script setup lang="ts">
// The default-policy strip. Every row is a policy the host already enforces:
// an iptables INPUT/OUTPUT/FORWARD chain, a UFW direction, a firewalld zone
// target or an nftables chain. The raw policy token stays visible because
// "ACCEPT" and "允许" are not interchangeable when reading a ruleset.
import { computed } from 'vue'
import type { FirewallInventoryDefault } from '../../../api/security'
import { UiTag, statusColor } from '../../../components/ui'
import { defaultSource, defaultTitle, policyTone } from '../firewall-format'

const props = defineProps<{ defaults: FirewallInventoryDefault[] }>()

const rows = computed(() =>
  props.defaults.map((row) => ({
    ...row,
    key: `${row.backend}:${row.family}:${row.table}:${row.chain}:${row.zone ?? ''}`,
  })),
)
</script>

<template>
  <section class="defaults" aria-label="默认策略">
    <h3 class="section-title">默认策略</h3>
    <div v-if="rows.length" class="default-grid">
      <article v-for="row in rows" :key="row.key" class="default">
        <span class="default-title">{{ defaultTitle(row) }}</span>
        <UiTag size="small" :color="statusColor(policyTone(row.policy))">
          {{ row.policy || '未设置' }}
        </UiTag>
        <span class="hint">{{ defaultSource(row) }}</span>
      </article>
    </div>
    <p v-else class="hint">
      没有读取到默认策略；后端可能未安装、未运行，或返回了空策略。
    </p>
  </section>
</template>

<style scoped>
.defaults {
  display: flex;
  flex-direction: column;
  gap: var(--sp-8);
  min-width: 0;
}

.section-title {
  margin: 0;
  color: var(--color-text-2);
  font-size: var(--fs-body);
  font-weight: 600;
}

.default-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(150px, 100%), 1fr));
  gap: var(--sp-8);
}

.default {
  display: flex;
  min-width: 0;
  flex-direction: column;
  gap: var(--sp-4);
  padding: var(--sp-8);
  border: 1px solid var(--color-border-2);
  border-radius: var(--border-radius-small);
}

.default-title {
  overflow-wrap: anywhere;
  color: var(--color-text-1);
  font-size: var(--fs-body);
  font-weight: 500;
}

.hint {
  color: var(--color-text-3);
  font-size: var(--fs-hint);
}
</style>
