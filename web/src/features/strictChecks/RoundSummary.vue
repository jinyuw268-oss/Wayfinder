<script setup lang="ts">
import { computed, ref } from 'vue'
import type { RoundSummaryModel } from './roundSummary'
import { evidenceUtc, statusText } from './viewModel'

const props = defineProps<{ model: RoundSummaryModel; onlyFailed?: boolean; redactedText?: () => string }>()
const rows = computed(() =>
  props.onlyFailed ? props.model.rows.filter((row) => row.status === 'failed') : props.model.rows,
)
const copying = ref(false)
const copyValue = computed(() => (copying.value ? (props.redactedText?.() ?? '') : ''))
function syncCopy(event: Event) {
  copying.value = (event.currentTarget as HTMLDetailsElement).open
}
function selectCopy(event: Event) {
  ;(event.currentTarget as HTMLTextAreaElement).select()
}
// Only display dates carried by this row; never substitute the UI clock for missing evidence.
const latestTimes = computed(() =>
  Object.fromEntries(
    rows.value.map((row) => {
      const times = row.entries.map((item) => item.observedAt).filter((value) => Number.isFinite(evidenceUtc(value)))
      const latest = times.sort((a, b) => evidenceUtc(b) - evidenceUtc(a))[0]
      return [row.id, latest]
    }),
  ),
)
const sourceState = { current: '当前记录', offline: '离线未关联', record_only: '独立记录', missing: '缺少证据' }
</script>

<template>
  <section class="round-summary" aria-label="检测结果汇总">
    <dl class="evidence-list">
      <div>
        <dt>本轮网络验收</dt>
        <dd
          :class="{ 'summary-alert': model.network.status === 'failed' }"
        >
          {{ model.network.label }}
        </dd>
      </div>
      <div>
        <dt>本轮终端关联</dt>
        <dd>
          {{ model.terminal.label }}
        </dd>
      </div>
      <div>
        <dt>本轮外部材料</dt>
        <dd>{{ model.external.label }}</dd>
      </div>
    </dl>
    <div class="summary-head" aria-hidden="true"><b>检测维度</b><b>当前结果</b></div>
    <section
      v-for="row in rows"
      :key="row.id"
      class="summary-row"
    >
      <h3>{{ row.label }}</h3>
      <div class="summary-value">
        <p :class="{ 'summary-alert': row.status === 'failed' || row.facts?.some((fact) => fact.tone === 'warning') }">
          <span class="summary-status">
            {{ statusText[row.status] }}
            <span v-if="row.id === 'external' && row.sources.length"> · {{ row.sources.join('、') }}</span>
          </span>
          <span>{{ row.compact || row.primary }}</span>
        </p>
        <details
          v-if="row.facts?.length || row.reason || row.next || row.sources.length"
          class="summary-details"
        >
          <summary>
            判读说明<span class="summary-row-name">：{{ row.label }}</span>
          </summary>
          <div class="fact-reading" tabindex="0" role="group" :aria-label="row.label + '判读说明'">
            <p>
              {{ sourceState[row.validity]
              }}<span v-if="row.sources.length && row.id !== 'external'"> · {{ row.sources.join('、') }}</span>
            </p>
            <p>
              最近记录时间：<time v-if="latestTimes[row.id]" :datetime="latestTimes[row.id]">
                {{ latestTimes[row.id] }}
              </time>
              <span v-else>未知</span>
            </p>
            <p v-if="row.compact && row.compact !== row.primary">{{ row.primary }}</p>
            <p
              v-if="row.reason || (row.next && (row.id !== 'external' || !row.entries.length))"
            >
              {{ [row.reason, row.id === 'external' && row.entries.length ? '' : row.next].filter(Boolean).join(' ') }}
            </p>
            <dl v-if="row.facts?.length" class="summary-fact-list">
              <div v-for="fact in row.facts" :key="fact.label">
                <dt>{{ fact.label }}</dt>
                <dd :class="{ 'summary-alert': fact.tone === 'warning' }">
                  <span v-if="fact.tone === 'warning'">需关注：</span>{{ fact.text }}
                </dd>
              </div>
            </dl>
          </div>
        </details>
        <slot name="detail" :row="row" />
      </div>
    </section>
    <details v-if="redactedText" class="copy-report" @toggle="syncCopy">
      <summary>复制脱敏报告</summary>
      <label>
        脱敏文本（选中后按系统复制快捷键）
        <textarea v-if="copying" readonly rows="4" :value="copyValue" @focus="selectCopy" />
      </label>
    </details>
  </section>
</template>

<style scoped>
.round-summary,
.summary-value,
.evidence-list > div {
  min-width: 0;
  overflow-wrap: anywhere;
}
.evidence-list {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 0.35rem 0.85rem;
  margin: 0;
}
.evidence-list dt {
  color: var(--wf-text-2, inherit);
}
.evidence-list dd,
.summary-row h3,
.summary-row p,
.summary-fact-list dd {
  margin: 0;
}
.evidence-list dd {
  font-weight: 600;
}
.summary-head,
.summary-row {
  display: grid;
  grid-template-columns: minmax(5.5rem, 26%) minmax(0, 1fr);
  gap: 0.55rem;
}
.summary-head {
  margin-block: 0.55rem 0.18rem;
}
.summary-row {
  border-block-start: 1px solid var(--wf-border, currentColor);
  padding-block: 0.38rem;
}
.summary-row h3 {
  font-size: 1rem;
}
.summary-status {
  display: inline;
  font-weight: 600;
  margin-inline-end: 0.45rem;
}
.summary-alert {
  color: var(--wf-danger, currentColor);
  font-weight: 600;
}
.summary-details summary,
.copy-report summary {
  cursor: pointer;
}
.summary-details p,
.summary-fact-list {
  margin-block: 0.25rem;
}
.summary-fact-list > div {
  display: grid;
  grid-template-columns: minmax(4em, 0.85fr) minmax(0, 1.15fr);
  gap: 0.35rem;
}
/* Keep collapsed explanations beside the result in a roomy dialog.
   Open details remain full-width; narrow layouts keep their original flow. */
@media (min-width: 1100px) {
  .summary-value {
    display: flex;
    flex-wrap: wrap;
    align-items: baseline;
    gap: 0.15rem 0.65rem;
  }
  .summary-value > p {
    flex: 1 1 24rem;
  }
  .summary-value > :deep(details:not([open])) {
    flex: 0 0 auto;
  }
  .summary-value > :deep(details[open]) {
    flex: 1 0 100%;
  }
}
.copy-report {
  margin-block-start: 0.45rem;
}
.copy-report label,
.copy-report textarea {
  display: block;
  width: 100%;
  min-width: 0;
  box-sizing: border-box;
}
.fact-reading:focus-visible,
.summary-details summary:focus-visible {
  outline: 2px solid currentColor;
  outline-offset: 2px;
}
.summary-row-name {
  position: absolute;
  width: 1px;
  height: 1px;
  overflow: hidden;
  clip-path: inset(50%);
}
@media (max-width: 420px) {
  .evidence-list,
  .summary-fact-list > div {
    grid-template-columns: minmax(0, 1fr);
  }
  .summary-head,
  .summary-row {
    grid-template-columns: minmax(4.4rem, 30%) minmax(0, 1fr);
    gap: 0.35rem;
  }
}
@media (max-width: 639px) {
  .round-summary :deep(summary) {
    min-height: var(--wf-touch-min, 44px);
    padding-block: var(--wf-space-3, 12px);
  }
}
</style>
