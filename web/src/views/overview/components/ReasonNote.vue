<!-- 卡片里「读不到」的说明:后端给出的原因与错误码;这时卡片不显示任何数值,数据源恢复后自动显示。 -->
<script setup lang="ts">
import { computed } from 'vue'
import { CircleAlert } from '@lucide/vue'
import { describeError } from '@/views/shared'
import type { Reason } from '@/views/shell/runtime'

const props = defineProps<{ reason: Reason }>()

const text = computed(() => describeError(props.reason))
</script>

<template>
  <div class="reason-note" role="status">
    <CircleAlert :size="16" class="reason-note__icon" aria-hidden="true" />
    <div class="reason-note__body">
      <p>{{ text }}</p>
      <p class="reason-note__meta">错误码 {{ reason.code }} · 恢复后自动显示</p>
    </div>
  </div>
</template>

<style scoped>
.reason-note {
  display: flex;
  align-items: flex-start;
  gap: var(--wf-space-2);
  color: var(--wf-text-2);
  font-size: var(--wf-text-sm);
}

.reason-note__icon {
  flex: none;
  margin-top: calc(var(--wf-space-1) / 2);
  color: var(--wf-warn);
}

.reason-note__body {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-1);
  min-width: 0;
  word-break: break-word;
}

.reason-note__meta {
  font-size: var(--wf-text-xs);
  color: var(--wf-text-3);
}
</style>
