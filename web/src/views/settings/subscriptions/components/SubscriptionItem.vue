<!-- 订阅列表的一行:名称与节点数、来源、更新时间与自动更新、提供方流量与到期、刷新结果或最近失败原因;右侧是启用开关与行内操作。 -->
<script setup lang="ts">
import { computed } from 'vue'
import { CircleAlert, CircleCheck, List, Pencil, RefreshCw, Trash2 } from '@lucide/vue'
import type { RefreshResult, SubscriptionView } from '@/api'
import { formatBytes } from '@/styles/semantic'
import { describeAutoUpdate, formatDateTime, formatRelative, useNow } from '@/views/shared'
import { dateWithRelative, refreshDetail, refreshTone, trafficInfo, trafficNotices, usageTone } from './subscription'

const props = defineProps<{
  sub: SubscriptionView
  /** 本次打开页面后收到的最近一次刷新结果(手动刷新、全部刷新或自动更新)。 */
  result?: RefreshResult
  toggling?: boolean
  refreshing?: boolean
  removing?: boolean
}>()
const emit = defineEmits<{ toggle: [enabled: boolean]; refresh: []; edit: []; nodes: []; remove: [] }>()

const now = useNow()
const status = computed(() => props.sub.status)
const remote = computed(() => props.sub.source === 'remote')
const busyRefresh = computed(() => props.refreshing || status.value.updating)

interface Part {
  text: string
  title?: string
}

const sourceParts = computed<Part[]>(() => {
  if (!remote.value) return [{ text: '本地内容（节点链接或配置文本）' }]
  const parts: Part[] = [{ text: `订阅链接 ${props.sub.urlCount} 条` }]
  const hosts = props.sub.urlHosts ?? []
  if (hosts.length) parts.push({ text: hosts.join('、'), title: '订阅链接的主机名' })
  return parts
})

const updateParts = computed<Part[]>(() => {
  const s = status.value
  const parts: Part[] = [
    s.updatedAt
      ? { text: `更新于 ${formatRelative(s.updatedAt, now.value)}`, title: formatDateTime(s.updatedAt) }
      : { text: '还没有更新过' },
  ]
  if (remote.value) {
    parts.push({ text: describeAutoUpdate(props.sub.autoUpdate) })
    if (props.sub.autoUpdate.enabled && s.nextUpdateAt) {
      const due = new Date(s.nextUpdateAt).getTime() <= now.value
      parts.push({
        text: due ? '等待下次更新' : `下次 ${formatRelative(s.nextUpdateAt, now.value)}`,
        title: formatDateTime(s.nextUpdateAt),
      })
    }
  }
  return parts
})

const traffic = computed(() => trafficInfo(status.value))
const usageTitle = computed(() => {
  const t = status.value.traffic
  return t && !status.value.usageMissing
    ? `上传 ${formatBytes(t.uploadBytes)} · 下载 ${formatBytes(t.downloadBytes)}`
    : undefined
})
const barTone = computed(() => usageTone(traffic.value?.percent))
const notices = computed(() => trafficNotices(traffic.value, now.value))

const resultTone = computed(() => (props.result ? refreshTone(props.result) : undefined))

// 开关只反映接口返回的状态:先把勾选复原,保存成功后随新数据更新;失败时保持原样。
function onToggle(ev: Event) {
  const el = ev.target as HTMLInputElement
  const want = el.checked
  el.checked = props.sub.enabled
  emit('toggle', want)
}
</script>

