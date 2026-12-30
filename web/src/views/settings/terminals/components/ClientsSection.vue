<!-- 终端分流页的「局域网终端」分节:IP、MAC、主机名、来源、最近出现与当前生效的策略;终端多时可搜索,每行可「为它新建策略」。 -->
<script setup lang="ts">
import { computed, ref } from 'vue'
import { Plus, RefreshCw, Search } from '@lucide/vue'
import type { LanClient } from '@/api'
import type { Resource } from '@/composables/useResource'
import { terminalMode } from '@/styles/semantic'
import { ResourceState, SettingsSection, formatDateTime, formatRelative, useNow } from '@/views/shared'
import { modeTagClass } from '../terminal'

const props = defineProps<{ resource: Resource<LanClient[]> }>()
const emit = defineEmits<{ create: [client: LanClient] }>()

/** 终端超过这么多台时显示搜索框。 */
const SEARCH_MIN = 8

const sourceName: Record<string, string> = {
  dhcp: 'DHCP 租约',
  arp: '邻居表',
  neighbor: '邻居表',
}
const sourceLabel = (source: string) => sourceName[source] ?? '其他来源'

const now = useNow()
const query = ref('')
const all = computed(() => props.resource.data.value ?? [])
const showSearch = computed(() => all.value.length > SEARCH_MIN)
const matched = computed(() => all.value.filter((c) => c.policyId).length)
const rows = computed(() => {
  const q = query.value.trim().toLowerCase()
  if (!q || !showSearch.value) return all.value
  return all.value.filter((c) =>
    [c.ip, c.mac, c.hostname, c.policyName, c.exitName].some((v) => v?.toLowerCase().includes(q)),
  )
})
const countText = computed(() => {
  const base = `共 ${all.value.length} 台，${matched.value} 台命中终端策略`
  return query.value.trim() && showSearch.value ? `${base}；搜索到 ${rows.value.length} 台` : base
})
const rowKey = (c: LanClient) => `${c.ip}|${c.mac ?? ''}`
</script>

