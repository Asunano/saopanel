<script setup lang="ts">
// Login and session security reuses the exact account cards from settings:
// only one implementation owns the 2FA ceremony and the device inventory.
import ActiveSessionsCard from '../../settings/components/ActiveSessionsCard.vue'
import TwoFactorCard from '../../settings/components/TwoFactorCard.vue'
</script>

<template>
  <div class="session-stack">
    <TwoFactorCard />
    <ActiveSessionsCard />
  </div>
</template>

<style scoped>
.session-stack {
  display: flex;
  flex-direction: column;
  gap: var(--sp-16);
  min-width: 0;
}
</style>
