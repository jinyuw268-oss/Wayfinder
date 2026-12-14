<!-- 登录(/login):整页 bare 布局;处理 401 密码错误、429 限流倒计时与账户锁定提示,自行处理鉴权状态读取失败。 -->
<script setup lang="ts">
import { computed, ref, shallowRef, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api, type ApiError } from '@/api'
import { refreshSession } from '@/composables/useSession'
import ErrorState from '@/components/ErrorState.vue'
import LoadingState from '@/components/LoadingState.vue'
import { PasswordField, describeError, formatDateTime, retryAfterSec, useAction, useNow } from '@/views/shared'
import AuthCard from './components/AuthCard.vue'
import { useSessionGate } from './components/useSessionGate'

const route = useRoute()
const router = useRouter()
const gate = useSessionGate()

const password = ref('')
const attempted = ref(false)
/** 登录请求已成功,正在读取新的登录状态(读不到时上方说明原因并自动重试)。 */
const loggedIn = ref(false)
/** 登录请求成功了,重新读取到的却仍是未登录(浏览器可能没有保存会话 Cookie)。 */
const notKept = ref(false)
/** 最近一次登录失败的原因;429 带等待秒数时改用下面的倒计时显示。 */
const failure = shallowRef<ApiError>()

// 429 的等待只按返回的相对秒数(retryAfterSec)在本机计时。服务器给的解锁时刻只用来显示,
// 不拿它和本机时钟比较,设备与浏览器的时钟不一致时也不会多禁用按钮。
const now = useNow(1000)
const wait = shallowRef<{ until: number; sec: number }>()
const waitSec = computed(() => {
  const w = wait.value
  return w ? Math.min(w.sec, Math.max(0, Math.ceil((w.until - now.value) / 1000))) : 0
})
const waitOver = computed(() => wait.value !== undefined && waitSec.value === 0)

/** 服务器记录的解锁时刻(按本地时间显示);正在按 429 倒计时时不再显示。 */
const lockedUntilText = computed(() => {
  const t = gate.state.value?.lockedUntil
  if (!t || wait.value) return ''
  const s = formatDateTime(t)
  return s === '—' ? '' : s
})

const pwError = computed(() => (attempted.value && !password.value ? '请输入访问密码。' : undefined))

/** 含控制字符(U+0000–U+001F、U+007F)。 */
function hasControlChar(s: string): boolean {
  for (let i = 0; i < s.length; i++) {
    const c = s.charCodeAt(i)
    if (c < 0x20 || c === 0x7f) return true
  }
  return false
}

/** 登录后回到的站内地址(保留查询串与 #);不是本站地址(//host、/\host、含控制字符等)时回概览。 */
function redirectTarget(): string | { name: 'overview' } {
  const overview = { name: 'overview' } as const
  const r = route.query.redirect
  if (typeof r !== 'string' || !r.startsWith('/') || r.includes('\\') || hasControlChar(r)) return overview
  try {
    const u = new URL(r, location.origin)
    if (u.origin !== location.origin || u.pathname.startsWith('//')) return overview
    return u.pathname + u.search + u.hash
  } catch {
    return overview
  }
}

const submit = useAction((body: { password: string }) => api.authLogin(body), { success: false, failure: false })

async function onSubmit() {
  attempted.value = true
  if (submit.busy.value || waitSec.value > 0 || !password.value) return
  loggedIn.value = false
  notKept.value = false
  failure.value = undefined
  wait.value = undefined
  const r = await submit.run({ password: password.value })
  if (r.ok) {
    // 读到已登录后由下面的 watch 跳转。
    loggedIn.value = true
    void refreshSession()
    return
  }
  const sec = retryAfterSec(r.error)
  if (sec !== undefined) {
    wait.value = { until: Date.now() + sec * 1000, sec }
    return
  }
  failure.value = r.error
  void refreshSession() // 可能刚被锁定,重新读取锁定信息。
}

// 已登录的回到原页面(没有就进概览),没设过密码的去设密页(鉴权状态读不到时落到本页才需要)。
watch(
  () => gate.state.value,
  (s) => {
    if (!s) return
    if (!s.passwordSet) void router.replace({ name: 'setup' })
    else if (s.authenticated) void router.replace(redirectTarget())
    else if (loggedIn.value) {
      // 登录请求成功后重新读到的仍是未登录:不再说「登录已成功」,改为在表单上方说明会话没有保存住。
      loggedIn.value = false
      notKept.value = true
    }
  },
  { immediate: true },
)

const showForm = computed(() => gate.state.value?.passwordSet && !gate.state.value.authenticated)
/** 有缓存的登录状态、但重新读取失败时,紧凑错误下面的说明。 */
const sessionNote = computed(() =>
  loggedIn.value ? '登录已成功。正在确认。确认后进入。' : '读取失败。下面用上次的状态。',
)
const buttonLabel = computed(() => {
  if (submit.busy.value) return '登录中…'
  if (waitSec.value > 0) return `请 ${waitSec.value} 秒后再试`
  return '登录'
})
</script>

<template>
  <AuthCard description="输入访问密码登录面板。">
    <ErrorState
      v-if="gate.error.value && !gate.state.value"
      :error="gate.error.value"
      :retry-in-ms="gate.retryInMs.value"
      @retry="gate.retryNow"
    />
    <LoadingState v-else-if="!showForm" label="正在读取…" />
    <form v-else class="auth-form" novalidate @submit.prevent="onSubmit">
      <div v-if="gate.error.value" class="auth-session">
        <ErrorState :error="gate.error.value" :retry-in-ms="gate.retryInMs.value" compact @retry="gate.retryNow" />
        <p class="auth-session__note wf-secondary">{{ sessionNote }}</p>
      </div>
      <div v-if="notKept" class="wf-banner wf-banner--warn" role="alert">
        请求已成功。重新读取仍未登录。请允许本站保存 Cookie。
      </div>
      <PasswordField
        v-model="password"
        label="访问密码"
        autocomplete="current-password"
        autofocus
        :disabled="submit.busy.value"
        :error="pwError"
      />
      <div v-if="waitSec > 0" class="wf-banner wf-banner--warn" role="status">
        登录尝试过多。已暂时锁定。请 {{ waitSec }} 秒后再试。
      </div>
      <div v-else-if="waitOver" class="wf-banner" role="status">等待时间已到，可以重新登录。</div>
      <div v-else-if="lockedUntilText" class="wf-banner wf-banner--warn" role="status">
        <p>
          登录尝试过多。已暂时锁定。预计 <span class="auth-form__time">{{ lockedUntilText }}</span> 解锁。
        </p>
      </div>
      <div v-if="failure" class="wf-banner wf-banner--danger" role="alert">{{ describeError(failure) }}</div>
      <button
        type="submit"
        class="wf-btn wf-btn--primary auth-form__submit"
        :disabled="submit.busy.value || waitSec > 0"
      >
        {{ buttonLabel }}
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

/* 横幅是 flex 容器,整句放在一个 <p> 里;解锁时刻不在日期中间折行。 */
.auth-form__time {
  white-space: nowrap;
}

.auth-form__submit {
  width: 100%;
}
</style>
