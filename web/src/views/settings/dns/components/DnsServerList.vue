<!--
  DNS 服务器列表编辑:每行一个地址(代理 DNS 每行另有出口),可新增、删除、上下移动;地址按所在列表逐行做基本校验。
  代理 DNS 的出口只能是节点组、链式代理或节点(停用的链不列出),不选时经首个代理组查询。
  v-model 绑定 DNSServer[](可为 undefined,表示后端没有给出这一项)。
-->
<script setup lang="ts">
import { computed, nextTick, ref, toRaw, useId } from 'vue'
import { Plus, Trash } from '@lucide/vue'
import type { DNSServer, RefKind } from '@/api'
import { MemberRefPicker, ReorderList, useRefCatalog, type FieldErrors } from '@/views/shared'
import { MAX_SERVERS, validateDnsAddress, type DnsListKind } from './validators'

/** 每个列表在 DNS 设置请求体里的字段名(后端指出出错字段时用的 JSON 路径)。 */
const LIST_PATH: Record<DnsListKind, string> = {
  direct: 'directServers',
  proxy: 'proxyServers',
  node: 'nodeServers',
}

const props = withDefaults(
  defineProps<{
    /** 列表名称,如「代理 DNS」,用于每行控件的无障碍名称。 */
    name: string
    /** 哪个列表:地址的限制按列表区分,代理 DNS 每行带出口选择。 */
    kind: DnsListKind
    /** 至少要有几个服务器。 */
    min?: number
    /** 列表为空时的说明。 */
    emptyText: string
    /** 列表变空时写回 undefined 而不是空数组(后端原本就没给这一项时)。 */
    emptyAsUndefined?: boolean
    disabled?: boolean
    /** 保存失败时后端指出的出错字段(页面的 useFieldErrors);落在本列表里的标到对应的行。 */
    fields?: FieldErrors
  }>(),
  { min: 0, emptyAsUndefined: false, disabled: false, fields: undefined },
)
const model = defineModel<DNSServer[] | undefined>({ required: true })

/** 代理 DNS 的出口:直连的上游写进直连 DNS,不能当代理 DNS 的出口。 */
const EXIT_KINDS: readonly RefKind[] = ['group', 'chain', 'node']

const withExit = computed(() => props.kind === 'proxy')
const catalog = useRefCatalog()
/** 停用的链不能作代理 DNS 的出口,选择器里不列出。 */
const disabledChains = computed(() => (catalog.chains.data.value ?? []).filter((c) => !c.enabled).map((c) => c.id))

// 行 id = 本列表实例唯一的前缀 + 行号;同一页有三个列表,只用行号会撞号,标签会关联到别的列表的输入框。
const uid = useId()
const ids = new WeakMap<object, string>()
let seq = 0
function idOf(s: DNSServer): string {
  const raw = toRaw(s)
  let id = ids.get(raw)
  if (!id) {
    id = `${uid}-row-${++seq}`
    ids.set(raw, id)
  }
  return id
}

const list = computed(() => model.value ?? [])
const items = computed(() => list.value.map((server, index) => ({ id: idOf(server), server, index })))
const listPath = computed(() => LIST_PATH[props.kind])
const listError = computed(() =>
  list.value.length < props.min
    ? `至少要保留 ${props.min} 个${props.name} 服务器`
    : props.fields?.exact(listPath.value),
)
const full = computed(() => list.value.length >= MAX_SERVERS)
const root = ref<HTMLElement>()

function write(next: DNSServer[]) {
  model.value = next.length === 0 && props.emptyAsUndefined ? undefined : next
}

async function add() {
  write([...list.value, { address: '' }])
  await nextTick()
  const inputs = root.value?.querySelectorAll<HTMLInputElement>('input.dns-list__addr')
  inputs?.[inputs.length - 1]?.focus()
}

function remove(index: number) {
  write(list.value.filter((_, i) => i !== index))
}

function reorder(order: string[]) {
  const byId = new Map(list.value.map((s) => [idOf(s), s]))
  write(order.map((id) => byId.get(id)).filter((s): s is DNSServer => s !== undefined))
}

const rowName = (index: number) => `第 ${index + 1} 个${props.name} 服务器`
const labelOf = (item: { server: DNSServer; index: number }) => item.server.address.trim() || rowName(item.index)
/** 地址的错误:先本地校验,再看后端是否指出了这一行(地址,或这一行本身)。 */
const errorOf = (s: DNSServer, index: number) =>
  validateDnsAddress(s.address, props.kind) ??
  props.fields?.at(`${listPath.value}[${index}].address`) ??
  props.fields?.exact(`${listPath.value}[${index}]`)
