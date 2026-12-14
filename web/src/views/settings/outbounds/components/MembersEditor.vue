<!--
  成员编辑器(自动择优 / 手动选择组与故障转移页签共用):取法、引用列表;
  按规则收入时再选来源订阅、填包含 / 排除正则,并用节点列表在浏览器里预览会收入哪些节点(以后端 RE2 为准)。
-->
<script setup lang="ts">
import { computed, ref, useId } from 'vue'
import { memberModeValues, type MemberMode } from '@/api'
import ErrorState from '@/components/ErrorState.vue'
import { ChoiceCards, GuideHint, SwitchRow, useRefCatalog, useSubscriptionCatalog } from '@/views/shared'
import RefListEditor from './RefListEditor.vue'
import { previewMembers, type MembersErrors, type MembersForm } from './groupForm'

const props = defineProps<{ selfId?: string; errors: MembersErrors }>()
const form = defineModel<MembersForm>({ required: true })

const catalog = useRefCatalog()
const subs = useSubscriptionCatalog()
const uid = useId()

const modeText: Record<MemberMode, { title: string; desc: string }> = {
  static: { title: '固定列表', desc: '只使用下面列出的成员。' },
  dynamic: {
    title: '固定列表 + 按规则收入',
    desc: '先用列出的成员。其余按规则收。',
  },
}
const modeOptions = memberModeValues.map((v) => ({ value: v, ...modeText[v] }))
const dynamic = computed(() => form.value.mode === 'dynamic')

// ---- 来源订阅 ----
const nodeCounts = computed(() => {
  const m = new Map<string, number>()
  for (const n of catalog.nodes.data.value ?? []) m.set(n.subscriptionId, (m.get(n.subscriptionId) ?? 0) + 1)
  return m
})

interface SubChoice {
  id: string
  label: string
  /** 名称不是读到的订阅名时(读取中、读取失败、已删除)的补充说明。 */
  note?: string
  count?: number
}

/**
 * 订阅列表里没有的订阅:名称按订阅名目录给的说明显示;不是订阅名(读取中、读取失败、已删除)时后面带上订阅 id,
 * 写成「说明(id)」,几个订阅之间分得出。
 */
function unlisted(id: string): SubChoice {
  const r = subs.resolve(id)
  const label = r.state === 'ok' || r.state === 'empty' ? r.name : `${r.name}（${id}）`
  return { id, label, note: r.note }
}

// 订阅列表读不到时,只能列出打开时已选的订阅;取消勾选后仍保留在列表里,可以再勾回来。
const initialSubs = [...form.value.subscriptionIds]

const subList = computed(() => subs.subscriptions.data.value)
const subChoices = computed<SubChoice[]>(() => {
  const selected = form.value.subscriptionIds
  const list = subList.value
  if (!list) return [...new Set([...initialSubs, ...selected])].map(unlisted)
  const out: SubChoice[] = list.map((s) => ({ id: s.id, label: s.name, count: nodeCounts.value.get(s.id) }))
  for (const id of selected) if (!out.some((c) => c.id === id)) out.push(unlisted(id))
  return out
})
const subsError = computed(() => (subList.value ? undefined : subs.error.value))

function toggleSub(id: string, on: boolean) {
  const rest = form.value.subscriptionIds.filter((x) => x !== id)
  if (!on) {
    form.value.subscriptionIds = rest
    return
  }
  const order = new Map((subList.value ?? []).map((s, i) => [s.id, i]))
  const at = (x: string) => order.get(x) ?? Number.MAX_SAFE_INTEGER
  form.value.subscriptionIds = [...rest, id].sort((a, b) => at(a) - at(b))
}

// ---- 预览 ----
const PREVIEW_MAX = 24
const showAll = ref(false)
const preview = computed(() => {
  const nodes = catalog.nodes.data.value
  return nodes ? previewMembers(nodes, form.value) : undefined
})
const shown = computed(() => {
  const p = preview.value
  if (!p || p.state !== 'ok') return []
  return showAll.value ? p.matched : p.matched.slice(0, PREVIEW_MAX)
})
const hiddenCount = computed(() => {
  const p = preview.value
  return p && p.state === 'ok' ? Math.max(0, p.matched.length - PREVIEW_MAX) : 0
})
</script>

