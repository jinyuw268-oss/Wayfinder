<!-- 新增 / 编辑订阅分享:名称、启用、分享内容(全部节点,或所选订阅加另选的节点)、过期时间(可选)。令牌由后端生成。 -->
<script setup lang="ts">
import { computed, ref, shallowRef, useId } from 'vue'
import { Search } from '@lucide/vue'
import { api, type ProxyNode, type ShareLinkInput, type ShareLinkView, type SubscriptionView } from '@/api'
import ErrorState from '@/components/ErrorState.vue'
import LoadingState from '@/components/LoadingState.vue'
import WfDialog from '@/components/WfDialog.vue'
import {
  SegmentedRadio,
  SwitchRow,
  describeError,
  displayTimeZone,
  useAction,
  useCloseGuard,
  useNow,
  useRefCatalog,
} from '@/views/shared'
import { fromLocalInput, toLocalInput } from './share'

const props = defineProps<{ link?: ShareLinkView; subscriptions: readonly SubscriptionView[] }>()
const emit = defineEmits<{ close: []; saved: [view: ShareLinkView] }>()

interface ShareForm {
  name: string
  enabled: boolean
  all: boolean
  subscriptionIds: string[]
  nodeIds: string[]
  expireAt: string
}

function formOf(v?: ShareLinkView): ShareForm {
  return {
    name: v?.name ?? '',
    enabled: v?.enabled ?? true,
    all: v?.selection.all ?? true,
    subscriptionIds: [...(v?.selection.subscriptionIds ?? [])],
    nodeIds: [...(v?.selection.nodeIds ?? [])],
    expireAt: toLocalInput(v?.expireAt),
  }
}

// 勾选顺序不算修改:比较时把 id 排序。
const keyOf = (f: ShareForm) =>
  JSON.stringify({ ...f, subscriptionIds: [...f.subscriptionIds].sort(), nodeIds: [...f.nodeIds].sort() })

const uid = useId()
const now = useNow()
const form = ref<ShareForm>(formOf(props.link))
const baseline = keyOf(form.value)
const dirty = computed(() => keyOf(form.value) !== baseline)
const submitted = ref(false)
const saveError = shallowRef<string>()

/** 「分享内容」单选用的两个值;表单里仍记成 all 布尔值。 */
type ShareScope = 'all' | 'pick'
const scopeOptions: { value: ShareScope; label: string }[] = [
  { value: 'all', label: '全部节点' },
  { value: 'pick', label: '选择订阅与节点' },
]
const scope = computed<ShareScope>({
  get: () => (form.value.all ? 'all' : 'pick'),
  set: (v) => {
    form.value.all = v === 'all'
  },
})

const catalog = useRefCatalog()
const nodes = catalog.nodes
const query = ref('')
const onlySelected = ref(false)

const subName = (id: string) => props.subscriptions.find((s) => s.id === id)?.name
const nodeMeta = (n: ProxyNode) => `${n.type} · ${subName(n.subscriptionId) ?? '未知订阅'}`
const pickedNodes = computed(() => new Set(form.value.nodeIds))
const pickedSubs = computed(() => new Set(form.value.subscriptionIds))

const shownNodes = computed(() => {
  const q = query.value.trim().toLowerCase()
  return (nodes.data.value ?? []).filter((n) => {
    if (onlySelected.value && !pickedNodes.value.has(n.id)) return false
    if (!q) return true
    return [n.name, n.type, subName(n.subscriptionId) ?? ''].some((s) => s.toLowerCase().includes(q))
  })
})

/** 已选但节点列表里已经没有的节点(订阅更新后被移除等);保存时原样保留,由后端忽略。 */
const missingCount = computed(() => {
  const list = nodes.data.value
  if (!list) return 0
  const ids = new Set(list.map((n) => n.id))
  return form.value.nodeIds.filter((id) => !ids.has(id)).length
})

/** 按当前节点列表估算会输出的节点数。 */
const estimate = computed(() => {
  const list = nodes.data.value
  if (!list) return undefined
  if (form.value.all) return list.length
  return list.filter((n) => pickedSubs.value.has(n.subscriptionId) || pickedNodes.value.has(n.id)).length
})

const expireMs = computed(() => {
  const iso = fromLocalInput(form.value.expireAt)
  return iso ? new Date(iso).getTime() : undefined
})

interface ShareErrors {
  name?: string
  selection?: string
  expireAt?: string
}

const errors = computed<ShareErrors>(() => {
  const f = form.value
  return {
    name: f.name.trim() ? undefined : '请填写名称。',
    selection: f.all || f.subscriptionIds.length + f.nodeIds.length > 0 ? undefined : '至少选择一个订阅或节点',
    expireAt: f.expireAt && expireMs.value === undefined ? '时间写法不对' : undefined,
  }
})
const shown = computed<ShareErrors>(() => (submitted.value ? errors.value : {}))
const expirePast = computed(() => expireMs.value !== undefined && expireMs.value <= now.value)

