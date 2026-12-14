<!-- 「真实路由」卡片:选发起方式与方法,点按钮才真实访问一次目标;结果显示开始时间、耗时、模拟终端信息与路径步骤。 -->
<script setup lang="ts">
import { computed, ref, shallowRef, useId } from 'vue'
import { LoaderCircle, Play, RotateCw } from '@lucide/vue'
import {
  api,
  diagnoseMethodValues,
  diagnoseModeValues,
  type ApiError,
  type DiagnoseMethod,
  type DiagnoseMode,
  type DiagnoseRequest,
  type RouteDiagnosis,
} from '@/api'
import EmptyState from '@/components/EmptyState.vue'
import LoadingState from '@/components/LoadingState.vue'
import {
  describeError,
  formatDateTime,
  formatElapsed,
  formatRelative,
  formatTime,
  SegmentedRadio,
  useAction,
  useEvents,
  useNow,
} from '@/views/shared'
import { NOTE_GATEWAY_REPOINTED, dhcpBeforeRepoint } from '../notes'
import { affectsRoute } from '../routeChange'
import TraceSteps from './TraceSteps.vue'
import VirtualClientInfo from './VirtualClientInfo.vue'

const props = defineProps<{
  /** 要诊断的目标(取页面顶部搜索框的内容)。 */
  target: string
}>()
const emit = defineEmits<{
  /** 目标为空,点了开始。 */
  invalid: []
  /** 已发起诊断。 */
  started: [target: string]
}>()

const modeInfo: Record<DiagnoseMode, { label: string; limit: string }> = {
  self: { label: '面板自测', limit: '从路由器本机发起。不经局域网终端入口。' },
  virtual_client: {
    label: '模拟终端',
    limit: '临时建一台虚拟终端。经 DHCP 加入后再发起。需要设备支持。期间可能出现在终端列表。',
  },
  kernel: { label: '内核诊断', limit: '经内核的本机入站发起，看不到入口放行。' },
}
const modeOptions = diagnoseModeValues.map((value) => ({ value, label: modeInfo[value].label }))
const methodOptions = diagnoseMethodValues.map((value) => ({ value, label: value }))

const mode = ref<DiagnoseMode>('self')
const method = ref<DiagnoseMethod>('GET')
const limitId = useId()
const titleId = useId()
const now = useNow()

const modeLabel = (m: DiagnoseMode) => modeInfo[m]?.label ?? m

interface Done {
  request: DiagnoseRequest
  result: RouteDiagnosis
}
interface Failed {
  request: DiagnoseRequest
  error: ApiError
}

const done = shallowRef<Done>()
const failed = shallowRef<Failed>()
const pending = shallowRef<DiagnoseRequest>()
/** 诊断之后设置有过变化。 */
const outdated = ref(false)

const diagnose = useAction((req: DiagnoseRequest) => api.routeDiagnose(req), { success: false, failure: false })
const busy = computed(() => diagnose.busy.value)

async function start() {
  if (busy.value) return
  const target = props.target.trim()
  if (!target) {
    emit('invalid')
    return
  }
  emit('started', target)
  const request: DiagnoseRequest = { target, mode: mode.value, method: method.value }
  done.value = undefined
  failed.value = undefined
  outdated.value = false
  pending.value = request
  const r = await diagnose.run(request)
  pending.value = undefined
  if (r.ok) done.value = { request, result: r.value }
  else if (r.error.code !== 'aborted') failed.value = { request, error: r.error }
}

useEvents('settings.changed', (ev) => {
  if (done.value && affectsRoute(ev)) outdated.value = true
})

const buttonLabel = computed(() => {
  if (busy.value) return '诊断中…'
  return done.value || failed.value ? '重新诊断' : '开始诊断'
})

const failure = computed(() => {
  const f = failed.value
  if (!f) return undefined
  const unsupported = f.error.code === 'not_supported'
  return {
    unsupported,
    title: unsupported ? `这台设备不支持「${modeLabel(f.request.mode)}」` : '诊断失败',
    reason: describeError(f.error),
    hint:
      unsupported && f.request.mode === 'virtual_client'
        ? '可以改用「面板自测」或「内核诊断」。'
        : '可以检查目标与网络后重新诊断。',
  }
})

const result = computed(() => done.value?.result)
const origin = computed(() => {
  const d = done.value
  return d ? `真实访问：${modeLabel(d.result.mode)} · ${d.request.method ?? 'GET'}` : ''
})
// 模拟终端信息里已有改指本机的醒目提示(连同 DHCP 原本下发的网关与 DNS),附加说明里不再重复这一条。
const hiddenNotes = computed(() => (result.value?.client?.repointed ? [NOTE_GATEWAY_REPOINTED] : []))
const dhcp = computed(() => dhcpBeforeRepoint(result.value?.trace.notes))
const trimmedTarget = computed(() => props.target.trim())
const startedText = computed(() => {
  const r = result.value
  return r ? `开始于 ${formatTime(r.startedAt)}（${formatRelative(r.startedAt, now.value)}）` : ''
})
const tookText = computed(() => (result.value ? `耗时 ${formatElapsed(result.value.durationMs)}` : ''))
</script>

