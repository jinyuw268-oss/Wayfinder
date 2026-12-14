<!-- 路径的附加说明列表:认识的说明码显示文字(参数已按含义写进文字),不认识的原样显示码与参数。 -->
<script setup lang="ts">
import { computed } from 'vue'
import { Info, TriangleAlert } from '@lucide/vue'
import type { TraceNote, TraceNoteCode } from '@/api'
import CopyHelp from '@/views/shared/CopyHelp.vue'
import { describeNotes } from '../notes'

const props = withDefaults(defineProps<{ notes?: readonly TraceNote[]; hide?: readonly TraceNoteCode[] }>(), {
  notes: () => [],
  hide: () => [],
})

const items = computed(() => describeNotes(props.notes, props.hide))
</script>

<template>
  <section v-if="items.length" class="trace-notes">
    <h3 class="trace-notes__title">附加说明</h3>
    <ul class="trace-notes__list">
      <li v-for="n in items" :key="n.key" class="trace-notes__item">
        <component
          :is="n.tone === 'warn' ? TriangleAlert : Info"
          :size="16"
          class="trace-notes__icon"
          :class="`trace-notes__icon--${n.tone}`"
          aria-hidden="true"
        />
        <span class="trace-notes__text">
          <template v-if="n.text">{{ n.text }}</template>
          <CopyHelp v-if="n.help" :text="n.help" />
          <code v-else class="trace-notes__code">{{ n.code }}</code>
          <span v-for="[k, v] in n.params" :key="k" class="trace-notes__param wf-mono">{{ k }}={{ v }}</span>
        </span>
      </li>
    </ul>
  </section>
</template>

<style scoped>
.trace-notes {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-2);
  padding-top: var(--wf-space-3);
  border-top: var(--wf-border-width) solid var(--wf-border);
}

.trace-notes__title {
  font-size: var(--wf-text-sm);
  color: var(--wf-text-2);
}

.trace-notes__list {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-2);
  margin: 0;
  padding: 0;
  list-style: none;
}

.trace-notes__item {
  display: flex;
  align-items: flex-start;
  gap: var(--wf-space-2);
  font-size: var(--wf-text-sm);
}

.trace-notes__icon {
  flex: none;
  margin-top: var(--wf-space-1);
  color: var(--wf-info);
}

.trace-notes__icon--warn {
  color: var(--wf-warn);
}

.trace-notes__text {
  min-width: 0;
  overflow-wrap: anywhere;
}

.trace-notes__code {
  font-weight: var(--wf-weight-medium);
}

.trace-notes__param {
  margin-left: var(--wf-space-2);
  color: var(--wf-text-3);
}
</style>
