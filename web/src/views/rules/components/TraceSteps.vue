<!-- 一条访问路径(RouteTrace)的步骤:发起访问 → DNS 查询 → 入口判定 → 规则匹配 → 最终出口,每步可展开看详情,末尾列附加说明。 -->
<script setup lang="ts">
import { computed } from 'vue'
import type { RouteTrace, TraceNoteCode } from '@/api'
import { dnsResolver, entryDecision, refKind, ruleSource, tproxyMode } from '@/styles/semantic'
import { describeError, formatDelay, formatElapsed, MemberRefLabel } from '@/views/shared'
import TraceNotes from './TraceNotes.vue'
import TraceStep from './TraceStep.vue'

const props = withDefaults(
  defineProps<{
    trace: RouteTrace
    /** 第一步「发起访问」的方式说明。 */
    origin: string
    /** 真实诊断:最终出口显示状态码与延迟。 */
    real?: boolean
    /** 不在附加说明里重复列出的说明码(页面已另行提示)。 */
    hideNotes?: readonly TraceNoteCode[]
  }>(),
  { real: false, hideNotes: () => [] },
)

const dns = computed(() => props.trace.dns)
const dnsSource = computed(() => (dns.value ? (dnsResolver[dns.value.resolver] ?? dns.value.resolver) : ''))
const dnsError = computed(() => (dns.value?.error ? describeError(dns.value.error) : ''))
const answers = computed(() => dns.value?.answers ?? [])
const answersBrief = computed(() => {
  const [first] = answers.value
  if (first === undefined) return ''
  return answers.value.length > 1 ? `${first} 等 ${answers.value.length} 个` : first
})

const entry = computed(() => props.trace.entry)
const entrySem = computed(() => (entry.value ? entryDecision[entry.value.decision] : undefined))
const viaLabel = computed(() => {
  const via = entry.value?.via
  return via ? (tproxyMode[via]?.label ?? via) : ''
})

const rule = computed(() => props.trace.rule)
const ruleLabel = computed(() => (rule.value ? (ruleSource[rule.value.source] ?? rule.value.source) : ''))
const ruleEntry = computed(() => {
  if (!rule.value) return ''
  if (rule.value.entryName) return rule.value.entryName
  return rule.value.source === 'fallback' ? '未命中任何条目，走兜底出口' : ''
})

const exit = computed(() => props.trace.exit)
const exitKind = computed(() => exit.value?.exit.kind)
const exitKindLabel = computed(() => (exitKind.value ? (refKind[exitKind.value] ?? exitKind.value) : ''))
const exitSpecial = computed(() => exitKind.value === 'direct' || exitKind.value === 'reject')
const chain = computed(() => exit.value?.chain ?? [])
const chainText = computed(() => chain.value.join(' → '))
const exitError = computed(() => (exit.value?.error ? describeError(exit.value.error) : ''))
</script>

