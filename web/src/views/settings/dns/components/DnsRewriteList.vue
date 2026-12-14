<!--
  DNS 改写列表:每行一条(启用开关、域名、匹配方式、地址),可新增、删除、上下移动(按顺序取第一条命中的启用条目)。
  地址写在一个输入框里,逗号或空格分隔;字段按后端保存时的同一套规则先在本地校验,保存失败时后端指出的字段
  (如 rewrites[1].addresses)标到对应的行。v-model 绑定 DNSRewrite[];列表变空时写回 undefined(与后端不返回这一项一致)。
-->
<script setup lang="ts">
import { computed, nextTick, ref, toRaw, useId } from 'vue'
import { Plus, Trash } from '@lucide/vue'
import type { DNSRewrite, DNSRewriteMatch } from '@/api'
import { ReorderList, type FieldErrors } from '@/views/shared'
import { MAX_REWRITES, rewriteErrors, splitAddresses } from './validators'

const props = withDefaults(
  defineProps<{
    disabled?: boolean
    /** 保存失败时后端指出的出错字段(页面的 useFieldErrors);落在本列表里的标到对应的行。 */
    fields?: FieldErrors
  }>(),
  { disabled: false, fields: undefined },
)
const model = defineModel<DNSRewrite[] | undefined>({ required: true })

const MATCHES: readonly { value: DNSRewriteMatch; label: string }[] = [
  { value: 'exact', label: '只匹配这个域名' },
  { value: 'suffix', label: '连同子域名' },
]

// 行 id = 本列表实例唯一的前缀 + 行号,标签与输入框据此关联;按对象记,上下移动后不变。
const uid = useId()
const ids = new WeakMap<object, string>()
let seq = 0
function idOf(r: DNSRewrite): string {
  const raw = toRaw(r)
  let id = ids.get(raw)
  if (!id) {
    id = `${uid}-rw-${++seq}`
    ids.set(raw, id)
  }
  return id
}

// 地址输入框按输入时的原样显示(逗号、空格照留,输入到一半的分隔符不会被吃掉),拆出的地址写回 addresses。
const texts = new WeakMap<object, string>()
const textOf = (r: DNSRewrite) => texts.get(toRaw(r)) ?? r.addresses.join(', ')
function onAddresses(r: DNSRewrite, ev: Event) {
  const v = (ev.target as HTMLInputElement).value
  texts.set(toRaw(r), v)
  r.addresses = splitAddresses(v)
}

const list = computed(() => model.value ?? [])
const items = computed(() => list.value.map((rewrite, index) => ({ id: idOf(rewrite), rewrite, index })))
const local = computed(() => rewriteErrors(list.value))
const full = computed(() => list.value.length >= MAX_REWRITES)
const root = ref<HTMLElement>()

function write(next: DNSRewrite[]) {
  model.value = next.length === 0 ? undefined : next
}

async function add() {
  write([...list.value, { domain: '', match: 'exact', addresses: [], enabled: true }])
  await nextTick()
  const inputs = root.value?.querySelectorAll<HTMLInputElement>('input.rw-list__domain')
  inputs?.[inputs.length - 1]?.focus()
}

function remove(index: number) {
  write(list.value.filter((_, i) => i !== index))
}

function reorder(order: string[]) {
  const byId = new Map(list.value.map((r) => [idOf(r), r]))
  write(order.map((id) => byId.get(id)).filter((r): r is DNSRewrite => r !== undefined))
}

const rowName = (index: number) => `第 ${index + 1} 条改写`
const labelOf = (item: { rewrite: DNSRewrite; index: number }) => item.rewrite.domain.trim() || rowName(item.index)
const path = (index: number, field?: string) => `rewrites[${index}]${field ? `.${field}` : ''}`
/** 各字段的错误:先本地校验,再看后端是否指出了这一行的这个字段(域名一项也收这一行本身的错误)。 */
const domainError = (index: number) =>
  local.value[index]?.domain ?? props.fields?.at(path(index, 'domain')) ?? props.fields?.exact(path(index))
const matchError = (index: number) => props.fields?.at(path(index, 'match'))
const addressError = (index: number) => local.value[index]?.addresses ?? props.fields?.at(path(index, 'addresses'))
const listError = computed(() => props.fields?.exact('rewrites'))
</script>

