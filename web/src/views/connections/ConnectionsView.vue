<!--
  连接(/connections):内核当前的活动连接。首屏先读一次连接表(connectionsList),随后以实时流(connectionsStream,约每秒一帧)为主;
  顶部汇总连接数与总流量,可搜索、排序、暂停 / 继续刷新,可关闭单条或全部连接。继续刷新或断线重连之后,收到新帧才标「实时更新中」。
  实时流断开时自动重连;数据源报错(连接还在)时说明暂不可用、恢复后自动继续。已有数据时在卡片上单独说明原因;
  还没有数据且首屏读取失败时只显示首屏读取的错误块,实时流的原因作为其中的附注;首屏还在读取时写在「正在读取连接…」下面。
-->
<script setup lang="ts">
import { computed, ref, useId } from 'vue'
import { useResource } from '@/composables/useResource'
import { RouterLink, useRoute } from 'vue-router'
import { ArrowDown, ArrowUp, Pause, Play, Search, TriangleAlert, X } from '@lucide/vue'
import { api } from '@/api'
import EmptyState from '@/components/EmptyState.vue'
import LoadingState from '@/components/LoadingState.vue'
import PageHeader from '@/components/PageHeader.vue'
import { showToast } from '@/composables/useToast'
import { formatBytes, type Tone } from '@/styles/semantic'
import {
  ConfirmDialog,
  ReadErrorBlock,
  describeError,
  formatTime,
  SegmentedRadio,
  useAction,
  useConfirm,
  useNow,
} from '@/views/shared'
import LineMark from '@/views/shared/LineMark.vue'
import { groupDevices } from './devices'
import ConnectionsSummary from './components/ConnectionsSummary.vue'
import ConnectionsTable from './components/ConnectionsTable.vue'
import { defaultDir, filterRows, sortOptions, sortRows, toRow, type ConnRow, type SortDir, type SortKey } from './model'
import { useConnectionsFeed } from './useConnectionsFeed'

const route = useRoute()
const baseId = useId()
const feed = useConnectionsFeed()
const now = useNow(1000)
const confirm = useConfirm()

const viewMode = ref<'device' | 'row'>('device')
const openIps = ref(new Set<string>())
const lan = useResource((signal) => api.lanClients(signal))
const groups = useResource((signal) => api.groupsList(signal))
const chains = useResource((signal) => api.chainsList(signal))
const query = ref('')
const sortKey = ref<SortKey>('start')
const sortDir = ref<SortDir>('desc')

const snapshot = computed(() => feed.snapshot.value)
const allRows = computed(() => (snapshot.value?.connections ?? []).map((c) => toRow(c, feed.rates.value)))
const rows = computed(() => sortRows(filterRows(allRows.value, query.value), sortKey.value, sortDir.value))
const devices = computed(() =>
  groupDevices(
    snapshot.value?.connections ?? [],
    lan.data.value ?? [],
    groups.data.value ?? [],
    chains.data.value ?? [],
  ),
)

function toggleIp(ip: string) {
  const next = new Set(openIps.value)
  if (next.has(ip)) next.delete(ip)
  else next.add(ip)
  openIps.value = next
}

function onSort(key: SortKey) {
  if (key === sortKey.value) sortDir.value = sortDir.value === 'asc' ? 'desc' : 'asc'
  else {
    sortKey.value = key
    sortDir.value = defaultDir(key)
  }
}

function onSortSelect(value: string) {
  const opt = sortOptions.find((o) => o.key === value)
  if (opt) onSort(opt.key)
}

// ---- 实时状态 ----
const streamError = computed(() => feed.streamError.value)
/** 实时流断开、正在重连;否则的错误是数据源报的(连接还在,数据源恢复后自动继续)。 */
const reconnecting = computed(() => streamError.value?.code === 'network')
const dataTime = computed(() => (snapshot.value ? formatTime(snapshot.value.at) : ''))

const status = computed<{ tone: Tone; text: string }>(() => {
  if (feed.paused.value) return { tone: 'neutral', text: '已暂停刷新' }
  if (streamError.value) {
    return reconnecting.value
      ? { tone: 'danger', text: '实时数据中断 · 正在重连' }
      : { tone: 'warn', text: '实时数据暂不可用' }
  }
  if (feed.live.value) return { tone: 'ok', text: '实时更新中 · 约每秒一次' }
  return { tone: 'info', text: '正在连接实时数据…' }
})

/** 已有数据时,中断说明里接下来会怎样。 */
const noteNext = computed(() => (reconnecting.value ? '正在自动重连，恢复后继续更新' : '数据源恢复后自动继续更新'))

