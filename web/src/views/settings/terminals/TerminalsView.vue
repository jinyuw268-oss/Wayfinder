<!-- 终端分流(/settings/terminals):按来源终端分流的策略(顺序即优先级,命中即覆盖目标分流)与局域网终端当前生效的策略。 -->
<script setup lang="ts">
import { computed, reactive, ref } from 'vue'
import { RouterLink } from 'vue-router'
import { Plus } from '@lucide/vue'
import { api, type LanClient, type PanelEvent, type SettingsSection as SectionName, type TerminalPolicy } from '@/api'
import EmptyState from '@/components/EmptyState.vue'
import { useResource } from '@/composables/useResource'
import { showToast } from '@/composables/useToast'
import {
  ConfirmDialog,
  ReorderList,
  ResourceState,
  SettingsSection,
  describeError,
  useAction,
  useApplyToasts,
  useConfirm,
  useEvents,
  useFieldErrors,
} from '@/views/shared'
import ClientsSection from './components/ClientsSection.vue'
import PolicyDialog from './components/PolicyDialog.vue'
import PolicyRow from './components/PolicyRow.vue'
import StrictDevicesSection from './components/StrictDevicesSection.vue'
import type { PolicyPrefill } from './terminal'
import { forceSourceActive } from './forceSource'

const policies = useResource((s) => api.terminalsList(s))
const kernel = useResource((s) => api.kernelStatus(s))
const warnForce = computed(() =>
  forceSourceActive(kernel.data.value?.transparentProxy.forceSourceMissing, policies.data.value),
)
const clients = useResource((s) => api.lanClients(s), { pollMs: 30_000 })
const confirm = useConfirm()

useApplyToasts()

/** 设置变更涉及这一部分;事件里没有列出变更的部分时按涉及处理。 */
function touches(ev: PanelEvent, section: SectionName): boolean {
  const s = (ev.data as { sections?: unknown } | undefined)?.sections
  return !Array.isArray(s) || s.includes(section)
}
useEvents(
  'settings.changed',
  (ev) => {
    if (touches(ev, 'terminals')) void policies.reload()
    void clients.reload()
  },
  {
    onReconnect: () => {
      void policies.reload()
      void clients.reload()
    },
  },
)

/** 用接口返回的结果改本地列表(列表是 shallowRef,整体替换)。 */
function updateList(fn: (list: TerminalPolicy[]) => TerminalPolicy[]) {
  const list = policies.data.value
  if (list) policies.data.value = fn(list)
}

// ---- 启用开关:即时生效 ----

const pendingEnabled = reactive(new Map<string, boolean>())
const toggle = useAction((p: TerminalPolicy, enabled: boolean) => api.terminalsUpdate(p.id, { ...p, enabled }), {
  key: (p) => p.id,
  success: (v) => (v.enabled ? `已启用「${v.name}」` : `已停用「${v.name}」`),
  failure: false,
})

async function onToggle(p: TerminalPolicy, enabled: boolean) {
  if (toggle.isBusy(p.id)) return
  pendingEnabled.set(p.id, enabled)
  const r = await toggle.run(p, enabled)
  pendingEnabled.delete(p.id)
  if (r.ok) {
    updateList((list) => list.map((x) => (x.id === r.value.id ? r.value : x)))
    void clients.reload()
  } else if (r.error.code !== 'aborted') {
    showToast(`${enabled ? '启用' : '停用'}「${p.name}」失败：${describeError(r.error)}`, 'danger', 8000)
  }
}

// ---- 排序:即时生效,失败时退回原顺序 ----

const reorder = useAction((ids: string[]) => api.terminalsReorder({ ids }), {
  success: '已调整策略顺序',
  failure: '调整顺序失败',
})

async function onReorder(ids: string[]) {
  const before = policies.data.value
  if (!before || reorder.busy.value) return
  const byId = new Map(before.map((p) => [p.id, p]))
  policies.data.value = ids.flatMap((id) => byId.get(id) ?? [])
  const r = await reorder.run(ids)
  if (r.ok) void clients.reload()
  else {
    policies.data.value = before
    void policies.reload()
  }
}

// ---- 删除 ----

const remove = useAction((p: TerminalPolicy) => api.terminalsDelete(p.id), {
  key: (p) => p.id,
  success: (_, p) => `已删除「${p.name}」`,
  failure: '删除失败',
})

async function onRemove(p: TerminalPolicy) {
  const ok = await confirm({
    title: '删除终端策略',
    message: `确定删除「${p.name}」。原来命中它的改走后面的策略。`,
    danger: true,
    confirmText: '删除',
  })
  if (!ok) return
  const r = await remove.run(p)
  if (r.ok) {
    updateList((list) => list.filter((x) => x.id !== p.id))
    void clients.reload()
  }
}