<template>
  <div class="members">
    <ChoiceCards v-model="form.mode" legend="成员取法" :options="modeOptions" />

    <RefListEditor
      v-model="form.refs"
      :label="dynamic ? '固定成员（排在按规则收入的节点前面）' : '成员'"
      :self-id="props.selfId"
      :error="errors.refs"
      :empty-text="dynamic ? '没有固定成员，只按下面的规则收入节点。' : '还没有成员，用下面的选择器添加。'"
    />

    <template v-if="dynamic">
      <fieldset class="members__subs">
        <legend class="wf-field__label">来源订阅</legend>
        <div v-if="subsError" class="members__subs-error wf-banner wf-banner--warn" role="status">
          <ErrorState
            :error="subsError"
            :retry-in-ms="subs.subscriptions.retryInMs.value"
            compact
            @retry="subs.reload"
          />
          <p class="wf-secondary">订阅列表读不到。</p>
        </div>
        <div v-else-if="!subList" class="wf-muted members__note">正在读取订阅列表…</div>
        <div v-if="subChoices.length" class="members__sub-list">
          <label v-for="c in subChoices" :key="c.id" class="members__sub" :title="c.note">
            <input
              type="checkbox"
              class="members__check"
              :checked="form.subscriptionIds.includes(c.id)"
              @change="toggleSub(c.id, ($event.target as HTMLInputElement).checked)"
            />
            <span class="members__sub-name">{{ c.label }}</span>
            <span v-if="c.count !== undefined" class="wf-muted wf-num members__sub-count">{{ c.count }} 个节点</span>
          </label>
        </div>
        <p v-else-if="subList" class="wf-muted members__note">还没有订阅。</p>
        <GuideHint topic="manual-nodes"> 都不勾选表示全部订阅。手动节点也收入。 </GuideHint>
      </fieldset>

      <div class="members__rules">
        <div class="wf-field">
          <label :for="`${uid}-include`" class="wf-field__label">包含（正则）</label>
          <input
            :id="`${uid}-include`"
            v-model="form.include"
            type="text"
            class="wf-input wf-mono"
            autocomplete="off"
            spellcheck="false"
            placeholder="例如 HK|SG"
            :aria-invalid="errors.include ? 'true' : undefined"
            :aria-describedby="`${uid}-include-hint${errors.include ? ` ${uid}-include-error` : ''}`"
          />
          <p :id="`${uid}-include-hint`" class="wf-field__hint">节点名称匹配才收入；留空不限。</p>
          <p v-if="errors.include" :id="`${uid}-include-error`" class="wf-field__error">{{ errors.include }}</p>
        </div>
        <div class="wf-field">
          <label :for="`${uid}-exclude`" class="wf-field__label">排除（正则）</label>
          <input
            :id="`${uid}-exclude`"
            v-model="form.exclude"
            type="text"
            class="wf-input wf-mono"
            autocomplete="off"
            spellcheck="false"
            placeholder="例如 过期|剩余"
            :aria-invalid="errors.exclude ? 'true' : undefined"
            :aria-describedby="`${uid}-exclude-hint${errors.exclude ? ` ${uid}-exclude-error` : ''}`"
          />
          <p :id="`${uid}-exclude-hint`" class="wf-field__hint">节点名称匹配就不收入；留空不排除。</p>
          <p v-if="errors.exclude" :id="`${uid}-exclude-error`" class="wf-field__error">{{ errors.exclude }}</p>
          <p class="wf-field__hint">名称按 RE2 匹配。</p>
        </div>
        <div class="wf-field">
          <label :for="`${uid}-rate`" class="wf-field__label">倍率上限</label>
          <input
            :id="`${uid}-rate`"
            v-model="form.maxRate"
            class="wf-input"
            inputmode="decimal"
            placeholder="留空不限"
            :aria-invalid="errors.maxRate ? 'true' : undefined"
            :aria-describedby="errors.maxRate ? `${uid}-rate-error` : undefined"
          />
          <p v-if="errors.maxRate" :id="`${uid}-rate-error`" class="wf-field__error">{{ errors.maxRate }}</p>
          <p v-else class="wf-field__hint">只收不高于这个倍率的节点。</p>
        </div>
        <SwitchRow v-model="form.excludeUnmarked" title="排除未标明" description="未标明倍率的节点不收入。" />
      </div>

      <div class="members__preview">
        <template v-if="!preview">
          <ErrorState
            v-if="catalog.nodes.error.value"
            :error="catalog.nodes.error.value"
            :retry-in-ms="catalog.nodes.retryInMs.value"
            compact
            @retry="catalog.nodes.reload"
          />
          <p v-else class="wf-muted">正在读取节点列表，读到后显示预览…</p>
        </template>
        <p v-else-if="preview.state === 'invalid'" class="wf-muted">规则写法有误，改好后显示预览。</p>
        <template v-else>
          <p class="members__preview-title" role="status">
            按现在的规则会收入 <strong class="wf-num">{{ preview.matched.length }}</strong> 个节点
            <span class="wf-muted">（来源订阅里共 {{ preview.base }} 个）</span>
          </p>
          <ul v-if="shown.length" class="members__chips" aria-label="会收入的节点">
            <li v-for="n in shown" :key="n.id" class="wf-tag">{{ n.name }}</li>
          </ul>
          <button
            v-if="hiddenCount > 0 || showAll"
            type="button"
            class="wf-btn wf-btn--ghost wf-btn--sm members__more"
            :aria-expanded="showAll ? 'true' : 'false'"
            @click="showAll = !showAll"
          >
            {{ showAll ? '只显示前面的' : `还有 ${hiddenCount} 个，全部显示` }}
          </button>
          <p class="wf-field__hint">预览仅供参考，保存后以实际结果为准。</p>
        </template>
      </div>
    </template>
  </div>
