<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, toRef, useId, watch } from 'vue'
import { useSession } from '@/composables/useSession'
import type { Observation } from './viewModel'
import ExternalRecordForm from './ExternalRecordForm.vue'
import RoundSummary from './RoundSummary.vue'
import { exportProtectedRound, roundSummary } from './roundSummary'
import { devicePattern, exactUtc } from './protectedView'
import { roundWindowActive, serializeRoundHandoff } from './roundHandoff'
import { protectedProjection } from './protectedPresentation'
import { isProtectedLocalPage, useProtectedChecks } from './useProtectedChecks'
import { useStrictReview } from './useStrictReview'
import ProtectedEvidenceDetails from './ProtectedEvidenceDetails.vue'
import ProtectedHandoffHelp from './ProtectedHandoffHelp.vue'

const props = defineProps<{ deviceId: string; ready: boolean; expectedNode?: string; context?: string }>()
const uid = useId()
const handoffRun = ref('')
let poll: ReturnType<typeof setTimeout> | undefined
const { state, error } = useSession()
const localPage = typeof window !== 'undefined' && isProtectedLocalPage(window)
const eligible = computed(
  () =>
    localPage &&
    !error.value &&
    state.value?.authenticated === true &&
    props.ready &&
    devicePattern.test(props.deviceId),
)
const checks = useProtectedChecks(
  computed(() => props.deviceId),
  eligible,
  undefined,
  toRef(() => props.context),
)
const { phase, message, view, canCancel, canReviewAgain, refreshSameRound, cancel, reset } = checks
const { scope, readingScope, scopeError, reviewScope, beginCheck } = useStrictReview(props, eligible, checks)

const panel = ref<HTMLElement>()
const progress = ref<HTMLElement>()
const now = ref(Date.now())
let clock: ReturnType<typeof setInterval> | undefined
onMounted(() => {
  clock = setInterval(() => {
    now.value = Date.now()
  }, 1_000)
})
onBeforeUnmount(() => clearInterval(clock))
watch(
  view,
  () => {
    now.value = Date.now()
  },
  { flush: 'sync' },
)
watch(phase, async () => {
  const active = document.activeElement
  if (!active || active === progress.value || !panel.value?.contains(active)) return
  await nextTick()
  if (!active.isConnected && document.activeElement === document.body) progress.value?.focus()
})
const activeRun = computed(() => {
  const checked = view.value
  return checked && checked.state !== 'cancelled' && eligible.value && roundWindowActive(checked.run, now.value)
    ? checked.run
    : undefined
})
const pollingForm = ref<string>()
// Poll only the job the operator started. A completed job without an
// explicitly downloaded handoff never schedules a follow-up read.
watch(
  [activeRun, phase, handoffRun],
  ([run, state, handoff]) => {
    clearTimeout(poll)
    if (!run || !eligible.value || view.value?.terminalCorrelated) return
    if (state !== 'pending' && !(state === 'completed' && run.runId === handoff)) return
    poll = setTimeout(
      async () => {
        if (phase.value !== state || activeRun.value?.runId !== run.runId || !eligible.value || !roundWindowActive(run))
          return
        if (state === 'completed') pollingForm.value = run.runId
        try {
          await refreshSameRound()
        } finally {
          if (pollingForm.value === run.runId) pollingForm.value = undefined
        }
      },
      state === 'pending' ? 2000 : 6000,
    )
  },
  { flush: 'post' },
)
onBeforeUnmount(() => clearTimeout(poll))
const remaining = computed(() => {
  const end = activeRun.value && exactUtc(activeRun.value.deadline)
  if (end === undefined) return 0
  const delta = end - BigInt(now.value) * 1_000_000n
  return delta > 0n ? Number((delta + 999_999_999n) / 1_000_000_000n) : 0
})
const complete = computed(() => (activeRun.value && view.value?.state === 'completed' ? view.value : undefined))
const result = computed(() => (complete.value ? protectedProjection(complete.value, now.value) : undefined))
const manual = ref<Observation[]>([])
// Hide the previous verdict during a refresh. Keep the form mounted during
// an automatic read of the same completed round, never after a failed read.
const manualScope = computed(() => {
  const id = complete.value?.run.runId ?? (phase.value === 'reading' && eligible.value ? pollingForm.value : undefined)
  return id ? props.deviceId + ':' + id : undefined
})
watch(
  manualScope,
  () => {
    manual.value = []
  },
  { flush: 'sync' },
)
const summary = computed(() =>
  roundSummary({
    mode: 'protected',
    now: now.value,
    view: activeRun.value ? view.value : undefined,
    manual: manual.value,
  }),
)
function saveText(text: string, name: string) {
  const url = URL.createObjectURL(new Blob([text], { type: 'application/json' }))
  const anchor = document.createElement('a')
  anchor.href = url
  anchor.download = name
  anchor.click()
  setTimeout(() => URL.revokeObjectURL(url), 1_000)
}
function copyRedacted() {
  if (!result.value || !complete.value || !roundWindowActive(complete.value.run)) return ''
  return exportProtectedRound(complete.value, Date.now(), manual.value)
}
function download() {
  const text = copyRedacted()
  if (text) saveText(text, 'wayfinder-protected-check-redacted.json')
}
function downloadRound() {
  if (!activeRun.value) return
  const text = serializeRoundHandoff(activeRun.value)
  if (text !== undefined) {
    saveText(text, 'wayfinder-windows-round.json')
    handoffRun.value = activeRun.value.runId
  }
}
</script>