<template>
  <div class="sub-item">
    <div class="sub-item__main">
      <div class="sub-item__title">
        <span class="sub-item__name">{{ sub.name }}</span>
        <span class="wf-secondary wf-num">（{{ status.nodeCount }} 个节点）</span>
        <span v-if="!sub.enabled" class="wf-tag">已停用</span>
        <span v-if="status.updating" class="wf-tag wf-tag--info">正在更新</span>
        <span v-for="n in notices" :key="n.label" class="wf-tag" :class="`wf-tag--${n.tone}`">{{ n.label }}</span>
      </div>

      <p class="sub-item__meta sub-item__parts">
        <span v-for="(p, i) in sourceParts" :key="i" :title="p.title" :class="{ 'wf-mono': i > 0 }">{{ p.text }}</span>
      </p>
      <p class="sub-item__meta sub-item__parts">
        <span v-for="(p, i) in updateParts" :key="i" :title="p.title">{{ p.text }}</span>
      </p>

      <div v-if="traffic" class="sub-item__usage">
        <span v-if="traffic.usedBytes !== undefined" class="wf-num" :title="usageTitle">
          已用 {{ formatBytes(traffic.usedBytes) }}
          <template v-if="traffic.totalBytes > 0"> / {{ formatBytes(traffic.totalBytes) }}</template>
        </span>
        <span v-else class="wf-secondary">{{ status.lastError ? '本次未核实用量' : '订阅未提供用量' }}</span>
        <span v-if="traffic.usedBytes === undefined && traffic.totalBytes > 0" class="wf-num">
          总量 {{ formatBytes(traffic.totalBytes) }}
        </span>
        <template v-if="traffic.percent !== undefined">
          <span
            class="sub-item__bar"
            role="progressbar"
            aria-label="提供方流量用量"
            aria-valuemin="0"
            aria-valuemax="100"
            :aria-valuenow="Math.round(traffic.percent)"
          >
            <span
              class="sub-item__fill"
              :class="barTone ? `sub-item__fill--${barTone}` : undefined"
              :style="{ width: `${traffic.percent}%` }"
            ></span>
          </span>
          <span class="wf-num wf-secondary">{{ Math.round(traffic.percent) }}%</span>
        </template>
        <span v-if="traffic.expireAt" class="wf-secondary" :title="formatDateTime(traffic.expireAt)">
          到期 {{ dateWithRelative(traffic.expireAt, now) }}
        </span>
      </div>

      <p v-if="result" class="sub-item__note" :class="`sub-item__note--${resultTone}`" role="status">
        <span class="sub-item__icon" aria-hidden="true">
          <component :is="result.ok ? CircleCheck : CircleAlert" :size="14" />
        </span>
        <span>
          <strong class="sub-item__note-head">{{ result.ok ? '刷新完成' : '刷新失败' }}</strong>
          <span class="wf-muted" :title="formatDateTime(result.at)">（{{ formatRelative(result.at, now) }}）</span>：{{
            refreshDetail(result)
          }}
        </span>
      </p>
      <p v-else-if="status.lastError" class="sub-item__note sub-item__note--danger">
        <span class="sub-item__icon" aria-hidden="true"><CircleAlert :size="14" /></span>
        <span>
          <template v-if="(status.failCount ?? 0) > 0">连续失败 {{ status.failCount }} 次。</template>
          最近一次：{{ status.lastError }}
        </span>
      </p>
    </div>

    <div class="sub-item__actions">
      <label class="sub-item__switch">
        <input
          type="checkbox"
          class="wf-switch"
          role="switch"
          :checked="sub.enabled"
          :disabled="toggling"
          :aria-label="`启用订阅「${sub.name}」`"
          @change="onToggle"
        />
        <span class="wf-secondary" aria-hidden="true">启用</span>
      </label>
      <button
        type="button"
        class="wf-btn wf-btn--sm"
        :disabled="busyRefresh"
        :aria-label="`刷新「${sub.name}」`"
        @click="emit('refresh')"
      >
        <RefreshCw :size="14" aria-hidden="true" :class="{ 'sub-item__spin': busyRefresh }" />
        {{ busyRefresh ? '刷新中…' : '刷新' }}
      </button>
      <button type="button" class="wf-btn wf-btn--sm" :aria-label="`查看「${sub.name}」的节点`" @click="emit('nodes')">
        <List :size="14" aria-hidden="true" />
        节点
      </button>
      <button type="button" class="wf-btn wf-btn--sm" :aria-label="`编辑「${sub.name}」`" @click="emit('edit')">
        <Pencil :size="14" aria-hidden="true" />
        编辑
      </button>
      <button
        type="button"
        class="wf-btn wf-btn--sm wf-btn--danger"
        :disabled="removing"
        :aria-label="`删除「${sub.name}」`"
        @click="emit('remove')"
      >
        <Trash2 :size="14" aria-hidden="true" />
        删除
      </button>
    </div>
  </div>
