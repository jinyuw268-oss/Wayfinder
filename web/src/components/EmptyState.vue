<!-- 空状态(契约文件:改动需同步 contracts.lock):读取成功但没有数据时的说明与引导操作(默认插槽)。 -->
<script setup lang="ts">
import { Inbox } from '@lucide/vue'

defineProps<{ title: string; description?: string }>()
</script>

<template>
  <div class="empty-state">
    <Inbox :size="28" aria-hidden="true" class="wf-muted" />
    <p class="empty-state__title">{{ title }}</p>
    <p v-if="description" class="wf-muted">{{ description }}</p>
    <div class="empty-state__actions"><slot /></div>
  </div>
</template>

<style scoped>
.empty-state {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: var(--wf-space-2);
  padding: var(--wf-space-8) var(--wf-space-4);
  text-align: center;
}

.empty-state__title {
  font-weight: var(--wf-weight-bold);
}

.empty-state__actions {
  display: flex;
  gap: var(--wf-space-2);
  margin-top: var(--wf-space-2);
}
</style>
