<!-- 组成员的概要:固定引用的个数与名称;动态取法再说明来源订阅与包含 / 排除规则。 -->
<script setup lang="ts">
import { computed } from 'vue'
import type { GroupMembers } from '@/api'
import { useRefCatalog, useSubscriptionCatalog } from '@/views/shared'

const props = defineProps<{ members: GroupMembers }>()

const catalog = useRefCatalog()
const subs = useSubscriptionCatalog()
const SHOW = 6

const refs = computed(() => props.members.refs ?? [])
const resolved = computed(() => refs.value.map((r) => catalog.resolve(r)))
// 名称还在读取或读取失败时只显示个数,不显示占位文字。
const names = computed(() =>
  resolved.value.some((r) => r.state === 'loading' || r.state === 'error')
    ? []
    : resolved.value.slice(0, SHOW).map((r) => r.name),
)
const more = computed(() => refs.value.length > SHOW)
const missing = computed(() => resolved.value.filter((r) => r.state === 'missing').length)
const dynamic = computed(() => props.members.mode === 'dynamic')
// 来源订阅:订阅名还在读取或读取失败时只写个数和订阅名目录给的说明;已删除的订阅按目录的说明显示,详情放 title。
const sources = computed<{ text: string; note?: string }>(() => {
  const ids = props.members.subscriptionIds ?? []
  if (!ids.length) return { text: '来自全部订阅' }
  const resolved = ids.map((id) => subs.resolve(id))
  const pending = resolved.find((r) => r.state === 'loading' || r.state === 'error')
  if (pending) return { text: `来自 ${ids.length} 个订阅（${pending.name}）`, note: pending.note }
  const notes = resolved.flatMap((r) => (r.note ? [r.note] : []))
  return { text: `来自 ${resolved.map((r) => r.name).join('、')}`, note: notes.length ? notes.join('；') : undefined }
})
</script>

<template>
  <span class="members-summary">
    <template v-if="refs.length">
      <span class="members-summary__lead">{{ refs.length }} 个引用</span>
      <span v-if="names.length" class="wf-secondary">{{ names.join('、') }}{{ more ? ' 等' : '' }}</span>
      <span v-if="missing" class="wf-tag wf-tag--warn">{{ missing }} 个引用的对象已不存在</span>
    </template>
    <span v-else-if="!dynamic" class="wf-tag wf-tag--warn">没有成员</span>
    <template v-if="dynamic">
      <span class="members-summary__lead">{{ refs.length ? '再按规则收入' : '按规则收入' }}</span>
      <span class="wf-secondary" :title="sources.note">{{ sources.text }}</span>
      <span v-if="members.include" class="wf-secondary">
        包含 <code class="members-summary__re">{{ members.include }}</code>
      </span>
      <span v-if="members.exclude" class="wf-secondary">
        排除 <code class="members-summary__re">{{ members.exclude }}</code>
      </span>
      <span v-if="members.maxRate">倍率上限 {{ members.maxRate }} 倍</span>
      <span v-if="members.excludeUnmarked">不收未标明</span>
    </template>
  </span>
</template>

<style scoped>
.members-summary {
  display: inline-flex;
  flex-wrap: wrap;
  align-items: center;
  column-gap: var(--wf-space-2);
  row-gap: var(--wf-space-1);
  min-width: 0;
}

.members-summary > :not(:first-child)::before {
  content: ' · ';
  color: var(--wf-text-3);
}

.members-summary__lead {
  font-weight: var(--wf-weight-medium);
}

.members-summary__re {
  padding: 0 var(--wf-space-1);
  border-radius: var(--wf-radius-sm);
  background: var(--wf-surface-2);
  word-break: break-all;
}
</style>
