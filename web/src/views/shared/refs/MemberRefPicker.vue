<!--
  引用选择器:v-model 一个 MemberRef / ExitRef(节点 / 节点组 / 链式代理 / 直连 / 拒绝),带搜索,可全程键盘操作。
  用法:<MemberRefPicker v-model="form.exit" label="出口" :kinds="['direct', 'group', 'node']" :exclude-ids="[form.id]" :error="errors.exit" />
-->
<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, useId, watch, type CSSProperties } from 'vue'
import { Check, ChevronDown, Search } from '@lucide/vue'
import { refKindValues, type MemberRef, type RefKind } from '@/api'
import { refKey, useRefCatalog } from './catalog'
import MemberRefLabel from './MemberRefLabel.vue'

const props = withDefaults(
  defineProps<{
    /** 字段名称(可见标签,也是无障碍名称)。 */
    label: string
    /** 允许选的种类,缺省全部。 */
    kinds?: readonly RefKind[]
    /** 不列出的 id,如编辑中的组自己。 */
    excludeIds?: readonly string[]
    /** 允许不选:给出「不选」这一项的文字(如「按分流规则」),选它时值为 undefined。 */
    emptyLabel?: string
    hint?: string
    /** 校验错误,显示在字段下方。 */
    error?: string
    disabled?: boolean
    /** 只把标签留给读屏软件(表格行内等空间紧的地方)。 */
    hideLabel?: boolean
  }>(),
  {
    kinds: () => refKindValues,
    excludeIds: () => [],
    emptyLabel: undefined,
    hint: undefined,
    error: undefined,
  },
)
const model = defineModel<MemberRef | undefined>()

interface Item {
  key: string
  ref: MemberRef | undefined
  name: string
  detail?: string
}

interface ItemGroup {
  id: string
  label: string
  header: boolean
  items: Item[]
}

const catalog = useRefCatalog()
const uid = useId()
const labelId = `${uid}-label`
const triggerId = `${uid}-trigger`
const listId = `${uid}-list`
const hintId = `${uid}-hint`
const errorId = `${uid}-error`

const root = ref<HTMLElement>()
const panel = ref<HTMLElement>()
const trigger = ref<HTMLButtonElement>()
const search = ref<HTMLInputElement>()
const open = ref(false)
const up = ref(false)
const query = ref('')
const active = ref(-1)
const panelStyle = ref<CSSProperties>({})

const describedBy = computed(
  () => [props.hint ? hintId : '', props.error ? errorId : ''].filter(Boolean).join(' ') || undefined,
)
const selectedKey = computed(() => refKey(model.value))

const groups = computed<ItemGroup[]>(() => {
  const q = query.value.trim().toLowerCase()
  const hit = (it: Item) => !q || it.name.toLowerCase().includes(q) || (it.detail ?? '').toLowerCase().includes(q)
  const out: ItemGroup[] = []
  if (props.emptyLabel !== undefined) {
    out.push({
      id: 'empty',
      label: props.emptyLabel,
      header: false,
      items: [{ key: '', ref: undefined, name: props.emptyLabel }],
    })
  }
  const builtin: Item[] = []
  for (const g of catalog.options({ kinds: props.kinds, excludeIds: props.excludeIds })) {
    const items = g.options.map((o) => ({ key: o.key, ref: o.ref, name: o.name, detail: o.detail }))
    if (g.kind === 'direct' || g.kind === 'reject') builtin.push(...items)
    else out.push({ id: g.kind, label: g.label, header: true, items })
  }
  if (builtin.length)
    out.splice(props.emptyLabel !== undefined ? 1 : 0, 0, {
      id: 'builtin',
      label: '直连与拒绝',
      header: false,
      items: builtin,
    })
  return out.map((g) => ({ ...g, items: g.items.filter(hit) })).filter((g) => g.items.length > 0)
})

const flat = computed(() => groups.value.flatMap((g) => g.items))
const indexOf = computed(() => new Map(flat.value.map((it, i) => [it.key, i])))
const optionId = (key: string) => `${uid}-opt-${indexOf.value.get(key) ?? 0}`
const activeId = computed(() => {
  const it = flat.value[active.value]
  return it ? optionId(it.key) : undefined
})

function place() {
  const el = trigger.value
  if (!el) return
  const r = el.getBoundingClientRect()
  const vw = window.innerWidth
  const vh = window.innerHeight
  const width = Math.min(Math.max(r.width, 280), vw - 16)
  const left = Math.max(8, Math.min(r.left, vw - width - 8))
  const below = vh - r.bottom
  const above = r.top
  up.value = below < 260 && above > below
  const avail = Math.max(160, (up.value ? above : below) - 16)
  panelStyle.value = {
    left: `${left}px`,
    width: `${width}px`,
    maxHeight: `${Math.min(400, avail)}px`,
    ...(up.value ? { bottom: `${vh - r.top}px` } : { top: `${r.bottom}px` }),
  }
}

function onOutside(ev: Event) {
  if (root.value && ev.target instanceof Node && !root.value.contains(ev.target)) close(false)
}

