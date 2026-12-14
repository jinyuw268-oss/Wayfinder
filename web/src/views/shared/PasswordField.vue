<!--
  密码输入框:默认隐藏内容,可切换明文显示;autocomplete 由使用方指定(登录用 current-password,设置新密码用 new-password)。
  用于登录、设置与修改访问密码;接口密钥一类用 SecretField(等宽字体,不让浏览器自动填入保存过的密码)。
  用法:<PasswordField v-model="password" label="访问密码" autocomplete="current-password" :error="errors.password" />
-->
<script setup lang="ts">
import { computed, onMounted, ref, useId } from 'vue'
import { Eye, EyeOff } from '@lucide/vue'

const props = withDefaults(
  defineProps<{
    label: string
    /** new-password(设置新密码、确认密码、密钥)或 current-password(登录)。 */
    autocomplete: 'new-password' | 'current-password'
    autofocus?: boolean
    disabled?: boolean
    error?: string
    hint?: string
    /** 用等宽字体显示(密钥类,方便分辨 0 与 O、1 与 l)。 */
    mono?: boolean
  }>(),
  { autofocus: false, disabled: false, error: undefined, hint: undefined, mono: false },
)
const model = defineModel<string>({ required: true })

const uid = useId()
const hintId = `${uid}-hint`
const errorId = `${uid}-error`
const describedBy = computed(
  () => [props.hint ? hintId : '', props.error ? errorId : ''].filter(Boolean).join(' ') || undefined,
)
const shown = ref(false)
const input = ref<HTMLInputElement>()

onMounted(() => {
  if (props.autofocus) input.value?.focus()
})
</script>

<template>
  <div class="wf-field">
    <label :for="uid" class="wf-field__label">{{ label }}</label>
    <div class="password-field">
      <input
        :id="uid"
        ref="input"
        v-model="model"
        :type="shown ? 'text' : 'password'"
        class="wf-input password-field__input"
        :class="{ 'wf-mono': mono }"
        :autocomplete="autocomplete"
        autocapitalize="off"
        spellcheck="false"
        :disabled="disabled"
        :aria-invalid="error ? 'true' : undefined"
        :aria-describedby="describedBy"
      />
      <!-- 切换按钮在 Tab 顺序里(输入框之后);名称固定为「显示<标签>」,是否正在显示由 aria-pressed 表示。 -->
      <button
        type="button"
        class="wf-btn wf-btn--ghost wf-btn--icon password-field__toggle"
        :disabled="disabled"
        :aria-label="`显示${label}`"
        :aria-pressed="shown ? 'true' : 'false'"
        @click="shown = !shown"
      >
        <component :is="shown ? EyeOff : Eye" :size="18" aria-hidden="true" />
      </button>
    </div>
    <p v-if="hint" :id="hintId" class="wf-field__hint">{{ hint }}</p>
    <p v-if="error" :id="errorId" class="wf-field__error">{{ error }}</p>
  </div>
</template>

<style scoped>
.password-field {
  position: relative;
  display: flex;
  align-items: center;
}

.password-field__input {
  padding-right: calc(var(--wf-control-height) + var(--wf-space-1));
}

.password-field__toggle {
  position: absolute;
  right: calc(var(--wf-space-1) / 2);
  color: var(--wf-text-3);
}
</style>
