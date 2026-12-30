<!--
  目标分流(/settings/routing):入口模式、分流条目(开关与出口即时生效)、兜底出口、规则集与恢复默认;其余修改随整页保存。
  跨页读取透明代理设置(tproxyGet)与 DNS 设置(dnsGet):透明代理开着、FakeIP 或 DNS 劫持没开时选白名单入口,
  事先说明并拦下保存。
-->
<script setup lang="ts">
import { computed, reactive, ref, useId, watch } from 'vue'
import { RouterLink } from 'vue-router'
import { Plus, RotateCcw } from '@lucide/vue'
import {
  api,
  entryModeValues,
  type MemberRef,
  type PanelEvent,
  type RoutingEntry,
  type RoutingEntryPatch,
  type RoutingSettings,
  type SettingsSection as SectionName,
} from '@/api'
import EmptyState from '@/components/EmptyState.vue'
import { useResource } from '@/composables/useResource'
import { showToast } from '@/composables/useToast'
import { entryMode } from '@/styles/semantic'
import {
  AutoUpdateField,
  ChoiceCards,
  ConfirmDialog,
  GuideHint,
  MemberRefPicker,
  ReorderList,
  ResourceState,
  SaveBar,
  SettingsSection,
  SwitchRow,
  describeError,
  useAction,
  useApplyToasts,
  useConfirm,
  useDraft,
  useEvents,
  useFieldErrors,
  useRefCatalog,
  validateAutoUpdate,
  validateHttpUrl,
  whitelistWithoutFakeIp,
  whitelistWithoutHijack,
} from '@/views/shared'
import CopyHelp from '@/views/shared/CopyHelp.vue'
import EntryDialog from './components/EntryDialog.vue'
import EntryRow from './components/EntryRow.vue'
import RuleSetsSection from './components/RuleSetsSection.vue'
import { entryKey } from './match'

const routing = useResource((s) => api.routingGet(s))
const ruleSets = useResource((s) => api.ruleSetsList(s))
// 跨页读取:透明代理方式与 FakeIP 开关,用来事先提示「透明代理开着时白名单入口要求开启 FakeIP」(后端保存时同样核对)。
const tproxy = useResource((s) => api.tproxyGet(s))
const dns = useResource((s) => api.dnsGet(s))
const draft = useDraft(() => routing.data.value)
const { form, dirty, outdated } = draft
const catalog = useRefCatalog()
const confirm = useConfirm()
const uid = useId()

useApplyToasts()

/** 设置变更涉及这一部分;事件里没有列出变更的部分时按涉及处理。 */
function touches(ev: PanelEvent, section: SectionName): boolean {
  const sections = (ev.data as { sections?: unknown } | undefined)?.sections
  return !Array.isArray(sections) || sections.includes(section)
}
const reloadAll = () => {
  void routing.reload()
  void ruleSets.reload()
  void tproxy.reload()
  void dns.reload()
}
useEvents(
  'settings.changed',
  (ev) => {
    if (touches(ev, 'routing')) {
      void routing.reload()
      void ruleSets.reload()
    }
    if (touches(ev, 'tproxy')) void tproxy.reload()
    if (touches(ev, 'dns')) void dns.reload()
  },
  { onReconnect: reloadAll },
)

const clone = <T,>(v: T): T => JSON.parse(JSON.stringify(v)) as T

/** 入口模式的单选项:名称与说明取自 semantic.ts,白名单入口再补一句它对 FakeIP 与 DNS 劫持的要求。 */
const modes = entryModeValues.map((value) => ({
  value,
  title: entryMode[value].label,
  desc: value === 'whitelist' ? '需开 FakeIP 与劫持。' : '其余流量进内核。',
}))

/** 已保存的条目(按 id),用来标出草稿里新加 / 改过的条目。 */
const savedEntries = computed(() => new Map((routing.data.value?.entries ?? []).map((e) => [e.id, e])))

function changeOf(e: RoutingEntry): 'new' | 'changed' | undefined {
  const saved = savedEntries.value.get(e.id)
  if (!saved) return 'new'
  return entryKey(saved) === entryKey(e) ? undefined : 'changed'
}

const entryName = (id: string) => savedEntries.value.get(id)?.name

// ---- 单条开关与出口:即时生效(PATCH),成功后把返回的条目并进源数据与草稿,不动其他未保存的修改 ----

const pending = reactive(new Map<string, RoutingEntryPatch>())
const patch = useAction((id: string, body: RoutingEntryPatch) => api.routingEntryPatch(id, body), {
  key: (id) => id,
  success: false,
  failure: false,
})

