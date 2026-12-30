<script setup lang="ts">
import NameField from './NameField.vue'
import ColorPicker from './ColorPicker.vue'

const name = defineModel<string>('name', { required: true })
const color = defineModel<number>('color')
defineProps<{ nameId: string; error?: string; markNumber?: number }>()
</script>
<template>
  <NameField :id="nameId" v-model="name" :error="error" hint="不能与节点、组或链重名。" />
  <div v-if="color !== undefined" class="wf-field">
    <span class="wf-field__label">线路颜色</span>
    <p class="wf-field__hint">
      {{ markNumber === undefined ? '编号保存后分配，不能改。' : `编号 ${markNumber}，不能改。` }}
    </p>
    <ColorPicker v-model="color" />
  </div>
</template>
