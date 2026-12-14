<!--
  代理(/proxies):按节点组查看当前出口与测速结果,手动选择组可直接切换,可测速全部 / 本组 / 单个节点并跟进排队;
  另有「全部节点」表格。数据来自 proxiesGet,probe.done / failover.switched / settings.changed 事件到达时刷新。
  读不到内核里各组的状态时,按后端给的原因(kernelError)说明是内核没运行,还是管理接口连不上、拒绝或超时。
-->
<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { RouterLink, useRoute, useRouter } from 'vue-router'
import { ChevronsDownUp, ChevronsUpDown, LoaderCircle, RefreshCw, TriangleAlert, Zap } from '@lucide/vue'
import { api, type ErrorInfo, type GroupMemberView, type GroupView, type ProbeRequest } from '@/api'
import EmptyState from '@/components/EmptyState.vue'
import PageHeader from '@/components/PageHeader.vue'
import { useResource } from '@/composables/useResource'
import { showToast } from '@/composables/useToast'
import {
  ResourceState,
  SegmentedRadio,
  describeError,
  formatTime,
  refKey,
  useAction,
  useEvents,
  useRefCatalog,
} from '@/views/shared'
import GroupCard from './components/GroupCard.vue'
import NodesPanel from './components/NodesPanel.vue'
import ProbeQueueBar from './components/ProbeQueueBar.vue'
import { collapsedGroups, expandedMembers } from './layoutState'
import { capAtOne } from './memberRows'
import { useProbeWatch } from './useProbeWatch'

type ViewMode = 'groups' | 'nodes'

const route = useRoute()
const router = useRouter()

const proxies = useResource((signal) => api.proxiesGet(signal))
const updatedAt = ref<number>()
watch(
  () => proxies.loading.value,
  (loading, prev) => {
    if (prev && !loading && proxies.data.value) updatedAt.value = Date.now()
  },
)
// 排队情况只在测速跟进期间由 useProbeWatch 每 2 秒读取,失败时等下一次读取,不另行退避重试。
const queue = useResource((signal) => api.probesQueue(signal), { immediate: false, retry: false })
// 故障转移的页签名称与模式、hidden 标记取自组配置(groupsList,经公共引用目录读取)。
const catalog = useRefCatalog()

const watcher = useProbeWatch({
  reload: () => proxies.reload(),
  queue,
  onEnd: (why) => {
    if (why === 'done') showToast('测速完成，结果已更新', 'ok')
    else showToast('测速未在 2 分钟内完成。已停止定时刷新。完成后仍会更新。', 'info', 8000)
  },
})

function startedIds(data: unknown): string[] {
  if (typeof data !== 'object' || data === null || !('started' in data) || !Array.isArray(data.started)) return []
  return data.started.filter((id): id is string => typeof id === 'string')
}

const events = useEvents(
  ['probe.done', 'failover.switched', 'settings.changed'],
  (ev) => {
    void proxies.reload()
    if (ev.type === 'probe.done') watcher.done(startedIds(ev.data))
  },
  { onReconnect: () => void proxies.reload() },
)

/**
 * 读不到内核里各组状态时的概括,按后端给的原因(ProxiesView.kernelError)区分:内核没在运行,还是在运行但管理接口
 * 连不上、拒绝了请求或超时;原因没给时只说读不到。
 */
const KERNEL_DOWN_EFFECT = '暂不能切换成员。'

function kernelTitle(err: ErrorInfo | undefined): string {
  switch (err?.code) {
    case 'unavailable':
      return '内核未运行'
    case 'kernel_unreachable':
      return '内核管理接口连不上'
    case 'kernel_rejected':
      return '内核管理接口拒绝了请求'
    case 'timeout':
      return '等待内核应答超时'
    default:
      return '读不到内核里各组的状态'
  }
}

const view = computed<ViewMode>(() => (route.query.view === 'nodes' ? 'nodes' : 'groups'))

function setView(v: ViewMode) {
  if (v === view.value) return
  const query = { ...route.query }
  if (v === 'nodes') query.view = 'nodes'
  else delete query.view
  void router.replace({ query })
}

const configs = computed(() => new Map((catalog.groups.data.value ?? []).map((g) => [g.id, g])))

function configState(id: string): 'ok' | 'loading' | 'error' | 'missing' {
  if (catalog.groups.data.value) return configs.value.has(id) ? 'ok' : 'missing'
  return catalog.groups.error.value ? 'error' : 'loading'
}

/** 设为隐藏的组不在本页显示(后端通常已去掉,这里按组配置再核对一次)。 */
const shownGroups = computed(() => (proxies.data.value?.groups ?? []).filter((g) => !configs.value.get(g.id)?.hidden))

