<!-- 首次设置访问密码(/setup):设好即自动登录并进入概览;整页 bare 布局,自行处理鉴权状态读取失败。 -->
<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { api } from '@/api'
import { refreshSession } from '@/composables/useSession'
import ErrorState from '@/components/ErrorState.vue'
import LoadingState from '@/components/LoadingState.vue'
import {
  PASSWORD_MAX_CHARS,
  PASSWORD_MIN_CHARS,
  PasswordField,
  describeError,
  useAction,
  validatePasswordRule,
} from '@/views/shared'
import AuthCard from './components/AuthCard.vue'
import { useSessionGate } from './components/useSessionGate'

const router = useRouter()
const gate = useSessionGate()

const password = ref('')
const confirm = ref('')
const attempted = ref(false)
/** 设密请求已成功:不再显示表单,读到新的登录状态后进入概览。 */
const done = ref(false)
/** 设密请求成功了,重新读取到的却仍是未设置密码。 */
const notSaved = ref(false)

const pwError = computed(() => {
  if (!attempted.value) return undefined
  if (!password.value) return '请设置访问密码。'
  return validatePasswordRule(password.value)
})
const confirmError = computed(() => {
  if (!attempted.value) return undefined
  if (!confirm.value) return '请再次输入密码。'
  if (confirm.value !== password.value) return '两次输入的密码不一致。'
  return undefined
})
const valid = computed(() => !validatePasswordRule(password.value) && confirm.value === password.value)
const passwordHint = `${PASSWORD_MIN_CHARS}–${PASSWORD_MAX_CHARS} 个字符，不能全是空白；用于以后登录面板。`

const submit = useAction((body: { password: string }) => api.authSetup(body), { success: false, failure: false })

async function onSubmit() {
  attempted.value = true
  if (!valid.value || submit.busy.value) return
  notSaved.value = false
  const r = await submit.run({ password: password.value })
  if (r.ok) done.value = true
  // 成功:读到新的登录状态后由下面的 watch 进入概览。
  // 失败:密码可能已在别的标签页或设备上设过,重新读取状态,watch 会转去登录页。
  void refreshSession()
}

// 已设过密码的,交回登录 / 概览(通常路由守卫已处理;鉴权状态当时读不到才会落到这里)。
watch(
  () => gate.state.value,
  (s) => {
    if (!s) return
    // 设密成功后重新读到的仍是未设密码时,恢复表单,不停在「正在进入」,并在表单上方说明。
    if (!s.passwordSet) {
      if (done.value) notSaved.value = true
      done.value = false
    } else void router.replace(s.authenticated ? { name: 'overview' } : { name: 'login' })
  },
  { immediate: true },
)

const needsSetup = computed(() => gate.state.value && !gate.state.value.passwordSet)
</script>

<template>
  <AuthCard description="首次使用网页面板，请设置访问密码。若已绑定手机，设密后需重新验证。">
    <ErrorState
      v-if="gate.error.value && !gate.state.value"
      :error="gate.error.value"
      :retry-in-ms="gate.retryInMs.value"
      @retry="gate.retryNow"
    />
    <div v-else-if="done && gate.error.value" class="auth-session">
      <ErrorState :error="gate.error.value" :retry-in-ms="gate.retryInMs.value" compact @retry="gate.retryNow" />
      <p class="auth-session__note wf-secondary">密码已设置。正在确认。确认后进入。</p>
    </div>
    <LoadingState v-else-if="done || !needsSetup" :label="done ? '正在进入…' : '正在读取…'" />
    <form v-else class="auth-form" novalidate @submit.prevent="onSubmit">
      <div v-if="gate.error.value" class="auth-session">
        <ErrorState :error="gate.error.value" :retry-in-ms="gate.retryInMs.value" compact @retry="gate.retryNow" />
        <p class="auth-session__note wf-secondary">读取失败。下面用上次的状态。</p>
      </div>
      <div v-if="notSaved" class="wf-banner wf-banner--warn" role="alert">
        请求已成功。重新读取仍未设密码。请再设置一次。仍如此就检查面板服务。
      </div>
      <PasswordField
        v-model="password"
        label="访问密码"
        autocomplete="new-password"
        autofocus
        :disabled="submit.busy.value"
        :error="pwError"
        :hint="passwordHint"
      />
      <PasswordField
        v-model="confirm"
        label="确认密码"
        autocomplete="new-password"
        :disabled="submit.busy.value"
        :error="confirmError"
      />
      <div v-if="submit.error.value" class="wf-banner wf-banner--danger" role="alert">
        {{ describeError(submit.error.value) }}
      </div>
      <button type="submit" class="wf-btn wf-btn--primary auth-form__submit" :disabled="submit.busy.value">
        {{ submit.busy.value ? '设置中…' : '设置密码并进入' }}
      </button>
    </form>
  </AuthCard>
</template>

<style scoped>
.auth-form {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-4);
}

.auth-session {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-1);
}

.auth-session__note {
  font-size: var(--wf-text-xs);
}

.auth-form__submit {
  width: 100%;
}
</style>
