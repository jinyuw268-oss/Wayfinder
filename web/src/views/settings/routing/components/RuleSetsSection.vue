<!-- 目标分流页的「规则集」分节:规则集列表(种类、来源、更新时间与最近一次下载失败、大小、引用条目)、立即更新并列出成败与原因;settings 插槽放下载地址与定时更新。 -->
<script setup lang="ts">
import { computed, ref } from 'vue'
import { RefreshCw, X } from '@lucide/vue'
import { api, type RuleSetInfo, type RuleSetUpdateResult } from '@/api'
import type { Resource } from '@/composables/useResource'
import { formatBytes, ruleSetKind } from '@/styles/semantic'
import {
  ResourceState,
  SettingsSection,
  formatDateTime,
  formatRelative,
  useAction,
  useNow,
  type Outcome,
} from '@/views/shared'

const props = defineProps<{
  resource: Resource<RuleSetInfo[]>
  /** 按条目 id 取已保存条目的名称;找不到返回 undefined。 */
  entryName: (id: string) => string | undefined
}>()

const now = useNow()
const last = ref<RuleSetUpdateResult>()

function describeUpdate(r: RuleSetUpdateResult): Outcome {
  const ok = r.updated.length
  const bad = r.failed?.length ?? 0
  if (bad > 0) {
    const lines = [`成功 ${ok} 个`, `失败 ${bad} 个`]
    return { tone: 'warn', title: '规则集更新完成', lines, text: `规则集更新完成：${lines.join('，')}` }
  }
  const title = ok > 0 ? `已更新 ${ok} 个规则集` : '没有需要更新的规则集'
  return { tone: 'ok', title, lines: [], text: title }
}

const update = useAction(() => api.ruleSetsUpdate(), { success: describeUpdate, failure: '更新规则集失败' })

async function runUpdate() {
  const r = await update.run()
  if (r.ok) {
    last.value = r.value
    void props.resource.reload()
  }
}

/** 把失败的规则集与原因配对(原因以「名称:原因」开头);配不上的原因单独列出。 */
const failures = computed(() => {
  const r = last.value
  const rest = [...(r?.errors ?? [])]
  const items = (r?.failed ?? []).map((name) => {
    const i = rest.findIndex((e) => e.startsWith(name) && /^[\s:\uFF1A]/.test(e.slice(name.length)))
    const hit = i >= 0 ? rest.splice(i, 1)[0] : undefined
    return { name, reason: hit?.slice(name.length).replace(/^[\s:\uFF1A]+/, '') }
  })
  return { items, rest }
})
const hasFailure = computed(() => failures.value.items.length > 0 || failures.value.rest.length > 0)

/**
 * 表格里这一行的失败标记,取自规则集列表里最近一次下载的结果(立即更新、定时更新与后台补下载都算):来源里没有的标
 * 「来源里没有」,其余失败标「下载失败」;悬停看时间与原因。
 */
function failureOf(r: RuleSetInfo): { label: string; detail: string } | undefined {
  if (!r.missing && !r.lastError) return undefined
  const reason = r.lastError || (r.missing ? '来源的每个下载地址都返回 404' : '')
  const at = r.lastErrorAt ? `${formatDateTime(r.lastErrorAt)} ` : ''
  return { label: r.missing ? '来源里没有' : '下载失败', detail: `${at}${reason}` }
}

/** 有被引用而还没下载的公共规则集:它们不写进配置,引用它的条目里这项条件不生效。 */
const missingReferenced = computed(() =>
  (props.resource.data.value ?? []).some((r) => r.kind !== 'local' && !r.updatedAt && (r.usedBy?.length ?? 0) > 0),
)

function usedBy(r: RuleSetInfo) {
  return (r.usedBy ?? []).map((id) => ({ id, name: props.entryName(id) }))
}
</script>

