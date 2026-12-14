<!--
  分段单选:一组互斥选项排成一行(原生 radio,方向键切换),legend 作组标签。
  组说明(如所选项的局限)写在页面里,把它的 id 用 aria-describedby 传给本组件(落到根元素 fieldset 上)。
  选项文字本身已说明用途时可加 hide-legend:legend 只给读屏软件,不占版面,仍是这组选项的名称。
  用法:<SegmentedRadio v-model="mode" legend="发起方式" :options="modeOptions" :disabled="busy" :aria-describedby="limitId" />
-->
<script setup lang="ts" generic="T extends string">
import { useId } from 'vue'

withDefaults(
  defineProps<{
    legend: string
    options: readonly { value: T; label: string }[]
    disabled?: boolean
    /** 为真时 legend 视觉隐藏,只给读屏软件。 */
    hideLegend?: boolean
    /** 选中项用强调色填满，一眼能看出选了哪一项。 */
    solid?: boolean
  }>(),
  { disabled: false, hideLegend: false, solid: false },
)
const model = defineModel<T>({ required: true })

const name = useId()
</script>

<template>
  <fieldset class="seg" :disabled="disabled">
    <legend :class="hideLegend ? 'wf-sr-only' : 'seg__legend wf-field__label'">{{ legend }}</legend>
    <div class="seg__track">
      <label
        v-for="o in options"
        :key="o.value"
        class="seg__item"
        :class="{ 'seg__item--on': model === o.value, 'seg__item--solid': solid && model === o.value }"
      >
        <input v-model="model" type="radio" class="seg__input" :name="name" :value="o.value" />
        <span>{{ o.label }}</span>
      </label>
    </div>
  </fieldset>
</template>

<style scoped>
.seg {
  min-width: 0;
  margin: 0;
  padding: 0;
  border: 0;
}

.seg__legend {
  margin-bottom: var(--wf-space-1);
  padding: 0;
}

.seg__track {
  display: inline-flex;
  flex-wrap: wrap;
  gap: var(--wf-space-1);
  max-width: 100%;
  padding: var(--wf-space-1);
  border: var(--wf-border-width) solid var(--wf-border);
  border-radius: var(--wf-radius-md);
  background: var(--wf-surface-2);
}

.seg__item {
  position: relative;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-height: var(--wf-control-height-sm);
  padding: 0 var(--wf-space-3);
  border-radius: var(--wf-radius-sm);
  color: var(--wf-text-2);
  font-size: var(--wf-text-sm);
  font-weight: var(--wf-weight-medium);
  white-space: nowrap;
  cursor: pointer;
  transition: background var(--wf-duration-fast) var(--wf-ease);
}

.seg__item:not(.seg__item--on):hover {
  color: var(--wf-text);
}

/* 选中项:浮起的底块加强调色文字,不只靠底色区分。 */
.seg__item--on {
  background: var(--wf-surface);
  color: var(--wf-accent-text);
  box-shadow: var(--wf-shadow-sm);
}

.seg__item--solid {
  background: var(--wf-accent);
  color: var(--wf-on-accent);
}

.seg__item:has(.seg__input:focus-visible) {
  box-shadow: var(--wf-focus-ring);
}

.seg__input {
  position: absolute;
  inset: 0;
  margin: 0;
  opacity: 0;
  cursor: inherit;
}

.seg:disabled .seg__item {
  opacity: 0.55;
  cursor: not-allowed;
}
</style>