<template>
  <div class="trace">
    <ol class="trace__steps">
      <TraceStep :index="1" title="发起访问">
        <template #summary>
          <span class="trace__target wf-mono">{{ trace.target }}</span>
        </template>
        <dl class="trace__facts">
          <dt>目标</dt>
          <dd class="wf-mono">{{ trace.target }}</dd>
          <dt>方式</dt>
          <dd>{{ origin }}</dd>
        </dl>
      </TraceStep>

      <TraceStep
        :index="2"
        title="DNS 查询"
        :state="!dns ? 'none' : dnsError ? 'error' : 'ok'"
        :open="!!dnsError"
        :expandable="!!dns"
      >
        <template #summary>
          <template v-if="dns">
            <span class="wf-tag">{{ dnsSource }}</span>
            <span v-if="answersBrief" class="wf-mono">{{ answersBrief }}</span>
            <span v-if="dns.durationMs !== undefined" class="wf-num">{{ formatElapsed(dns.durationMs) }}</span>
            <span v-if="dnsError" class="trace__error">{{ dnsError }}</span>
          </template>
          <span v-else class="wf-muted">没有 DNS 查询的信息。</span>
        </template>
        <dl v-if="dns" class="trace__facts">
          <dt>来源</dt>
          <dd>{{ dnsSource }}<template v-if="dns.resolver === 'none'">（目标是 IP）</template></dd>
          <dt>服务器</dt>
          <dd class="wf-mono">{{ dns.server || '—' }}</dd>
          <dt>应答地址</dt>
          <dd>
            <template v-if="answers.length">
              <span v-for="a in answers" :key="a" class="trace__answer wf-mono">{{ a }}</span>
            </template>
            <template v-else>—</template>
          </dd>
          <dt>耗时</dt>
          <dd class="wf-num">{{ formatElapsed(dns.durationMs) }}</dd>
          <template v-if="dnsError">
            <dt>错误</dt>
            <dd class="trace__error">{{ dnsError }}</dd>
          </template>
        </dl>
      </TraceStep>

      <TraceStep :index="3" title="入口判定" :state="entry ? 'ok' : 'none'" :expandable="!!entry">
        <template #summary>
          <template v-if="entry && entrySem">
            <span class="wf-tag" :class="`wf-tag--${entrySem.tone}`">{{ entrySem.label }}</span>
            <span v-if="entry.decision === 'kernel' && viaLabel">经 {{ viaLabel }}</span>
            <span v-if="entry.matchedSet" class="trace__pair">
              <span>命中集合</span>
              <span class="wf-mono">{{ entry.matchedSet }}</span>
            </span>
          </template>
          <span v-else class="wf-muted">没有入口判定的信息。</span>
        </template>
        <dl v-if="entry && entrySem" class="trace__facts">
          <dt>判定</dt>
          <dd>{{ entrySem.label }}</dd>
          <template v-if="entry.decision === 'kernel'">
            <dt>进内核方式</dt>
            <dd>{{ viaLabel || '—' }}</dd>
          </template>
          <dt>命中的地址集合</dt>
          <dd class="wf-mono">{{ entry.matchedSet || '—' }}</dd>
        </dl>
      </TraceStep>

      <TraceStep :index="4" title="规则匹配" :state="rule ? 'ok' : 'none'" :expandable="!!rule">
        <template #summary>
          <template v-if="rule">
            <span class="wf-tag">{{ ruleLabel }}</span>
            <span v-if="ruleEntry" class="trace__strong">{{ ruleEntry }}</span>
            <code v-if="rule.rule" class="trace__rule">{{ rule.rule }}</code>
          </template>
          <span v-else class="wf-muted">
            {{ entry?.decision === 'bypass' ? '已在入口放行，不经过内核的规则' : '没有规则匹配的信息' }}
          </span>
        </template>
        <dl v-if="rule" class="trace__facts">
          <dt>来源</dt>
          <dd>{{ ruleLabel }}</dd>
          <dt>命中条目</dt>
          <dd>{{ ruleEntry || '—' }}</dd>
          <dt>具体规则</dt>
          <dd class="wf-mono">{{ rule.rule || '—' }}</dd>
        </dl>
      </TraceStep>

      <TraceStep
        :index="5"
        title="最终出口"
        :state="!exit ? 'none' : exitError ? 'error' : 'ok'"
        :open="!!exitError"
        :expandable="!!exit"
      >
        <template #summary>
          <template v-if="exit">
            <span v-if="exitSpecial" class="wf-tag" :class="{ 'wf-tag--danger': exitKind === 'reject' }">
              {{ exitKindLabel }}
            </span>
            <template v-else-if="chain.length || exit.exitName">
              <span class="wf-tag">{{ exitKindLabel }}</span>
              <span class="trace__strong">{{ chain.length ? chainText : exit.exitName }}</span>
            </template>
            <MemberRefLabel v-else :value="exit.exit" />
            <template v-if="real">
              <span v-if="exit.httpStatus" class="wf-tag wf-num">状态码 {{ exit.httpStatus }}</span>
              <span v-if="exit.delayMs !== undefined" class="wf-num">{{ formatDelay(exit.delayMs) }}</span>
            </template>
            <span v-if="exitError" class="trace__error">{{ exitError }}</span>
          </template>
          <span v-else class="wf-muted">没有出口的信息。</span>
        </template>
        <dl v-if="exit" class="trace__facts">
          <dt>出口</dt>
          <dd>
            <template v-if="exitSpecial">{{ exitKindLabel }}</template>
            <template v-else-if="exit.exitName">{{ exitKindLabel }} · {{ exit.exitName }}</template>
            <MemberRefLabel v-else :value="exit.exit" />
          </dd>
          <dt>出站链</dt>
          <dd>{{ chainText || '—' }}</dd>
          <template v-if="real">
            <dt>状态码</dt>
            <dd class="wf-num">{{ exit.httpStatus ?? '—' }}</dd>
            <dt>延迟</dt>
            <dd class="wf-num">{{ formatDelay(exit.delayMs) }}</dd>
          </template>
          <template v-if="exitError">
            <dt>错误</dt>
            <dd class="trace__error">{{ exitError }}</dd>
          </template>
        </dl>
      </TraceStep>
    </ol>
    <TraceNotes :notes="trace.notes" :hide="hideNotes" />
  </div>
</template>

<style scoped>
.trace {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-3);
}

.trace__steps {
  margin: 0;
  padding: 0;
}

.trace__target {
  color: var(--wf-text);
}

/* 「说明 + 值」一组,两段之间的源码空白不显示。 */
.trace__pair {
  display: inline-flex;
  align-items: baseline;
  gap: var(--wf-space-1);
  min-width: 0;
}

.trace__strong {
  color: var(--wf-text);
  font-weight: var(--wf-weight-medium);
}

.trace__rule {
  color: var(--wf-text-3);
}

.trace__error {
  color: var(--wf-danger);
}

.trace__facts {
  display: grid;
  grid-template-columns: max-content minmax(0, 1fr);
  gap: var(--wf-space-1) var(--wf-space-4);
  margin: 0;
  padding: var(--wf-space-2) var(--wf-space-3);
  border-radius: var(--wf-radius-md);
  background: var(--wf-surface-2);
  font-size: var(--wf-text-sm);
}

.trace__facts dt {
  color: var(--wf-text-3);
}

.trace__facts dd {
  margin: 0;
  min-width: 0;
  overflow-wrap: anywhere;
}

.trace__answer {
  display: block;
}
</style>
