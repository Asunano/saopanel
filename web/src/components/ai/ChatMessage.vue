<script setup lang="ts">
// One bubble. Roles differ by alignment and label only; there is no bespoke
// theme here, which is what keeps a chat page looking like the rest of the panel.

defineProps<{ role: 'user' | 'assistant'; text: string }>()
</script>

<template>
  <div class="bubble" :class="role">
    <span class="who">{{ role === 'user' ? '你' : 'AI' }}</span>
    <div class="text">{{ text }}</div>
  </div>
</template>

<style scoped>
.bubble {
  display: flex;
  flex-direction: column;
  gap: var(--sp-4);
  max-width: 72%;
}

.bubble.user {
  align-self: flex-end;
  align-items: flex-end;
}

.bubble.assistant {
  align-self: flex-start;
}

.who {
  font-size: var(--fs-hint);
  color: var(--color-text-3);
}

.text {
  padding: var(--sp-8) var(--sp-12);
  border-radius: 8px;
  background: var(--color-fill-2);
  color: var(--color-text-1);
  font-size: var(--fs-body);
  line-height: 1.6;
  white-space: pre-wrap;
  word-break: break-word;
}
</style>