<template>
  <div ref="root" class="rw-list">
    <ReorderList
      v-if="items.length"
      :items="items"
      :label-of="labelOf"
      :draggable="false"
      :disabled="disabled"
      @reorder="reorder"
    >
      <template #default="{ item }">
        <div class="rw-list__row" :class="{ 'rw-list__row--off': !item.rewrite.enabled }">
          <label class="rw-list__switch">
            <span class="wf-sr-only">启用{{ rowName(item.index) }}</span>
            <input
              v-model="item.rewrite.enabled"
              type="checkbox"
              class="wf-switch"
              role="switch"
              :disabled="disabled"
              :title="item.rewrite.enabled ? '已启用' : '已停用'"
            />
          </label>
          <div class="wf-field rw-list__field rw-list__cell--domain">
            <label :for="`${idOf(item.rewrite)}-domain`" class="wf-sr-only">{{ rowName(item.index) }}的域名</label>
            <input
              :id="`${idOf(item.rewrite)}-domain`"
              v-model="item.rewrite.domain"
              type="text"
              class="wf-input wf-mono rw-list__domain"
              autocomplete="off"
              spellcheck="false"
              placeholder="域名，如 nas.example.lan"
              :disabled="disabled"
              :aria-invalid="domainError(item.index) ? 'true' : undefined"
              :aria-describedby="domainError(item.index) ? `${idOf(item.rewrite)}-domain-err` : undefined"
            />
            <p v-if="domainError(item.index)" :id="`${idOf(item.rewrite)}-domain-err`" class="wf-field__error">
              {{ domainError(item.index) }}
            </p>
          </div>
          <div class="wf-field rw-list__field rw-list__cell--match">
            <label :for="`${idOf(item.rewrite)}-match`" class="wf-sr-only">{{ rowName(item.index) }}的匹配方式</label>
            <select
              :id="`${idOf(item.rewrite)}-match`"
              v-model="item.rewrite.match"
              class="wf-select"
              :disabled="disabled"
              :aria-invalid="matchError(item.index) ? 'true' : undefined"
              :aria-describedby="matchError(item.index) ? `${idOf(item.rewrite)}-match-err` : undefined"
            >
              <option v-for="m in MATCHES" :key="m.value" :value="m.value">{{ m.label }}</option>
            </select>
            <p v-if="matchError(item.index)" :id="`${idOf(item.rewrite)}-match-err`" class="wf-field__error">
              {{ matchError(item.index) }}
            </p>
          </div>
          <div class="wf-field rw-list__field rw-list__cell--addr">
            <label :for="`${idOf(item.rewrite)}-addr`" class="wf-sr-only">{{ rowName(item.index) }}回答的地址</label>
            <input
              :id="`${idOf(item.rewrite)}-addr`"
              :value="textOf(item.rewrite)"
              type="text"
              class="wf-input wf-mono rw-list__addr"
              autocomplete="off"
              spellcheck="false"
              placeholder="地址，如 192.0.2.10, fd00::10"
              :disabled="disabled"
              :aria-invalid="addressError(item.index) ? 'true' : undefined"
              :aria-describedby="addressError(item.index) ? `${idOf(item.rewrite)}-addr-err` : undefined"
              @input="onAddresses(item.rewrite, $event)"
            />
            <p v-if="addressError(item.index)" :id="`${idOf(item.rewrite)}-addr-err`" class="wf-field__error">
              {{ addressError(item.index) }}
            </p>
          </div>
          <button
            type="button"
            class="wf-btn wf-btn--ghost wf-btn--icon wf-btn--sm rw-list__remove"
            :disabled="disabled"
            :aria-label="`删除${rowName(item.index)}`"
            :title="`删除${rowName(item.index)}`"
            @click="remove(item.index)"
          >
            <Trash :size="16" aria-hidden="true" />
          </button>
        </div>
      </template>
    </ReorderList>
    <p v-else class="rw-list__empty wf-secondary">还没有 DNS 改写。</p>
    <p v-if="listError" class="wf-field__error" role="alert">{{ listError }}</p>
    <div class="rw-list__add">
      <button type="button" class="wf-btn wf-btn--sm" :disabled="disabled || full" @click="add">
        <Plus :size="14" aria-hidden="true" />
        添加改写
      </button>
      <span v-if="full" class="wf-field__hint">最多 {{ MAX_REWRITES }} 条改写。</span>
    </div>
  </div>
</template>

<style scoped>
.rw-list {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-3);
}

.rw-list__row {
  display: grid;
  grid-template-columns: auto minmax(0, 3fr) minmax(0, 2fr) minmax(0, 3fr) auto;
  gap: var(--wf-space-2);
  align-items: start;
}

.rw-list__row--off .rw-list__field {
  opacity: 0.6;
}

.rw-list__switch {
  display: inline-flex;
  align-items: center;
  min-height: var(--wf-control-height);
}

.rw-list__field {
  min-width: 0;
}

.rw-list__remove {
  margin-top: calc((var(--wf-control-height) - var(--wf-control-height-sm)) / 2);
  color: var(--wf-text-3);
}

.rw-list__remove:hover:not(:disabled) {
  color: var(--wf-danger);
}

.rw-list__empty {
  font-size: var(--wf-text-sm);
  padding: var(--wf-space-3);
  border: var(--wf-border-width) dashed var(--wf-border-strong);
  border-radius: var(--wf-radius-md);
}

.rw-list__add {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--wf-space-2) var(--wf-space-3);
}

/* 平板与手机上域名占一整行,匹配方式与地址排在下一行:五列并排时平板最窄处每个输入框只剩一百来像素。 */
@media (max-width: 1023px) {
  .rw-list__row {
    grid-template-columns: auto minmax(0, 1fr) minmax(0, 2fr) auto;
  }

  .rw-list__cell--domain {
    grid-column: 2 / 4;
    grid-row: 1;
  }

  .rw-list__remove {
    grid-column: 4;
    grid-row: 1;
  }

  .rw-list__cell--match {
    grid-column: 2;
    grid-row: 2;
  }

  .rw-list__cell--addr {
    grid-column: 3;
    grid-row: 2;
  }
}
</style>