const viewOptions = computed<{ value: ViewMode; label: string }[]>(() => [
  { value: 'groups', label: `节点组 ${shownGroups.value.length}` },
  { value: 'nodes', label: `全部节点 ${proxies.data.value?.nodes.length ?? 0}` },
])

// ---- 测速 ----
const probe = useAction((req: ProbeRequest, _label: string) => api.probesStart(req), {
  key: (req) => `${req.scope}:${req.target ?? ''}`,
  success: (acc, req, label) => (req.scope === 'all' ? '已发起全部测速。' : `已发起测速：${label}`),
  failure: '测速未能发起',
})

async function startProbe(req: ProbeRequest, label: string) {
  const r = await probe.run(req, label)
  if (r.ok) watcher.start(r.value.started, req.scope === 'all')
}

function probeBusy(key: string): boolean {
  if (probe.isBusy(key)) return true
  const id = key.slice(key.indexOf(':') + 1)
  return id !== '' && watcher.isPending(id)
}

const allBusy = computed(() => probe.isBusy('all:') || watcher.all.value)

// ---- 手动选择 ----
/** 正在切换的组 → 目标成员(refKey)。 */
const selecting = reactive(new Map<string, string>())

const select = useAction(
  (groupId: string, member: GroupMemberView) => api.proxiesSelect(groupId, { member: member.ref }),
  {
    key: (groupId) => groupId,
    success: (updated, _id, member) => `已将「${updated.name}」切换到「${updated.now || member.name}」`,
    failure: '切换失败',
  },
)

function patchGroup(updated: GroupView) {
  const cur = proxies.data.value
  if (!cur) return
  proxies.data.value = { ...cur, groups: cur.groups.map((g) => (g.id === updated.id ? updated : g)) }
}

const capErrors = reactive(new Map<string, string>())

async function onCap(group: GroupView) {
  const config = configs.value.get(group.id)
  if (!config) return
  try {
    const next = capAtOne(config, group.activeLane ?? 0)
    await api.groupsUpdate(group.id, next)
    capErrors.delete(group.id)
    void catalog.groups.reload()
    void proxies.reload()
  } catch (err) {
    capErrors.set(group.id, describeError(err))
  }
}

async function onSelect(group: GroupView, member: GroupMemberView) {
  if (selecting.has(group.id)) return
  selecting.set(group.id, refKey(member.ref))
  const r = await select.run(group.id, member)
  selecting.delete(group.id)
  if (r.ok) patchGroup(r.value)
}

// ---- 收起 / 展开 ----
function toggleIn(set: Set<string>, id: string) {
  if (set.has(id)) set.delete(id)
  else set.add(id)
}

function setAllCollapsed(collapsed: boolean) {
  for (const g of shownGroups.value) {
    if (collapsed) collapsedGroups.add(g.id)
    else collapsedGroups.delete(g.id)
  }
}
</script>

