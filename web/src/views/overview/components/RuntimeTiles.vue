<!-- 概览底部:当前连接数、测速排队(三档的运行与排队)、面板运行时长;快照说明某项读不到时那一块只显示原因。 -->
<script setup lang="ts">
import { computed } from 'vue'
import { RouterLink } from 'vue-router'
import { ArrowRight } from '@lucide/vue'
import { probePriorityValues, type OverviewSnapshot } from '@/api'
import { formatDuration, probePriority } from '@/styles/semantic'
import ReasonNote from './ReasonNote.vue'

const props = defineProps<{ snapshot: OverviewSnapshot; panelUptimeSec: number }>()

const errors = computed(() => props.snapshot.errors ?? {})
</script>

<template>
  <div class="tiles">
    <section class="wf-card" aria-labelledby="overview-connections-title">
      <header class="wf-card__header">
        <h2 id="overview-connections-title" class="wf-card__title">连接</h2>
        <span class="wf-spacer" />
        <RouterLink :to="{ name: 'connections' }" class="tile__link">
          查看连接
          <ArrowRight :size="14" aria-hidden="true" />
        </RouterLink>
      </header>
      <ReasonNote v-if="errors.connections" :reason="errors.connections" />
      <template v-else>
        <p class="tile__value wf-num">{{ snapshot.connections }}</p>
        <p class="tile__hint">当前活动连接</p>
      </template>
    </section>

    <section class="wf-card" aria-labelledby="overview-probes-title">
      <header class="wf-card__header">
        <h2 id="overview-probes-title" class="wf-card__title">测速排队</h2>
      </header>
      <ReasonNote v-if="errors.probes" :reason="errors.probes" />
      <template v-else>
        <p class="tile__summary wf-num">
          运行 <strong>{{ snapshot.probes.running }}</strong> · 排队 <strong>{{ snapshot.probes.queued }}</strong>
        </p>
        <div class="wf-table-wrap">
          <table class="wf-table">
            <thead>
              <tr>
                <th scope="col">档位</th>
                <th scope="col" class="tile__num">运行</th>
                <th scope="col" class="tile__num">排队</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="p in probePriorityValues" :key="p">
                <th scope="row" class="tile__tier" :title="probePriority[p].hint">{{ probePriority[p].label }}</th>
                <td class="tile__num wf-num">{{ snapshot.probes[p].running }}</td>
                <td class="tile__num wf-num">{{ snapshot.probes[p].queued }}</td>
              </tr>
            </tbody>
          </table>
        </div>
      </template>
    </section>

    <section class="wf-card" aria-labelledby="overview-panel-title">
      <header class="wf-card__header">
        <h2 id="overview-panel-title" class="wf-card__title">面板</h2>
      </header>
      <p class="tile__value tile__value--text wf-num">{{ formatDuration(panelUptimeSec) }}</p>
      <p class="tile__hint">面板进程已运行</p>
    </section>
  </div>
</template>

<style scoped>
.tiles {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: var(--wf-space-3);
  min-width: 0;
}

@media (max-width: 699px) {
  .tiles {
    grid-template-columns: 1fr;
  }
}

.tile__link {
  display: inline-flex;
  align-items: center;
  gap: var(--wf-space-1);
  font-size: var(--wf-text-sm);
}

.tile__value {
  font-size: var(--wf-text-hero);
  overflow-wrap: anywhere;
  font-weight: var(--wf-weight-bold);
  line-height: var(--wf-leading-tight);
}

.tile__value--text {
  font-size: var(--wf-text-xl);
}

.tile__hint {
  margin-top: var(--wf-space-1);
  font-size: var(--wf-text-xs);
  color: var(--wf-text-3);
}

.tile__summary {
  margin-bottom: var(--wf-space-2);
  color: var(--wf-text-2);
}

.tile__summary strong {
  color: var(--wf-text);
}

.tile__tier {
  color: var(--wf-text-2);
}

.tile__num {
  text-align: right;
}
</style>