<template>
  <section
    ref="panel"
    class="wf-card wf-stack protected-checks"
    :aria-labelledby="uid + '-title'"
    :aria-busy="phase === 'starting' || phase === 'reading' || phase === 'cancelling'"
  >
    <h3 :id="uid + '-title'">受保护的本轮检测</h3>
    <component :is="complete ? 'details' : 'div'" class="check-scope">
      <summary v-if="complete">检测范围与本机权限</summary>
      <p :id="uid + '-intro'">
        默认未启用。仅限本机回环面板。服务端须显式启用。点击后只使用已批准的固定目标。
        不会自动探测、重试、更改配置或切换线路。
      </p>
    </component>
    <p v-if="!eligible" role="status">当前不能发起检测。需要本机回环和有效会话。设备也须可核实。</p>
    <p v-if="scopeError" role="alert">{{ scopeError }}</p>
    <div v-if="scope" :id="uid + '-scope'">
      <p>设备 {{ scope.device }} · 当前节点 {{ scope.node }} · 获准固定服务 {{ scope.service }}</p>
      <p>
        网关会发送固定 HTTPS 请求。还会发送 DNS 查询。STUN
        请求携带事务标识。服务可见出口地址。开启域名检测后，还会查询规则域名。也会查询随机对照名。
      </p>
      <p>单次网络测量最多 10 秒。交接与补读窗口为 {{ scope.windowSeconds }} 秒。</p>
      <p v-if="!scope.node.startsWith('pair:')">
        单出口约每 4 秒续租。未开原子租约时，续租后审核和结果失效。请启用 UseAtomicLease。
      </p>
      <p v-if="scope.compareOnly">仅比对。未提供独立预期出口。本轮不能判定通过，也不会批准出口。</p>
      <p v-else>已登记独立预期出口，地址已遮盖。</p>
    </div>
    <div class="check-actions">
      <button
        v-if="(phase === 'idle' || canReviewAgain) && !scope"
        class="wf-btn"
        type="button"
        :disabled="!eligible || readingScope"
        :aria-describedby="uid + '-intro'"
        @click="reviewScope"
      >
        {{ readingScope ? '正在核对检测范围' : canReviewAgain ? '重新核对检测范围' : '查看本次检测范围' }}
      </button>
      <button
        v-if="phase === 'idle' && scope"
        class="wf-btn"
        type="button"
        :disabled="!eligible"
        :aria-describedby="uid + '-scope'"
        @click="beginCheck"
      >
        发起固定目标检测
      </button>
      <button
        v-if="activeRun || phase === 'reading'"
        class="wf-btn"
        type="button"
        :disabled="!activeRun || phase === 'reading'"
        @click="refreshSameRound"
      >
        补读本轮结果
      </button>
      <button
        v-if="activeRun"
        class="wf-btn"
        type="button"
        :aria-describedby="uid + '-handoff'"
        @click="downloadRound"
      >
        下载 Windows 交接文件
      </button>
      <button
        v-if="canCancel"
        class="wf-btn"
        type="button"
        :disabled="!eligible"
        @click="cancel"
      >
        取消本轮
      </button>
      <button
        v-if="phase === 'completed' || phase === 'stopped' || phase === 'error'"
        class="wf-btn"
        type="button"
        @click="reset"
      >
        清除本轮界面状态
      </button>
      <button v-if="result" class="wf-btn" type="button" @click="download">
        导出本轮脱敏报告
      </button>
    </div>
    <ProtectedHandoffHelp v-if="activeRun" :id="uid + '-handoff'" :remaining="remaining" />
    <p ref="progress" tabindex="-1" role="status" aria-live="polite">
      <template v-if="phase === 'starting'">正在发起检测，等待本轮结果。</template>
      <template v-else-if="phase === 'pending'">本轮已受理，正在读取进度。可下载交接文件或取消未完成的测量。</template>
      <template v-else-if="phase === 'reading'">正在补读同一轮，不会重新测量。</template>
      <template v-else-if="phase === 'cancelling'">正在等待服务端取消确认。</template>
      <template v-else-if="phase === 'completed'">已取得本轮结果。</template>
    </p>
    <p v-if="message" :role="phase === 'error' ? 'alert' : 'status'">{{ message }}</p>
    <p v-if="complete?.run.environment === 'synthetic'">
      合成证据，仅供隔离测试，不是实机验收。
    </p>
    <p v-if="complete && !summary.terminal.associated">
      当前缺少有效终端关联。可补读本轮。若仍无记录，请核对交接和本机权限。
    </p>
    <p v-if="!activeRun && phase === 'completed'">本轮证据已过期，不再用于判断。</p>
    <RoundSummary :model="summary" :redacted-text="result ? copyRedacted : undefined">
      <template #detail="{ row }">
        <ExternalRecordForm v-if="row.id === 'external' && manualScope" :key="manualScope" v-model="manual" />
        <ProtectedEvidenceDetails
          :key="view?.run.runId"
          :row="row"
          :terminal-associated="!!complete && summary.terminal.associated"
        />
      </template>
    </RoundSummary>
  </section>
</template>

<style scoped>
.protected-checks {
  min-width: 0;
  padding: var(--wf-space-3);
  gap: var(--wf-space-2);
  overflow-wrap: anywhere;
}
.protected-checks > h3,
.protected-checks > p,
.check-scope p {
  margin-block: 0;
}
.check-scope summary {
  cursor: pointer;
}
.check-actions {
  display: flex;
  flex-wrap: wrap;
  gap: var(--wf-space-2);
}
@media (max-width: 639px) {
  .check-scope summary {
    min-height: var(--wf-touch-min, 44px);
    padding-block: var(--wf-space-3, 12px);
  }
}
</style>
