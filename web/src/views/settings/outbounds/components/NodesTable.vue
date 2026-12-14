<!--
  全部节点:名称、协议、来源订阅、UDP、最近一次测速;可按来源订阅筛选、按名称或协议搜索。
  每页 50 个,节点多时分页显示;表格放在 wf-table-wrap 里,窄屏横向滚动不撑破页面。
-->
<script setup lang="ts">
import { computed, ref, useId, watch } from 'vue'
import { RouterLink } from 'vue-router'
import { ChevronLeft, ChevronRight, Search } from '@lucide/vue'
import { nodeProtocol, rateDisplay } from '@/styles/semantic'
import { ProbeTag, ResourceState, SettingsSection, useRefCatalog, useSubscriptionCatalog } from '@/views/shared'

const PAGE_SIZE = 50

const catalog = useRefCatalog()
const subs = useSubscriptionCatalog()
const uid = useId()

const sub = ref('')
const query = ref('')
const page = ref(0)

const nodes = computed(() => catalog.nodes.data.value ?? [])

/**
 * 来源订阅的显示名。订阅名目录给的不是订阅名(读取中、读取失败、已删除)时,后面带上订阅 id,
 * 写成「说明(id)」,几个订阅之间分得出;补充说明放 title。
 */
function sourceOf(id: string) {
  const r = subs.resolve(id)
  const label = r.state === 'ok' || r.state === 'empty' ? r.name : `${r.name}（${id}）`
  return { label, state: r.state, note: r.note }
}

// 筛选项按订阅的配置顺序,只列有节点的订阅;订阅列表读不到时按节点里出现的顺序。
const subOptions = computed(() => {
  const counts = new Map<string, number>()
  for (const n of nodes.value) counts.set(n.subscriptionId, (counts.get(n.subscriptionId) ?? 0) + 1)
  const known = (subs.subscriptions.data.value ?? []).map((s) => s.id).filter((id) => counts.has(id))
  const rest = [...counts.keys()].filter((id) => !known.includes(id))
  return [...known, ...rest].map((id) => ({ id, ...sourceOf(id), count: counts.get(id) ?? 0 }))
})

const filtered = computed(() => {
  const q = query.value.trim().toLowerCase()
  return nodes.value.filter(
    (n) =>
      (!sub.value || n.subscriptionId === sub.value) &&
      (!q || n.name.toLowerCase().includes(q) || n.type.toLowerCase().includes(q)),
  )
})
const pages = computed(() => Math.max(1, Math.ceil(filtered.value.length / PAGE_SIZE)))
// 来源订阅一栏:显示 sourceOf 给的名称,不是订阅名时弱化显示。
const rows = computed(() =>
  filtered.value
    .slice(page.value * PAGE_SIZE, (page.value + 1) * PAGE_SIZE)
    .map((node) => ({ node, source: sourceOf(node.subscriptionId) })),
)
const filtering = computed(() => sub.value !== '' || query.value.trim() !== '')
const range = computed(() => {
  const from = page.value * PAGE_SIZE + 1
  return `${from}–${Math.min(filtered.value.length, from + PAGE_SIZE - 1)}`
})

watch([sub, query], () => {
  page.value = 0
})
watch(pages, (p) => {
  if (page.value > p - 1) page.value = p - 1
})
watch(subOptions, (opts) => {
  if (sub.value && !opts.some((o) => o.id === sub.value)) sub.value = ''
})

function clearFilters() {
  sub.value = ''
  query.value = ''
}
</script>