/** 还没有数据时实时流的原因(带错误码):首屏读取失败时作错误块的附注,首屏还在读取时写在「正在读取连接…」下面。 */
const streamReason = computed(() => {
  const e = streamError.value
  return e ? `${describeError(e)}（错误码 ${e.code}）` : ''
})

/** 实时流报内核没在运行或连不上时,在中断说明(还没有数据时是首屏错误的附注)里补一句去哪里看。 */
const kernelDown = computed(() => {
  const code = streamError.value?.code
  return code === 'unavailable' || code === 'kernel_unreachable'
})

// ---- 关闭连接 ----
const closeOne = useAction((row: ConnRow) => api.connectionsClose(row.id), {
  key: (row) => row.id,
  success: (_v, row) => `已关闭连接：${row.target}`,
  failure: '关闭连接失败',
})

async function onClose(row: ConnRow) {
  const r = await closeOne.run(row)
  if (r.ok) feed.drop([row.id])
}

const closeAll = useAction(() => api.connectionsCloseAll(), { success: false, failure: '关闭全部连接失败' })

async function onCloseAll() {
  const n = snapshot.value?.connections.length ?? 0
  await confirm({
    title: '关闭全部连接',
    message: `确定关闭全部 ${n} 条？进行中的会中断。`,
    danger: true,
    confirmText: '全部关闭',
    onConfirm: async () => {
      const r = await closeAll.run()
      if (!r.ok) throw r.error
      feed.drop()
      showToast(n ? `已关闭全部连接（${n} 条）` : '已关闭全部连接', 'ok')
    },
  })
}
</script>