function adoptEntry(saved: RoutingEntry, sent: RoutingEntryPatch) {
  const src = routing.data.value
  if (!src) return
  const before = src.entries.find((e) => e.id === saved.id)
  const next: RoutingSettings = {
    ...src,
    entries: src.entries.map((e) => (e.id === saved.id ? clone(saved) : e)),
  }
  const current = form.value ? clone(form.value) : undefined
  const keepOutdated = outdated.value
  routing.data.value = next
  draft.commit(next)
  if (current) {
    const i = current.entries.findIndex((e) => e.id === saved.id)
    const target = current.entries[i]
    if (target && before && entryKey(before) === entryKey(target)) {
      // 这一条在草稿里没有别的修改:整条换成返回值。
      current.entries[i] = clone(saved)
    } else if (target) {
      // 草稿里这一条还有没保存的修改:只换这次即时修改的字段,其余保持草稿内容。
      if (sent.enabled !== undefined) target.enabled = saved.enabled
      if (sent.exit) target.exit = clone(saved.exit)
    }
    form.value = current
  }
  outdated.value = keepOutdated
}

function exitText(ref: MemberRef): string {
  const r = catalog.resolve(ref)
  return r.kind === 'direct' || r.kind === 'reject' ? r.kindLabel : `${r.kindLabel}「${r.name}」`
}

async function applyPatch(entry: RoutingEntry, body: RoutingEntryPatch, failText: string) {
  if (patch.isBusy(entry.id)) return
  if (!savedEntries.value.has(entry.id)) {
    // 还没保存过的新条目:只改草稿,随整页保存。
    if (body.enabled !== undefined) entry.enabled = body.enabled
    if (body.exit) entry.exit = body.exit
    return
  }
  pending.set(entry.id, body)
  const r = await patch.run(entry.id, body)
  pending.delete(entry.id)
  if (r.ok) {
    adoptEntry(r.value, body)
    const e = r.value
    if (body.exit) showToast(`「${e.name}」的出口已改为${exitText(e.exit)}`, 'ok')
    else showToast(e.enabled ? `已启用「${e.name}」` : `已停用「${e.name}」`, 'ok')
  } else if (r.error.code !== 'aborted') {
    showToast(`${failText}：${describeError(r.error)}`, 'danger', 8000)
  }
}

function onToggle(entry: RoutingEntry, enabled: boolean) {
  void applyPatch(entry, { enabled }, `${enabled ? '启用' : '停用'}「${entry.name}」失败`)
}

function onExit(entry: RoutingEntry, exit: MemberRef) {
  void applyPatch(entry, { exit }, `修改「${entry.name}」的出口失败`)
}

// ---- 排序与自定义条目的增删改:只改草稿 ----

function onReorder(ids: string[]) {
  const f = form.value
  if (!f) return
  const byId = new Map(f.entries.map((e) => [e.id, e]))
  f.entries = ids.flatMap((id) => byId.get(id) ?? [])
}

const dialogOpen = ref(false)
const editing = ref<RoutingEntry>()

function openNew() {
  editing.value = undefined
  dialogOpen.value = true
}

function openEdit(entry: RoutingEntry) {
  editing.value = clone(entry)
  dialogOpen.value = true
}

function onDialogSave(e: RoutingEntry) {
  const f = form.value
  if (f) {
    const i = f.entries.findIndex((x) => x.id === e.id)
    const old = f.entries[i]
    if (!old) {
      // 顺序即优先级:新加的条目通常是为了覆盖已有条目,默认放在最前面。
      f.entries.unshift(e)
      showToast(`已把「${e.name}」加到最前面。可拖动调整优先级。保存后生效。`, 'info')
    } else if (entryKey(old) !== entryKey(e)) {
      f.entries[i] = { ...old, name: e.name, exit: e.exit, match: e.match }
    }
  }
  dialogOpen.value = false
}

async function onRemove(entry: RoutingEntry) {
  const isNew = !savedEntries.value.has(entry.id)
  const ok = await confirm({
    title: '删除分流条目',
    message: isNew
      ? `确定移除还没保存的条目「${entry.name}」？`
      : `确定删除「${entry.name}」？保存后才生效。保存前可以放弃。`,
    danger: true,
    confirmText: '删除',
  })
  const f = form.value
  if (ok && f) f.entries = f.entries.filter((e) => e.id !== entry.id)
}

function setFallback(v: MemberRef | undefined) {
  if (v && form.value) form.value.fallback = v
}

// ---- 整页保存 ----

/** 下载地址模板:清空时记为未设置(不删字段,字段顺序不变,改回原值时不算修改)。 */
const ruleSetSource = computed({
  get: () => form.value?.ruleSetSource ?? '',
  set: (v: string) => {
    if (form.value) form.value.ruleSetSource = v || undefined
  },
})

