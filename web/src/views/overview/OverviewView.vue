<!-- 概览(/overview):内核状态与透明代理、网络检测、流量与内存的实时曲线、连接数、测速排队与面板运行时长;快照与流量实时流和侧栏底部共用。 -->
<script setup lang="ts">
import { computed, watch } from 'vue'
import { useRoute } from 'vue-router'
import { api, type MemSample } from '@/api'
import EmptyState from '@/components/EmptyState.vue'
import ErrorState from '@/components/ErrorState.vue'
import PageHeader from '@/components/PageHeader.vue'
import { RouterLink } from 'vue-router'
import { useResource } from '@/composables/useResource'
import { useStream } from '@/composables/useStream'
import { formatBytes, formatRate, memSource } from '@/styles/semantic'
import { buildExitRows, type LoadState } from './exitBoard'
import { formatMbps, MEMORY_LINES, TRAFFIC_LINES } from './chart'
import { useEvents, useNow } from '@/views/shared'
import { useSharedConnectivity, useSharedGroups } from './overviewReads'
import { memoryFigure } from '@/views/shell/labels'
import {
  CHART_WINDOW_SEC,
  freshSnapshot,
  pickReading,
  sinceSnapshot,
  snapshotClock,
  trafficReading,
  useOverviewSource,
  useTrafficSource,
} from '@/views/shell/runtime'
import { createRecorder } from '@/views/shell/trend'
import ConnectivityCard from './components/ConnectivityCard.vue'
import ExitTable from './components/ExitTable.vue'
import FigureStat from './components/FigureStat.vue'
import RuntimeTiles from './components/RuntimeTiles.vue'
import SitesTable from './components/SitesTable.vue'
import SubFailList from './components/SubFailList.vue'
import TrendCard from './components/TrendCard.vue'

/** 速率曲线纵轴至少到 1 KB/s;内存曲线至少到 1 MB。 */
const RATE_FLOOR = 1024
const MEMORY_FLOOR = 1024 * 1024

const route = useRoute()
const overview = useOverviewSource()
const routing = useResource((signal) => api.routingGet(signal))
const groups = useSharedGroups()
const chains = useResource((signal) => api.chainsList(signal))
const proxies = useResource((signal) => api.proxiesGet(signal))
const subscriptions = useResource((signal) => api.subscriptionsList(signal))
const connections = useResource((signal) => api.connectionsList(signal))
const sites = useResource((signal) => api.sitesCheck({}, signal))
const panel = useResource((signal) => api.panelSettingsGet(signal))
const connectivity = useSharedConnectivity()

function stateOf(data: unknown, error: unknown, loading: boolean): LoadState {
  if (data !== undefined) return 'ok'
  if (error) return 'error'
  return loading ? 'loading' : 'error'
}
const snapshot = overview.resource.data
const receivedAt = overview.receivedAt
const traffic = useTrafficSource()
const trafficTrend = traffic.trend
const now = useNow(1000)
const endSec = computed(() => now.value / 1000)
/** 快照刷新失败时,下方各块显示的是这个时刻读到的数据。 */
const staleAt = computed(() => (overview.resource.stale.value ? receivedAt.value : undefined))
const asOf = computed(() => snapshotClock(overview, now.value))

const memoryRecorder = createRecorder(2, CHART_WINDOW_SEC)
const memoryTrend = memoryRecorder.trend
const recordMemory = (m: MemSample) =>
  memoryRecorder.record([m.rssBytes ?? null, m.inuseBytes], Date.parse(m.at) / 1000)
const memoryStream = useStream<MemSample>((h) => api.memoryStream(h), recordMemory, { holdWhenHidden: true })
watch(memoryStream.error, (e) => {
  if (e) memoryRecorder.markBreak()
})
const memory = useResource((signal) => api.memoryGet(signal))
watch(memory.data, (m) => {
  if (m) recordMemory(m)
})

function refresh() {
  void overview.resource.reload()
  void memory.reload()
}
useEvents(['kernel.state', 'tproxy.degraded'], refresh, { onReconnect: refresh })

const trafficNow = computed(() => trafficReading(overview, traffic, true))
const memoryNow = computed(() => {
  const snap = freshSnapshot(overview)
  return pickReading(memoryStream, {
    fallbacks: [memory.stale.value ? undefined : memory.data.value, snap?.memory],
    itemError: snap?.errors?.memory,
    otherError: memory.error.value,
    keepLast: true,
  })
})
const memoryMain = computed(() => (memoryNow.value.sample ? memoryFigure(memoryNow.value.sample) : undefined))

