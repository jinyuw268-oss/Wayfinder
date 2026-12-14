<!--
  整数输入框:标签、单位、说明、提醒与错误,v-model 绑定数字。可选字段留空时值为 undefined;
  必填字段留空或写的不是整数时值为 NaN,保存前由表单校验拦下(Number.isInteger 不通过)。输入框保留用户正在敲的原文。
  用法:<IntField v-model="form.timeoutMs" label="测速超时" unit="毫秒" :hint="timeoutHint" :error="errors.timeoutMs" />
-->
<script setup lang="ts" generic="T extends number | undefined">
import { computed, ref, useId, watch } from 'vue'

const props = withDefaults(
  defineProps<{
    label: string
    /** 单位,显示在输入框右侧。 */
    unit?: string
    hint?: string
    /** 不拦保存的提醒(如数值组合不合常理),显示在说明下方。 */
    warning?: string
    error?: string
    /** 允许留空(值为 undefined)。 */
    optional?: boolean
    disabled?: boolean
    placeholder?: string
  }>(),
  {
    unit: undefined,
    hint: undefined,
    warning: undefined,
    error: undefined,
    optional: false,
    disabled: false,
    placeholder: undefined,
  },
)
const model = defineModel<T>({ required: true })

const uid = useId()
const unitId = `${uid}-unit`
const hintId = `${uid}-hint`
const warnId = `${uid}-warn`
const errorId = `${uid}-error`
const describedBy = computed(
  () =>
    [props.unit ? unitId : '', props.hint ? hintId : '', props.warning ? warnId : '', props.error ? errorId : '']
      .filter(Boolean)
      .join(' ') || undefined,
)

const show = (v: number | undefined) => (v === undefined || Number.isNaN(v) ? '' : String(v))
const read = (s: string): number | undefined => {
  const t = s.trim()
  if (t === '') return props.optional ? undefined : Number.NaN
  return /^-?\d+$/.test(t) ? Number(t) : Number.NaN
}

const text = ref(show(model.value))
watch(model, (v) => {
  if (!Object.is(read(text.value), v)) text.value = show(v)
})

function onInput(ev: Event) {
  text.value = (ev.target as HTMLInputElement).value
  model.value = read(text.value) as T
}
</script>

<template>
  <div class="wf-field">
    <label :for="uid" class="wf-field__label">{{ label }}</label>
    <div class="int-field">
      <input
        :id="uid"
        :value="text"
        type="text"
        inputmode="numeric"
        autocomplete="off"
        spellcheck="false"
        class="wf-input wf-num"
        :placeholder="placeholder"
        :disabled="disabled"
        :aria-invalid="error ? 'true' : undefined"
        :aria-describedby="describedBy"
        @input="onInput"
      />
      <span v-if="unit" :id="unitId" class="int-field__unit wf-secondary">{{ unit }}</span>
    </div>
    <p v-if="hint" :id="hintId" class="wf-field__hint">{{ hint }}</p>
    <p v-if="warning" :id="warnId" class="wf-field__hint int-field__warn">{{ warning }}</p>
    <p v-if="error" :id="errorId" class="wf-field__error">{{ error }}</p>
  </div>
</template>

<style scoped>
.int-field {
  display: flex;
  align-items: center;
  gap: var(--wf-space-2);
}

.int-field .wf-input {
  flex: 1;
  min-width: 0;
}

.int-field__unit {
  flex: none;
  font-size: var(--wf-text-sm);
}

.int-field__warn {
  color: var(--wf-warn);
}
</style>