const exitErrorOf = (index: number) => props.fields?.at(`${listPath.value}[${index}].exit`)
</script>

<template>
  <div ref="root" class="dns-list">
    <ReorderList
      v-if="items.length"
      :items="items"
      :label-of="labelOf"
      :draggable="false"
      :disabled="disabled"
      @reorder="reorder"
    >
      <template #default="{ item }">
        <div class="dns-list__row" :class="{ 'dns-list__row--exit': withExit }">
          <div class="wf-field dns-list__field">
            <label :for="`${idOf(item.server)}-addr`" class="wf-sr-only">{{ rowName(item.index) }}的地址</label>
            <input
              :id="`${idOf(item.server)}-addr`"
              v-model="item.server.address"
              type="text"
              class="wf-input wf-mono dns-list__addr"
              autocomplete="off"
              spellcheck="false"
              placeholder="例如 223.5.5.5 或 https://…/dns-query"
              :disabled="disabled"
              :aria-invalid="errorOf(item.server, item.index) ? 'true' : undefined"
              :aria-describedby="errorOf(item.server, item.index) ? `${idOf(item.server)}-err` : undefined"
            />
            <p v-if="errorOf(item.server, item.index)" :id="`${idOf(item.server)}-err`" class="wf-field__error">
              {{ errorOf(item.server, item.index) }}
            </p>
          </div>
          <MemberRefPicker
            v-if="withExit"
            v-model="item.server.exit"
            class="dns-list__exit"
            :label="`${rowName(item.index)}的出口`"
            hide-label
            empty-label="首个代理组"
            :kinds="EXIT_KINDS"
            :exclude-ids="disabledChains"
            :disabled="disabled"
            :error="exitErrorOf(item.index)"
          />
          <button
            type="button"
            class="wf-btn wf-btn--ghost wf-btn--icon wf-btn--sm dns-list__remove"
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
    <p v-else class="dns-list__empty wf-secondary">{{ emptyText }}</p>
    <p v-if="listError" class="wf-field__error" role="alert">{{ listError }}</p>
    <div class="dns-list__add">
      <button type="button" class="wf-btn wf-btn--sm" :disabled="disabled || full" @click="add">
        <Plus :size="14" aria-hidden="true" />
        添加{{ name }} 服务器
      </button>
      <span v-if="full" class="wf-field__hint">每个列表最多 {{ MAX_SERVERS }} 个服务器。</span>
    </div>
  </div>
</template>

<style scoped>
.dns-list {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-3);
}

.dns-list__row {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto;
  gap: var(--wf-space-2);
  align-items: start;
}

.dns-list__row--exit {
  grid-template-columns: minmax(0, 3fr) minmax(0, 2fr) auto;
}

.dns-list__field {
  min-width: 0;
}

.dns-list__exit {
  min-width: 0;
}

.dns-list__remove {
  margin-top: calc((var(--wf-control-height) - var(--wf-control-height-sm)) / 2);
  color: var(--wf-text-3);
}

.dns-list__remove:hover:not(:disabled) {
  color: var(--wf-danger);
}

.dns-list__empty {
  font-size: var(--wf-text-sm);
  padding: var(--wf-space-3);
  border: var(--wf-border-width) dashed var(--wf-border-strong);
  border-radius: var(--wf-radius-md);
}

@media (max-width: 699px) {
  .dns-list :deep(.reorder__item) {
    display: grid;
    grid-template-columns: minmax(0, 1fr) auto auto;
    align-items: center;
  }

  .dns-list :deep(.reorder__content),
  .dns-list :deep(.dns-list__row),
  .dns-list :deep(.dns-list__row--exit) {
    display: contents;
  }

  .dns-list__field {
    grid-column: 1 / -1;
    grid-row: 1;
  }

  .dns-list__exit {
    grid-column: 1;
    grid-row: 2;
    min-width: 0;
  }

  .dns-list :deep(.reorder__moves) {
    grid-column: 2;
    grid-row: 2;
  }

  .dns-list__remove {
    grid-column: 3;
    grid-row: 2;
    margin-top: 0;
  }
}

.dns-list__add {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--wf-space-2) var(--wf-space-3);
}

/* 平板与手机上出口选择器换到地址下面一行:三列并排时,平板最窄处出口只剩约 140px,名字会被截断。 */
@media (max-width: 1023px) {
  .dns-list__row--exit {
    grid-template-columns: minmax(0, 1fr) auto;
  }

  .dns-list__row--exit .dns-list__exit {
    grid-column: 1;
    grid-row: 2;
  }
}
</style>
