<script setup lang="ts">
import { computed, ref } from 'vue'
import { sourceText, statusText, type Observation } from './viewModel'
import { roundObservationSource, type RoundSummaryRow } from './roundSummary'
import { domainPresentation, observationNames, observationReason, presentationValue } from './protectedPresentation'

const props = defineProps<{ row: RoundSummaryRow; terminalAssociated: boolean }>()
const domain = computed(() => domainPresentation(props.row.id === 'system' ? props.row.entries : []))
const otherEntries = computed(() => props.row.entries.filter((item) => !domain.value.isDomain(item)))
const pageSize = 32
const domainPage = ref(0)
function isTerminalMatch(item: Observation) {
  return /^(terminal\.network\.(gateway|dns)_matches)$/.test(item.id) && typeof item.observed === 'boolean'
}
function currentHit(rule: Observation) {
  return rule.status === 'passed' && rule.observed === true && rule.reason !== 'prior_confirmed'
}
</script>

<template>
  <details v-if="row.id === 'terminal' && terminalAssociated && !row.entries.some(isTerminalMatch)">
    <summary>终端证据与本机权限</summary>
    <p>
      本机须有授权基线，并可读取。须用有效现场交接文件。符合条件时，两个参数一起用。<code>-RoundFile</code>
      指定交接。<code>-UseLocalBaseline</code>。无权读取时请核对权限。补读只查看本轮，不重新采集。
    </p>
  </details>
  <details v-if="row.id === 'system' && row.entries.length">
    <summary>域名计数与 Windows 记录</summary>
    <dl class="evidence-list" aria-label="本轮域名规则计数">
      <template v-for="counter in domain.counts" :key="counter.key">
        <dt>{{ counter.label }}</dt>
        <dd>
          {{
            !counter.item
              ? '缺少证据'
              : counter.item.reason === 'policy_not_applicable'
                ? '不适用'
                : counter.item.status === 'not_applicable'
                  ? '未配置'
                  : typeof counter.item.observed === 'number'
                    ? counter.item.observed
                    : statusText[counter.item.status]
          }}
          <template v-if="counter.item">
            · {{ sourceText[counter.item.source] }} · {{ observationReason(counter.item) }}
            <time :datetime="counter.item.observedAt">{{ counter.item.observedAt }}</time>
          </template>
        </dd>
      </template>
    </dl>
    <p v-if="domain.limited">逐条证据可能超出容量或不可用。未核实数量不记为零。</p>
    <details v-if="domain.pairs.length">
      <summary>逐条命中与相邻对照（{{ domain.pairs.length }} 条）</summary>
      <p>
        累计成对实测 {{ domain.sampled }} / {{ domain.total }}，拒绝命中 {{ domain.hits }} 条。
      </p>
      <p>只累计当前绑定的有效回执。此前批次显示本轮核对时间。换设备、出口或规则后重新计数。租约换代也会清零。</p>
      <p v-if="domain.sampled < domain.total">每轮最多测 32 条，限时 3 秒。请重新发起检测以继续。补读不会继续测量。</p>
      <div v-if="domain.pairs.length > pageSize" class="check-actions">
        <button type="button" class="wf-btn" :disabled="domainPage === 0" @click="domainPage--">上一页</button>
        <span aria-live="polite"> 第 {{ domainPage + 1 }} / {{ Math.ceil(domain.pairs.length / pageSize) }} 页 </span>
        <button
          type="button"
          class="wf-btn"
          :disabled="(domainPage + 1) * pageSize >= domain.pairs.length"
          @click="domainPage++"
        >
          下一页
        </button>
      </div>
      <ul>
        <li
          v-for="pair in domain.pairs.slice(domainPage * pageSize, (domainPage + 1) * pageSize)"
          :key="pair.id"
        >
          规则 {{ pair.id }}：{{ pair.conclusion }}。命中拒绝：{{
            pair.rule ? statusText[pair.rule.status] : '缺少证据'
          }}；相邻对照：{{ pair.control ? statusText[pair.control.status] : '缺少证据' }}。
          <span v-if="pair.rule">
            {{ sourceText[pair.rule.source] }} · {{ observationReason(pair.rule) }}
            <span v-if="currentHit(pair.rule)">本轮最近命中</span>
            <time :datetime="pair.rule.observedAt"> {{ pair.rule.observedAt }}。 </time>
          </span>
          <span v-if="pair.control">
            {{ sourceText[pair.control.source] }} · {{ observationReason(pair.control) }}
            <time :datetime="pair.control.observedAt"> {{ pair.control.observedAt }}。 </time>
          </span>
        </li>
      </ul>
    </details>
    <p>Windows 系统记录只读。包括地区、时区、定位、语言和时钟。这里不更改系统设置。</p>
  </details>
  <details v-if="otherEntries.length">
    <summary>查看该项证据</summary>
    <dl
      v-for="item in otherEntries"
      :key="(item.recordOrigin ? item.recordOrigin + ':' : '') + item.source + ':' + item.id"
      class="evidence-list"
    >
      <dt>{{ observationNames[item.id] ?? '规则或扩展观察' }}</dt>
      <dd>
        {{
          item.id === 'gateway.protection.active_port' && item.observed !== undefined
            ? '端口已遮盖'
            : presentationValue(item)
        }}
        · {{ roundObservationSource(item) }} · {{ statusText[item.status] }}。 {{ observationReason(item) }}。
        <time :datetime="item.observedAt">{{ item.observedAt }}</time>
      </dd>
    </dl>
  </details>
</template>

<style scoped>
.check-actions {
  display: flex;
  flex-wrap: wrap;
  gap: var(--wf-space-2);
}
.evidence-row {
  border-block-start: 1px solid currentColor;
  padding-block-start: var(--wf-space-2);
}
.evidence-list {
  display: grid;
  grid-template-columns: minmax(0, 1fr) minmax(0, 2fr);
  gap: 0.25rem 0.75rem;
}
.evidence-list dd {
  margin: 0;
}
@media (max-width: 420px) {
  .evidence-list {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>