<template>
  <section class="wf-stack">
    <PageHeader :title="route.meta.title" description="按设备看当前连接。">
      <button v-if="feed.paused.value" type="button" class="wf-btn" @click="feed.resume()">
        <Play :size="16" aria-hidden="true" />
        继续刷新
      </button>
      <button v-else type="button" class="wf-btn" @click="feed.pause()">
        <Pause :size="16" aria-hidden="true" />
        暂停刷新
      </button>
      <button
        type="button"
        class="wf-btn wf-btn--danger"
        :disabled="closeAll.busy.value || !snapshot || !snapshot.connections.length"
        @click="onCloseAll"
      >
        <X :size="16" aria-hidden="true" />
        关闭全部
      </button>
    </PageHeader>

    <ConnectionsSummary v-if="snapshot" :snapshot="snapshot" :rates="feed.rates.value" :shown="rows.length" />

    <div class="wf-card conn-card">
      <div class="conn-toolbar">
        <div v-if="snapshot" class="conn-search">
          <label :for="`${baseId}-q`" class="wf-sr-only">搜索连接</label>
          <Search :size="16" class="conn-search__icon" aria-hidden="true" />
          <input
            :id="`${baseId}-q`"
            v-model="query"
            type="search"
            class="wf-input conn-search__input"
            placeholder="IP 或域名"
            autocomplete="off"
          />
        </div>
        <div v-if="snapshot" class="conn-sortbar">
          <label :for="`${baseId}-sort`" class="conn-sortbar__label">排序</label>
          <select
            :id="`${baseId}-sort`"
            class="wf-select conn-sortbar__select"
            :value="sortKey"
            @change="onSortSelect(($event.target as HTMLSelectElement).value)"
          >
            <option v-for="o in sortOptions" :key="o.key" :value="o.key">{{ o.label }}</option>
          </select>
          <button
            type="button"
            class="wf-btn wf-btn--icon"
            :aria-label="sortDir === 'asc' ? '当前升序，改为降序' : '当前降序，改为升序'"
            :title="sortDir === 'asc' ? '升序' : '降序'"
            @click="sortDir = sortDir === 'asc' ? 'desc' : 'asc'"
          >
            <ArrowUp v-if="sortDir === 'asc'" :size="16" aria-hidden="true" />
            <ArrowDown v-else :size="16" aria-hidden="true" />
          </button>
        </div>
        <p class="conn-status" role="status">
          <span class="wf-tag" :class="`wf-tag--${status.tone}`">{{ status.text }}</span>
          <span v-if="dataTime" class="wf-muted wf-num">数据时间 {{ dataTime }}</span>
        </p>
      </div>

      <div v-if="streamError && snapshot" class="wf-banner wf-banner--warn conn-note" role="alert">
        <TriangleAlert :size="16" class="conn-note__icon" aria-hidden="true" />
        <div class="conn-note__body">
          <p v-if="reconnecting">
            <strong>实时数据中断</strong>：{{ describeError(streamError) }}
            <span class="wf-muted">（错误码 {{ streamError.code }}）</span>
          </p>
          <p v-else>
            <strong>实时数据暂不可用</strong>：{{ describeError(streamError) }}
            <span class="wf-muted">（错误码 {{ streamError.code }}）</span>
          </p>
          <p class="wf-secondary">{{ noteNext }}。</p>
          <p v-if="kernelDown" class="wf-secondary">
            内核未运行时读不到连接。
            <RouterLink :to="{ name: 'settings-kernel' }">内核设置</RouterLink>
          </p>
        </div>
      </div>
      <div v-else-if="feed.paused.value && snapshot" class="wf-banner conn-note" role="status">
        <Pause :size="16" class="conn-note__icon" aria-hidden="true" />
        <p>已暂停。点继续刷新。</p>
      </div>

      <SegmentedRadio
        v-if="snapshot"
        v-model="viewMode"
        class="conn-mode"
        legend="查看方式"
        hide-legend
        :options="[
          { value: 'device', label: '按设备' },
          { value: 'row', label: '按连接' },
        ]"
      />
      <p v-if="snapshot" class="wf-muted">未进内核的不在此表。</p>

      <template v-if="snapshot">
        <EmptyState v-if="!snapshot.connections.length" title="当前没有活动连接" description="还没有活动连接。" />
        <EmptyState v-else-if="!rows.length" title="没有匹配的连接" description="没有匹配的连接。">
          <button type="button" class="wf-btn wf-btn--sm" @click="query = ''">清除搜索</button>
        </EmptyState>
        <div v-else-if="viewMode === 'device'" class="devices">
          <div class="devices__head" aria-hidden="true">
            <span>设备</span>
            <span>连接</span>
            <span>代理</span>
            <span>直连</span>
            <span>主要出口</span>
            <span>最近</span>
          </div>
          <article v-for="d in devices" :key="d.ip" class="device">
            <button type="button" class="device__row" :aria-expanded="openIps.has(d.ip)" @click="toggleIp(d.ip)">
              <span class="device__who">
                <b>{{ d.name }}</b>
                <small v-if="d.name !== d.ip">{{ d.ip }}</small>
              </span>
              <span class="wf-num">{{ d.total }}</span>
              <span class="wf-num device__extra">{{ d.proxy }}</span>
              <span class="wf-num device__extra">{{ d.direct }}</span>
              <span class="device__exit">
                <LineMark :kind="d.mark.kind" :color="d.mark.color" :number="d.mark.number" />
                <span>{{ d.exitName }}</span>
              </span>
              <span class="device__extra">{{ d.latest ? formatTime(d.latest) : '—' }}</span>
            </button>
            <div v-if="openIps.has(d.ip)" class="device__nest">
              <div class="device__conn device__conn--head">
                <span>目标</span>
                <span>规则</span>
                <span>出口</span>
                <span>流量</span>
              </div>
              <div v-for="c in d.connections" :key="c.id" class="device__conn">
                <span><i>目标</i>{{ c.host || c.destinationIp || '—' }}</span>
                <span><i>规则</i>{{ c.rule || '—' }}</span>
                <span><i>出口</i>{{ c.exit === 'direct' ? '直连' : c.exit === 'block' ? '拒绝' : c.exit || '—' }}</span>
                <span class="wf-num"><i>流量</i>{{ formatBytes(c.uploadBytes + c.downloadBytes) }}</span>
              </div>
            </div>
          </article>
        </div>
        <ConnectionsTable
          v-else
          :rows="rows"
          :sort-key="sortKey"
          :sort-dir="sortDir"
          :now="now"
          :closing="(id) => closeOne.isBusy(id)"
          @sort="onSort"
          @close="onClose"
        />
      </template>
      <ReadErrorBlock
        v-else-if="feed.first.error.value"
        :error="feed.first.error.value"
        :retry-in-ms="feed.first.retryInMs.value"
        @retry="feed.first.reload()"
      >
        <template v-if="streamReason" #default>
          <p v-if="reconnecting">
            正在自动重连。<span>{{ streamReason }}</span>
          </p>
          <p v-else>
            恢复后自动继续。<span>{{ streamReason }}</span>
          </p>
          <p v-if="kernelDown">
            内核未运行时读不到连接。
            <RouterLink :to="{ name: 'settings-kernel' }">内核设置</RouterLink>
          </p>
        </template>
      </ReadErrorBlock>
      <div v-else>
        <LoadingState label="正在读取连接…" />
        <p v-if="streamReason" class="conn-loading__note wf-secondary">
          <span v-if="reconnecting">正在自动重连。</span>
          <span v-else>恢复后自动继续。</span>
          <span>{{ streamReason }}</span>
        </p>
      </div>
    </div>

    <ConfirmDialog />
  </section>
