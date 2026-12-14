<!-- 多行内容输入(节点链接、订阅文本或配置文件内容):文本框,可从本地文件读入。v-model 绑定字符串。 -->
<script setup lang="ts">
import { computed, ref, useId } from 'vue'
import { FileUp } from '@lucide/vue'

const props = withDefaults(
  defineProps<{
    label: string
    hint?: string
    error?: string
    placeholder?: string
    rows?: number
    disabled?: boolean
  }>(),
  { hint: undefined, error: undefined, placeholder: undefined, rows: 8, disabled: false },
)
const model = defineModel<string>({ required: true })
const emit = defineEmits<{ file: [name: string] }>()

/** 读入文件的上限;订阅文本与配置文件远小于它,超出多半是选错了文件。 */
const MAX_MB = 10

const uid = useId()
const hintId = `${uid}-hint`
const errorId = `${uid}-error`
const picker = ref<HTMLInputElement>()
const readError = ref<string>()
const reading = ref(false)

const shownError = computed(() => props.error ?? readError.value)
const describedBy = computed(
  () => [props.hint ? hintId : '', shownError.value ? errorId : ''].filter(Boolean).join(' ') || undefined,
)

async function onPick(ev: Event) {
  const input = ev.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (!file) return
  readError.value = undefined
  if (file.size > MAX_MB * 1024 * 1024) {
    readError.value = `「${file.name}」超过 ${MAX_MB} MB，请确认选对了文件`
    return
  }
  reading.value = true
  try {
    model.value = await file.text()
    emit('file', file.name)
  } catch (e) {
    readError.value = `读取「${file.name}」失败：${e instanceof Error ? e.message : String(e)}`
  } finally {
    reading.value = false
  }
}
</script>

<template>
  <div class="wf-field">
    <div class="content-field__head">
      <label :for="uid" class="wf-field__label">{{ label }}</label>
      <button type="button" class="wf-btn wf-btn--sm" :disabled="disabled || reading" @click="picker?.click()">
        <FileUp :size="14" aria-hidden="true" />
        {{ reading ? '正在读取…' : '从文件读入' }}
      </button>
      <input ref="picker" type="file" hidden @change="onPick" />
    </div>
    <textarea
      :id="uid"
      v-model="model"
      class="wf-textarea wf-mono"
      :rows="rows"
      :placeholder="placeholder"
      :disabled="disabled"
      :aria-invalid="shownError ? 'true' : undefined"
      :aria-describedby="describedBy"
      spellcheck="false"
      autocomplete="off"
    ></textarea>
    <p v-if="hint" :id="hintId" class="wf-field__hint">{{ hint }}</p>
    <p v-if="shownError" :id="errorId" class="wf-field__error">{{ shownError }}</p>
  </div>
</template>

<style scoped>
.content-field__head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--wf-space-2);
}
</style>
