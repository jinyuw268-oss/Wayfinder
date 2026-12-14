<!--
  订阅管理(/settings/subscriptions):订阅列表(拖动或上下移排序、启用、刷新、编辑、节点预览、删除),
  页头可新增订阅、本地导入、全部刷新;下方是订阅分享。收到订阅刷新事件时重新读取列表。
-->
<script setup lang="ts">
import { computed, reactive, ref } from 'vue'
import { FileUp, Plus, RefreshCw } from '@lucide/vue'
import { api, type RefreshResult, type SubscriptionView } from '@/api'
import { useResource } from '@/composables/useResource'
import {
  ConfirmDialog,
  ReorderList,
  ResourceState,
  SettingsSection,
  useAction,
  useApplyToasts,
  useConfirm,
  useEvents,
} from '@/views/shared'
import ImportDialog from './components/ImportDialog.vue'
import NodesDialog from './components/NodesDialog.vue'
import ShareLinksSection from './components/ShareLinksSection.vue'
import SubscriptionDialog from './components/SubscriptionDialog.vue'
import SubscriptionItem from './components/SubscriptionItem.vue'
import { describeRefresh, describeRefreshAll, keepInput } from './components/subscription'

useApplyToasts()

const subs = useResource((s) => api.subscriptionsList(s))
/** 本次打开页面后每条订阅最近一次的刷新结果(手动刷新、全部刷新或事件推送)。 */
const results = reactive(new Map<string, RefreshResult>())

function isRefreshResult(v: unknown): v is RefreshResult {
  return typeof v === 'object' && v !== null && 'subscriptionId' in v && 'ok' in v
}

useEvents(
  ['subscription.refreshed', 'settings.changed'],
  (ev) => {
    if (ev.type === 'subscription.refreshed' && isRefreshResult(ev.data)) results.set(ev.data.subscriptionId, ev.data)
    void subs.reload()
  },
  { onReconnect: () => void subs.reload() },
)

const confirm = useConfirm()
const nameOf = (id: string) => subs.data.value?.find((s) => s.id === id)?.name ?? '已删除的订阅'
const labelOf = (s: SubscriptionView) => s.name

/** 以接口返回值替换列表里的一条(或追加新的一条)。 */
function upsert(v: SubscriptionView) {
  const list = subs.data.value ?? []
  subs.data.value = list.some((s) => s.id === v.id) ? list.map((s) => (s.id === v.id ? v : s)) : [...list, v]
}

// 排序:先按新顺序显示,保存失败再换回原顺序。
const pendingOrder = ref<string[]>()
const ordered = computed(() => {
  const list = subs.data.value ?? []
  const order = pendingOrder.value
  if (!order) return list
  const pos = new Map(order.map((id, i) => [id, i]))
  return [...list].sort((a, b) => (pos.get(a.id) ?? list.length) - (pos.get(b.id) ?? list.length))
})

const reorder = useAction((ids: string[]) => api.subscriptionsReorder({ ids }), {
  success: '已调整订阅顺序',
  failure: '调整顺序失败',
})

async function onReorder(ids: string[]) {
  if (reorder.busy.value) return
  pendingOrder.value = ids
  const r = await reorder.run(ids)
  if (r.ok) subs.data.value = ordered.value
  pendingOrder.value = undefined
}

const toggle = useAction(
  (s: SubscriptionView, enabled: boolean) => api.subscriptionsUpdate(s.id, keepInput(s, { enabled })),
  { key: (s) => s.id, success: (v) => `已${v.enabled ? '启用' : '停用'}订阅「${v.name}」`, failure: '保存失败' },
)

async function onToggle(s: SubscriptionView, enabled: boolean) {
  const r = await toggle.run(s, enabled)
  if (r.ok) upsert(r.value)
}

const refresh = useAction((s: SubscriptionView) => api.subscriptionsRefresh(s.id), {
  key: (s) => s.id,
  success: (r, s) => describeRefresh(r, s.name),
  failure: '刷新失败',
})

async function onRefresh(s: SubscriptionView) {
  const r = await refresh.run(s)
  if (!r.ok) return
  results.set(s.id, r.value)
  void subs.reload()
}

const refreshAll = useAction(() => api.subscriptionsRefreshAll(), {
  success: (list) => describeRefreshAll(list, nameOf),
  failure: '全部刷新失败',
})