</template>

<style scoped>
.sub-item {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto;
  align-items: start;
  gap: var(--wf-space-3) var(--wf-space-4);
  padding: var(--wf-space-1) 0;
}

.sub-item__main {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-1);
  min-width: 0;
}

.sub-item__title {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--wf-space-1) var(--wf-space-2);
}

.sub-item__name {
  font-weight: var(--wf-weight-bold);
  overflow-wrap: anywhere;
}

.sub-item__meta {
  font-size: var(--wf-text-sm);
  color: var(--wf-text-2);
  overflow-wrap: anywhere;
}

/* 同一行的几段之间用「 · 」隔开;分隔符用正文字体(主机名那段是等宽字体)。 */
.sub-item__parts > span + span::before {
  content: ' · ';
  font-family: var(--wf-font);
}

.sub-item__usage {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--wf-space-1) var(--wf-space-2);
  font-size: var(--wf-text-sm);
}

.sub-item__bar {
  display: inline-block;
  width: calc(var(--wf-space-10) * 3);
  max-width: 100%;
  height: var(--wf-space-2);
  border-radius: var(--wf-radius-pill);
  background: var(--wf-border);
  overflow: hidden;
}

.sub-item__fill {
  display: block;
  height: 100%;
  border-radius: var(--wf-radius-pill);
  background: var(--wf-accent);
}

.sub-item__fill--warn {
  background: var(--wf-warn);
}

.sub-item__fill--danger {
  background: var(--wf-danger);
}

.sub-item__note {
  display: flex;
  align-items: flex-start;
  gap: var(--wf-space-1);
  font-size: var(--wf-text-sm);
  color: var(--wf-text-2);
  overflow-wrap: anywhere;
}

/* 图标与第一行文字居中对齐:容器高度等于一行文字的行高。 */
.sub-item__icon {
  flex: none;
  display: inline-flex;
  align-items: center;
  height: calc(var(--wf-text-sm) * var(--wf-leading));
}

.sub-item__note--ok .sub-item__icon,
.sub-item__note--ok .sub-item__note-head {
  color: var(--wf-ok);
}

.sub-item__note--warn .sub-item__icon,
.sub-item__note--warn .sub-item__note-head {
  color: var(--wf-warn);
}

.sub-item__note--danger .sub-item__icon,
.sub-item__note--danger .sub-item__note-head {
  color: var(--wf-danger);
}

.sub-item__note-head {
  font-weight: var(--wf-weight-medium);
}

.sub-item__actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: flex-end;
  gap: var(--wf-space-2);
}

.sub-item__switch {
  display: inline-flex;
  align-items: center;
  gap: var(--wf-space-2);
  margin-right: var(--wf-space-2);
  font-size: var(--wf-text-sm);
  cursor: pointer;
}

.sub-item__spin {
  animation: sub-item-spin 0.9s linear infinite;
}

@keyframes sub-item-spin {
  to {
    transform: rotate(360deg);
  }
}

@media (prefers-reduced-motion: reduce) {
  .sub-item__spin {
    animation: none;
  }
}

@media (max-width: 1023px) {
  .sub-item {
    grid-template-columns: minmax(0, 1fr);
  }

  .sub-item__actions {
    justify-content: flex-start;
  }
}
</style>
