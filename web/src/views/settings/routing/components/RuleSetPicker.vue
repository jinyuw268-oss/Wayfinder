<!-- 规则集多选:来自规则集列表,按 GeoSite / GeoIP / 本地分组并可搜索;已选的列在上方可逐个移除,列表读不到时显示原因并自动重试。 -->
<script setup lang="ts">
import { computed, ref, useId } from 'vue'
import { Search, X } from '@lucide/vue'
import { ruleSetKindValues, type RuleSetInfo } from '@/api'
import type { Resource } from '@/composables/useResource'
import { formatBytes, ruleSetKind } from '@/styles/semantic'
import { ResourceState } from '@/views/shared'

const props = defineProps<{ resource: Resource<RuleSetInfo[]> }>()
const model = defineModel<string[]>({ required: true })

const uid = useId()
const query = ref('')

const selected = computed(() => new Set(model.value))
const list = computed(() => props.resource.data.value ?? [])
const known = computed(() => new Set(list.value.map((r) => r.name)))
const groups = computed(() => {
  const q = query.value.trim().toLowerCase()
  return ruleSetKindValues
    .map((kind) => {
      const all = list.value.filter((r) => r.kind === kind)
      return {
        kind,
        label: ruleSetKind[kind],
        total: all.length,
        items: q ? all.filter((r) => r.name.toLowerCase().includes(q)) : all,
      }
    })
    .filter((g) => g.items.length > 0)
})

/** 列表读到后仍找不到的已选名字(可能已被移除)。 */
const isMissing = (name: string) => props.resource.data.value !== undefined && !known.value.has(name)

function setChecked(name: string, on: boolean) {
  if (on && !selected.value.has(name)) model.value = [...model.value, name]
  else if (!on) model.value = model.value.filter((n) => n !== name)
}
</script>

<template>
  <fieldset class="rs-picker">
    <legend class="wf-field__label rs-picker__legend">规则集</legend>
    <div class="rs-picker__chosen">
      <span v-if="!model.length" class="wf-muted rs-picker__nothing">未选择规则集</span>
      <span
        v-for="name in model"
        :key="name"
        class="rs-picker__chip"
        :class="{ 'rs-picker__chip--missing': isMissing(name) }"
        :title="isMissing(name) ? '规则集列表里没有这个规则集' : undefined"
      >
        <span class="wf-mono">{{ name }}</span>
        <span v-if="isMissing(name)">（列表中没有）</span>
        <button
          type="button"
          class="rs-picker__remove"
          :aria-label="`移除规则集 ${name}`"
          @click="setChecked(name, false)"
        >
          <X :size="12" aria-hidden="true" />
        </button>
      </span>
    </div>
    <ResourceState
      :resource="resource"
      empty
      empty-title="还没有规则集"
      empty-description="可先更新规则集。或只填其他条件。"
      loading-label="正在读取规则集…"
    >
      <template #default>
        <div class="rs-picker__box">
          <div class="rs-picker__search">
            <Search :size="16" aria-hidden="true" class="wf-muted" />
            <input
              v-model="query"
              type="search"
              class="rs-picker__input"
              placeholder="搜索规则集名称"
              aria-label="搜索规则集"
              autocomplete="off"
              spellcheck="false"
            />
          </div>
          <div class="rs-picker__list">
            <div v-for="g in groups" :key="g.kind" role="group" :aria-labelledby="`${uid}-${g.kind}`">
              <p :id="`${uid}-${g.kind}`" class="rs-picker__group">
                {{ g.label }}<span class="wf-muted"> · 共 {{ g.total }} 个</span>
              </p>
              <label v-for="r in g.items" :key="r.name" class="rs-picker__option">
                <input
                  type="checkbox"
                  class="rs-picker__check"
                  :checked="selected.has(r.name)"
                  @change="setChecked(r.name, ($event.target as HTMLInputElement).checked)"
                />
                <span class="wf-mono rs-picker__name">{{ r.name }}</span>
                <span class="wf-muted rs-picker__size">
                  {{ r.updatedAt || r.sizeBytes > 0 ? formatBytes(r.sizeBytes) : '尚未下载' }}
                </span>
              </label>
            </div>
            <p v-if="!groups.length" class="wf-muted rs-picker__empty" role="status">没有名称匹配的规则集。</p>
          </div>
        </div>
      </template>
    </ResourceState>
  </fieldset>