const windowText = `最近 ${CHART_WINDOW_SEC} 秒`
const exitBoard = computed(() => {
  return buildExitRows({
    routing: routing.data.value,
    routingState: stateOf(routing.data.value, routing.error.value, routing.loading.value),
    groups: groups.data.value,
    groupsState: stateOf(groups.data.value, groups.error.value, groups.loading.value),
    chains: chains.data.value,
    chainsState: stateOf(chains.data.value, chains.error.value, chains.loading.value),
    proxies: proxies.data.value,
    proxiesState: stateOf(proxies.data.value, proxies.error.value, proxies.loading.value),
    connections: connections.data.value?.connections,
    connectionsState: stateOf(connections.data.value, connections.error.value, connections.loading.value),
    direct: connectivity.report.data.value?.direct,
  })
})
const exitLoading = computed(() => exitBoard.value.rows.length === 0 && !exitBoard.value.empty && routing.loading.value)
const trafficLabel = computed(() => {
  const s = trafficNow.value.sample
  const head = `${windowText}的上传与下载速率曲线`
  return s ? `${head}。当前上传 ${formatRate(s.upBps)}，下载 ${formatRate(s.downBps)}。` : `${head}。`
})
const memoryLabel = computed(() => {
  const f = memoryMain.value
  const head = `${windowText}的内存曲线`
  return f ? `${head}。当前${memSource[f.source]} ${formatBytes(f.bytes)}。` : `${head}。`
})
</script>

<template>
  <div>
    <PageHeader :title="route.meta.title">
      <SubFailList
        :subscriptions="subscriptions.data.value ?? []"
        :unread="!!subscriptions.error.value && subscriptions.data.value === undefined"
        @retry="subscriptions.reload()"
      />
    </PageHeader>
    <div class="wf-stack">
      <ErrorState
        v-if="routing.error.value"
        :error="routing.error.value"
        :retry-in-ms="routing.retryInMs.value"
        @retry="routing.reload()"
      />
      <div v-else-if="exitBoard.empty && !exitLoading" class="wf-card">
        <EmptyState title="还没有启用的分流" description="打开一条分流后，这里列出出口。">
          <RouterLink :to="{ name: 'settings-routing' }" class="wf-btn wf-btn--sm">目标分流</RouterLink>
        </EmptyState>
      </div>
      <ExitTable v-else :rows="exitBoard.rows" :empty="false" :loading="exitLoading" />

      <div class="overview__split">
        <TrendCard
          title="近 120 秒"
          window-label=""
          :x-marks="true"
          :height="168"
          :stream="traffic.stream"
          :reading="trafficNow"
          :trend="trafficTrend"
          :lines="TRAFFIC_LINES"
          :end-sec="endSec"
          :format="formatMbps"
          :floor="RATE_FLOOR"
          :chart-label="trafficLabel"
        >
          <template #default="{ sample }">
            <div class="overview__figures">
              <FigureStat
                label="上传"
                :color="TRAFFIC_LINES[0]?.color"
                :value="formatRate(sample.upBps)"
                :sub="`本次运行累计 ${formatBytes(sample.upTotalBytes)}`"
              />
              <FigureStat
                label="下载"
                :color="TRAFFIC_LINES[1]?.color"
                :value="formatRate(sample.downBps)"
                :sub="`本次运行累计 ${formatBytes(sample.downTotalBytes)}`"
              />
            </div>
          </template>
        </TrendCard>
        <ConnectivityCard />
      </div>

      <SitesTable
        :sites="sites.data.value?.sites ?? []"
        :names="panel.data.value?.sites ?? []"
        :loading="sites.loading.value && !sites.data.value"
        :error="sites.error.value"
        :has-report="sites.data.value !== undefined"
        @retry="sites.reload()"
      />

      <p v-if="snapshot && staleAt !== undefined" class="overview__note" role="status">刷新失败，显示较早的数据。</p>
      <RuntimeTiles
        v-if="snapshot"
        :snapshot="snapshot"
        :panel-uptime-sec="sinceSnapshot(snapshot.panelUptimeSec, receivedAt, asOf)"
      />

      <TrendCard
        title="内存"
        :stream="memoryStream"
        :reading="memoryNow"
        :trend="memoryTrend"
        :lines="MEMORY_LINES"
        :end-sec="endSec"
        :format="formatBytes"
        :floor="MEMORY_FLOOR"
        :chart-label="memoryLabel"
      >
        <template #default="{ sample }">
          <div v-if="memoryMain" class="overview__figures">
            <FigureStat
              :label="memSource[memoryMain.source]"
              :color="MEMORY_LINES[memoryMain.source === 'rss' ? 0 : 1]?.color"
              :value="formatBytes(memoryMain.bytes)"
            />
            <FigureStat
              v-if="memoryMain.source === 'rss'"
              :label="memSource.inuse"
              :color="MEMORY_LINES[1]?.color"
              :value="formatBytes(sample.inuseBytes)"
              minor
            />
          </div>
          <p v-if="memoryMain?.source === 'inuse'" class="overview__note">暂无常驻内存。</p>
        </template>
      </TrendCard>
    </div>
  </div>
</template>

<style scoped>
.overview__split {
  display: grid;
  gap: var(--wf-space-4);
  grid-template-columns: minmax(0, 1.4fr) minmax(0, 0.8fr);
}

@media (max-width: 899px) {
  .overview__split {
    grid-template-columns: 1fr;
  }
}

.overview__figures {
  display: flex;
  flex-wrap: wrap;
  gap: var(--wf-space-4) var(--wf-space-8);
}

.overview__note {
  font-size: var(--wf-text-xs);
  color: var(--wf-text-3);
}
</style>
