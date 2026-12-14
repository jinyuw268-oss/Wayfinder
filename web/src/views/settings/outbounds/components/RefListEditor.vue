<!--
  引用列表编辑:用 MemberRefPicker 添加(不列出自己与已在列表里的对象),可移除、上下移或拖动调整顺序。
  v-model 绑定 MemberRef[];顺序就是成员顺序。
-->
<script setup lang="ts">
import { computed, ref, useId, watch } from 'vue'
import { X } from '@lucide/vue'
import { refKindValues, type MemberRef, type RefKind } from '@/api'
import { MemberRefLabel, MemberRefPicker, ReorderList, refKey, useRefCatalog } from '@/views/shared'

const props = withDefaults(
  defineProps<{
    label: string
    /** 正在编辑的对象自己的 id,不能引用自己。 */
    selfId?: string
    error?: string
    /** 列表为空时的说明。 */
    emptyText?: string
    kinds?: readonly RefKind[]
  }>(),
  { selfId: undefined, error: undefined, emptyText: '还没有成员', kinds: () => refKindValues },
)
const refs = defineModel<MemberRef[]>({ required: true })

const catalog = useRefCatalog()
const uid = useId()

const items = computed(() => refs.value.map((r) => ({ id: refKey(r), ref: r })))
const excludeIds = computed(() => [
  ...(props.selfId ? [props.selfId] : []),
  ...refs.value.flatMap((r) => (r.id ? [r.id] : [])),
])
// 直连、拒绝没有 id,已在列表里时从可选种类里去掉。
const pickKinds = computed(() =>
  props.kinds.filter((k) => !((k === 'direct' || k === 'reject') && refs.value.some((r) => r.kind === k))),
)

const pick = ref<MemberRef>()
watch(pick, (r) => {
  if (!r) return
  if (!refs.value.some((x) => refKey(x) === refKey(r))) refs.value = [...refs.value, r]
  pick.value = undefined
})

function onReorder(ids: string[]) {
  const byKey = new Map(items.value.map((it) => [it.id, it.ref]))
  refs.value = ids.flatMap((id) => {
    const r = byKey.get(id)
    return r ? [r] : []
  })
}

function remove(index: number) {
  refs.value = refs.value.filter((_, i) => i !== index)
}
</script>

<template>
  <div class="ref-list" role="group" :aria-labelledby="`${uid}-label`">
    <div class="ref-list__head">
      <span :id="`${uid}-label`" class="wf-field__label">{{ label }}</span>
      <span class="wf-muted ref-list__count">{{ refs.length }} 个</span>
    </div>
    <ReorderList v-if="refs.length" :items="items" :label-of="(it) => catalog.nameOf(it.ref)" @reorder="onReorder">
      <template #default="{ item, index }">
        <div class="ref-list__item">
          <span class="ref-list__index wf-num wf-muted">{{ index + 1 }}</span>
          <MemberRefLabel :value="item.ref" />
          <button
            type="button"
            class="wf-btn wf-btn--ghost wf-btn--icon wf-btn--sm ref-list__remove"
            :aria-label="`移除「${catalog.nameOf(item.ref)}」`"
            @click="remove(index)"
          >
            <X :size="16" aria-hidden="true" />
          </button>
        </div>
      </template>
    </ReorderList>
    <p v-else class="ref-list__empty wf-muted">{{ emptyText }}</p>
    <MemberRefPicker
      v-model="pick"
      label="添加"
      :kinds="pickKinds"
      :exclude-ids="excludeIds"
      hint="加到列表末尾。已有的不重复。"
      :error="error"
    />
  </div>
</template>

<style scoped>
.ref-list {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-2);
  min-width: 0;
}

.ref-list__head {
  display: flex;
  align-items: baseline;
  gap: var(--wf-space-2);
}

.ref-list__count {
  font-size: var(--wf-text-xs);
}

.ref-list__item {
  display: flex;
  align-items: center;
  gap: var(--wf-space-2);
  min-width: 0;
}

.ref-list__index {
  flex: none;
  min-width: 2ch;
  font-size: var(--wf-text-xs);
  text-align: right;
}

.ref-list__item :deep(.ref-label) {
  flex: 1;
}

.ref-list__remove {
  flex: none;
  margin-left: auto;
}

.ref-list__empty {
  padding: var(--wf-space-2) var(--wf-space-3);
  border: var(--wf-border-width) dashed var(--wf-border-strong);
  border-radius: var(--wf-radius-md);
  font-size: var(--wf-text-sm);
}
</style>