<template>
  <section class="wf-stack">
    <PageHeader :title="route.meta.title" description="查看各组出口与延迟。">
      <span class="proxies__fresh">
        <button type="button" class="wf-btn" :disabled="proxies.loading.value" @click="proxies.reload()">
          <LoaderCircle v-if="proxies.loading.value" :size="16" class="proxies__spin" aria-hidden="true" />
          <RefreshCw v-else :size="16" aria-hidden="true" />
          刷新
        </button>
        <span v-if="updatedAt" class="proxies__updated">已更新 {{ formatTime(updatedAt) }}</span>
      </span>
      <button
        type="button"
        class="wf-btn wf-btn--primary"
        :disabled="!proxies.data.value?.groups.length || allBusy"
        @click="startProbe({ scope: 'all' }, '全部')"
      >
        <LoaderCircle v-if="allBusy" :size="16" class="proxies__spin" aria-hidden="true" />
        <Zap v-else :size="16" aria-hidden="true" />
        {{ allBusy ? '全部测速中…' : '全部测速' }}
      </button>
    </PageHeader>

    <ResourceState :resource="proxies" loading-label="正在读取节点组与节点…">
      <template #default="{ data }">
        <div class="wf-stack">
          <div v-if="!data.kernelRunning" class="wf-banner wf-banner--warn proxies__kernel" role="status">
            <TriangleAlert :size="16" class="proxies__banner-icon" aria-hidden="true" />
            <div class="proxies__kernel-body">
              <p>
                <strong>{{ kernelTitle(data.kernelError) }}：</strong>
                {{ KERNEL_DOWN_EFFECT }}
                <RouterLink :to="{ name: 'settings-kernel' }">前往内核设置</RouterLink>
              </p>
              <p v-if="data.kernelError" class="wf-secondary">
                原因：{{ describeError(data.kernelError) }}（错误码 {{ data.kernelError.code }}）
              </p>
            </div>
          </div>

          <ProbeQueueBar v-if="watcher.active.value" :queue="queue" />

          <div class="proxies__bar">
            <SegmentedRadio
              :model-value="view"
              legend="显示方式"
              hide-legend
              :options="viewOptions"
              @update:model-value="setView"
            />
            <p v-if="events.error.value" class="proxies__events" :title="describeError(events.error.value)">
              <TriangleAlert :size="14" aria-hidden="true" />
              <span class="wf-truncate">实时更新中断，正在重连：{{ describeError(events.error.value) }}</span>
            </p>
            <span class="wf-spacer" />
            <div v-if="view === 'groups' && shownGroups.length" class="proxies__bulk">
              <button type="button" class="wf-btn wf-btn--ghost wf-btn--sm" @click="setAllCollapsed(false)">
                <ChevronsUpDown :size="14" aria-hidden="true" />
                全部展开
              </button>
              <button type="button" class="wf-btn wf-btn--ghost wf-btn--sm" @click="setAllCollapsed(true)">
                <ChevronsDownUp :size="14" aria-hidden="true" />
                全部收起
              </button>
            </div>
          </div>

          <template v-if="view === 'groups'">
            <EmptyState v-if="!shownGroups.length" title="没有可显示的节点组" description="隐藏的组不在这里。">
              <RouterLink :to="{ name: 'settings-outbounds' }" class="wf-btn wf-btn--sm">前往出站节点</RouterLink>
            </EmptyState>
            <div class="proxies__grid">
              <GroupCard
                v-for="g in shownGroups"
                :key="g.id"
                :group="g"
                :config="configs.get(g.id)"
                :config-state="configState(g.id)"
                :kernel-running="data.kernelRunning"
                :kernel-note="kernelTitle(data.kernelError)"
                :collapsed="collapsedGroups.has(g.id)"
                :show-all-members="expandedMembers.has(g.id)"
                :selecting-key="selecting.get(g.id)"
                :probe-busy="probeBusy"
                :cap-error="capErrors.get(g.id)"
                @toggle="toggleIn(collapsedGroups, g.id)"
                @toggle-members="toggleIn(expandedMembers, g.id)"
                @select="(m) => onSelect(g, m)"
                @probe-group="startProbe({ scope: 'group', target: g.id }, g.name)"
                @probe-node="(m) => startProbe({ scope: 'node', target: m.ref.id }, m.name)"
                @cap="onCap(g)"
                @retry-config="catalog.groups.reload()"
              />
            </div>
          </template>

          <template v-else>
            <EmptyState
              v-if="!data.nodes.length"
              title="还没有节点"
              description="添加订阅或手动节点后，节点会出现在这里。"
            >
              <RouterLink :to="{ name: 'settings-subscriptions' }" class="wf-btn wf-btn--sm">前往订阅管理</RouterLink>
            </EmptyState>
            <NodesPanel
              v-else
              :nodes="data.nodes"
              :probe-busy="probeBusy"
              @probe="(n) => startProbe({ scope: 'node', target: n.id }, n.name)"
            />
          </template>
        </div>
      </template>
    </ResourceState>
  </section>
</template>

<style scoped>
.proxies__spin {
  animation: proxies-spin 0.9s linear infinite;
}

.proxies__banner-icon {
  flex: none;
  margin-top: calc(var(--wf-space-1) / 2);
  color: var(--wf-warn);
}

.proxies__kernel-body {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-1);
  min-width: 0;
  overflow-wrap: anywhere;
}

.proxies__bar {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--wf-space-2);
}

.proxies__fresh {
  display: inline-flex;
  align-items: center;
  gap: var(--wf-space-2);
  flex-wrap: nowrap;
}

.proxies__updated {
  color: var(--wf-text-3);
  font-size: var(--wf-text-xs);
  white-space: nowrap;
}

.proxies__grid {
  display: grid;
  gap: var(--wf-space-4);
  min-width: 0;
}

@media (min-width: 1100px) {
  .proxies__grid {
    grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
  }
}

/* 展开 / 收起两个按钮放在一起,窄屏放不下时一起换到下一行。 */
.proxies__bulk {
  display: flex;
  flex-wrap: wrap;
  gap: var(--wf-space-2);
}

.proxies__events {
  display: inline-flex;
  align-items: center;
  gap: var(--wf-space-1);
  min-width: 0;
  max-width: 100%;
  font-size: var(--wf-text-sm);
  color: var(--wf-warn);
}

@keyframes proxies-spin {
  to {
    transform: rotate(360deg);
  }
}

@media (prefers-reduced-motion: reduce) {
  .proxies__spin {
    animation: none;
  }
}
</style>
