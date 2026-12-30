<script setup lang="ts">
import { reactive, ref } from 'vue'
import { validToolVersion, type Observation } from './viewModel'
const manual = defineModel<Observation[]>({ required: true })
const initialExternal = {
  tool: 'hgrguard',
  mode: 'gateway',
  version: '',
  timestamp: '',
  score: '',
  maxScore: '',
  warnings: '',
  anomalies: '',
}
const toolbar = reactive({ ...initialExternal })
const manualError = ref('')
const platform = ref('应用内通知')
const feedback = ref('')
const date = ref('')
const terminal = reactive({ item: 'dns', result: '无法确认', time: '' })
const choices = [
  ['dns', 'DNS'],
  ['https', 'HTTPS 出口'],
  ['udp', 'UDP 出口'],
  ['ipv6', 'IPv6'],
  ['timezone', '时区'],
  ['language', '语言'],
  ['location', '定位'],
  ['clock', '系统时钟'],
] as const
function exactTime(value: string) {
  const epoch = Date.parse(value)
  return Number.isFinite(epoch) && epoch <= Date.now() && new Date(epoch).toISOString().replace('.000Z', 'Z') === value
}
function appendRecord(name: string, observed: string, observedAt: string) {
  const id = 'external.' + name
  manual.value = [
    ...manual.value.filter((o) => o.id !== id),
    {
      id,
      observed,
      observedAt,
      source: 'manual_record',
      status: 'observed',
      reason: 'manual_entry',
    },
  ]
}
function noteTerminal() {
  if (
    !choices.some(([key]) => key === terminal.item) ||
    !['一致', '有差异', '无法确认'].includes(terminal.result) ||
    !exactTime(terminal.time)
  ) {
    manualError.value = '请核对终端项目、结果及实际 UTC 时间。'
    return
  }
  appendRecord('manual_' + terminal.item, '人工核对 · ' + terminal.result, terminal.time)
  manualError.value = ''
}
function recordFeedback() {
  const when = date.value + 'T00:00:00Z'
  if (
    !['应用内通知', '平台站内信', '客服答复'].includes(platform.value) ||
    !['notice', 'restriction', 'none_reported'].includes(feedback.value) ||
    !/^\d{4}-\d{2}-\d{2}$/.test(date.value) ||
    !exactTime(when)
  ) {
    manualError.value = '请单独核对平台来源、反馈及日期。'
    return
  }
  appendRecord('platform_source', platform.value, when)
  appendRecord('platform_date', date.value, when)
  appendRecord('platform_feedback', feedback.value, when)
  manualError.value = ''
}
const toolFields = new Set(['tool', 'mode', 'version', 'score', 'max_score', 'warnings', 'anomalies'])
function recordExternal() {
  const { tool, mode, version, timestamp, score, maxScore, warnings, anomalies } = toolbar
  const withScore = score !== '' || maxScore !== ''
  if (
    !['hgrguard', 'other_verified_tool'].includes(tool) ||
    !['gateway', 'redir_host', 'other'].includes(mode) ||
    !validToolVersion(version) ||
    !exactTime(timestamp) ||
    !/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z$/.test(timestamp) ||
    [warnings, anomalies].some((v) => v !== '' && !/^\d{1,5}$/.test(v)) ||
    (withScore &&
      (!/^\d{1,5}$/.test(score) ||
        !/^\d{1,5}$/.test(maxScore) ||
        Number(maxScore) < 1 ||
        Number(score) > Number(maxScore)))
  ) {
    manualError.value = '请核对版本、UTC 时间与原始得分。填写了得分也要填写满分。'
    return
  }
  const fields: [string, string | number][] = [
    ['tool', tool],
    ['mode', mode],
    ['version', version],
  ]
  if (withScore) fields.push(['score', Number(score)], ['max_score', Number(maxScore)])
  if (warnings !== '') fields.push(['warnings', Number(warnings)])
  if (anomalies !== '') fields.push(['anomalies', Number(anomalies)])
  const rows: Observation[] = fields.map(([id, observed]) => ({
    id: 'external.' + id,
    observed,
    observedAt: timestamp,
    source: 'manual_record',
    status: 'observed',
    reason: 'manual_entry',
  }))
  manual.value = [...rows, ...manual.value.filter((o) => !toolFields.has(o.id.slice(9)))]
  manualError.value = ''
}
function clearManual() {
  manual.value = []
  Object.assign(toolbar, initialExternal)
  feedback.value = ''
  platform.value = '应用内通知'
  date.value = ''
  Object.assign(terminal, { item: 'dns', result: '无法确认', time: '' })
  manualError.value = ''
}
</script>