const save = useAction(
  (body: ShareLinkInput) => (props.link ? api.shareLinksUpdate(props.link.id, body) : api.shareLinksCreate(body)),
  { success: (v) => (props.link ? `已保存分享「${v.name}」` : `已新增分享「${v.name}」`), failure: false },
)
const saving = save.busy
const { open, onCancel, onClose, request } = useCloseGuard({ dirty, busy: saving, close: () => emit('close') })

async function onSubmit() {
  if (saving.value) return
  submitted.value = true
  saveError.value = undefined
  if (Object.values(errors.value).some(Boolean)) return
  const f = form.value
  const r = await save.run({
    name: f.name.trim(),
    enabled: f.enabled,
    selection: f.all ? { all: true } : { all: false, subscriptionIds: f.subscriptionIds, nodeIds: f.nodeIds },
    expireAt: fromLocalInput(f.expireAt),
  })
  if (r.ok) emit('saved', r.value)
  else saveError.value = describeError(r.error)
}
</script>

<template>
  <WfDialog
    v-model:open="open"
    :title="link ? `编辑分享「${link.name}」` : '新增分享'"
    width="min(640px, calc(100vw - 32px))"
    @cancel="onCancel"
    @close="onClose"
  >
    <form :id="`${uid}-form`" class="share-form" novalidate @submit.prevent="onSubmit">
      <p v-if="dirty" class="share-form__dirty wf-secondary" role="status">有未保存的修改</p>

      <div class="wf-field">
        <label :for="`${uid}-name`" class="wf-field__label">名称</label>
        <input
          :id="`${uid}-name`"
          v-model="form.name"
          class="wf-input"
          autocomplete="off"
          :aria-invalid="shown.name ? 'true' : undefined"
        />
        <p v-if="shown.name" class="wf-field__error">{{ shown.name }}</p>
      </div>

      <SwitchRow v-model="form.enabled" title="启用" description="停用后暂时取不到内容。重新启用即恢复。" />

      <div class="share-form__group">
        <SegmentedRadio v-model="scope" legend="分享内容" :options="scopeOptions" />

        <template v-if="!form.all">
          <div class="share-form__block">
            <span :id="`${uid}-subs-label`" class="wf-field__label">订阅（输出这些订阅里的全部有效节点）</span>
            <p v-if="subscriptions.length === 0" class="wf-muted share-form__small">还没有订阅。</p>
            <div v-else class="share-form__subs" role="group" :aria-labelledby="`${uid}-subs-label`">
              <label v-for="s in subscriptions" :key="s.id" class="share-form__check">
                <input v-model="form.subscriptionIds" type="checkbox" :value="s.id" />
                <span class="wf-truncate">{{ s.name }}</span>
                <span class="wf-muted wf-num">{{ s.status.nodeCount }}</span>
              </label>
            </div>
          </div>

          <div class="share-form__block">
            <div class="share-form__nodes-head">
              <span :id="`${uid}-nodes-label`" class="wf-field__label">另选节点</span>
              <span class="wf-secondary share-form__small">已选 {{ form.nodeIds.length }} 个</span>
              <label class="share-form__only">
                <input v-model="onlySelected" type="checkbox" />
                <span>只看已选</span>
              </label>
            </div>
            <div class="share-form__search">
              <Search :size="16" aria-hidden="true" class="wf-muted" />
              <input
                v-model="query"
                type="search"
                class="share-form__search-input"
                aria-label="搜索节点"
                placeholder="例如 HK 或 vless"
                autocomplete="off"
                spellcheck="false"
              />
            </div>
            <ErrorState
              v-if="nodes.error.value && !nodes.data.value"
              :error="nodes.error.value"
              :retry-in-ms="nodes.retryInMs.value"
              compact
              @retry="nodes.reload"
            />
            <LoadingState v-else-if="!nodes.data.value" label="正在读取节点…" />
            <ul v-else class="share-form__nodes" role="list" :aria-labelledby="`${uid}-nodes-label`">
              <li v-for="n in shownNodes" :key="n.id">
                <label class="share-form__check">
                  <input v-model="form.nodeIds" type="checkbox" :value="n.id" />
                  <span class="wf-truncate">{{ n.name }}</span>
                  <span v-if="pickedSubs.has(n.subscriptionId)" class="wf-tag">已随订阅包含</span>
                  <span class="wf-muted share-form__node-meta wf-truncate">{{ nodeMeta(n) }}</span>
                </label>
              </li>
              <li v-if="shownNodes.length === 0" class="wf-muted share-form__small share-form__none">
                {{ query.trim() || onlySelected ? '没有匹配的节点' : '还没有节点' }}
              </li>
            </ul>
            <p v-if="missingCount" class="wf-field__hint">
              另有 {{ missingCount }} 个已不在节点列表。可能已随更新移除。
            </p>
          </div>
          <p v-if="shown.selection" class="wf-field__error">{{ shown.selection }}</p>
        </template>
        <p v-if="estimate !== undefined" class="wf-field__hint">按当前节点列表，将输出 {{ estimate }} 个节点。</p>
      </div>

      <div class="wf-field">
        <label :for="`${uid}-expire`" class="wf-field__label">过期时间（可选）</label>
        <div class="share-form__expire">
          <input
            :id="`${uid}-expire`"
            v-model="form.expireAt"
            type="datetime-local"
            class="wf-input"
            :aria-invalid="shown.expireAt ? 'true' : undefined"
          />
          <button v-if="form.expireAt" type="button" class="wf-btn wf-btn--sm" @click="form.expireAt = ''">
            不过期
          </button>
        </div>
        <p v-if="shown.expireAt" class="wf-field__error">{{ shown.expireAt }}</p>
        <p v-else-if="expirePast" class="wf-field__hint share-form__warn">这个时间已经过去，保存后链接立即失效。</p>
        <p v-else class="wf-field__hint">
          留空表示不过期；按{{ displayTimeZone ? `面板的时区（${displayTimeZone}）` : '这台设备的时区' }}填写。
        </p>
      </div>

      <p v-if="saveError" class="wf-banner wf-banner--danger" role="alert">保存失败：{{ saveError }}</p>
    </form>

    <template #footer>
      <button type="button" class="wf-btn" :disabled="saving" @click="request()">取消</button>
      <button type="submit" class="wf-btn wf-btn--primary" :form="`${uid}-form`" :disabled="saving">
        {{ saving ? '保存中…' : link ? '保存' : '新增' }}
      </button>
    </template>
  </WfDialog>
