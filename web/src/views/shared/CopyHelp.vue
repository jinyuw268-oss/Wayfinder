<!-- 问号：页面上只留短句，原因和细节点开再看。点开的内容不计入页面句子。 -->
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
  height: 1.25em;
  min-width: 0;
}

.copy-help .wf-btn {
  width: 1.25em;
  height: 1.25em;
  min-height: 0;
  padding: 0;
}

.copy-help__text {
  font-size: var(--wf-text-sm);
}
</style>
