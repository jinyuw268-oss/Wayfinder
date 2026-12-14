<!-- 侧栏底部的运行状态(紧凑):上传 / 下载速率与累计、连接数、内存、内核运行时长;读不到时只显示简短原因,全文放 title。 -->
<script setup lang="ts">
import { computed } from 'vue'
import type { ErrorInfo } from '@/api'
import { formatBytes, formatDuration, formatRate, kernelState, memSource } from '@/styles/semantic'
import { describeError, formatTime, useNow } from '@/views/shared'
import { memoryFigure, shortReason } from '../labels'
import {
  freshSnapshot,
  kernelUptimeSec,
  trafficReading,
  useOverviewSource,
  useTrafficSource,
  type Reason,
} from '../runtime'

interface Cell {
  text: string
  title: string
  /** 显示的是原因而不是数值。 */
  problem?: boolean
}

const overview = useOverviewSource()
const traffic = useTrafficSource()
const now = useNow(1000)

const READING: Cell = { text: '读取中', title: '正在读取', problem: true }
const reasonCell = (r: Reason): Cell => ({ text: shortReason(r), title: describeError(r), problem: true })

/** at 有值表示这不是实时流的数值,而是概览快照在那一刻读到的。 */
function rateCell(what: string, bps: number, total: number, at?: string): Cell {
  const note = at ? `（${formatTime(at)} 读到）` : ''
  return {
    text: `${formatRate(bps)} · ${formatBytes(total)}`,
    title: `${what}速率 ${formatRate(bps)}，本次运行累计 ${formatBytes(total)}${note}`,
  }
}

const rows = computed(() => {
  const snap = freshSnapshot(overview)
  const snapError = overview.resource.error.value
  const missing = (item?: ErrorInfo): Cell => (item ? reasonCell(item) : snapError ? reasonCell(snapError) : READING)

  const t = trafficReading(overview, traffic)
  const noTraffic = t.reason ? reasonCell(t.reason) : READING
  const at = t.sample && !t.live ? t.sample.at : undefined
  const up = t.sample ? rateCell('上传', t.sample.upBps, t.sample.upTotalBytes, at) : noTraffic
  const down = t.sample ? rateCell('下载', t.sample.downBps, t.sample.downTotalBytes, at) : noTraffic

  const connError = snap?.errors?.connections
  const conn: Cell =
    snap && !connError
      ? { text: String(snap.connections), title: `当前 ${snap.connections} 条连接` }
      : missing(connError)

  const memError = snap?.errors?.memory
  let mem = missing(memError)
  if (snap?.memory && !memError) {
    const f = memoryFigure(snap.memory)
    mem = { text: formatBytes(f.bytes), title: `${memSource[f.source]} ${formatBytes(f.bytes)}` }
  }

  // 这一行是内核运行时长(不是面板的);内核不在运行时显示它的状态(已停止 / 启动中 / 停止中 / 异常)。
  let uptime = missing()
  const k = snap?.kernel
  if (k) {
    const sec = kernelUptimeSec(k, overview.receivedAt.value, now.value)
    const state = kernelState[k.state].label
    uptime =
      sec !== undefined
        ? { text: formatDuration(sec), title: `内核已运行 ${formatDuration(sec)}` }
        : { text: state, title: k.error ? describeError(k.error) : `内核${state}`, problem: true }
  }

  return [
    { key: 'up', label: '上传', cell: up },
    { key: 'down', label: '下载', cell: down },
    { key: 'conn', label: '连接', cell: conn },
    { key: 'mem', label: '内存', cell: mem },
    { key: 'uptime', label: '内核运行', cell: uptime },
  ]
})
</script>

<template>
  <section class="shell-status" aria-label="运行状态">
    <p class="shell-status__title">运行状态</p>
    <dl class="shell-status__list">
      <div v-for="row in rows" :key="row.key" class="shell-status__row">
        <dt class="shell-status__label">{{ row.label }}</dt>
        <dd
          class="shell-status__value wf-num wf-truncate"
          :class="{ 'shell-status__value--problem': row.cell.problem }"
          :title="row.cell.title"
        >
          {{ row.cell.text }}
        </dd>
      </div>
    </dl>
  </section>
</template>

<style scoped>
.shell-status {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-2);
  padding: var(--wf-space-3) var(--wf-space-2) 0;
  border-top: var(--wf-border-width) solid var(--wf-border);
  font-size: var(--wf-text-xs);
}

.shell-status__title {
  color: var(--wf-text-3);
  font-weight: var(--wf-weight-medium);
}

.shell-status__list {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-1);
  margin: 0;
}

.shell-status__row {
  display: grid;
  grid-template-columns: auto minmax(0, 1fr);
  gap: var(--wf-space-2);
}

.shell-status__label {
  color: var(--wf-text-3);
}

.shell-status__value {
  margin: 0;
  text-align: right;
  color: var(--wf-text-2);
}

.shell-status__value--problem {
  color: var(--wf-text-3);
}
</style>