<template>
  <SettingsSection title="局域网终端" description="每台终端和当前策略。" help="来自 DHCP 租约与邻居表。">
    <template #actions>
      <button type="button" class="wf-btn" :disabled="resource.loading.value" @click="resource.reload()">
        <RefreshCw :size="16" aria-hidden="true" />{{ resource.loading.value ? '正在读取…' : '刷新' }}
      </button>
    </template>
    <div class="wf-card clients">
      <ResourceState
        :resource="resource"
        empty
        empty-title="没有读到局域网终端"
        empty-description="终端连上路由器、取得地址后会出现在这里。"
        loading-label="正在读取局域网终端…"
      >
        <template #default>
          <div class="clients__bar">
            <p class="wf-secondary clients__count" aria-live="polite">{{ countText }}</p>
            <div v-if="showSearch" class="clients__search">
              <Search :size="16" aria-hidden="true" class="wf-muted" />
              <input
                v-model="query"
                type="search"
                class="clients__input"
                placeholder="搜索 IP、MAC、主机名或策略"
                aria-label="搜索局域网终端"
                autocomplete="off"
                spellcheck="false"
              />
            </div>
          </div>
          <div class="wf-table-wrap">
            <table class="wf-table wf-table--cards">
              <thead>
                <tr>
                  <th scope="col">名字</th>
                  <th scope="col">IP</th>
                  <th scope="col">网卡地址</th>
                  <th scope="col">来源</th>
                  <th scope="col">最近出现</th>
                  <th scope="col">当前生效</th>
                  <th scope="col"><span class="wf-sr-only">操作</span></th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="c in rows" :key="rowKey(c)">
                  <td data-card="title" data-label="名字">
                    <template v-if="c.hostname">{{ c.hostname }}</template>
                    <span v-else class="wf-table-only wf-muted">—</span>
                    <span v-if="!c.hostname" class="wf-card-only">{{ c.ip }}</span>
                  </td>
                  <td class="wf-mono clients__nowrap" data-card="meta" data-label="IP">
                    {{ c.ip }}<span class="wf-card-only"> · {{ c.mac || '—' }}</span>
                  </td>
                  <td class="wf-mono clients__nowrap" data-card="skip" data-label="网卡地址">
                    <template v-if="c.mac">{{ c.mac }}</template>
                    <span v-else class="wf-muted">—</span>
                  </td>
                  <td data-card="line" data-label="来源">
                    <span class="wf-tag">{{ sourceLabel(c.source) }}</span>
                  </td>
                  <td class="clients__nowrap" data-card="beside" data-label="最近出现">
                    <span class="wf-card-only">最近出现</span>
                    <span v-if="c.lastSeen" :title="formatDateTime(c.lastSeen)">{{
                      formatRelative(c.lastSeen, now)
                    }}</span>
                    <span v-else class="wf-muted">—</span>
                  </td>
                  <td data-card="split" data-label="当前生效">
                    <span class="wf-card-only">当前生效</span>
                    <span v-if="c.strictDeviceId" class="clients__effect">严格代理设备：{{ c.policyName }}</span>
                    <span v-else-if="c.policyId" class="clients__effect">
                      <span class="clients__policy">{{ c.policyName || c.policyId }}</span>
                      <span v-if="c.mode" class="wf-tag" :class="modeTagClass(c.mode)">{{
                        terminalMode[c.mode].label
                      }}</span>
                      <span v-if="c.mode === 'exit'" class="wf-secondary clients__nowrap">{{ c.exitName || '—' }}</span>
                    </span>
                    <span v-else class="wf-muted clients__nowrap">落目标分流</span>
                  </td>
                  <td class="clients__op" data-card="quiet" data-label="操作">
                    <button
                      v-if="!c.strictDeviceId"
                      type="button"
                      class="wf-btn wf-btn--sm"
                      :aria-label="`为它新建策略：${c.hostname || c.ip}`"
                      :disabled="resource.loading.value || resource.stale.value || !!resource.error.value"
                      @click="emit('create', c)"
                    >
                      <Plus :size="14" aria-hidden="true" />为它新建策略
                    </button>
                  </td>
                </tr>
              </tbody>
            </table>
          </div>
          <p v-if="!rows.length" class="wf-muted clients__none" role="status">没有匹配的终端。</p>
        </template>
      </ResourceState>
    </div>
  </SettingsSection>
</template>

<style scoped>
.clients {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-3);
}

.clients__bar {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--wf-space-2) var(--wf-space-4);
}

.clients__count {
  font-size: var(--wf-text-sm);
}

.clients__search {
  display: flex;
  align-items: center;
  gap: var(--wf-space-2);
  flex: 0 1 320px;
  min-width: 0;
  margin-left: auto;
  padding: 0 var(--wf-space-3);
  border: var(--wf-border-width) solid var(--wf-border-strong);
  border-radius: var(--wf-radius-md);
  background: var(--wf-surface);
}

.clients__search:focus-within {
  border-color: var(--wf-accent);
  box-shadow: var(--wf-focus-ring);
}

.clients__input {
  flex: 1;
  min-width: 0;
  height: var(--wf-control-height);
  border: none;
  background: transparent;
  color: var(--wf-text);
  font: inherit;
}

.clients__input:focus-visible {
  box-shadow: none;
}

.clients__nowrap {
  white-space: nowrap;
}

/* 策略名、动作、出口各自不拆行,放不下时整段换到下一行。 */
.clients__effect {
  display: inline-flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--wf-space-1) var(--wf-space-2);
}

.clients__policy {
  font-weight: var(--wf-weight-medium);
  white-space: nowrap;
}

.clients__op {
  text-align: right;
}

.clients__none {
  padding: var(--wf-space-3);
  text-align: center;
  font-size: var(--wf-text-sm);
}

@media (max-width: 699px) {
  .clients__search {
    flex: 1 1 100%;
    margin-left: 0;
  }
}
</style>
