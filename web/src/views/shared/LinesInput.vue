<!--
  多行文本 ↔ string[](一行一个):v-model 绑定数组,编辑时按行拆分、去掉首尾空格与空行。
  可传 validate 逐行校验,错误按行号列在下方。用法:<LinesInput v-model="form.urls" label="订阅链接" :validate="validateHttpUrl" placeholder="例如 https://example.com/sub" />
-->
<script setup lang="ts">
import { computed, ref, useId, watch } from 'vue'
import type { Validator } from './validate'

const props = withDefaults(
  defineProps<{
    label: string
    /** 每一行的校验函数;返回原因字符串表示该行不合法。 */
    validate?: Validator
    hint?: string
    placeholder?: string
    rows?: number
    disabled?: boolean
    /** 外部传入的整体错误(如后端返回的),显示在逐行错误之上。 */
    error?: string
  }>(),
  { validate: undefined, hint: undefined, placeholder: undefined, rows: 4, disabled: false, error: undefined },
)
const model = defineModel<string[]>({ default: () => [] })

const uid = useId()
const hintId = `${uid}-hint`
const errorId = `${uid}-error`

const toLines = (arr: string[]) => arr.join('\n')
const parse = (text: string): string[] =>
  text
    .split('\n')
    .map((l) => l.trim())
    .filter((l) => l.length > 0)

// 本地文本保留用户正在敲的原始内容(含空行);边输入边写回数组(表单随即显示有未保存修改),外部变更时再与文本对齐。
// 外部变更可能是换一个新数组，也可能是原地改这个数组（push、splice），所以按内容监听，不只看引用。
const text = ref(toLines(model.value))
watch(
  () => toLines(model.value),
  (lines) => {
    if (parse(text.value).join('\n') !== lines) text.value = lines
  },
)

function commit() {
  const next = parse(text.value)
  if (next.join('\n') !== model.value.join('\n')) model.value = next
}
watch(text, commit)

// 行号按文本框里的实际行数(含空行)计算,用户能直接找到出错的那一行。
const lineErrors = computed(() => {
  const check = props.validate
  if (!check) return []
  const out: { line: number; value: string; reason: string }[] = []
  text.value.split('\n').forEach((raw, i) => {
    const value = raw.trim()
    if (!value) return
    const reason = check(value)
    if (reason) out.push({ line: i + 1, value, reason })
  })
  return out
})

const describedBy = computed(
  () =>
    [props.hint ? hintId : '', props.error || lineErrors.value.length ? errorId : ''].filter(Boolean).join(' ') ||
    undefined,
)
const invalid = computed(() => Boolean(props.error) || lineErrors.value.length > 0)
</script>

<template>
  <div class="wf-field">
    <label :for="uid" class="wf-field__label">{{ label }}</label>
    <textarea
      :id="uid"
      v-model="text"
      class="wf-textarea"
      :rows="rows"
      :placeholder="placeholder"
      :disabled="disabled"
      :aria-invalid="invalid ? 'true' : undefined"
      :aria-describedby="describedBy"
      spellcheck="false"
    ></textarea>
    <p v-if="hint" :id="hintId" class="wf-field__hint">{{ hint }}</p>
    <div v-if="error || lineErrors.length" :id="errorId" class="wf-field__error lines-input__errors">
      <p v-if="error">{{ error }}</p>
      <p v-for="e in lineErrors" :key="e.line">第 {{ e.line }} 行「{{ e.value }}」：{{ e.reason }}</p>
    </div>
  </div>
</template>

<style scoped>
.lines-input__errors {
  display: flex;
  flex-direction: column;
  gap: calc(var(--wf-space-1) / 2);
}
</style>
