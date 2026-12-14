<!-- 轻提示容器(契约文件:改动需同步 contracts.lock),在 App.vue 里挂一次;视图用 composables/useToast 的 showToast。 -->
<script setup lang="ts">
import { X } from '@lucide/vue'
import { useToasts } from '@/composables/useToast'

const { toasts, dismiss } = useToasts()
</script>

<template>
  <div class="toast-host" aria-live="polite">
    <div v-for="t in toasts" :key="t.id" class="toast" :class="`toast--${t.tone}`" role="status">
      <span class="toast__msg">{{ t.message }}</span>
      <button
        type="button"
        class="wf-btn wf-btn--ghost wf-btn--icon wf-btn--sm"
        aria-label="关闭"
        @click="dismiss(t.id)"
      >
        <X :size="14" aria-hidden="true" />
      </button>
    </div>
  </div>
</template>

<style scoped>
.toast-host {
  position: fixed;
  right: var(--wf-space-4);
  bottom: var(--wf-space-4);
  z-index: var(--wf-z-toast);
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-2);
  max-width: min(420px, calc(100vw - 32px));
}

.toast {
  display: flex;
  align-items: center;
  gap: var(--wf-space-2);
  padding: var(--wf-space-2) var(--wf-space-2) var(--wf-space-2) var(--wf-space-4);
  border-radius: var(--wf-radius-md);
  background: var(--wf-surface);
  border: var(--wf-border-width) solid var(--wf-border);
  border-left: 4px solid var(--wf-info);
  box-shadow: var(--wf-shadow-md);
}

.toast--ok {
  border-left-color: var(--wf-ok);
}

.toast--warn {
  border-left-color: var(--wf-warn);
}

.toast--alert {
  border-left-color: var(--wf-alert);
}

.toast--danger {
  border-left-color: var(--wf-danger);
}

.toast--neutral {
  border-left-color: var(--wf-neutral);
}

.toast__msg {
  flex: 1;
}

@media (max-width: 639px) {
  .toast-host {
    bottom: calc(var(--wf-bottom-nav-height) + var(--wf-space-3));
    right: var(--wf-space-3);
  }
}
</style>
