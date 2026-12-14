<!--
  新增 / 编辑共享网络服务:名称、类型、监听地址与端口、加密方式(仅 Shadowsocks)、用户、出口。
  已保存用户的密码接口不返回原文,输入框留空即保留原密码。端口冲突等 409 错误显示后端给出的原因。
-->
<script setup lang="ts">
import { computed, ref, shallowRef, useId } from 'vue'
import { Plus, X } from '@lucide/vue'
import { api, sharedServerTypeValues, type SharedServer, type SharedServerType } from '@/api'
import WfDialog from '@/components/WfDialog.vue'
import {
  IntField,
  MemberRefPicker,
  SecretField,
  SwitchRow,
  describeError,
  useAction,
  useCloseGuard,
} from '@/views/shared'
import {
  base64Bytes,
  canAddUser,
  formBody,
  formOf,
  newForm,
  serverErrors,
  ss2022KeyBytes,
  ssMethods,
  typeMeta,
  type ServerForm,
  type UserForm,
} from './server'

const props = defineProps<{ server?: SharedServer }>()
const emit = defineEmits<{ close: []; saved: [server: SharedServer] }>()

const uid = useId()
const form = ref<ServerForm>(props.server ? formOf(props.server) : newForm())
const baseline = JSON.stringify(form.value)
const dirty = computed(() => JSON.stringify(form.value) !== baseline)
const submitted = ref(false)
const saveError = shallowRef<string>()

const isSs = computed(() => form.value.type === 'shadowsocks')
const keyBytes = computed(() => (isSs.value ? ss2022KeyBytes(form.value.method) : undefined))

function addUser() {
  form.value.users.push({ name: '', password: '' })
}

function removeUser(i: number) {
  form.value.users.splice(i, 1)
}

function setType(t: SharedServerType) {
  form.value.type = t
  if (t === 'shadowsocks' && form.value.users.length === 0) addUser()
}

const errors = computed(() => serverErrors(form.value))
const hasErrors = computed(() => {
  const e = errors.value
  return Boolean(e.name || e.listen || e.port || e.usersCount || e.users.some((u) => u.name || u.password))
})
/** Shadowsocks 只有一个用户:只在多出来时(如从其他类型切换过来)给删除按钮,删到只剩一个。 */
const canRemoveUser = computed(() => !isSs.value || form.value.users.length > 1)
const shown = computed(() => (submitted.value ? errors.value : undefined))

/** 密码框的说明:已保存且没改名的用户,留空即原样提交接口返回的值(空或占位值),保留原密码。 */
function passwordHint(u: UserForm): string | undefined {
  return u.savedName !== undefined && u.name.trim() === u.savedName ? '已保存的密码不显示。留空即保留。' : undefined
}

/** 2022 系列加密方式的密钥长度提示(不拦保存,后端与内核做最终校验)。 */
function keyWarning(password: string): string | undefined {
  const need = keyBytes.value
  if (need === undefined || password === '') return undefined
  return base64Bytes(password) === need
    ? undefined
    : `${form.value.method}。要 Base64。${need} 字节密钥。这个密码可能不能用。`
}

const save = useAction(
  (body: SharedServer) =>
    props.server ? api.sharedServersUpdate(props.server.id, body) : api.sharedServersCreate(body),
  { success: (v) => (props.server ? `已保存「${v.name}」` : `已新增「${v.name}」`), failure: false },
)
const saving = save.busy
const { open, onCancel, onClose, request } = useCloseGuard({ dirty, busy: saving, close: () => emit('close') })

async function onSubmit() {
  if (saving.value) return
  submitted.value = true
  saveError.value = undefined
  if (hasErrors.value) return
  const r = await save.run(formBody(form.value, props.server?.id))
  if (r.ok) emit('saved', r.value)
  else saveError.value = describeError(r.error)
}
</script>