</template>

<style scoped>
.members {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-4);
  min-width: 0;
}

.members__subs {
  margin: 0;
  padding: 0;
  border: 0;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-2);
}

.members__subs legend {
  padding: 0;
  margin-bottom: var(--wf-space-1);
}

.members__subs-error {
  flex-direction: column;
  gap: var(--wf-space-1);
}

.members__note {
  font-size: var(--wf-text-sm);
}

.members__sub-list {
  display: flex;
  flex-wrap: wrap;
  gap: var(--wf-space-2);
}

.members__sub {
  display: inline-flex;
  align-items: center;
  gap: var(--wf-space-2);
  min-height: var(--wf-control-height);
  padding: 0 var(--wf-space-3);
  border: var(--wf-border-width) solid var(--wf-border-strong);
  border-radius: var(--wf-radius-md);
  cursor: pointer;
  max-width: 100%;
}

.members__sub:has(:checked) {
  border-color: var(--wf-accent);
  background: var(--wf-accent-soft);
}

.members__check {
  flex: none;
  margin: 0;
  accent-color: var(--wf-accent);
}

.members__sub-name {
  min-width: 0;
  overflow-wrap: anywhere;
}

.members__sub-count {
  flex: none;
  font-size: var(--wf-text-xs);
}

.members__rules {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(14em, 1fr));
  gap: var(--wf-space-3);
}

.members__preview {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: var(--wf-space-2);
  padding: var(--wf-space-3);
  border-radius: var(--wf-radius-md);
  background: var(--wf-surface-2);
  font-size: var(--wf-text-sm);
}

.members__preview > * {
  max-width: 100%;
}

.members__chips {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-wrap: wrap;
  gap: var(--wf-space-1);
}

.members__more {
  margin-left: calc(-1 * var(--wf-space-2));
}
</style>
