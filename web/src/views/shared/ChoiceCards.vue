<!--
  带说明的卡片单选:一组互斥选项排成卡片网格,每张卡片有标题与一句说明,可带角标(如「推荐」)、可单独禁用。
  原生 radio 放在 fieldset / legend 里,方向键切换;选中的卡片描边、换底色并显示对勾,不只靠颜色区分。
  legend 默认显示为字段标签。hide-legend 让 legend 只留给读屏:页面上已有可见的组标题时用;legend 换一个能和标题区分的名字,如「选择动作」。
  组说明的 id 可以用 aria-describedby 传入(落到根元素 fieldset)。
  用法:<ChoiceCards v-model="form.mode" legend="接管方式" :options="modeOptions" :disabled="saving" />
    options 每项 { value, title, desc?, badge?, disabled? }
-->
<script setup lang="ts" generic="V extends string">
import { useId } from 'vue'
import { Check } from '@lucide/vue'

withDefaults(
  defineProps<{
    legend: string
    options: readonly { value: V; title: string; desc?: string; badge?: string; disabled?: boolean }[]
    disabled?: boolean
    /** legend 只给读屏:页面上已有可见的组标题时用;legend 换一个能和标题区分的名字,如「选择动作」。 */
    hideLegend?: boolean
  }>(),
  { disabled: false, hideLegend: false },
)
const model = defineModel<V>({ required: true })

const name = useId()
</script>

<template>
  <fieldset class="choices" :disabled="disabled">
    <legend :class="hideLegend ? 'wf-sr-only' : 'wf-field__label choices__legend'">{{ legend }}</legend>
    <div class="choices__list">
      <label
        v-for="o in options"
        :key="o.value"
        class="choices__item"
        :class="{ 'choices__item--on': model === o.value, 'choices__item--disabled': o.disabled }"
      >
        <input
          v-model="model"
          type="radio"
          class="choices__radio"
          :name="name"
          :value="o.value"
          :disabled="o.disabled"
        />
        <span class="choices__text">
          <span class="choices__title">
            {{ o.title }}
            <span v-if="o.badge" class="wf-tag wf-tag--ok">{{ o.badge }}</span>
          </span>
          <span v-if="o.desc" class="choices__desc wf-secondary">{{ o.desc }}</span>
        </span>
        <!-- 对勾的位置始终留着,选中前后卡片里的文字不会重新折行。 -->
        <span class="choices__check" :class="{ 'choices__check--on': model === o.value }" aria-hidden="true">
          <Check :size="16" />
        </span>
      </label>
    </div>
  </fieldset>
</template>

<style scoped>
.choices {
  min-width: 0;
  margin: 0;
  padding: 0;
  border: 0;
}

.choices__legend {
  margin-bottom: var(--wf-space-2);
  padding: 0;
}

/* 卡片按最小宽度自动排列:宽处并排,窄处一行一张。 */
.choices__list {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(100%, calc(var(--wf-space-10) * 5)), 1fr));
  gap: var(--wf-space-2);
}

.choices__item {
  display: flex;
  align-items: flex-start;
  gap: var(--wf-space-2);
  min-width: 0;
  padding: var(--wf-space-2) var(--wf-space-3);
  border: var(--wf-border-width) solid var(--wf-border-strong);
  border-radius: var(--wf-radius-md);
  background: var(--wf-surface);
  cursor: pointer;
  transition:
    border-color var(--wf-duration-fast) var(--wf-ease),
    background var(--wf-duration-fast) var(--wf-ease);
}

.choices:not(:disabled) .choices__item:not(.choices__item--on, .choices__item--disabled):hover {
  background: var(--wf-surface-hover);
}

.choices__item--on {
  border-color: var(--wf-accent);
  background: var(--wf-accent-soft);
}

.choices__item:has(.choices__radio:focus-visible) {
  box-shadow: var(--wf-focus-ring);
}

.choices__radio {
  flex: none;
  margin: var(--wf-space-1) 0 0;
  accent-color: var(--wf-accent);
}

/* 焦点环画在整张卡片上,radio 自己不再画。 */
.choices__radio:focus-visible {
  box-shadow: none;
}

.choices__text {
  display: flex;
  flex: 1;
  flex-direction: column;
  gap: calc(var(--wf-space-1) / 2);
  min-width: 0;
}

.choices__title {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--wf-space-1) var(--wf-space-2);
  font-weight: var(--wf-weight-medium);
}

.choices__desc {
  font-size: var(--wf-text-sm);
}

/* 对勾与标题第一行居中对齐:容器高度等于一行文字的行高。 */
.choices__check {
  flex: none;
  display: inline-flex;
  align-items: center;
  height: calc(1em * var(--wf-leading));
  color: var(--wf-accent-text);
  visibility: hidden;
}

.choices__check--on {
  visibility: visible;
}

.choices:disabled .choices__item,
.choices__item--disabled {
  opacity: 0.55;
  cursor: not-allowed;
}
</style>
