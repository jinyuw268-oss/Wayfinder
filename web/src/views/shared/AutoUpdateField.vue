<!--
  编辑定时自动更新(AutoUpdate):开关 + 每天 HH:MM / 每隔 N 分钟。时刻按面板时区。
  用法:<AutoUpdateField v-model="form.autoUpdate" label="自动更新" :min-interval-min="10" />;
  min-interval-min 是按间隔更新的最短间隔(分钟),与后端的下限一致;文案用同目录导出的 describeAutoUpdate。
-->
<script setup lang="ts">
import { computed, useId } from 'vue'
import type { AutoUpdate, UpdateMode } from '@/api'
import { updateModeValues } from '@/api'
import SwitchRow from './SwitchRow.vue'
import { validateAutoUpdate } from './autoUpdate'

const props = withDefaults(
  defineProps<{
    label?: string
    disabled?: boolean
    minIntervalMin?: number
    /** 外面给的错误(如保存失败时后端指出这一项的原因):本地校验没问题时显示在当前输入框下方,关闭时显示在开关下方。 */
    error?: string
  }>(),
  { label: '自动更新', disabled: false, minIntervalMin: 1, error: undefined },
)
const model = defineModel<AutoUpdate>({ required: true })

const uid = useId()
const modeLabel: Record<UpdateMode, string> = { daily: '每天定时', interval: '按间隔' }

function patch(part: Partial<AutoUpdate>) {
  model.value = { ...model.value, ...part }
}

/** 当前方式下那个输入框的错误(只显示一种方式的输入框):先本地校验,再外面给的。 */
const shownError = computed(() => validateAutoUpdate(model.value, props.minIntervalMin) ?? props.error)

const enabled = computed({
  get: () => model.value.enabled,
  set: (v: boolean) => patch({ enabled: v }),
})

const intervalMin = computed({
  get: () => model.value.intervalMin ?? 0,
  set: (v) => patch({ intervalMin: Number.isFinite(v) && v > 0 ? Math.floor(v) : undefined }),
})
</script>

<template>
  <fieldset class="auto-update" :disabled="disabled">
    <SwitchRow v-model="enabled" :title="label" :disabled="disabled" />
    <!-- 关闭时下面的输入框不显示,外面给的错误(如已填的时刻写法不对)写在开关下方。 -->
    <p v-if="!model.enabled && error" :id="`${uid}-off-error`" class="wf-field__error">{{ error }}</p>

    <div v-if="model.enabled" class="auto-update__body">
      <div class="wf-field">
        <label :for="`${uid}-mode`" class="wf-field__label">方式</label>
        <select
          :id="`${uid}-mode`"
          class="wf-select"
          :value="model.mode"
          @change="patch({ mode: ($event.target as HTMLSelectElement).value as UpdateMode })"
        >
          <option v-for="m in updateModeValues" :key="m" :value="m">{{ modeLabel[m] }}</option>
        </select>
      </div>

      <div v-if="model.mode === 'daily'" class="wf-field">
        <label :for="`${uid}-at`" class="wf-field__label">时刻（面板时区）</label>
        <input
          :id="`${uid}-at`"
          type="time"
          class="wf-input"
          :value="model.at ?? ''"
          :aria-invalid="shownError ? 'true' : undefined"
          :aria-describedby="shownError ? `${uid}-at-error` : undefined"
          @change="patch({ at: ($event.target as HTMLInputElement).value })"
        />
        <p v-if="shownError" :id="`${uid}-at-error`" class="wf-field__error">{{ shownError }}</p>
      </div>

      <div v-else class="wf-field">
        <label :for="`${uid}-interval`" class="wf-field__label">间隔（分钟）</label>
        <input
          :id="`${uid}-interval`"
          v-model.number="intervalMin"
          type="number"
          :min="minIntervalMin"
          step="1"
          class="wf-input"
          :aria-invalid="shownError ? 'true' : undefined"
          :aria-describedby="`${uid}-interval-hint${shownError ? ` ${uid}-interval-error` : ''}`"
        />
        <p :id="`${uid}-interval-hint`" class="wf-field__hint">不少于 {{ minIntervalMin }} 分钟。</p>
        <p v-if="shownError" :id="`${uid}-interval-error`" class="wf-field__error">{{ shownError }}</p>
      </div>
    </div>
  </fieldset>
</template>

<style scoped>
.auto-update {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-3);
  margin: 0;
  padding: 0;
  border: none;
}

.auto-update__toggle {
  display: flex;
  align-items: center;
  gap: var(--wf-space-2);
}

.auto-update__body {
  display: grid;
  gap: var(--wf-space-3);
  grid-template-columns: repeat(auto-fit, minmax(180px, 1fr));
}
</style>
