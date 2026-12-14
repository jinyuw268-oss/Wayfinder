<!-- 加载中(契约文件:改动需同步 contracts.lock)。只表示「正在读取」,不画任何假数据骨架内容。 -->
<script setup lang="ts">
import { LoaderCircle } from '@lucide/vue'

defineProps<{ label?: string }>()
</script>

<template>
  <div class="loading-state" role="status" aria-live="polite">
    <LoaderCircle :size="18" class="loading-state__spin" aria-hidden="true" />
    <span>{{ label ?? '正在读取…' }}</span>
  </div>
</template>

<style scoped>
.loading-state {
  display: flex;
  align-items: center;
  gap: var(--wf-space-2);
  padding: var(--wf-space-4);
  color: var(--wf-text-3);
}

.loading-state__spin {
  animation: wf-spin 0.9s linear infinite;
}

@keyframes wf-spin {
  to {
    transform: rotate(360deg);
  }
}

@media (prefers-reduced-motion: reduce) {
  .loading-state__spin {
    animation: none;
  }
}
</style>
