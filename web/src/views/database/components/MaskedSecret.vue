<script setup lang="ts">
// One-time passwords are masked until the operator asks to see them; copy
// still works without revealing the value on screen.
import { computed, ref } from 'vue'
import { UiButton, toast } from '../../../components/ui'

const props = defineProps<{ value: string }>()

const revealed = ref(false)
const mask = computed(() => '•'.repeat(Math.min(16, Math.max(8, props.value.length))))

async function copy() {
  if (!props.value) return
  try {
    await navigator.clipboard.writeText(props.value)
    toast.success('密码已复制')
  } catch {
    toast.error('浏览器不允许写剪贴板，请显示后手动复制')
  }
}
</script>

<template>
  <div class="masked-secret">
    <code :aria-label="revealed ? '密码明文' : '密码已隐藏'">{{ revealed ? value : mask }}</code>
    <UiButton size="small" @click="revealed = !revealed">
      {{ revealed ? '隐藏' : '显示' }}
    </UiButton>
    <UiButton size="small" @click="copy">复制</UiButton>
  </div>
</template>

<style scoped>
.masked-secret {
  display: flex;
  min-width: 0;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-8);
  margin-top: var(--sp-12);
  padding: var(--sp-8) var(--sp-12);
  border: 1px solid var(--color-border-1);
  border-radius: var(--border-radius-medium);
}

code {
  flex: 1;
  min-width: 0;
  overflow-wrap: anywhere;
  font-family: var(--font-mono);
  font-size: var(--fs-body);
}
</style>
