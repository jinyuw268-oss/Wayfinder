<!--
  链式代理(/settings/chains):列出各条链(名称、启用、跳点链路、最近一次测速),可测速、新增、编辑、删除、开关。
  链与跳点名称读引用目录(chainsList / nodesList / groupsList,与出口选择器共用一份)。
-->
<script setup lang="ts">
import { computed, reactive, ref } from 'vue'
import { Plus } from '@lucide/vue'
import { api, type Chain, type NodeProbe } from '@/api'
import ErrorState from '@/components/ErrorState.vue'
import { nodeStatus } from '@/styles/semantic'
import {
  ConfirmDialog,
  ResourceState,
  SettingsSection,
  describeError,
  formatDelay,
  useAction,
  useApplyToasts,
  useConfirm,
  useRefCatalog,
  type Outcome,
} from '@/views/shared'
import ChainDialog from './components/ChainDialog.vue'
import ChainItem from './components/ChainItem.vue'
import { DISABLE_EFFECT } from './components/chainForm'
import { referrersOf, type DeleteError } from './components/references'
import { chainProbes } from './components/results'

useApplyToasts()
const catalog = useRefCatalog()
const confirm = useConfirm()
const chains = catalog.chains

// 跳点名称来自节点与节点组列表;它们一次都没读到时说明原因(链列表本身的错误由 ResourceState 显示)。
const nameLists = { node: catalog.nodes, group: catalog.groups, chain: catalog.chains } as const
const nameErrors = computed(() =>
  catalog.errors.value.filter((e) => e.kind !== 'chain' && nameLists[e.kind].data.value === undefined),
)

function replaceChain(saved: Chain) {
  const list = chains.data.value
  if (!list) return
  chains.data.value = list.some((c) => c.id === saved.id)
    ? list.map((c) => (c.id === saved.id ? saved : c))
    : [...list, saved]
}

// ---- 新增 / 编辑 ----
const dialog = ref<{ key: number; chain?: Chain }>()
let dialogSeq = 0

function openDialog(chain?: Chain) {
  dialogSeq++
  dialog.value = { key: dialogSeq, chain }
}

function closeDialog() {
  dialog.value = undefined
}

/** 以接口返回值为准更新列表;跳点变了,之前的测速结果不再适用。 */
function onSaved(saved: Chain) {
  const before = chains.data.value?.find((c) => c.id === saved.id)
  if (before && JSON.stringify(before.hops) !== JSON.stringify(saved.hops)) chainProbes.delete(saved.id)
  replaceChain(saved)
  void catalog.reload()
}

// ---- 测速 ----
function probeOutcome(c: Chain, p: NodeProbe): Outcome {
  const s = nodeStatus[p.status]
  const title = `「${c.name}」测速结果：${s.label}`
  let detail = ''
  if ((p.status === 'ok' || p.status === 'slow') && p.delayMs !== undefined) detail = formatDelay(p.delayMs)
  else if (p.status === 'unexpected' && p.statusCode !== undefined) detail = `HTTP ${p.statusCode}`
  else if (p.reason) detail = p.reason
  const lines = detail ? [detail] : []
  return { tone: s.tone, title, lines, text: detail ? `${title} · ${detail}` : title }
}

const test = useAction((c: Chain) => api.chainTest(c.id), {
  key: (c) => c.id,
  success: (p, c) => probeOutcome(c, p),
  failure: '测速失败',
})

async function onTest(c: Chain) {
  const r = await test.run(c)
  if (r.ok) chainProbes.set(c.id, r.value)
}

// ---- 启用 / 停用 ----
const toggle = useAction((c: Chain) => api.chainsUpdate(c.id, c), {
  key: (c) => c.id,
  success: (saved) => (saved.enabled ? `已启用「${saved.name}」` : `已停用「${saved.name}」`),
  failure: '修改失败',
})

