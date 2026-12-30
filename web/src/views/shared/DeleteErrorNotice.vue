<script setup lang="ts">
import { X } from '@lucide/vue'

defineProps<{ message: string }>()
defineEmits<{ dismiss: [] }>()
</script>
<template>
  <div
    class="wf-banner wf-banner--danger delete-error"
    :class="{ 'delete-error--details': $slots.default }"
    role="alert"
  >
    <div class="delete-error__text">
      <p>删除失败：{{ message }}</p>
      <slot />
    </div>
    <button
      type="button"
      class="wf-btn wf-btn--ghost wf-btn--icon wf-btn--sm"
      aria-label="关闭这条提示"
      @click="$emit('dismiss')"
    >
      <X :size="14" aria-hidden="true" />
    </button>
  </div>
</template>
<style scoped>
.delete-error {
  align-items: center;
}
.delete-error--details {
  align-items: flex-start;
}
.delete-error__text {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-1);
  overflow-wrap: anywhere;
}
</style>