async function onRefreshAll() {
  const r = await refreshAll.run()
  if (!r.ok) return
  for (const x of r.value) results.set(x.subscriptionId, x)
  void subs.reload()
}

const remove = useAction((s: SubscriptionView) => api.subscriptionsDelete(s.id), {
  key: (s) => s.id,
  success: (_v, s) => `已删除订阅「${s.name}」`,
  failure: '删除失败',
})

async function onRemove(s: SubscriptionView) {
  const ok = await confirm({
    title: '删除订阅',
    message: `确定删除「${s.name}」？它的 ${s.status.nodeCount} 个节点会一并移除；如果仍被节点组等引用，需要先解除引用。`,
    confirmText: '删除',
    danger: true,
  })
  if (!ok) return
  const r = await remove.run(s)
  if (!r.ok) return
  subs.data.value = (subs.data.value ?? []).filter((x) => x.id !== s.id)
  results.delete(s.id)
}

const editing = ref<SubscriptionView | 'new'>()
const editingSub = computed(() => (editing.value === 'new' ? undefined : editing.value))
const importing = ref(false)
const viewing = ref<SubscriptionView>()
// 节点预览用列表里的最新数据,保存停用设置时不覆盖别处刚改过的字段。
const viewingSub = computed(() => {
  const v = viewing.value
  return v ? (subs.data.value?.find((s) => s.id === v.id) ?? v) : undefined
})

function onSaved(v: SubscriptionView) {
  editing.value = undefined
  upsert(v)
}

function onImported(v: SubscriptionView) {
  importing.value = false
  upsert(v)
}

function onNodesSaved(v: SubscriptionView) {
  viewing.value = v
  upsert(v)
}
</script>

<template>
  <div class="wf-stack">
    <SettingsSection
      title="订阅"
      description="节点来自链接或本地内容。"
      help="顺序就是节点先后。可拖左侧把手。也可用右侧箭头。"
    >
      <template #actions>
        <button
          type="button"
          class="wf-btn"
          :disabled="refreshAll.busy.value || !subs.data.value?.length"
          @click="onRefreshAll"
        >
          <RefreshCw :size="16" aria-hidden="true" />
          {{ refreshAll.busy.value ? '正在刷新…' : '全部刷新' }}
        </button>
        <button type="button" class="wf-btn" @click="importing = true">
          <FileUp :size="16" aria-hidden="true" />
          本地导入
        </button>
        <button type="button" class="wf-btn wf-btn--primary" @click="editing = 'new'">
          <Plus :size="16" aria-hidden="true" />
          新增订阅
        </button>
      </template>

      <ResourceState
        :resource="subs"
        empty
        empty-title="还没有订阅"
        empty-description="添加订阅或导入本地内容。"
        loading-label="正在读取订阅…"
      >
        <template #default>
          <ReorderList :items="ordered" :label-of="labelOf" :disabled="reorder.busy.value" @reorder="onReorder">
            <template #default="{ item }">
              <SubscriptionItem
                :sub="item"
                :result="results.get(item.id)"
                :toggling="toggle.isBusy(item.id)"
                :refreshing="refresh.isBusy(item.id) || refreshAll.busy.value"
                :removing="remove.isBusy(item.id)"
                @toggle="onToggle(item, $event)"
                @refresh="onRefresh(item)"
                @edit="editing = item"
                @nodes="viewing = item"
                @remove="onRemove(item)"
              />
            </template>
          </ReorderList>
        </template>
        <template #empty-actions>
          <button type="button" class="wf-btn" @click="importing = true">
            <FileUp :size="16" aria-hidden="true" />
            本地导入
          </button>
          <button type="button" class="wf-btn wf-btn--primary" @click="editing = 'new'">
            <Plus :size="16" aria-hidden="true" />
            新增订阅
          </button>
        </template>
      </ResourceState>
    </SettingsSection>

    <ShareLinksSection :subscriptions="subs.data.value ?? []" />

    <SubscriptionDialog v-if="editing" :sub="editingSub" @close="editing = undefined" @saved="onSaved" />
    <ImportDialog v-if="importing" @close="importing = false" @saved="onImported" />
    <NodesDialog v-if="viewingSub" :sub="viewingSub" @close="viewing = undefined" @saved="onNodesSaved" />
    <ConfirmDialog />
  </div>
</template>
