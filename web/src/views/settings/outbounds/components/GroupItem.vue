<!--
  节点组列表的一项:名称、类型、是否在代理页显示、成员概要(故障转移列出各页签与挑选方式)、测速参数概要;
  右上角编辑与删除,删除失败的原因(如仍被引用)留在这一项下方。
-->
<script setup lang="ts">
import { computed } from 'vue'
import { EyeOff, Pencil, Trash2, X } from '@lucide/vue'
import type { Group } from '@/api'
import { groupType, laneMode } from '@/styles/semantic'
import LineMark from '@/views/shared/LineMark.vue'
import { markFromLine } from '@/views/shared/marks'
import MembersSummary from './MembersSummary.vue'
import { describeProbe } from './groupForm'

const props = defineProps<{ group: Group; deleting?: boolean; deleteError?: string }>()
defineEmits<{ edit: []; delete: []; dismissError: [] }>()

const lanes = computed(() => props.group.lanes ?? [])
const mark = computed(() => markFromLine(props.group.mark, 'group'))
</script>

<template>
  <article class="group-item">
    <header class="group-item__head">
      <div class="group-item__title">
        <LineMark :kind="mark.kind" :color="mark.color" :number="mark.number" />
        <h3 class="group-item__name">{{ group.name }}</h3>
        <span class="wf-tag">{{ groupType[group.type] }}</span>
      </div>
      <span v-if="group.hidden" class="wf-tag" title="代理页不列出。分流和其他组仍可引用。">
        <EyeOff :size="12" aria-hidden="true" />不在代理页显示
      </span>
      <span class="wf-spacer" />
      <div class="group-item__actions">
        <button type="button" class="wf-btn wf-btn--sm" :aria-label="`编辑「${group.name}」`" @click="$emit('edit')">
          <Pencil :size="14" aria-hidden="true" />编辑
        </button>
        <button
          type="button"
          class="wf-btn wf-btn--sm wf-btn--danger"
          :disabled="deleting"
          :aria-label="`删除「${group.name}」`"
          @click="$emit('delete')"
        >
          <Trash2 :size="14" aria-hidden="true" />{{ deleting ? '删除中…' : '删除' }}
        </button>
      </div>
    </header>
    <dl class="group-item__facts">
      <template v-if="group.type === 'failover'">
        <dt>页签</dt>
        <dd>
          <span class="group-item__lead">{{ lanes.length }} 个，按顺序使用</span>
          <ol class="group-item__lanes">
            <li v-for="(lane, i) in lanes" :key="i" class="group-item__lane">
              <span class="wf-num wf-muted group-item__lane-no">{{ i + 1 }}.</span>
              <div class="group-item__lane-body">
                <span class="group-item__lane-head">
                  <span class="group-item__lane-name">{{ lane.name || `页签 ${i + 1}` }}</span>
                  <span class="wf-tag">{{ laneMode[lane.mode] }}</span>
                </span>
                <MembersSummary :members="lane.members" />
              </div>
            </li>
          </ol>
        </dd>
      </template>
      <template v-else>
        <dt>成员</dt>
        <dd><MembersSummary :members="group.members" /></dd>
      </template>
      <dt>测速</dt>
      <dd class="group-item__probe">{{ describeProbe(group.probe, group.type) }}</dd>
    </dl>
    <div v-if="deleteError" class="wf-banner wf-banner--danger group-item__error" role="alert">
      <span class="group-item__error-text">删除失败：{{ deleteError }}</span>
      <button
        type="button"
        class="wf-btn wf-btn--ghost wf-btn--icon wf-btn--sm"
        aria-label="关闭这条提示"
        @click="$emit('dismissError')"
      >
        <X :size="14" aria-hidden="true" />
      </button>
    </div>
  </article>
</template>

<style scoped>
.group-item {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-2);
  min-width: 0;
  padding: var(--wf-space-1) 0;
}

.group-item__head {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--wf-space-2);
  min-width: 0;
}

.group-item__name {
  min-width: 0;
  font-size: var(--wf-text-md);
  overflow-wrap: anywhere;
}

.group-item__title {
  display: flex;
  align-items: center;
  gap: var(--wf-space-2);
  min-width: 0;
}

.group-item__actions {
  display: flex;
  gap: var(--wf-space-2);
}

@media (max-width: 699px) {
  .group-item__head {
    align-items: stretch;
  }

  .group-item__title {
    flex: 1 1 100%;
    flex-wrap: nowrap;
  }

  .group-item__name {
    flex: 1;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .group-item__actions {
    width: 100%;
  }
}

.group-item__facts {
  display: grid;
  grid-template-columns: auto minmax(0, 1fr);
  gap: var(--wf-space-1) var(--wf-space-3);
  margin: 0;
  font-size: var(--wf-text-sm);
}

.group-item__facts dt {
  color: var(--wf-text-3);
  white-space: nowrap;
}

.group-item__facts dd {
  margin: 0;
  min-width: 0;
}

.group-item__lead {
  font-weight: var(--wf-weight-medium);
}

.group-item__lanes {
  list-style: none;
  margin: var(--wf-space-1) 0 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-1);
}

.group-item__lane {
  display: grid;
  grid-template-columns: auto minmax(0, 1fr);
  align-items: baseline;
  column-gap: var(--wf-space-2);
}

.group-item__lane-body {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--wf-space-1) var(--wf-space-3);
  min-width: 0;
}

.group-item__lane-head {
  display: inline-flex;
  align-items: center;
  gap: var(--wf-space-2);
}

.group-item__lane-name {
  font-weight: var(--wf-weight-medium);
}

.group-item__probe {
  color: var(--wf-text-2);
  overflow-wrap: anywhere;
}

.group-item__error {
  align-items: center;
}

.group-item__error-text {
  flex: 1;
  min-width: 0;
  overflow-wrap: anywhere;
}
</style>
