<!--
  密钥输入框(如管理接口密钥):等宽字体,默认隐藏内容,可切换显示;不让浏览器自动填入保存过的密码。说明文字由使用方给出。
  就是 autocomplete="new-password"、等宽字体的 PasswordField。
  用法:<SecretField v-model="form.secret" label="管理接口密钥" :hint="secretHint" :error="errors.secret" />
-->
<script setup lang="ts">
import PasswordField from './PasswordField.vue'

withDefaults(defineProps<{ label: string; hint?: string; error?: string; disabled?: boolean }>(), {
  hint: undefined,
  error: undefined,
  disabled: false,
})
const model = defineModel<string>({ required: true })
</script>

<template>
  <PasswordField
    v-model="model"
    :label="label"
    :hint="hint"
    :error="error"
    :disabled="disabled"
    autocomplete="new-password"
    mono
  />
</template>
