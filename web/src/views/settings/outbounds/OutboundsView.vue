<!--
  出站节点(/settings/outbounds):节点组按配置顺序列出,可排序、新增、编辑、删除;下方查看全部节点并按订阅筛选。
  组与节点读引用目录(groupsList / nodesList,与出口选择器共用一份);订阅名称读订阅名目录(跨页读取 subscriptionsList)。
-->
<script setup lang="ts">
import { computed, reactive, ref } from 'vue'
import { Plus } from '@lucide/vue'
import { api, type Group } from '@/api'
import ErrorState from '@/components/ErrorState.vue'
import {
  ConfirmDialog,
  ReorderList,
  ResourceState,
  SettingsSection,
  describeError,
  useAction,
  useApplyToasts,
  useConfirm,
  useRefCatalog,
  useSubscriptionCatalog,
} from '@/views/shared'
import GroupDialog from './components/GroupDialog.vue'
import GroupItem from './components/GroupItem.vue'
import NodesTable from './components/NodesTable.vue'

useApplyToasts()
const catalog = useRefCatalog()
const subs = useSubscriptionCatalog()
const confirm = useConfirm()
const groups = catalog.groups

// 订阅名称读不到或刷新失败时说明原因;组和节点都没读到时页面上没有要显示订阅名称的地方,不重复报错。
const subsProblem = computed(() => {
  const err = subs.error.value
  if (!err) return undefined
  return groups.data.value || catalog.nodes.data.value ? err : undefined
})

// ---- 新增 / 编辑 ----
const dialog = ref<{ key: number; group?: Group }>()
let dialogSeq = 0

function openDialog(group?: Group) {
  dialogSeq++
  dialog.value = { key: dialogSeq, group }
}

function closeDialog() {
  dialog.value = undefined
}

/** 以接口返回值为准更新列表,再重新读取引用目录(名称、成员候选随之更新)。 */
function onSaved(saved: Group) {
  const list = groups.data.value
  if (list) {
    groups.data.value = list.some((g) => g.id === saved.id)
      ? list.map((g) => (g.id === saved.id ? saved : g))
      : [...list, saved]
  }
  void catalog.reload()
}

// ---- 删除 ----
const deleteErrors = reactive(new Map<string, string>())
const del = useAction((g: Group) => api.groupsDelete(g.id), {
  key: (g) => g.id,
  success: (_v, g) => `已删除节点组「${g.name}」`,
  failure: '删除失败',
})

async function onDelete(g: Group) {
  deleteErrors.delete(g.id)
  const ok = await confirm({
    title: '删除节点组',
    message: `确定删除「${g.name}」？删除后不能恢复。被其他设置引用时不能删除。`,
    danger: true,
    confirmText: '删除',
  })
  if (!ok) return
  const r = await del.run(g)
  if (r.ok) {
    const list = groups.data.value
    if (list) groups.data.value = list.filter((x) => x.id !== g.id)
    void catalog.reload()
  } else if (r.error.code === 'conflict') {
    // 仍被引用:把后端给的引用方留在这一项下面,用户照着去改引用它的设置。
    deleteErrors.set(g.id, describeError(r.error))
  }
}

// ---- 排序 ----
const reorder = useAction((ids: string[]) => api.groupsReorder({ ids }), {
  success: '已调整节点组顺序',
  failure: '调整顺序失败',
})

async function onReorder(ids: string[]) {
  const before = groups.data.value
  if (!before) return
  const byId = new Map(before.map((g) => [g.id, g]))
  groups.data.value = ids.flatMap((id) => {
    const g = byId.get(id)
    return g ? [g] : []
  })
  const r = await reorder.run(ids)
  if (!r.ok) groups.data.value = before
  void catalog.reload()
}
</script>

<template>
  <div class="wf-stack">
    <div v-if="subsProblem" class="wf-banner wf-banner--warn outbounds__subs" role="status">
      <ErrorState :error="subsProblem" :retry-in-ms="subs.subscriptions.retryInMs.value" compact @retry="subs.reload" />
      <p class="wf-secondary outbounds__subs-note">
        {{
          subs.subscriptions.data.value ? '订阅列表刷新失败。名称用的是上次的。' : '订阅列表没读到。来源名称暂不显示。'
        }}
      </p>
    </div>

    <SettingsSection
      title="节点组"
      description="组合出口，供分流和代理页用。"
      help="成员可以是节点、其他组、链或直连。排列顺序就是代理页的显示顺序。"
    >
      <template #actions>
        <button type="button" class="wf-btn wf-btn--primary" @click="openDialog()">
          <Plus :size="16" aria-hidden="true" />新增节点组
        </button>
      </template>
      <ResourceState
        :resource="groups"
        empty
        empty-title="还没有节点组"
        empty-description="可自动择优、手选或故障转移。"
      >
        <template #default="{ data }">
          <ReorderList :items="data" :label-of="(g) => g.name" :disabled="reorder.busy.value" @reorder="onReorder">
            <template #default="{ item }">
              <GroupItem
                :group="item"
                :deleting="del.isBusy(item.id)"
                :delete-error="deleteErrors.get(item.id)"
                @edit="openDialog(item)"
                @delete="onDelete(item)"
                @dismiss-error="deleteErrors.delete(item.id)"
              />
            </template>
          </ReorderList>
          <p class="wf-field__hint outbounds__hint">拖左侧把手，或用右侧箭头。调整后立即保存。</p>
        </template>
        <template #empty-actions>
          <button type="button" class="wf-btn wf-btn--primary" @click="openDialog()">
            <Plus :size="16" aria-hidden="true" />新增节点组
          </button>
        </template>
      </ResourceState>
    </SettingsSection>

    <NodesTable />

    <GroupDialog v-if="dialog" :key="dialog.key" :group="dialog.group" @close="closeDialog" @saved="onSaved" />
    <ConfirmDialog />
  </div>
</template>

<style scoped>
.outbounds__subs {
  flex-direction: column;
  gap: var(--wf-space-1);
}

.outbounds__subs-note {
  font-size: var(--wf-text-xs);
}

.outbounds__hint {
  margin-top: calc(-1 * var(--wf-space-2));
}
</style>