async function onToggle(c: Chain, enabled: boolean) {
  // 停用会断开引用它的流量,先确认;启用不用确认。
  if (!enabled) {
    const ok = await confirm({
      title: '停用链式代理',
      message: `确定停用「${c.name}」？${DISABLE_EFFECT}`,
      danger: true,
      confirmText: '停用',
    })
    if (!ok) return
  }
  const before = chains.data.value
  const next = { ...c, enabled }
  replaceChain(next)
  const r = await toggle.run(next)
  if (r.ok) replaceChain(r.value)
  else if (before) chains.data.value = before
  void catalog.reload()
}

// ---- 删除 ----
const deleteErrors = reactive(new Map<string, DeleteError>())
const del = useAction((c: Chain) => api.chainsDelete(c.id), {
  key: (c) => c.id,
  success: (_v, c) => `已删除链式代理「${c.name}」`,
  failure: '删除失败',
})

async function onDelete(c: Chain) {
  deleteErrors.delete(c.id)
  const ok = await confirm({
    title: '删除链式代理',
    message: `确定删除「${c.name}」？删除后不能恢复；仍被其他设置引用时不能删除。`,
    danger: true,
    confirmText: '删除',
  })
  if (!ok) return
  const r = await del.run(c)
  if (r.ok) {
    const list = chains.data.value
    if (list) chains.data.value = list.filter((x) => x.id !== c.id)
    chainProbes.delete(c.id)
    void catalog.reload()
  } else if (r.error.code === 'conflict') {
    // 仍被引用:把后端给的引用方(detail.references)留在这一项下面,用户照着去改引用它的设置。
    deleteErrors.set(c.id, { message: describeError(r.error), referrers: referrersOf(r.error) })
  }
}
</script>

<template>
  <div class="wf-stack">
    <SettingsSection
      title="链式代理"
      description="把几个出口串成一条链。"
      help="第一跳先连上。之后每一跳经前一跳拨号。最后一跳是出口。可在分流和节点组里引用。"
    >
      <template #actions>
        <button type="button" class="wf-btn wf-btn--primary" @click="openDialog()">
          <Plus :size="16" aria-hidden="true" />新增链式代理
        </button>
      </template>
      <ResourceState :resource="chains" empty empty-title="还没有链式代理" empty-description="至少要有两跳。">
        <template #default="{ data }">
          <div v-for="e in nameErrors" :key="e.kind" class="wf-banner wf-banner--warn chains__names" role="status">
            <ErrorState :error="e.error" :retry-in-ms="e.retryInMs" compact @retry="catalog.reload" />
            <p class="wf-secondary chains__names-note">{{ e.label }}读不到，用到的跳点名称暂时显示不出来。</p>
          </div>
          <ul class="chains" role="list">
            <li v-for="c in data" :key="c.id">
              <ChainItem
                :chain="c"
                :probe="chainProbes.get(c.id)"
                :testing="test.isBusy(c.id)"
                :toggling="toggle.isBusy(c.id)"
                :deleting="del.isBusy(c.id)"
                :delete-error="deleteErrors.get(c.id)"
                @test="onTest(c)"
                @edit="openDialog(c)"
                @delete="onDelete(c)"
                @toggle="onToggle(c, $event)"
                @dismiss-error="deleteErrors.delete(c.id)"
              />
            </li>
          </ul>
          <p class="wf-field__hint">测速走整条链。延迟含逐跳拨号。显示本次打开以来的结果。</p>
        </template>
        <template #empty-actions>
          <button type="button" class="wf-btn wf-btn--primary" @click="openDialog()">
            <Plus :size="16" aria-hidden="true" />新增链式代理
          </button>
        </template>
      </ResourceState>
    </SettingsSection>

    <ChainDialog v-if="dialog" :key="dialog.key" :chain="dialog.chain" @close="closeDialog" @saved="onSaved" />
    <ConfirmDialog />
  </div>
</template>

<style scoped>
.chains {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-3);
}

.chains__names {
  flex-direction: column;
  gap: var(--wf-space-1);
}

.chains__names-note {
  font-size: var(--wf-text-xs);
}
</style>