const sourceError = computed(() => {
  const s = form.value?.ruleSetSource?.trim()
  if (!s) return undefined
  if (!s.includes('{name}')) return '地址里要有 {name}。'
  return validateHttpUrl(s.replaceAll('{name}', 'name'))
})
/** 规则集按间隔更新的最短间隔(分钟),与后端一致:上游规则集每天发布一次,更密没有意义。 */
const RULE_SET_MIN_INTERVAL_MIN = 60
const updateError = computed(() => {
  const u = form.value?.ruleSetUpdate
  return u ? validateAutoUpdate(u, RULE_SET_MIN_INTERVAL_MIN) : undefined
})
/**
 * 透明代理开着时用白名单入口,DNS 设置里还没开启的 FakeIP / DNS 劫持:后端不接受,事先说明并拦下保存。
 * 透明代理或 DNS 设置读不到时不判断,以后端为准。
 */
const whitelistNeeds = computed(() => {
  const f = form.value
  const tp = tproxy.data.value
  const d = dns.data.value
  if (!f || !tp || !d) return ''
  const missing = [
    whitelistWithoutFakeIp(f.entryMode, tp.mode, d.fakeip.enabled) ? 'FakeIP' : '',
    whitelistWithoutHijack(f.entryMode, tp.mode, d.hijack) ? 'DNS 劫持' : '',
  ].filter(Boolean)
  return missing.join(' 与 ')
})
const entryModeErrorId = `${uid}-entry-mode-error`
const invalid = computed(() => Boolean(sourceError.value || updateError.value || whitelistNeeds.value))

// 保存失败时后端指出的字段(如 entries[2].match.domains[0]),标到对应的位置;页面一改就不再标。
const fields = useFieldErrors()
watch(form, () => fields.clear(), { deep: true })
const entryError = (i: number) => fields.at(`entries[${i}]`)
const sourceShown = computed(() => sourceError.value ?? fields.at('ruleSetSource'))

const save = useAction((body: RoutingSettings) => api.routingPut(body), {
  success: '已保存目标分流设置',
  failure: '保存失败',
})
const resetAction = useAction(() => api.routingReset(), { success: '已恢复默认分流', failure: '恢复默认失败' })
const locked = computed(() => save.busy.value || resetAction.busy.value)

function adoptAll(saved: RoutingSettings) {
  routing.data.value = saved
  draft.commit(saved)
  void ruleSets.reload()
}

async function onSave() {
  const f = form.value
  if (!f || invalid.value || patch.busy.value) return
  const body = clone(f)
  const source = body.ruleSetSource?.trim()
  if (source) body.ruleSetSource = source
  else delete body.ruleSetSource
  const r = await save.run(body)
  if (r.ok) adoptAll(r.value)
  else fields.take(r.error)
}

async function onReset() {
  const ok = await confirm({
    title: '恢复默认分流',
    message: '恢复出厂分流？',
    danger: true,
    confirmText: '恢复默认',
  })
  if (!ok) return
  const r = await resetAction.run()
  if (r.ok) adoptAll(r.value)
}

const sourceId = `${uid}-source`
</script>

