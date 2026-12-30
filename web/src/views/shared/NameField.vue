<script setup lang="ts">
import { computed } from 'vue'

const value = defineModel<string>({ required: true })
const props = defineProps<{ id: string; hint?: string; error?: string; autofocus?: boolean }>()
const describedBy = computed(() => {
  const ids = []
  if (props.hint) ids.push(props.id + '-hint')
  if (props.error) ids.push(props.id + '-error')
  return ids.join(' ') || undefined
})
</script>
<template>
  <div class="wf-field">
    <label :for="id" class="wf-field__label">名称</label>
    <input
      :id="id"
      v-model="value"
      type="text"
      class="wf-input"
      autocomplete="off"
      :autofocus="autofocus"
      :aria-invalid="error ? 'true' : undefined"
      :aria-describedby="describedBy"
    />
    <p v-if="hint" :id="id + '-hint'" class="wf-field__hint">{{ hint }}</p>
    <p v-if="error" :id="id + '-error'" class="wf-field__error">{{ error }}</p>
  </div>
</template>