<template>
  <section class="wf-card rules-card" :aria-labelledby="titleId">
    <header class="rules-card__head">
      <h2 :id="titleId" class="wf-card__title">真实路由</h2>
      <p class="rules-card__desc wf-secondary">从路由器真实访问一次目标，看实际走的路径；耗时较长，点按钮才会发起。</p>
    </header>

    <div class="diag__controls">
      <div class="diag__mode">
        <SegmentedRadio
          v-model="mode"
          legend="发起方式"
          :options="modeOptions"
          :disabled="busy"
          :aria-describedby="limitId"
        />
        <p :id="limitId" class="diag__limit wf-secondary">{{ modeInfo[mode].limit }}</p>
      </div>
      <div class="diag__run">
        <SegmentedRadio v-model="method" legend="方法" :options="methodOptions" :disabled="busy" />
        <button type="button" class="wf-btn wf-btn--primary diag__start" :disabled="busy" @click="start">
          <LoaderCircle v-if="busy" :size="16" class="diag__spin" aria-hidden="true" />
          <RotateCw v-else-if="done || failed" :size="16" aria-hidden="true" />
          <Play v-else :size="16" aria-hidden="true" />
          {{ buttonLabel }}
        </button>
      </div>
      <p v-if="trimmedTarget" class="wf-field__hint diag__target">
        <span>目标：</span>
        <span class="wf-mono diag__target-value">{{ trimmedTarget }}</span>
        <span>（取上方搜索框的内容）</span>
      </p>
      <p v-else class="wf-field__hint">先在上方搜索框输入要诊断的域名或 IP。</p>
    </div>

    <div class="diag__result">
      <LoadingState
        v-if="busy && pending"
        :label="`正在用「${modeLabel(pending.mode)}」诊断 ${pending.target}，真实访问需要一些时间…`"
      />
      <div
        v-else-if="failed && failure"
        class="wf-banner diag__failure"
        :class="failure.unsupported ? 'wf-banner--warn' : 'wf-banner--danger'"
        role="alert"
      >
        <p class="diag__failure-title">{{ failure.title }}</p>
        <p>{{ failure.reason }}</p>
        <p class="wf-secondary diag__failure-meta">
          {{ modeLabel(failed.request.mode) }} · {{ failed.request.method }} ·
          <span class="wf-mono">{{ failed.request.target }}</span> · 错误码 {{ failed.error.code }}
        </p>
        <p class="wf-secondary diag__failure-meta">{{ failure.hint }}</p>
      </div>
      <template v-else-if="done && result">
        <p class="diag__meta" role="status">
          <span class="wf-tag wf-tag--info">{{ modeLabel(result.mode) }}</span>
          <span class="wf-mono">{{ done.request.method }}</span>
          <span class="wf-num" :title="formatDateTime(result.startedAt)">{{ startedText }}</span>
          <span class="wf-num">{{ tookText }}</span>
        </p>
        <p v-if="outdated" class="wf-banner wf-banner--warn" role="status">设置已变化。结果可能不准。可以重新诊断。</p>
        <VirtualClientInfo v-if="result.client" :client="result.client" :dhcp="dhcp" />
        <TraceSteps :trace="result.trace" :origin="origin" real :hide-notes="hiddenNotes" />
      </template>
      <EmptyState v-else title="还没有诊断" description="点开始诊断，真实访问一次。" />
    </div>
  </section>
</template>

<style scoped>
.rules-card {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-3);
  min-width: 0;
}

.rules-card__head {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-1);
}

.rules-card__desc {
  font-size: var(--wf-text-sm);
}

.diag__controls {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-3);
  padding-bottom: var(--wf-space-3);
  border-bottom: var(--wf-border-width) solid var(--wf-border);
}

.diag__mode {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-2);
}

.diag__limit {
  font-size: var(--wf-text-sm);
}

.diag__run {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-end;
  gap: var(--wf-space-3);
}

.diag__start {
  margin-left: auto;
}

.diag__spin {
  animation: diag-spin 0.9s linear infinite;
}

/* 目标可能是很长的完整 URL:允许在任意位置换行,不撑破卡片。 */
.diag__target,
.diag__result {
  overflow-wrap: anywhere;
}

/* 弹性排列:几段文字之间的源码空白不显示。 */
.diag__target {
  display: flex;
  flex-wrap: wrap;
}

.diag__target-value {
  min-width: 0;
}

.diag__result {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-3);
  min-width: 0;
}

.diag__failure {
  flex-direction: column;
  gap: var(--wf-space-1);
}

.diag__failure-title {
  font-weight: var(--wf-weight-bold);
}

.diag__failure-meta {
  font-size: var(--wf-text-xs);
  overflow-wrap: anywhere;
}

.diag__meta {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--wf-space-1) var(--wf-space-3);
  color: var(--wf-text-2);
  font-size: var(--wf-text-sm);
}

@keyframes diag-spin {
  to {
    transform: rotate(360deg);
  }
}

@media (prefers-reduced-motion: reduce) {
  .diag__spin {
    animation: none;
  }
}
</style>