// ---- 新增 / 编辑 ----

const dialogOpen = ref(false)
const editing = ref<TerminalPolicy>()
const prefill = ref<PolicyPrefill>()
const dialogError = ref<string>()
/** 上一次提交失败时后端指出的出错字段(name、match.ips[0]、exit 等),由对话框标到对应的字段下方。 */
const dialogFields = useFieldErrors()
/** 每打开一次对话框加一;提交结果回来时据此判断发起它的对话框是否还开着。 */
let dialogSession = 0

function openDialog(p?: TerminalPolicy, pre?: PolicyPrefill) {
  dialogSession++
  editing.value = p
  prefill.value = pre
  dialogError.value = undefined
  dialogFields.clear()
  dialogOpen.value = true
}

function createFor(c: LanClient) {
  if (clients.stale.value || clients.error.value || clients.loading.value || !clients.data.value?.includes(c)) return
  const who = c.hostname || c.ip
  const note = c.policyId
    ? `已按「${who}」预填。它现在命中「${c.policyName || c.policyId}」。新策略排在末尾。要生效请前移。`
    : `已按「${who}」预填。新策略排在末尾。保存后可调整顺序。`
  openDialog(undefined, { name: who, ips: [c.ip], macs: c.mac ? [c.mac] : [], note })
}

const save = useAction(
  (body: TerminalPolicy) => (body.id ? api.terminalsUpdate(body.id, body) : api.terminalsCreate(body)),
  {
    success: (v, body) => (body.id ? `已保存「${v.name}」` : `已新增「${v.name}」`),
    // 失败时对话框保持打开,原因写在对话框里(模态对话框会盖住页面上的提示)。
    failure: false,
  },
)

async function onSubmit(body: TerminalPolicy) {
  const session = dialogSession
  dialogError.value = undefined
  dialogFields.clear()
  const r = await save.run(body)
  const sameDialog = dialogOpen.value && session === dialogSession
  if (!r.ok) {
    if (r.error.code === 'aborted') return
    const reason = describeError(r.error)
    // 对话框还开着就写在里面;已经关掉(或换成了别的)就用提示说明。
    if (sameDialog) {
      dialogError.value = reason
      dialogFields.take(r.error)
    } else showToast(`保存「${body.name}」失败：${reason}`, 'danger', 8000)
    return
  }
  const saved = r.value
  updateList((list) =>
    list.some((x) => x.id === saved.id) ? list.map((x) => (x.id === saved.id ? saved : x)) : [...list, saved],
  )
  if (sameDialog) dialogOpen.value = false
  void clients.reload()
}
</script>

<template>
  <div class="wf-stack">
    <p v-if="warnForce" class="wf-banner wf-banner--warn" role="status">
      内核不支持强制进入。走代理或拒绝的终端可能直连。
      <RouterLink :to="{ name: 'settings-kernel' }">去内核设置</RouterLink>
    </p>
    <SettingsSection
      title="终端策略"
      description="命中则盖过目标分流。"
      help="未命中则按目标分流走。从上到下逐条匹配。顺序即优先级。调整后立即生效。"
    >
      <template #actions>
        <button type="button" class="wf-btn wf-btn--primary" @click="openDialog()">
          <Plus :size="16" aria-hidden="true" />新增策略
        </button>
      </template>
      <ResourceState :resource="policies" loading-label="正在读取终端策略…">
        <template #default="{ data }">
          <ReorderList
            v-if="data.length"
            :items="data"
            :label-of="(p) => p.name"
            :disabled="reorder.busy.value"
            @reorder="onReorder"
          >
            <template #default="{ item, index }">
              <PolicyRow
                :policy="item"
                :index="index"
                :busy="toggle.isBusy(item.id)"
                :removing="remove.isBusy(item.id)"
                :pending-enabled="pendingEnabled.get(item.id)"
                @toggle="(v) => onToggle(item, v)"
                @edit="openDialog(item)"
                @remove="onRemove(item)"
              />
            </template>
          </ReorderList>
          <div v-else class="wf-card">
            <EmptyState title="还没有终端策略" description="所有终端都按目标分流走。">
              <button type="button" class="wf-btn wf-btn--primary" @click="openDialog()">
                <Plus :size="16" aria-hidden="true" />新增策略
              </button>
            </EmptyState>
          </div>
        </template>
      </ResourceState>
    </SettingsSection>

    <StrictDevicesSection />

    <ClientsSection :resource="clients" @create="createFor" />

    <PolicyDialog
      v-if="dialogOpen"
      :policy="editing"
      :clients="clients"
      :prefill="prefill"
      :saving="save.busy.value"
      :error="dialogError"
      :fields="dialogFields"
      @submit="onSubmit"
      @close="dialogOpen = false"
    />
    <ConfirmDialog />
  </div>
</template>
