<!--
  全部节点:按来源订阅分组的表格(名称、协议、UDP、测速结果、单独测速);可按名称或协议搜索,每个订阅可收起。
  订阅名经公共订阅名目录读取;读取中、读取失败或订阅已删除时如实说明(原因放 title)并附订阅 id,不编名字。
-->
<script setup lang="ts">
import { computed, ref, useId } from 'vue'
import { ChevronDown, ChevronRight, LoaderCircle, Search, Zap } from '@lucide/vue'
import type { ProxyNode } from '@/api'
import { nodeProtocol, rateDisplay } from '@/styles/semantic'
import EmptyState from '@/components/EmptyState.vue'
import { ProbeTag, useSubscriptionCatalog, type ResolvedSubscription } from '@/views/shared'
import { collapsedSubscriptions } from '../layoutState'

const props = defineProps<{
  nodes: ProxyNode[]
  /** 某个测速请求(scope:target)是否进行中。 */
  probeBusy: (key: string) => boolean
}>()

const emit = defineEmits<{ probe: [node: ProxyNode] }>()

const baseId = useId()
const subs = useSubscriptionCatalog()
const query = ref('')
const terms = computed(() => query.value.trim().toLowerCase().split(/\s+/).filter(Boolean))
const filtered = computed(() => {
  if (!terms.value.length) return props.nodes
  return props.nodes.filter((n) => {
    const text = `${n.name} ${n.type}`.toLowerCase()
    return terms.value.every((t) => text.includes(t))
  })
})

interface Section {
  id: string
  /** 订阅名;读取中、失败或找不到时是说明文字。 */
  sub: ResolvedSubscription
  nodes: ProxyNode[]
  total: number
}

const totals = computed(() => {
  const m = new Map<string, number>()
  for (const n of props.nodes) m.set(n.subscriptionId, (m.get(n.subscriptionId) ?? 0) + 1)
  return m
})

const sections = computed<Section[]>(() => {
  const m = new Map<string, ProxyNode[]>()
  for (const n of filtered.value) {
    const list = m.get(n.subscriptionId)
    if (list) list.push(n)
    else m.set(n.subscriptionId, [n])
  }
  return [...m].map(([id, nodes]) => ({
    id,
    sub: subs.resolve(id),
    nodes,
    total: totals.value.get(id) ?? nodes.length,
  }))
})

function nameClass(sub: ResolvedSubscription) {
  return {
    'wf-muted': sub.state === 'loading' || sub.state === 'empty',
    'nodes__sub-name--bad': sub.state === 'error' || sub.state === 'missing',
  }
}

/** 搜索时全部展开,免得结果藏在收起的订阅里。 */
const isCollapsed = (id: string) => !terms.value.length && collapsedSubscriptions.has(id)

function toggle(id: string) {
  if (collapsedSubscriptions.has(id)) collapsedSubscriptions.delete(id)
  else collapsedSubscriptions.add(id)
}
</script>