<template>
  <SettingsSection title="全部节点" description="这里查看全部有效节点。" help="增删和停用在订阅管理里。">
    <ResourceState :resource="catalog.nodes" empty empty-title="还没有节点" empty-description="到订阅管理里添加。">
      <template #default>
        <div class="wf-card nodes">
          <div class="nodes__toolbar">
            <div class="wf-field nodes__filter">
              <label :for="`${uid}-sub`" class="wf-field__label">来源订阅</label>
              <select :id="`${uid}-sub`" v-model="sub" class="wf-select">
                <option value="">全部订阅（{{ nodes.length }}）</option>
                <option v-for="o in subOptions" :key="o.id" :value="o.id" :title="o.note">
                  {{ o.label }}（{{ o.count }}）
                </option>
              </select>
            </div>
            <div class="wf-field nodes__search">
              <label :for="`${uid}-q`" class="wf-field__label">搜索名称或协议</label>
              <div class="nodes__search-box">
                <Search :size="16" aria-hidden="true" class="nodes__search-icon wf-muted" />
                <input
                  :id="`${uid}-q`"
                  v-model="query"
                  type="search"
                  class="wf-input nodes__search-input"
                  autocomplete="off"
                  spellcheck="false"
                />
              </div>
            </div>
            <p class="nodes__count wf-secondary" role="status">
              <template v-if="filtering">筛出 {{ filtered.length }} 个，共 {{ nodes.length }} 个</template>
              <template v-else>共 {{ nodes.length }} 个</template>
            </p>
          </div>

          <div v-if="!filtered.length" class="nodes__none">
            <p class="wf-secondary">没有符合筛选条件的节点。</p>
            <button type="button" class="wf-btn wf-btn--sm" @click="clearFilters">清除筛选</button>
          </div>
          <div v-else class="wf-table-wrap">
            <table class="wf-table wf-table--cards nodes__table">
              <caption class="wf-sr-only">
                全部节点{{
                  pages > 1 ? `，第 ${page + 1} 页，共 ${pages} 页` : ''
                }}
              </caption>
              <thead>
                <tr>
                  <th scope="col">名称</th>
                  <th scope="col">协议</th>
                  <th scope="col">倍率</th>
                  <th scope="col">来源订阅</th>
                  <th scope="col">UDP</th>
                  <th scope="col">最近测速</th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="{ node, source } in rows" :key="node.id">
                  <td class="nodes__name" data-card="title" data-label="名称">{{ node.name }}</td>
                  <td class="nodes__nowrap" data-card="inline" data-label="协议">{{ nodeProtocol[node.type] }}</td>
                  <td class="nodes__nowrap" data-card="inline" data-label="倍率">
                    <span :class="`wf-rate--${rateDisplay(node.rate).tier}`">{{ rateDisplay(node.rate).text }}</span>
                  </td>
                  <td
                    class="nodes__nowrap"
                    data-label="来源订阅"
                    :class="source.state === 'ok' ? undefined : 'wf-muted'"
                    :title="source.note"
                  >
                    {{ source.label }}
                  </td>
                  <td class="nodes__nowrap" data-label="UDP" :class="node.udp ? undefined : 'wf-muted'">
                    {{ node.udp ? '支持' : '不支持' }}
                  </td>
                  <td class="nodes__nowrap" data-label="最近测速"><ProbeTag :probe="node.probe" /></td>
                </tr>
              </tbody>
            </table>
          </div>

          <nav v-if="pages > 1" class="nodes__pager" aria-label="节点分页">
            <button type="button" class="wf-btn wf-btn--sm" :disabled="page === 0" @click="page--">
              <ChevronLeft :size="16" aria-hidden="true" />上一页
            </button>
            <span class="wf-secondary wf-num">第 {{ page + 1 }} / {{ pages }} 页 · {{ range }}</span>
            <button type="button" class="wf-btn wf-btn--sm" :disabled="page >= pages - 1" @click="page++">
              下一页<ChevronRight :size="16" aria-hidden="true" />
            </button>
          </nav>
        </div>
      </template>
      <template #empty-actions>
        <RouterLink :to="{ name: 'settings-subscriptions' }" class="wf-btn">前往订阅管理</RouterLink>
      </template>
    </ResourceState>
  </SettingsSection>
</template>

<style scoped>
.nodes {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-3);
  min-width: 0;
}

.nodes__toolbar {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-end;
  gap: var(--wf-space-3);
}

.nodes__filter {
  flex: 0 1 14em;
  min-width: 10em;
}

.nodes__search {
  flex: 1 1 14em;
  min-width: 10em;
  max-width: 24em;
}

.nodes__search-box {
  position: relative;
}

.nodes__search-icon {
  position: absolute;
  top: 50%;
  left: var(--wf-space-3);
  transform: translateY(-50%);
  pointer-events: none;
}

/* 左侧留出放大镜图标(16px = --wf-space-4)的位置。 */
.nodes__search-input {
  padding-left: calc(var(--wf-space-3) + var(--wf-space-4) + var(--wf-space-2));
}

.nodes__count {
  margin-left: auto;
  font-size: var(--wf-text-sm);
  white-space: nowrap;
  line-height: var(--wf-control-height);
}

.nodes__none {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: var(--wf-space-2);
  padding: var(--wf-space-6) var(--wf-space-4);
}

.nodes__table {
  min-width: 34em;
}

@media (max-width: 699px) {
  .nodes__table {
    min-width: 0;
  }
}

.nodes__name {
  min-width: 8em;
  overflow-wrap: anywhere;
}

.nodes__nowrap {
  white-space: nowrap;
}

.nodes__pager {
  display: flex;
  align-items: center;
  justify-content: center;
  flex-wrap: wrap;
  gap: var(--wf-space-3);
  font-size: var(--wf-text-sm);
}
</style>
