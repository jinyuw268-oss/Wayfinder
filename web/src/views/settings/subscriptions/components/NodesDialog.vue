<!--
  订阅的节点预览:按去向(有效 / 已过滤 / 已停用 / 不支持)筛选,显示名称、协议与原因。
  有效与已停用的节点可以切换停用;改动按原始名登记到订阅的停用列表,点「保存」后一并提交(不改订阅链接与内容)。
-->
<script setup lang="ts">
import { computed, reactive, ref, shallowRef } from 'vue'
import { api, type NodePreview, type NodePreviewState, type SubscriptionInput, type SubscriptionView } from '@/api'
import WfDialog from '@/components/WfDialog.vue'
import { useResource } from '@/composables/useResource'
import { nodeProtocol, rateDisplay, type Tone } from '@/styles/semantic'
import { ResourceState, describeError, useAction, useCloseGuard } from '@/views/shared'
import { keepInput } from './subscription'

const props = defineProps<{ sub: SubscriptionView }>()
const emit = defineEmits<{ close: []; saved: [view: SubscriptionView] }>()

const preview = useResource((s) => api.subscriptionNodes(props.sub.id, s))

const states: NodePreviewState[] = ['kept', 'excluded', 'disabled', 'unsupported']
const stateMeta: Record<NodePreviewState, { label: string; tone: Tone }> = {
  kept: { label: '有效', tone: 'ok' },
  excluded: { label: '已过滤', tone: 'neutral' },
  disabled: { label: '已停用', tone: 'warn' },
  unsupported: { label: '不支持', tone: 'danger' },
}

type Filter = 'all' | NodePreviewState
const filter = ref<Filter>('all')

const counts = computed(() => {
  const c: Record<Filter, number> = { all: 0, kept: 0, excluded: 0, disabled: 0, unsupported: 0 }
  for (const p of preview.data.value ?? []) {
    c.all++
    c[p.state]++
  }
  return c
})
const filters = computed(() => [
  { value: 'all' as Filter, label: '全部', count: counts.value.all },
  ...states.map((s) => ({ value: s as Filter, label: stateMeta[s].label, count: counts.value[s] })),
])

const rows = computed(() => {
  const list = preview.data.value ?? []
  return filter.value === 'all' ? list : list.filter((p) => p.state === filter.value)
})

/** 未保存的改动:原始名 → 是否启用。 */
const changes = reactive(new Map<string, boolean>())
const dirty = computed(() => changes.size > 0)

const canToggle = (p: NodePreview) => p.state === 'kept' || p.state === 'disabled'
const isOn = (p: NodePreview) => changes.get(p.rawName) ?? p.state === 'kept'

function toggle(p: NodePreview, on: boolean) {
  if (on === (p.state === 'kept')) changes.delete(p.rawName)
  else changes.set(p.rawName, on)
}

function reasonOf(p: NodePreview): string {
  if (p.reason) return p.reason
  if (p.state === 'disabled') return '手动停用'
  return ''
}

const save = useAction((body: SubscriptionInput) => api.subscriptionsUpdate(props.sub.id, body), {
  success: (v) => `已保存「${v.name}」的节点停用设置`,
  failure: false,
})
const saveError = shallowRef<string>()
const saving = save.busy
const { open, onCancel, onClose, request } = useCloseGuard({ dirty, busy: saving, close: () => emit('close') })

async function onSave() {
  if (!dirty.value || saving.value) return
  saveError.value = undefined
  // 以订阅现有的停用列表为基础,只改这次动过的节点;已不在订阅里的停用记录原样保留。
  const disabled = new Set(props.sub.disabledNodes ?? [])
  for (const [raw, on] of changes) {
    if (on) disabled.delete(raw)
    else disabled.add(raw)
  }
  const r = await save.run(keepInput(props.sub, { disabledNodes: [...disabled] }))
  if (!r.ok) {
    saveError.value = describeError(r.error)
    return
  }
  changes.clear()
  emit('saved', r.value)
  void preview.reload()
}

const rulesText = computed(() => {
  const parts: string[] = []
  if (props.sub.include) parts.push(`包含 ${props.sub.include}`)
  if (props.sub.exclude) parts.push(`排除 ${props.sub.exclude}`)
  return parts.join('；')
})
</script>