<template>
  <div class="wf-card nodes">
    <div class="nodes__bar">
      <div class="nodes__search">
        <label :for="`${baseId}-q`" class="wf-sr-only">搜索节点</label>
        <Search :size="16" class="nodes__search-icon" aria-hidden="true" />
        <input
          :id="`${baseId}-q`"
          v-model="query"
          type="search"
          class="wf-input nodes__search-input"
          placeholder="例如 HK-01 或 vless"
          autocomplete="off"
        />
      </div>
      <p class="wf-muted nodes__count">
        <template v-if="terms.length">匹配 {{ filtered.length }} / {{ nodes.length }} 个节点</template>
        <template v-else>共 {{ nodes.length }} 个节点</template>，按来源订阅分组
      </p>
    </div>

    <EmptyState v-if="!filtered.length" title="没有匹配的节点" description="按名称或协议搜索。空格分隔多个词。">
      <button type="button" class="wf-btn wf-btn--sm" @click="query = ''">清除搜索</button>
    </EmptyState>

    <section v-for="(s, i) in sections" :key="s.id" class="nodes__section">
      <h2 class="nodes__title">
        <button
          type="button"
          class="nodes__toggle"
          :aria-expanded="!isCollapsed(s.id)"
          :aria-controls="`${baseId}-s${i}`"
          @click="toggle(s.id)"
        >
          <ChevronRight v-if="isCollapsed(s.id)" :size="18" class="nodes__chevron" aria-hidden="true" />
          <ChevronDown v-else :size="18" class="nodes__chevron" aria-hidden="true" />
          <span class="nodes__sub-name" :class="nameClass(s.sub)" :title="s.sub.note">{{ s.sub.name }}</span>
          <code v-if="s.sub.state !== 'ok' && s.id" class="nodes__sub-id">{{ s.id }}</code>
        </button>
        <span class="wf-muted wf-num nodes__sub-count">
          {{ s.nodes.length === s.total ? `${s.total} 个节点` : `${s.nodes.length} / ${s.total} 个节点` }}
        </span>
      </h2>
      <div v-show="!isCollapsed(s.id)" :id="`${baseId}-s${i}`" class="wf-table-wrap">
        <table class="wf-table nodes__table">
          <thead>
            <tr>
              <th scope="col">名称</th>
              <th scope="col">协议</th>
              <th scope="col">倍率</th>
              <th scope="col">UDP</th>
              <th scope="col">测速结果</th>
              <th scope="col" class="nodes__action"><span class="wf-sr-only">操作</span></th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="n in s.nodes" :key="n.id">
              <td class="nodes__name">
                <span class="wf-truncate" :title="n.name">{{ n.name }}</span>
              </td>
              <td>{{ nodeProtocol[n.type] ?? n.type }}</td>
              <td
                class="wf-num"
                :class="rateDisplay(n.rate).tier === 'plain' ? '' : `wf-rate--${rateDisplay(n.rate).tier}`"
              >
                {{ rateDisplay(n.rate).text }}
              </td>
              <td :class="{ 'wf-muted': !n.udp }">{{ n.udp ? '支持' : '不支持' }}</td>
              <td><ProbeTag :probe="n.probe" /></td>
              <td class="nodes__action">
                <button
                  type="button"
                  class="wf-btn wf-btn--sm"
                  :disabled="probeBusy(`node:${n.id}`)"
                  :aria-label="`测速 ${n.name}`"
                  @click="emit('probe', n)"
                >
                  <LoaderCircle v-if="probeBusy(`node:${n.id}`)" :size="14" class="nodes__spin" aria-hidden="true" />
                  <Zap v-else :size="14" aria-hidden="true" />
                  测速
                </button>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </section>
  </div>
</template>

<style scoped>
.nodes {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-4);
}

.nodes__bar {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--wf-space-2) var(--wf-space-4);
}

.nodes__search {
  position: relative;
  flex: 1 1 16em;
  max-width: 24em;
}

.nodes__search-icon {
  position: absolute;
  top: 50%;
  left: var(--wf-space-3);
  transform: translateY(-50%);
  color: var(--wf-text-3);
  pointer-events: none;
}

.nodes__search-input {
  padding-left: calc(var(--wf-space-3) + var(--wf-space-4) + var(--wf-space-2));
}

.nodes__count {
  font-size: var(--wf-text-sm);
}

.nodes__section {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-2);
}

.nodes__title {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--wf-space-2);
  font-size: var(--wf-text-md);
}

.nodes__toggle {
  display: inline-flex;
  align-items: center;
  gap: var(--wf-space-2);
  padding: var(--wf-space-1) var(--wf-space-2) var(--wf-space-1) 0;
  border: 0;
  border-radius: var(--wf-radius-sm);
  background: transparent;
  color: inherit;
  font: inherit;
  cursor: pointer;
}

.nodes__toggle:hover {
  background: var(--wf-surface-hover);
}

.nodes__chevron {
  flex: none;
  color: var(--wf-text-3);
}

.nodes__sub-name--bad {
  color: var(--wf-danger);
}

/* 订阅名读不到时附上 id,区分各个订阅。 */
.nodes__sub-id {
  color: var(--wf-text-3);
  font-weight: var(--wf-weight-regular);
}

.nodes__sub-count {
  font-size: var(--wf-text-sm);
  font-weight: var(--wf-weight-regular);
}

.nodes__table td {
  vertical-align: middle;
}

.nodes__name {
  max-width: 24em;
}

.nodes__name > span {
  display: block;
}

.nodes__action {
  width: 1%;
  text-align: right;
  white-space: nowrap;
}

.nodes__spin {
  animation: nodes-spin 0.9s linear infinite;
}

@keyframes nodes-spin {
  to {
    transform: rotate(360deg);
  }
}

@media (prefers-reduced-motion: reduce) {
  .nodes__spin {
    animation: none;
  }
}
</style>
