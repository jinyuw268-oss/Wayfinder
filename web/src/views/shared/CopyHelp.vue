<!-- 问号：页面上只留短句，原因和细节点开再看。展开后仍需保持短句。 -->
<script setup lang="ts">
import { ref } from 'vue'
import { CircleHelp } from '@lucide/vue'

defineProps<{ text: string }>()
const open = ref(false)
</script>

<template>
  <span class="copy-help">
    <button
      type="button"
      class="wf-btn wf-btn--ghost wf-btn--icon wf-btn--sm"
      aria-label="说明"
      :aria-expanded="open"
      @click="open = !open"
    >
      <CircleHelp :size="16" aria-hidden="true" />
    </button>
    <span v-if="open" class="copy-help__text wf-secondary" data-copy-help>{{ text }}</span>
  </span>
</template>

<style scoped>
.copy-help {
  display: inline-flex;
  align-items: center;
  vertical-align: middle;
  max-width: 100%;
  min-width: 0;
}

.copy-help .wf-btn {
  flex: none;
  width: 1.25em;
  height: 1.25em;
  min-height: 0;
  padding: 0;
}

.copy-help__text {
  font-size: var(--wf-text-sm);
  overflow-wrap: anywhere;
}
@media (max-width: 639px) {
  .copy-help .wf-btn {
    width: var(--wf-touch-min);
    height: var(--wf-touch-min);
    min-height: var(--wf-touch-min);
  }
}
</style>