<template>
  <div class="wf-stack routing">
    <ResourceState :resource="routing" loading-label="正在读取目标分流设置…">
      <template #default>
        <div v-if="form" class="wf-stack">
          <SettingsSection title="入口模式" description="透明代理入口先决定哪些流量交给内核分流。">
            <div class="wf-card wf-stack">
              <ChoiceCards
                v-model="form.entryMode"
                legend="选择入口模式"
                hide-legend
                :options="modes"
                :disabled="locked"
                :aria-describedby="whitelistNeeds || fields.at('entryMode') ? entryModeErrorId : undefined"
              />
              <p v-if="whitelistNeeds" :id="entryModeErrorId" class="wf-field__error" role="alert">
                先开启 {{ whitelistNeeds }}。否则在入口被放行。
                <CopyHelp
                  text="请先开 FakeIP 和 DNS 劫持。否则按域名代理的网站拿不到地址。流量会在入口放行，不进内核。"
                />
                <RouterLink :to="{ name: 'settings-dns' }">DNS 设置</RouterLink>
              </p>
              <p v-else-if="fields.at('entryMode')" :id="entryModeErrorId" class="wf-field__error" role="alert">
                {{ fields.at('entryMode') }}
              </p>
              <SwitchRow
                v-model="form.subscriptionSitesDirect"
                title="订阅和节点站点直连"
                description="更新订阅和连节点时不走代理。"
                help="订阅地址与节点服务器的域名、IP 一律直连。"
                :disabled="locked"
              />
              <SwitchRow
                v-model="form.directBypassKernel"
                title="直连不进内核"
                description="直连的目标在入口直接放行。"
                help="直连目标在透明代理入口放行。不再经过内核。"
                :disabled="locked"
              />
            </div>
          </SettingsSection>

          <SettingsSection title="分流条目" description="按顺序匹配，第一条生效。">
            <template #actions>
              <button type="button" class="wf-btn wf-btn--primary" :disabled="locked" @click="openNew">
                <Plus :size="16" aria-hidden="true" />新增条目
              </button>
            </template>
            <GuideHint topic="ai-region"> 地区受限时，选按地区筛过的组。 </GuideHint>
            <ReorderList
              v-if="form.entries.length"
              :items="form.entries"
              :label-of="(e) => e.name"
              :disabled="locked"
              @reorder="onReorder"
            >
              <template #default="{ item, index }">
                <EntryRow
                  :entry="item"
                  :index="index"
                  :busy="patch.isBusy(item.id)"
                  :locked="locked"
                  :pending="pending.get(item.id)"
                  :change="changeOf(item)"
                  :error="entryError(index)"
                  @toggle="(v) => onToggle(item, v)"
                  @exit="(v) => onExit(item, v)"
                  @edit="openEdit(item)"
                  @remove="onRemove(item)"
                />
              </template>
            </ReorderList>
            <div v-else class="wf-card">
              <EmptyState title="还没有分流条目" description="没有条目时，全部流量走兜底出口。">
                <button type="button" class="wf-btn wf-btn--primary" :disabled="locked" @click="openNew">
                  <Plus :size="16" aria-hidden="true" />新增条目
                </button>
              </EmptyState>
            </div>
            <div class="wf-card routing__fallback-row">
              <span class="routing__fallback-label">兜底</span>
              <MemberRefPicker
                class="routing__fallback"
                :model-value="form.fallback"
                label="兜底出口"
                hide-label
                :disabled="locked"
                :error="fields.at('fallback')"
                @update:model-value="setFallback"
              />
            </div>
          </SettingsSection>
        </div>
      </template>
    </ResourceState>

    <RuleSetsSection :resource="ruleSets" :entry-name="entryName">
      <template v-if="form" #settings>
        <div v-if="form" class="wf-stack">
          <div class="wf-field">
            <label :for="sourceId" class="wf-field__label">下载地址模板</label>
            <input
              :id="sourceId"
              v-model="ruleSetSource"
              type="text"
              inputmode="url"
              class="wf-input"
              placeholder="含 {name} 的网址"
              autocomplete="off"
              spellcheck="false"
              :disabled="locked"
              :aria-invalid="sourceShown ? 'true' : undefined"
              :aria-describedby="sourceShown ? `${sourceId}-hint ${sourceId}-error` : `${sourceId}-hint`"
            />
            <p :id="`${sourceId}-hint`" class="wf-field__hint">地址里的 {name} 换成规则集名。</p>
            <p v-if="sourceShown" :id="`${sourceId}-error`" class="wf-field__error">{{ sourceShown }}</p>
          </div>
          <AutoUpdateField
            v-model="form.ruleSetUpdate"
            label="定时更新"
            :min-interval-min="RULE_SET_MIN_INTERVAL_MIN"
            :disabled="locked"
            :error="fields.at('ruleSetUpdate')"
          />
        </div>
      </template>
    </RuleSetsSection>

    <SettingsSection v-if="form" title="恢复默认">
      <div class="wf-card routing__reset">
        <p class="wf-secondary routing__reset-text">恢复后自定义条目会清除。</p>
        <button type="button" class="wf-btn wf-btn--danger" :disabled="locked || patch.busy.value" @click="onReset">
          <RotateCcw :size="16" aria-hidden="true" />{{ resetAction.busy.value ? '正在恢复…' : '恢复默认分流' }}
        </button>
      </div>
    </SettingsSection>

    <SaveBar
      v-if="form"
      :dirty="dirty"
      :saving="save.busy.value"
      :outdated="outdated"
      :can-save="!invalid && !patch.busy.value && !resetAction.busy.value"
      @save="onSave"
      @reset="draft.reset"
    />

    <EntryDialog
      v-if="dialogOpen"
      :entry="editing"
      :rule-sets="ruleSets"
      @save="onDialogSave"
      @close="dialogOpen = false"
    />
    <ConfirmDialog />
  </div>
</template>

<style scoped>
.routing__fallback-row {
  display: flex;
  align-items: center;
  gap: var(--wf-space-3);
  min-height: 44px;
  margin-top: var(--wf-space-2);
  padding: var(--wf-space-2) var(--wf-space-3);
}

.routing__fallback-label {
  flex: none;
  font-size: var(--wf-text-md);
  font-weight: var(--wf-weight-bold);
}

.routing__fallback {
  max-width: 420px;
}

.routing__reset {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--wf-space-3) var(--wf-space-4);
}

.routing__reset-text {
  flex: 1 1 280px;
  font-size: var(--wf-text-sm);
}
</style>
