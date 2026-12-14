<!-- 概览的内核卡片:状态、版本、运行时长、透明代理实际生效方式与放行位;透明代理降级、内核异常或未运行时给出说明。 -->
<script setup lang="ts">
import { computed } from 'vue'
import { RouterLink } from 'vue-router'
import { ArrowRight, CircleAlert, Info, TriangleAlert } from '@lucide/vue'
import type { KernelStatus } from '@/api'
import { formatDuration, kernelState, tproxyMode } from '@/styles/semantic'
import { describeError } from '@/views/shared'
import { withReason } from '@/views/shared/sentence'

const props = withDefaults(defineProps<{ kernel: KernelStatus; uptimeSec?: number }>(), { uptimeSec: undefined })

const state = computed(() => kernelState[props.kernel.state])
const proxy = computed(() => props.kernel.transparentProxy)
const effective = computed(() => tproxyMode[proxy.value.effective])
const configured = computed(() => tproxyMode[proxy.value.configured])

const idleNote = computed(() => {
  switch (props.kernel.state) {
    case 'stopped':
      return '内核未运行。流量、内存与连接数要等内核启动后才有数据。'
    case 'starting':
      return '内核正在启动，流量、内存与连接数稍后显示。'
    case 'stopping':
      return '内核正在停止。'
    default:
      return ''
  }
})
</script>

<template>
  <section class="wf-card" aria-labelledby="overview-kernel-title">
    <header class="wf-card__header">
      <h2 id="overview-kernel-title" class="wf-card__title">内核</h2>
      <span class="wf-tag" :class="`wf-tag--${state.tone}`">{{ state.label }}</span>
      <span class="wf-spacer" />
      <RouterLink :to="{ name: 'settings-kernel' }" class="kernel-card__link">
        内核设置
        <ArrowRight :size="14" aria-hidden="true" />
      </RouterLink>
    </header>
    <div class="kernel-card__body">
      <dl class="kernel-card__facts">
        <div v-if="kernel.version" class="kernel-card__fact">
          <dt>版本</dt>
          <dd class="wf-mono">{{ kernel.version }}</dd>
        </div>
        <div v-if="uptimeSec !== undefined" class="kernel-card__fact">
          <dt>已运行</dt>
          <dd class="wf-num">{{ formatDuration(uptimeSec) }}</dd>
        </div>
        <div class="kernel-card__fact">
          <dt>透明代理</dt>
          <dd>
            <span class="wf-tag" :class="`wf-tag--${proxy.degraded ? 'warn' : effective.tone}`">{{
              effective.label
            }}</span>
            <span v-if="proxy.configured !== proxy.effective" class="wf-muted kernel-card__aside">
              设置的方式是 {{ configured.label }}
            </span>
          </dd>
        </div>
        <div v-if="proxy.passMark" class="kernel-card__fact">
          <dt>放行位</dt>
          <dd class="wf-mono">{{ proxy.passMark }}</dd>
        </div>
      </dl>

      <div v-if="proxy.degraded" class="wf-banner wf-banner--warn" role="alert">
        <TriangleAlert :size="16" class="kernel-card__icon kernel-card__icon--warn" aria-hidden="true" />
        <div class="kernel-card__text">
          <p class="kernel-card__strong">
            透明代理已降级。设置的方式是 {{ configured.label }}。实际以 {{ effective.label }} 生效。
          </p>
          <p v-if="proxy.degradedReason" class="kernel-card__reason">原因：{{ proxy.degradedReason }}</p>
        </div>
      </div>

      <div v-if="kernel.state === 'failed'" class="wf-banner wf-banner--danger" role="alert">
        <CircleAlert :size="16" class="kernel-card__icon kernel-card__icon--danger" aria-hidden="true" />
        <p class="kernel-card__text">
          {{ withReason('内核运行异常', kernel.error ? describeError(kernel.error) : '没有给出原因') }}
        </p>
      </div>

      <div v-else-if="idleNote" class="wf-banner" role="status">
        <Info :size="16" class="kernel-card__icon" aria-hidden="true" />
        <p class="kernel-card__text">
          {{ idleNote }}
          <RouterLink v-if="kernel.state === 'stopped'" :to="{ name: 'settings-kernel' }">去内核设置启动</RouterLink>
        </p>
      </div>
    </div>
  </section>
</template>

<style scoped>
.kernel-card__link {
  display: inline-flex;
  align-items: center;
  gap: var(--wf-space-1);
  font-size: var(--wf-text-sm);
}

.kernel-card__body {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-3);
}

.kernel-card__facts {
  display: flex;
  flex-wrap: wrap;
  gap: var(--wf-space-3) var(--wf-space-8);
  margin: 0;
}

.kernel-card__fact {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-1);
  min-width: 0;
}

.kernel-card__fact dt {
  font-size: var(--wf-text-xs);
  color: var(--wf-text-3);
}

.kernel-card__fact dd {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--wf-space-2);
  margin: 0;
  font-weight: var(--wf-weight-medium);
}

.kernel-card__aside {
  font-size: var(--wf-text-xs);
  font-weight: var(--wf-weight-regular);
}

.kernel-card__icon {
  flex: none;
  margin-top: calc(var(--wf-space-1) / 2);
  color: var(--wf-info);
}

.kernel-card__icon--warn {
  color: var(--wf-warn);
}

.kernel-card__icon--danger {
  color: var(--wf-danger);
}

.kernel-card__text {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-1);
  min-width: 0;
  word-break: break-word;
}

.kernel-card__strong {
  font-weight: var(--wf-weight-medium);
}

.kernel-card__reason {
  color: var(--wf-text-2);
}
</style>