</template>

<style scoped>
.share-form {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-4);
}

.share-form__dirty,
.share-form__small {
  font-size: var(--wf-text-xs);
}

.share-form__group {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-3);
}

.share-form__block {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-2);
  padding: var(--wf-space-3);
  border-radius: var(--wf-radius-md);
  background: var(--wf-surface-2);
}

.share-form__subs {
  display: grid;
  gap: var(--wf-space-1) var(--wf-space-3);
  grid-template-columns: repeat(auto-fill, minmax(calc(var(--wf-space-10) * 4.5), 1fr));
}

.share-form__check {
  display: flex;
  align-items: center;
  gap: var(--wf-space-2);
  min-width: 0;
  min-height: var(--wf-control-height-sm);
  cursor: pointer;
}

.share-form__nodes-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--wf-space-2) var(--wf-space-3);
}

.share-form__only {
  display: inline-flex;
  align-items: center;
  gap: var(--wf-space-1);
  margin-left: auto;
  font-size: var(--wf-text-sm);
  cursor: pointer;
}

.share-form__search {
  display: flex;
  align-items: center;
  gap: var(--wf-space-2);
  height: var(--wf-control-height);
  padding: 0 var(--wf-space-3);
  border: var(--wf-border-width) solid var(--wf-border-strong);
  border-radius: var(--wf-radius-md);
  background: var(--wf-surface);
}

.share-form__search:focus-within {
  border-color: var(--wf-accent);
  box-shadow: var(--wf-focus-ring);
}

.share-form__search-input {
  flex: 1;
  min-width: 0;
  border: none;
  background: transparent;
  color: var(--wf-text);
  font: inherit;
}

.share-form__search-input:focus-visible {
  box-shadow: none;
}

.share-form__nodes {
  list-style: none;
  margin: 0;
  padding: var(--wf-space-1) var(--wf-space-2);
  max-height: calc(var(--wf-space-10) * 6);
  overflow-y: auto;
  border: var(--wf-border-width) solid var(--wf-border);
  border-radius: var(--wf-radius-md);
  background: var(--wf-surface);
}

.share-form__node-meta {
  margin-left: auto;
  flex: none;
  max-width: 45%;
  font-size: var(--wf-text-xs);
}

.share-form__none {
  padding: var(--wf-space-2) 0;
}

.share-form__expire {
  display: flex;
  align-items: center;
  gap: var(--wf-space-2);
}

.share-form__expire .wf-input {
  max-width: calc(var(--wf-space-10) * 7);
}

.share-form__warn {
  color: var(--wf-warn);
}
</style>