<template>
  <WfDialog
    v-model:open="open"
    :title="server ? `编辑「${server.name}」` : '新增共享服务'"
    width="min(640px, calc(100vw - 32px))"
    @cancel="onCancel"
    @close="onClose"
  >
    <form :id="`${uid}-form`" class="srv-form" novalidate @submit.prevent="onSubmit">
      <p v-if="dirty" class="srv-form__dirty wf-secondary" role="status">有未保存的修改</p>

      <div class="srv-form__row">
        <div class="wf-field">
          <label :for="`${uid}-name`" class="wf-field__label">名称</label>
          <input
            :id="`${uid}-name`"
            v-model="form.name"
            class="wf-input"
            autocomplete="off"
            :aria-invalid="shown?.name ? 'true' : undefined"
          />
          <p v-if="shown?.name" class="wf-field__error">{{ shown.name }}</p>
        </div>
        <div class="wf-field">
          <label :for="`${uid}-type`" class="wf-field__label">类型</label>
          <select
            :id="`${uid}-type`"
            class="wf-select"
            :value="form.type"
            @change="setType(($event.target as HTMLSelectElement).value as SharedServerType)"
          >
            <option v-for="t in sharedServerTypeValues" :key="t" :value="t">{{ typeMeta[t].label }}</option>
          </select>
          <p class="wf-field__hint">{{ typeMeta[form.type].hint }}</p>
        </div>
      </div>

      <SwitchRow v-model="form.enabled" title="启用" description="停用后不再监听。正在连入的会断开。" />

      <div class="srv-form__row">
        <div class="wf-field">
          <label :for="`${uid}-listen`" class="wf-field__label">监听地址</label>
          <input
            :id="`${uid}-listen`"
            v-model="form.listen"
            class="wf-input wf-mono"
            :list="`${uid}-listen-options`"
            autocomplete="off"
            spellcheck="false"
            :aria-invalid="shown?.listen ? 'true' : undefined"
          />
          <datalist :id="`${uid}-listen-options`">
            <option value="0.0.0.0">全部 IPv4 地址</option>
            <option value="::">全部 IPv4 与 IPv6 地址</option>
          </datalist>
          <p v-if="shown?.listen" class="wf-field__error">{{ shown.listen }}</p>
          <p v-else class="wf-field__hint">0.0.0.0 监听全部 IPv4。:: 同时监听 IPv6。也可以填局域网地址。</p>
        </div>
        <IntField
          v-model="form.port"
          label="端口"
          placeholder="例如 18388"
          hint="不能和路由器上其他服务的端口重复。"
          :error="shown?.port"
        />
      </div>

      <div v-if="isSs" class="wf-field">
        <label :for="`${uid}-method`" class="wf-field__label">加密方式</label>
        <select :id="`${uid}-method`" v-model="form.method" class="wf-select wf-mono">
          <option v-for="m in ssMethods" :key="m" :value="m">{{ m }}</option>
        </select>
        <p v-if="keyBytes" class="wf-field__hint">2022 系列的密码要是 Base64。{{ keyBytes }} 字节密钥。</p>
      </div>

      <fieldset class="srv-form__users">
        <legend class="wf-field__label">用户</legend>
        <p class="wf-field__hint">
          {{
            isSs ? '只有一个连接密码。只能有一个用户。用户名可不填。' : '不添加用户就不用认证。添加后需要用户名和密码。'
          }}
          已存密码不显示。留空即保留。
        </p>
        <div v-for="(u, i) in form.users" :key="i" class="srv-form__user">
          <div class="wf-field">
            <label :for="`${uid}-user-${i}`" class="wf-field__label">{{ isSs ? '用户名（可不填）' : '用户名' }}</label>
            <input
              :id="`${uid}-user-${i}`"
              v-model="u.name"
              class="wf-input"
              autocomplete="off"
              spellcheck="false"
              :aria-invalid="shown?.users[i]?.name ? 'true' : undefined"
            />
            <p v-if="shown?.users[i]?.name" class="wf-field__error">{{ shown.users[i]?.name }}</p>
          </div>
          <div class="srv-form__pass">
            <SecretField v-model="u.password" label="密码" :hint="passwordHint(u)" :error="shown?.users[i]?.password" />
            <p v-if="!shown?.users[i]?.password && keyWarning(u.password)" class="wf-field__hint srv-form__warn">
              {{ keyWarning(u.password) }}
            </p>
          </div>
          <button
            v-if="canRemoveUser"
            type="button"
            class="wf-btn wf-btn--ghost wf-btn--icon srv-form__remove"
            :aria-label="`删除用户 ${u.name || i + 1}`"
            @click="removeUser(i)"
          >
            <X :size="16" aria-hidden="true" />
          </button>
        </div>
        <p v-if="isSs && form.users.length > 1" class="wf-field__error" role="alert">{{ errors.usersCount }}</p>
        <p v-else-if="shown?.usersCount" class="wf-field__error">{{ shown.usersCount }}</p>
        <div v-if="canAddUser(form)">
          <button type="button" class="wf-btn wf-btn--sm" @click="addUser">
            <Plus :size="14" aria-hidden="true" />
            添加用户
          </button>
        </div>
      </fieldset>

      <MemberRefPicker
        v-model="form.exit"
        label="出口"
        :kinds="['direct', 'group', 'chain', 'node']"
        empty-label="按分流规则"
        hint="选按分流规则时，和本机一样走分流。选了出口则全部经它。"
      />

      <p v-if="saveError" class="wf-banner wf-banner--danger" role="alert">保存失败：{{ saveError }}</p>
    </form>

    <template #footer>
      <button type="button" class="wf-btn" :disabled="saving" @click="request()">取消</button>
      <button type="submit" class="wf-btn wf-btn--primary" :form="`${uid}-form`" :disabled="saving">
        {{ saving ? '保存中…' : server ? '保存' : '新增' }}
      </button>
    </template>
  </WfDialog>
</template>

<style scoped>
.srv-form {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-4);
}

.srv-form__dirty {
  font-size: var(--wf-text-xs);
}

.srv-form__row {
  display: grid;
  gap: var(--wf-space-3);
  grid-template-columns: repeat(auto-fit, minmax(calc(var(--wf-space-10) * 5.5), 1fr));
}

.srv-form__users {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-2);
  margin: 0;
  padding: var(--wf-space-3);
  border: none;
  border-radius: var(--wf-radius-md);
  background: var(--wf-surface-2);
}

/* 分组有底色:legend 浮动后不再压在分组的上边线上,作为普通的第一项排在内边距里。 */
.srv-form__users > legend {
  float: left;
  padding: 0;
}

.srv-form__user {
  display: grid;
  grid-template-columns: minmax(0, 1fr) minmax(0, 1fr) auto;
  align-items: start;
  gap: var(--wf-space-2);
}

.srv-form__pass {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-1);
  min-width: 0;
}

.srv-form__remove {
  margin-top: calc(var(--wf-text-sm) * var(--wf-leading) + var(--wf-space-1));
}

.srv-form__warn {
  color: var(--wf-warn);
}

@media (max-width: 639px) {
  .srv-form__user {
    grid-template-columns: minmax(0, 1fr) auto;
  }

  .srv-form__pass {
    grid-column: 1;
  }

  .srv-form__remove {
    grid-row: 1;
    grid-column: 2;
  }
}
</style>
