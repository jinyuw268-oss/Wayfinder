<!--
  读取失败的统一展示(契约文件:改动需同步 contracts.lock):显示后端给出的原因、错误码与自动重试倒计时,并可立即重试。
  配合 useResource 使用:<ErrorState v-if="res.error.value" :error="res.error.value" :retry-in-ms="res.retryInMs.value" @retry="res.reload" />
-->
<script setup lang="ts">
import { computed } from 'vue'
import { CircleAlert } from '@lucide/vue'
import type { ApiError } from '@/api/http'
import { errorCode } from '@/styles/semantic'
import { endSentence } from '@/views/shared/sentence'

const props = defineProps<{ error: ApiError; retryInMs?: number; compact?: boolean }>()
defineEmits<{ retry: [] }>()

// 只显示概括、后端给的原因与错误码;detail 里的结构化字段(如 not_implemented 的接口 id)不显示。
const summary = computed(() => errorCode[props.error.code] ?? '读取失败')

const meta = computed(() => {
  const http = props.error.status ? ` · HTTP ${props.error.status}` : ''
  const code = `错误码 ${props.error.code}${http}`
  if (props.retryInMs === undefined) return code
  const sec = Math.ceil(props.retryInMs / 1000)
  return endSentence(`${code} · ${sec} 秒后自动重试`)
})
</script>

<template>
  <div class="error-state" :class="{ 'error-state--compact': compact }" role="alert">
    <CircleAlert :size="compact ? 16 : 20" class="error-state__icon" aria-hidden="true" />
    <div class="error-state__body">
      <p class="error-state__title">{{ summary }}</p>
      <p class="error-state__message">{{ error.message }}</p>
      <p class="wf-muted error-state__meta">{{ meta }}</p>
    </div>
    <button type="button" class="wf-btn wf-btn--sm" @click="$emit('retry')">立即重试</button>
  </div>
</template>

<style scoped>
.error-state {
  display: flex;
  align-items: flex-start;
  gap: var(--wf-space-3);
  padding: var(--wf-space-4);
  border-radius: var(--wf-radius-md);
  background: var(--wf-danger-soft);
}

.error-state--compact {
  padding: var(--wf-space-2) var(--wf-space-3);
}

.error-state__icon {
  color: var(--wf-danger);
  flex: none;
  margin-top: 2px;
}

.error-state__body {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.error-state__title {
  font-weight: var(--wf-weight-bold);
}

.error-state__message {
  word-break: break-word;
}

.error-state__meta {
  font-size: var(--wf-text-xs);
}
</style>
