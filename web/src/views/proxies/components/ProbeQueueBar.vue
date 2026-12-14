<!-- 测速跟进提示:测速受理后显示排队情况(手动发起的与全部队列的运行 / 排队数),随代理数据每 2 秒刷新一次。 -->
<script setup lang="ts">
import { computed } from 'vue'
import { LoaderCircle } from '@lucide/vue'
import type { ProbeQueueStatus } from '@/api'
import type { Resource } from '@/composables/useResource'
import { describeError } from '@/views/shared'

const props = defineProps<{ queue: Resource<ProbeQueueStatus> }>()

const q = computed(() => props.queue.data.value)
/** 全部队列里另有的复查与后台定时测速。 */
const others = computed(() => {
  const v = q.value
  if (!v) return ''
  const parts: string[] = []
  const critical = v.critical.running + v.critical.queued
  const background = v.background.running + v.background.queued
  if (critical) parts.push(`复查 ${critical}`)
  if (background) parts.push(`后台定时 ${background}`)
  return parts.join('、')
})
</script>

<template>
  <div class="wf-banner probe-bar">
    <LoaderCircle :size="16" class="probe-bar__spin" aria-hidden="true" />
    <div class="probe-bar__body">
      <p role="status">
        <strong>测速进行中</strong>
        <span class="wf-secondary">每 2 秒刷新。最长 2 分钟。</span>
      </p>
      <p v-if="q" class="wf-num">
        手动发起：运行 {{ q.interactive.running }} 个，排队 {{ q.interactive.queued }} 个
        <!-- prettier 会在全角括号前把结束括号折到下一行，和缩进规则对不上。 -->
        <!-- eslint-disable vue/html-closing-bracket-newline, vue/html-indent -->
        <span class="wf-muted">
          · 全部队列：运行 {{ q.running }} 个，排队 {{ q.queued }} 个<template v-if="others"
            >（含{{ others }}）</template
          >
        </span>
        <!-- eslint-enable vue/html-closing-bracket-newline, vue/html-indent -->
      </p>
      <p v-else-if="!queue.error.value" class="wf-muted">正在读取排队情况…</p>
      <p v-if="queue.error.value" class="probe-bar__error">排队情况读取失败：{{ describeError(queue.error.value) }}</p>
    </div>
  </div>
</template>

<style scoped>
.probe-bar__spin {
  flex: none;
  margin-top: calc(var(--wf-space-1) / 2);
  color: var(--wf-info);
  animation: probe-bar-spin 0.9s linear infinite;
}

.probe-bar__body {
  display: flex;
  flex-direction: column;
  gap: calc(var(--wf-space-1) / 2);
  min-width: 0;
}

.probe-bar__error {
  color: var(--wf-danger);
  word-break: break-word;
}

@keyframes probe-bar-spin {
  to {
    transform: rotate(360deg);
  }
}

@media (prefers-reduced-motion: reduce) {
  .probe-bar__spin {
    animation: none;
  }
}
</style>