<template>
  <WfDialog
    v-model:open="open"
    :title="`「${sub.name}」的节点`"
    width="min(820px, calc(100vw - 32px))"
    @cancel="onCancel"
    @close="onClose"
  >
    <div class="nodes">
      <p class="nodes__intro wf-secondary">这里是全部条目和去向。停用的不进节点列表。更新后仍停用。</p>
      <p v-if="rulesText" class="nodes__intro wf-secondary">
        名称规则：<code>{{ rulesText }}</code>
      </p>

      <ResourceState :resource="preview" loading-label="正在读取节点…">
        <template #default="{ data }">
          <div class="nodes__toolbar" role="group" aria-label="按去向筛选">
            <button
              v-for="f in filters"
              :key="f.value"
              type="button"
              class="wf-btn wf-btn--sm"
              :class="{ 'nodes__filter--on': filter === f.value }"
              :aria-pressed="filter === f.value ? 'true' : 'false'"
              @click="filter = f.value"
            >
              {{ f.label }} <span class="wf-num wf-secondary">{{ f.count }}</span>
            </button>
          </div>

          <p v-if="data.length === 0" class="nodes__none wf-muted">订阅里还没有节点，刷新订阅后再来看。</p>
          <p v-else-if="rows.length === 0" class="nodes__none wf-muted">没有这一类的节点。</p>
          <div v-else class="wf-table-wrap">
            <table class="wf-table wf-table--cards">
              <thead>
                <tr>
                  <th scope="col">名称</th>
                  <th scope="col">协议</th>
                  <th scope="col">倍率</th>
                  <th scope="col">去向</th>
                  <th scope="col">原因</th>
                  <th scope="col" class="nodes__col-switch">启用</th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="p in rows" :key="p.node.id">
                  <td class="nodes__name" data-card="title" data-label="名称">
                    {{ p.node.name }}
                    <span v-if="p.rawName !== p.node.name" class="wf-muted nodes__raw">原名 {{ p.rawName }}</span>
                  </td>
                  <td data-card="inline" data-label="协议">{{ nodeProtocol[p.node.type] }}</td>
                  <td data-card="inline" data-label="倍率">
                    <span :class="`wf-rate--${rateDisplay(p.node.rate).tier}`">{{
                      rateDisplay(p.node.rate).text
                    }}</span>
                  </td>
                  <td data-label="去向">
                    <span class="wf-tag" :class="`wf-tag--${stateMeta[p.state].tone}`">{{
                      stateMeta[p.state].label
                    }}</span>
                    <span v-if="changes.has(p.rawName)" class="wf-tag wf-tag--info nodes__pending">
                      {{ isOn(p) ? '将恢复' : '将停用' }}
                    </span>
                  </td>
                  <td class="nodes__reason wf-secondary" data-label="原因">{{ reasonOf(p) || '—' }}</td>
                  <td class="nodes__col-switch" data-label="启用">
                    <input
                      v-if="canToggle(p)"
                      type="checkbox"
                      class="wf-switch"
                      role="switch"
                      :checked="isOn(p)"
                      :disabled="saving"
                      :aria-label="`启用节点「${p.node.name}」`"
                      @change="toggle(p, ($event.target as HTMLInputElement).checked)"
                    />
                    <span v-else class="wf-muted" title="被规则过滤或不受支持的节点不能在这里启用">—</span>
                  </td>
                </tr>
              </tbody>
            </table>
          </div>
        </template>
      </ResourceState>

      <p v-if="saveError" class="wf-banner wf-banner--danger" role="alert">保存失败：{{ saveError }}</p>
    </div>

    <template #footer>
      <span v-if="dirty" class="nodes__dirty wf-secondary" role="status">
        已改动 {{ changes.size }} 个节点，未保存。
      </span>
      <button type="button" class="wf-btn" :disabled="saving" @click="request()">
        {{ dirty ? '取消' : '关闭' }}
      </button>
      <button type="button" class="wf-btn wf-btn--primary" :disabled="!dirty || saving" @click="onSave">
        {{ saving ? '保存中…' : '保存' }}
      </button>
    </template>
  </WfDialog>
</template>

<style scoped>
.nodes {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-3);
}

.nodes__intro {
  font-size: var(--wf-text-sm);
}

.nodes__toolbar {
  position: sticky;
  top: calc(var(--wf-space-2) * -1);
  z-index: var(--wf-z-sticky);
  display: flex;
  flex-wrap: wrap;
  gap: var(--wf-space-2);
  padding: var(--wf-space-2) 0;
  background: var(--wf-surface);
}

.nodes__filter--on {
  border-color: var(--wf-accent);
  background: var(--wf-accent-soft);
  color: var(--wf-accent-text);
}

.nodes__none {
  padding: var(--wf-space-4) 0;
  font-size: var(--wf-text-sm);
}

.nodes__name {
  min-width: calc(var(--wf-space-10) * 4);
  overflow-wrap: anywhere;
}

.nodes__raw {
  display: block;
  font-size: var(--wf-text-xs);
}

.nodes__reason {
  min-width: calc(var(--wf-space-10) * 4);
  overflow-wrap: anywhere;
}

.nodes__pending {
  margin-left: var(--wf-space-1);
}

.nodes__col-switch {
  text-align: center;
  white-space: nowrap;
}

/* 开关比一行文字高,按行内居中放,和同一行其他列的文字对齐。 */
.nodes__col-switch .wf-switch {
  vertical-align: middle;
}

/* 手机宽度下放宽名称与原因两列的最小宽度,表格尽量不用横向滚动。 */
@media (max-width: 639px) {
  .nodes__name,
  .nodes__reason {
    min-width: calc(var(--wf-space-10) * 2.5);
  }
}

.nodes__dirty {
  margin-right: auto;
  align-self: center;
  font-size: var(--wf-text-sm);
}
</style>