// 面板里列表自己的滚动不影响面板位置,不用重新定位。
function onScroll(ev: Event) {
  if (panel.value && ev.target instanceof Node && panel.value.contains(ev.target)) return
  place()
}

function listen(on: boolean) {
  const fn = on ? window.addEventListener : window.removeEventListener
  fn('resize', place)
  fn('scroll', onScroll, true)
  const doc = on ? document.addEventListener : document.removeEventListener
  doc.call(document, 'pointerdown', onOutside, true)
}

function show() {
  if (open.value || props.disabled) return
  query.value = ''
  open.value = true
  place()
  listen(true)
  // 等清空搜索词引起的重置(watch(query))过后,再把高亮放到当前选中项上。
  void nextTick(() => {
    active.value = Math.max(0, indexOf.value.get(selectedKey.value) ?? 0)
    search.value?.focus()
    scrollToActive()
  })
}

function close(focusTrigger: boolean) {
  if (!open.value) return
  open.value = false
  listen(false)
  if (focusTrigger) trigger.value?.focus()
}

function toggle() {
  if (open.value) close(true)
  else show()
}

function choose(it: Item | undefined) {
  if (!it) return
  model.value = it.ref ? { ...it.ref } : undefined
  close(true)
}

function scrollToActive() {
  const id = activeId.value
  if (id) document.getElementById(id)?.scrollIntoView({ block: 'nearest' })
}

function move(to: number) {
  const n = flat.value.length
  if (!n) return
  active.value = Math.min(n - 1, Math.max(0, to))
  void nextTick(scrollToActive)
}

function onTriggerKeydown(ev: KeyboardEvent) {
  if (ev.key === 'ArrowDown' || ev.key === 'ArrowUp') {
    ev.preventDefault()
    show()
  }
}

function onSearchKeydown(ev: KeyboardEvent) {
  const n = flat.value.length
  switch (ev.key) {
    case 'ArrowDown':
      ev.preventDefault()
      move(active.value + 1 >= n ? 0 : active.value + 1)
      break
    case 'ArrowUp':
      ev.preventDefault()
      move(active.value <= 0 ? n - 1 : active.value - 1)
      break
    case 'PageDown':
      ev.preventDefault()
      move(active.value + 10)
      break
    case 'PageUp':
      ev.preventDefault()
      move(active.value - 10)
      break
    case 'Enter':
      ev.preventDefault()
      choose(flat.value[active.value])
      break
    case 'Escape':
      ev.preventDefault()
      ev.stopPropagation()
      close(true)
      break
    case 'Tab':
      close(false)
      break
  }
}

function onPanelMousedown(ev: MouseEvent) {
  if (ev.target instanceof Element && !ev.target.closest('input, button')) ev.preventDefault()
}

function onFocusOut(ev: FocusEvent) {
  const next = ev.relatedTarget
  if (open.value && next instanceof Node && root.value && !root.value.contains(next)) close(false)
}

watch(query, () => {
  active.value = flat.value.length ? 0 : -1
})
watch(
  () => props.disabled,
  (d) => d && close(false),
)
onBeforeUnmount(() => {
  if (open.value) listen(false)
})
</script>

<template>
  <div ref="root" class="wf-field ref-picker" @focusout="onFocusOut">
    <span :id="labelId" class="wf-field__label" :class="{ 'wf-sr-only': hideLabel }">{{ label }}</span>
    <button
      :id="triggerId"
      ref="trigger"
      type="button"
      class="wf-input ref-picker__trigger"
      aria-haspopup="listbox"
      :aria-expanded="open ? 'true' : 'false'"
      :aria-controls="open ? listId : undefined"
      :aria-labelledby="`${labelId} ${triggerId}`"
      :aria-describedby="describedBy"
      :aria-invalid="error ? 'true' : undefined"
      :disabled="disabled"
      @click="toggle"
      @keydown="onTriggerKeydown"
    >
      <MemberRefLabel :value="model" :empty-text="emptyLabel ?? '未选择'" />
      <ChevronDown :size="16" aria-hidden="true" class="ref-picker__chevron" />
    </button>
    <p v-if="hint" :id="hintId" class="wf-field__hint">{{ hint }}</p>
    <p v-if="error" :id="errorId" class="wf-field__error">{{ error }}</p>
    <div
      v-if="open"
      ref="panel"
      class="ref-picker__panel"
      :class="up ? 'ref-picker__panel--up' : 'ref-picker__panel--down'"
      :style="panelStyle"
      @mousedown="onPanelMousedown"
    >
      <div class="ref-picker__search">
        <Search :size="16" aria-hidden="true" class="wf-muted" />
        <input
          ref="search"
          v-model="query"
          type="text"
          role="combobox"
          class="ref-picker__input"
          aria-autocomplete="list"
          aria-expanded="true"
          :aria-controls="listId"
          :aria-activedescendant="activeId"
          :aria-label="`搜索${label}`"
          autocomplete="off"
          spellcheck="false"
          @keydown="onSearchKeydown"
        />
      </div>
      <div v-for="e in catalog.errors.value" :key="e.kind" class="ref-picker__notice" role="alert">
        <span class="ref-picker__notice-text">{{ e.label }}读取失败：{{ e.error.message }}</span>
        <button type="button" class="wf-btn wf-btn--sm" @click="catalog.reload()">重试</button>
      </div>
      <div :id="listId" role="listbox" :aria-labelledby="labelId" class="ref-picker__list">
        <div
          v-for="g in groups"
          :key="g.id"
          role="group"
          :aria-labelledby="g.header ? `${uid}-group-${g.id}` : undefined"
          :aria-label="g.header ? undefined : g.label"
        >
          <div v-if="g.header" :id="`${uid}-group-${g.id}`" role="presentation" class="ref-picker__group">
            {{ g.label }}
          </div>
          <div
            v-for="it in g.items"
            :id="optionId(it.key)"
            :key="it.key"
            role="option"
            class="ref-picker__option"
            :class="{ 'ref-picker__option--active': flat[active]?.key === it.key }"
            :aria-selected="it.key === selectedKey ? 'true' : 'false'"
            @click="choose(it)"
            @mousemove="active = indexOf.get(it.key) ?? active"
          >
            <span class="ref-picker__name wf-truncate">{{ it.name }}</span>
            <span v-if="it.detail" class="ref-picker__detail wf-muted wf-truncate">{{ it.detail }}</span>
            <Check v-if="it.key === selectedKey" :size="14" aria-hidden="true" class="ref-picker__check" />
          </div>
        </div>
      </div>
      <p v-if="!flat.length" class="ref-picker__none wf-muted" role="status">
        {{ catalog.loading.value ? '正在读取…' : query.trim() ? '没有匹配的对象' : '没有可选的对象' }}
      </p>
    </div>
  </div>
