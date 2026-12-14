<!--
  面板设置「访问密码」:修改访问密码(当前密码、新密码、确认新密码;新密码 8–128 个字符、不能全是空白,两次一致)与退出登录。
-->
<script setup lang="ts">
import { computed, reactive, ref } from 'vue'
import { useRouter } from 'vue-router'
import { LogOut } from '@lucide/vue'
import { api, type PasswordChange } from '@/api'
import { markSessionExpired, refreshSession } from '@/composables/useSession'
import {
  PASSWORD_MAX_CHARS,
  PASSWORD_MIN_CHARS,
  describeError,
  PasswordField,
  SettingsSection,
  useAction,
  validatePasswordRule,
} from '@/views/shared'

const router = useRouter()
const form = reactive({ current: '', next: '', confirm: '' })
/** 点过一次「修改密码」后才在字段下方显示校验错误。 */
const attempted = ref(false)

const errors = computed(() => {
  if (!attempted.value) return { current: undefined, next: undefined, confirm: undefined }
  const next = form.next ? validatePasswordRule(form.next) : '请输入新密码。'
  let confirm: string | undefined
  if (!form.confirm) confirm = '请再次输入新密码。'
  else if (form.confirm !== form.next) confirm = '两次输入的新密码不一致。'
  return { current: form.current ? undefined : '请输入当前密码。', next, confirm }
})
const valid = computed(() => !!form.current && !validatePasswordRule(form.next) && form.confirm === form.next)
const nextHint = `${PASSWORD_MIN_CHARS}–${PASSWORD_MAX_CHARS} 个字符，不能全是空白。`

const change = useAction((body: PasswordChange) => api.authChangePassword(body), {
  success: '已修改访问密码，下次登录请用新密码',
  failure: '修改访问密码失败',
})
const changing = computed(() => change.busy.value)

async function onSubmit() {
  attempted.value = true
  if (!valid.value || changing.value) return
  const r = await change.run({ currentPassword: form.current, newPassword: form.next })
  if (!r.ok) return
  form.current = ''
  form.next = ''
  form.confirm = ''
  attempted.value = false
}

const logout = useAction(() => api.authLogout(), { success: '已退出登录', failure: '退出登录失败' })

async function onLogout() {
  const r = await logout.run()
  if (!r.ok) return
  // 先在本地标记为未登录:即使随后读不到鉴权状态,也能进入登录页。
  markSessionExpired()
  await refreshSession()
  void router.replace({ name: 'login' })
}
</script>

<template>
  <SettingsSection title="访问密码" description="登录这个面板用的密码。">
    <form class="wf-card pw-form" novalidate @submit.prevent="onSubmit">
      <div class="pw-form__grid">
        <PasswordField
          v-model="form.current"
          class="pw-form__current"
          label="当前密码"
          autocomplete="current-password"
          :disabled="changing"
          :error="errors.current"
        />
        <PasswordField
          v-model="form.next"
          class="pw-form__next"
          label="新密码"
          autocomplete="new-password"
          :hint="nextHint"
          :disabled="changing"
          :error="errors.next"
        />
        <PasswordField
          v-model="form.confirm"
          label="确认新密码"
          autocomplete="new-password"
          :disabled="changing"
          :error="errors.confirm"
        />
      </div>
      <div v-if="change.error.value" class="wf-banner wf-banner--danger" role="alert">
        修改没有成功：{{ describeError(change.error.value) }}
      </div>
      <div class="pw-form__actions">
        <button type="submit" class="wf-btn wf-btn--primary" :disabled="changing">
          {{ changing ? '修改中…' : '修改密码' }}
        </button>
      </div>
    </form>

    <div class="wf-card pw-logout">
      <div class="pw-logout__text">
        <h3 class="pw-logout__title">退出登录</h3>
        <p class="wf-secondary pw-logout__desc">退出后回到登录页，再进要输密码。</p>
      </div>
      <button type="button" class="wf-btn" :disabled="logout.busy.value" @click="onLogout">
        <LogOut :size="16" aria-hidden="true" />
        {{ logout.busy.value ? '正在退出…' : '退出登录' }}
      </button>
    </div>
  </SettingsSection>
</template>

<style scoped>
.pw-form {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-4);
}

.pw-form__grid {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: var(--wf-space-4);
}

.pw-form__actions {
  display: flex;
  justify-content: flex-end;
}

.pw-logout {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--wf-space-3) var(--wf-space-4);
}

.pw-logout__text {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-1);
}

.pw-logout__title {
  font-size: var(--wf-text-md);
}

.pw-logout__desc {
  font-size: var(--wf-text-sm);
}

@media (min-width: 640px) {
  .pw-form__grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }

  /* 当前密码独占第一行左半边,新密码与确认新密码并排在第二行。 */
  .pw-form__next {
    grid-column: 1;
  }
}
</style>