<template>
  <details>
    <summary>手工记录外部结果与终端单项</summary>
    <form class="strict-actions" @submit.prevent="noteTerminal">
      <label class="wf-field">
        终端单项
        <select v-model="terminal.item" class="wf-select" name="terminalItem">
          <option v-for="[id, label] in choices" :key="id" :value="id">{{ label }}</option>
        </select>
      </label>
      <label class="wf-field">
        手填结果
        <select v-model="terminal.result" class="wf-select" name="terminalResult">
          <option>无法确认</option>
          <option>一致</option>
          <option>有差异</option>
        </select>
      </label>
      <label class="wf-field">
        终端核对时间（UTC）
        <input
          v-model="terminal.time"
          class="wf-input"
          name="terminalTime"
          maxlength="20"
          placeholder="YYYY-MM-DDTHH:mm:ssZ"
          required
        />
      </label>
      <button class="wf-btn" type="submit">记录终端单项</button>
    </form>
    <form class="strict-actions" @submit.prevent="recordExternal">
      <label class="wf-field">
        工具
        <select v-model="toolbar.tool" class="wf-select" name="tool">
          <option value="hgrguard">HgrGuard</option>
          <option value="other_verified_tool">其他已核对工具</option>
        </select>
      </label>
      <label class="wf-field">
        版本
        <input v-model="toolbar.version" class="wf-input" name="version" maxlength="40" required />
      </label>
      <label class="wf-field">
        实测时间（UTC）
        <input
          v-model="toolbar.timestamp"
          class="wf-input"
          name="timestamp"
          placeholder="YYYY-MM-DDTHH:mm:ssZ"
          maxlength="20"
          required
        />
      </label>
      <label class="wf-field">
        原始模式
        <select v-model="toolbar.mode" class="wf-select" name="mode">
          <option value="gateway">gateway</option>
          <option value="redir_host">redir_host</option>
          <option value="other">其他</option>
        </select>
      </label>
      <label class="wf-field">
        原始得分
        <input v-model="toolbar.score" class="wf-input" name="score" inputmode="numeric" maxlength="5" />
      </label>
      <label class="wf-field">
        原始满分
        <input v-model="toolbar.maxScore" class="wf-input" name="maxScore" inputmode="numeric" maxlength="5" />
      </label>
      <label class="wf-field">
        警告数
        <input v-model="toolbar.warnings" class="wf-input" name="warnings" type="number" min="0" max="99999" />
      </label>
      <label class="wf-field">
        异常数
        <input v-model="toolbar.anomalies" class="wf-input" name="anomalies" type="number" min="0" max="99999" />
      </label>
      <button class="wf-btn" type="submit">记录工具成绩</button>
    </form>
    <form class="strict-actions" @submit.prevent="recordFeedback">
      <label class="wf-field">
        反馈来源
        <select v-model="platform" class="wf-select" name="platform">
          <option>应用内通知</option>
          <option>平台站内信</option>
          <option>客服答复</option>
        </select>
      </label>
      <label class="wf-field">
        反馈日期（UTC）
        <input v-model="date" class="wf-input" name="platformDate" type="date" required />
      </label>
      <label class="wf-field">
        平台反馈
        <select v-model="feedback" class="wf-select" name="feedback" required>
          <option value="">未知</option>
          <option value="notice">有提示</option>
          <option value="restriction">有限制</option>
          <option value="none_reported">未见提示</option>
        </select>
      </label>
      <button class="wf-btn" type="submit">记录平台反馈</button>
      <button v-if="manual.length" class="wf-btn" type="button" @click="clearManual">
        清除本页手填记录
      </button>
    </form>
    <p v-if="manualError" role="alert">{{ manualError }}</p>
    <p>只在本页保留，不影响网络判定。</p>
  </details>
</template>

<style scoped>
.strict-actions {
  display: flex;
  flex-wrap: wrap;
  gap: var(--wf-space-2);
  align-items: center;
}
.strict-actions label {
  flex: 1 1 12rem;
  min-width: 0;
}
.strict-actions :is(input, select) {
  max-width: 100%;
}
@media (max-width: 639px) {
  .strict-actions :is(input, select) {
    min-height: var(--wf-touch-min);
  }
}
</style>