</template>

<style scoped>
.conn-card {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-3);
  min-width: 0;
}

.conn-mode {
  display: flex;
  gap: var(--wf-space-3);
  margin-bottom: var(--wf-space-2);
}

.devices {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-2);
  min-width: 0;
}

.devices__head,
.device__row,
.device__conn {
  display: grid;
  grid-template-columns: minmax(0, 1.3fr) 0.7fr 0.6fr 0.6fr minmax(0, 1fr) 0.7fr;
  align-items: center;
  gap: var(--wf-space-2);
  min-width: 0;
}

.devices__head {
  padding: 0 var(--wf-space-3);
  color: var(--wf-text-3);
  font-size: var(--wf-text-xs);
}

.device {
  overflow: hidden;
  border-radius: var(--wf-radius-lg);
  background: var(--wf-surface);
  box-shadow: var(--wf-shadow-card);
}

.device__row {
  width: 100%;
  min-height: 52px;
  padding: var(--wf-space-2) var(--wf-space-3);
  border: 0;
  background: transparent;
  text-align: left;
}

.device__who {
  display: flex;
  flex-direction: column;
  min-width: 0;
}

.device__who b {
  overflow: hidden;
  font-size: var(--wf-text-md);
  font-weight: var(--wf-weight-bold);
  text-overflow: ellipsis;
  white-space: nowrap;
}

.device__who small {
  color: var(--wf-text-3);
  font-size: var(--wf-text-xs);
}

.device__exit {
  display: flex;
  align-items: center;
  gap: var(--wf-space-1);
  min-width: 0;
}

.device__nest {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-1);
  padding: 0 var(--wf-space-3) var(--wf-space-3) var(--wf-space-6);
}

.device__conn {
  grid-template-columns: minmax(0, 1.4fr) minmax(0, 1fr) minmax(0, 1fr) 80px;
  min-height: 32px;
  color: var(--wf-text-2);
  font-size: var(--wf-text-sm);
}

.device__conn i {
  display: none;
  margin-right: var(--wf-space-2);
  color: var(--wf-text-3);
  font-style: normal;
}

.device__conn--head {
  color: var(--wf-text-3);
  font-size: var(--wf-text-xs);
}

@media (max-width: 699px) {
  .devices__head {
    display: none;
  }

  .device__row {
    grid-template-columns: minmax(0, 1fr) auto auto;
  }

  .device__extra {
    display: none;
  }

  .device__conn {
    display: flex;
    flex-direction: column;
    align-items: stretch;
    gap: 0;
  }

  .device__conn i {
    display: inline;
  }

  .device__conn--head {
    display: none;
  }
}

.conn-toolbar {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--wf-space-2) var(--wf-space-3);
}

.conn-search {
  position: relative;
  flex: 1 1 18em;
  max-width: 28em;
}

.conn-search__icon {
  position: absolute;
  top: 50%;
  left: var(--wf-space-3);
  transform: translateY(-50%);
  color: var(--wf-text-3);
  pointer-events: none;
}

.conn-search__input {
  padding-left: calc(var(--wf-space-3) + var(--wf-space-4) + var(--wf-space-2));
}

.conn-sortbar {
  display: flex;
  align-items: center;
  gap: var(--wf-space-2);
}

.conn-sortbar__label {
  font-size: var(--wf-text-sm);
  color: var(--wf-text-2);
}

.conn-sortbar__select {
  width: auto;
}

.conn-status {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--wf-space-2);
  margin-left: auto;
  font-size: var(--wf-text-sm);
}

.conn-note__icon {
  flex: none;
  margin-top: calc(var(--wf-space-1) / 2);
}

.conn-note__body {
  display: flex;
  flex-direction: column;
  gap: calc(var(--wf-space-1) / 2);
  min-width: 0;
  word-break: break-word;
}

/* 「正在读取连接…」下面的实时流原因:紧接在读取提示下方,左边与读取提示的图标对齐。 */
.conn-loading__note {
  margin-top: calc(-1 * var(--wf-space-2));
  padding: 0 var(--wf-space-4) var(--wf-space-4);
  font-size: var(--wf-text-sm);
  word-break: break-word;
}

@media (max-width: 639px) {
  .conn-search {
    max-width: none;
  }

  .conn-status {
    margin-left: 0;
  }
}
</style>