<template>
  <SettingsSection title="规则集" description="公共规则集和本地规则集。">
    <template #actions>
      <button type="button" class="wf-btn" :disabled="update.busy.value" @click="runUpdate">
        <RefreshCw :size="16" aria-hidden="true" />{{ update.busy.value ? '正在更新…' : '更新规则集' }}
      </button>
    </template>

    <div v-if="last" class="wf-banner rs-result" :class="{ 'wf-banner--warn': hasFailure }" role="status">
      <div class="rs-result__body">
        <p class="rs-result__title">
          {{ hasFailure ? '规则集更新完成，有失败的项' : '规则集更新完成' }}
          <span class="wf-muted rs-result__at">{{ formatDateTime(last.at) }}</span>
        </p>
        <p v-if="last.updated.length" class="rs-result__line">
          <span class="wf-secondary">更新成功 {{ last.updated.length }} 个：</span>
          <code v-for="name in last.updated" :key="name" class="rs-result__name">{{ name }}</code>
        </p>
        <p v-else class="rs-result__line wf-secondary">没有更新成功的规则集。</p>
        <template v-if="hasFailure">
          <p class="rs-result__line wf-secondary">更新失败 {{ failures.items.length }} 个：</p>
          <ul class="rs-result__list">
            <li v-for="f in failures.items" :key="f.name">
              <code class="rs-result__name">{{ f.name }}</code>
              <span>{{ f.reason || '没有给出原因。' }}</span>
            </li>
            <li v-for="(e, i) in failures.rest" :key="`rest-${i}`">{{ e }}</li>
          </ul>
        </template>
      </div>
      <button
        type="button"
        class="wf-btn wf-btn--ghost wf-btn--icon wf-btn--sm"
        aria-label="关闭更新结果"
        @click="last = undefined"
      >
        <X :size="16" aria-hidden="true" />
      </button>
    </div>

    <div class="wf-card rs-card">
      <ResourceState
        :resource="resource"
        empty
        empty-title="还没有规则集"
        empty-description="点更新规则集下载。"
        loading-label="正在读取规则集…"
      >
        <template #default="{ data }">
          <div class="wf-table-wrap">
            <table class="wf-table wf-table--cards">
              <thead>
                <tr>
                  <th scope="col">名称</th>
                  <th scope="col">种类</th>
                  <th scope="col">来源</th>
                  <th scope="col">更新时间</th>
                  <th scope="col">大小</th>
                  <th scope="col">被哪些条目引用</th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="r in data" :key="r.name">
                  <td class="wf-mono rs-card__name" data-label="名称">{{ r.name }}</td>
                  <td data-label="种类">
                    <span class="wf-tag">{{ ruleSetKind[r.kind] }}</span>
                  </td>
                  <td class="wf-secondary" data-label="来源">
                    {{ r.source || (r.kind === 'local' ? '面板生成' : '—') }}
                  </td>
                  <td class="rs-card__nowrap" data-label="更新时间">
                    <span v-if="r.updatedAt" :title="formatDateTime(r.updatedAt)">
                      {{ formatRelative(r.updatedAt, now) }}
                    </span>
                    <span v-else-if="!failureOf(r)" class="wf-muted">尚未下载</span>
                    <span
                      v-if="failureOf(r)"
                      class="wf-tag wf-tag--danger rs-card__fail"
                      :title="failureOf(r)?.detail"
                      :aria-label="`${failureOf(r)?.label}：${failureOf(r)?.detail}`"
                    >
                      {{ failureOf(r)?.label }}
                    </span>
                  </td>
                  <td class="wf-num rs-card__nowrap" data-label="大小">
                    {{ r.updatedAt || r.sizeBytes > 0 ? formatBytes(r.sizeBytes) : '—' }}
                  </td>
                  <td data-label="被哪些条目引用">
                    <span v-if="!r.usedBy?.length" class="wf-muted">未被引用</span>
                    <span v-else class="rs-card__used">
                      <template v-for="u in usedBy(r)" :key="u.id">
                        <span v-if="u.name" class="rs-card__entry">{{ u.name }}</span>
                        <code v-else class="rs-card__entry" title="没有找到这个条目的名称">{{ u.id }}</code>
                      </template>
                    </span>
                  </td>
                </tr>
              </tbody>
            </table>
          </div>
          <p v-if="missingReferenced" class="wf-field__hint rs-card__hint">未下载的规则集暂不生效。</p>
        </template>
      </ResourceState>
    </div>

    <SettingsSection v-if="$slots.settings" level="h3" title="下载与定时更新">
      <div class="wf-card">
        <slot name="settings" />
      </div>
    </SettingsSection>
  </SettingsSection>
</template>

<style scoped>
.rs-result {
  align-items: flex-start;
}

.rs-result__body {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-1);
}

.rs-result__title {
  font-weight: var(--wf-weight-bold);
}

.rs-result__at {
  margin-left: var(--wf-space-2);
  font-weight: var(--wf-weight-regular);
  font-size: var(--wf-text-xs);
}

.rs-result__line {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--wf-space-1) var(--wf-space-2);
}

.rs-result__list {
  margin: 0;
  padding-left: var(--wf-space-5);
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-1);
}

.rs-result__list li {
  word-break: break-word;
}

.rs-result__name {
  word-break: break-all;
}

.rs-result__list .rs-result__name {
  margin-right: var(--wf-space-2);
}

.rs-card {
  padding-top: var(--wf-space-2);
  padding-bottom: var(--wf-space-2);
}

/* 名称不拆行:窄屏时整张表在 .wf-table-wrap 里横向滚动,而不是把名称挤成一列单字。 */
.rs-card__name {
  white-space: nowrap;
}

.rs-card__nowrap {
  white-space: nowrap;
}

.rs-card__fail {
  margin-left: var(--wf-space-1);
  cursor: help;
}

.rs-card__hint {
  margin: var(--wf-space-2) var(--wf-space-3) 0;
}

.rs-card__used {
  display: flex;
  flex-wrap: wrap;
  gap: var(--wf-space-1) var(--wf-space-2);
}

.rs-card__entry {
  white-space: nowrap;
}
</style>