</template>

<style scoped>
.ref-picker {
  position: relative;
  min-width: 0;
}

.ref-picker__trigger {
  display: flex;
  align-items: center;
  gap: var(--wf-space-2);
  text-align: left;
  cursor: pointer;
}

.ref-picker__trigger:disabled {
  opacity: 0.55;
  cursor: not-allowed;
}

.ref-picker__trigger :deep(.ref-label) {
  flex: 1;
}

.ref-picker__chevron {
  flex: none;
  margin-left: auto;
  color: var(--wf-text-3);
}

.ref-picker__panel {
  position: fixed;
  z-index: var(--wf-z-dropdown);
  display: flex;
  flex-direction: column;
  background: var(--wf-surface);
  border: var(--wf-border-width) solid var(--wf-border);
  border-radius: var(--wf-radius-md);
  box-shadow: var(--wf-shadow-md);
  overflow: hidden;
}

.ref-picker__panel--down {
  margin-top: var(--wf-space-1);
}

.ref-picker__panel--up {
  margin-bottom: var(--wf-space-1);
}

.ref-picker__search {
  display: flex;
  align-items: center;
  gap: var(--wf-space-2);
  padding: var(--wf-space-2) var(--wf-space-3);
  border-bottom: var(--wf-border-width) solid var(--wf-border);
}

/* 搜索框本身不画焦点环(面板打开期间它一直有焦点),用分隔线变色表示焦点所在。 */
.ref-picker__search:focus-within {
  border-bottom-color: var(--wf-accent);
}

.ref-picker__input {
  flex: 1;
  min-width: 0;
  height: var(--wf-control-height-sm);
  border: none;
  background: transparent;
  color: var(--wf-text);
  font: inherit;
}

.ref-picker__input:focus-visible {
  box-shadow: none;
}

.ref-picker__notice {
  display: flex;
  align-items: center;
  gap: var(--wf-space-2);
  padding: var(--wf-space-2) var(--wf-space-3);
  background: var(--wf-danger-soft);
  font-size: var(--wf-text-sm);
}

.ref-picker__notice-text {
  flex: 1;
  min-width: 0;
  word-break: break-word;
}

.ref-picker__list {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  padding: var(--wf-space-1) 0;
}

.ref-picker__group {
  padding: var(--wf-space-2) var(--wf-space-3) var(--wf-space-1);
  font-size: var(--wf-text-xs);
  font-weight: var(--wf-weight-medium);
  color: var(--wf-text-3);
}

.ref-picker__option {
  display: flex;
  align-items: center;
  gap: var(--wf-space-2);
  min-height: var(--wf-control-height);
  padding: 0 var(--wf-space-3);
  cursor: pointer;
}

/* 键盘高亮项:底色之外再加一圈强调色描边,亮色主题下也看得清。 */
.ref-picker__option--active {
  background: var(--wf-surface-hover);
  outline: var(--wf-border-width) solid var(--wf-accent);
  outline-offset: calc(-1 * var(--wf-border-width));
}

.ref-picker__option[aria-selected='true'] {
  color: var(--wf-accent-text);
  font-weight: var(--wf-weight-medium);
}

.ref-picker__name {
  min-width: 0;
}

.ref-picker__detail {
  flex: none;
  max-width: 40%;
  margin-left: auto;
  font-size: var(--wf-text-xs);
}

.ref-picker__check {
  flex: none;
}

.ref-picker__none {
  padding: var(--wf-space-3);
  font-size: var(--wf-text-sm);
}
</style>