</template>

<style scoped>
.rs-picker {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-2);
  min-width: 0;
  margin: 0;
  padding: 0;
  border: none;
}

.rs-picker__legend {
  padding: 0;
  margin-bottom: var(--wf-space-1);
}

.rs-picker__chosen {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--wf-space-1) var(--wf-space-2);
  min-height: var(--wf-control-height-sm);
}

.rs-picker__nothing {
  font-size: var(--wf-text-sm);
}

.rs-picker__chip {
  display: inline-flex;
  align-items: center;
  gap: var(--wf-space-1);
  max-width: 100%;
  padding: 0 var(--wf-space-1) 0 var(--wf-space-2);
  border-radius: var(--wf-radius-pill);
  background: var(--wf-accent-soft);
  color: var(--wf-accent-text);
  font-size: var(--wf-text-xs);
  line-height: var(--wf-leading);
  word-break: break-all;
}

.rs-picker__chip--missing {
  background: var(--wf-warn-soft);
  color: var(--wf-warn);
}

.rs-picker__remove {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex: none;
  padding: var(--wf-space-1);
  border: none;
  border-radius: var(--wf-radius-pill);
  background: transparent;
  color: inherit;
  cursor: pointer;
}

@media (max-width: 639px) {
  .rs-picker__remove {
    min-width: var(--wf-touch-min);
  }
}

.rs-picker__remove:hover {
  background: var(--wf-surface-hover);
}

.rs-picker__box {
  border: var(--wf-border-width) solid var(--wf-border-strong);
  border-radius: var(--wf-radius-md);
  overflow: hidden;
}

.rs-picker__search {
  display: flex;
  align-items: center;
  gap: var(--wf-space-2);
  padding: var(--wf-space-1) var(--wf-space-3);
  border-bottom: var(--wf-border-width) solid var(--wf-border);
}

.rs-picker__input {
  flex: 1;
  min-width: 0;
  height: var(--wf-control-height-sm);
  border: none;
  background: transparent;
  color: var(--wf-text);
  font: inherit;
}

.rs-picker__input:focus-visible {
  box-shadow: none;
}

.rs-picker__search:focus-within {
  box-shadow: inset 0 0 0 var(--wf-border-width) var(--wf-accent);
}

.rs-picker__list {
  max-height: calc(var(--wf-control-height) * 7);
  overflow-y: auto;
  padding: var(--wf-space-1) 0;
}

.rs-picker__group {
  padding: var(--wf-space-2) var(--wf-space-3) var(--wf-space-1);
  font-size: var(--wf-text-xs);
  font-weight: var(--wf-weight-medium);
  color: var(--wf-text-3);
}

.rs-picker__option {
  display: flex;
  align-items: center;
  gap: var(--wf-space-2);
  min-height: var(--wf-control-height-sm);
  padding: 0 var(--wf-space-3);
  cursor: pointer;
}

.rs-picker__option:hover {
  background: var(--wf-surface-hover);
}

.rs-picker__check {
  flex: none;
  margin: 0;
  accent-color: var(--wf-accent);
}

.rs-picker__name {
  min-width: 0;
  word-break: break-all;
}

.rs-picker__size {
  flex: none;
  margin-left: auto;
  font-size: var(--wf-text-xs);
}

.rs-picker__empty {
  padding: var(--wf-space-2) var(--wf-space-3);
  font-size: var(--wf-text-sm);
}
</style>
