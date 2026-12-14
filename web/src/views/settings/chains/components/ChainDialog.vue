<!--
  新增 / 编辑链式代理的对话框:名称、启用、跳点列表(至少两跳)。
  保存前校验,错误写在字段下方;保存失败的原因写在对话框底部。有未保存的修改时关闭要先确认。
-->
<script setup lang="ts">
import { computed, ref, useId, watch } from 'vue'
import { api, type Chain } from '@/api'
import WfDialog from '@/components/WfDialog.vue'
import { SwitchRow, describeError, useAction, useCloseGuard, useFieldErrors, useRefCatalog } from '@/views/shared'
import ColorPicker from '@/views/shared/ColorPicker.vue'
import HopsEditor from './HopsEditor.vue'
import {
  DISABLE_DETAIL,
  DISABLE_EFFECT,
  chainNameOwner,
  chainToForm,
  countChainErrors,
  formToChain,
  validateChainForm,
} from './chainForm'

const props = defineProps<{ chain?: Chain }>()
const emit = defineEmits<{ close: []; saved: [chain: Chain] }>()

const catalog = useRefCatalog()
const uid = useId()
const selfId = props.chain?.id

const form = ref(chainToForm(props.chain))
// 按要提交的内容比较:只加了还没选的空跳点不算修改。
const payload = () => JSON.stringify(formToChain(form.value, selfId ?? ''))
const initial = payload()
const dirty = computed(() => payload() !== initial)
const submitted = ref(false)
let saved = false

// 节点、节点组与链式代理都是内核里的出站,名称不能重复;比较方式与后端一致(见 chainNameOwner)。
const taken = computed(() =>
  chainNameOwner(
    catalog.nodes.data.value ?? [],
    catalog.groups.data.value ?? [],
    catalog.chains.data.value ?? [],
    selfId,
  ),
)
const errors = computed(() => validateChainForm(form.value, submitted.value, taken.value))
const blocking = computed(() => countChainErrors(validateChainForm(form.value, true, taken.value)))

// 编辑期间列表重新读取后,这条链有了别处改过的新版本,或已不在列表里。
const latestNote = computed(() => {
  const list = catalog.chains.data.value
  if (!props.chain || !list || saved) return ''
  const latest = list.find((c) => c.id === props.chain?.id)
  if (!latest) return '这条链式代理已不在列表里。保存会失败。'
  return JSON.stringify(latest) !== JSON.stringify(props.chain) ? '编辑期间有过修改。保存以当前内容为准。' : ''
})

const save = useAction((body: Chain) => (selfId ? api.chainsUpdate(selfId, body) : api.chainsCreate(body)), {
  success: (c) => (selfId ? `已保存链式代理「${c.name}」` : `已新增链式代理「${c.name}」`),
  failure: false,
})

const { open, onCancel, onClose, request } = useCloseGuard({ dirty, busy: save.busy, close: () => emit('close') })

// 保存失败时后端指出的字段(name、hops、hops[1] 等),标到对应的位置;本地校验的错误优先,一改就不再标。
// 保存前每一跳都已选好(没选的拦在本地),所以 hops[i] 就是表单里的第 i 跳。
const fields = useFieldErrors()
watch(form, () => fields.clear(), { deep: true })

async function onSave() {
  submitted.value = true
  if (blocking.value > 0 || save.busy.value) return
  const r = await save.run(formToChain(form.value, selfId ?? ''))
  if (!r.ok) {
    fields.take(r.error)
    return
  }
  saved = true
  emit('saved', r.value)
  emit('close')
}

const title = computed(() => (props.chain ? `编辑链式代理「${props.chain.name}」` : '新增链式代理'))
const nameError = computed(() => errors.value.name ?? fields.at('name'))
const hopsError = computed(() => errors.value.hops ?? fields.exact('hops'))
const hopErrors = computed(() => errors.value.hopRefs.map((e, i) => e ?? fields.at(`hops[${i}]`)))
</script>

<template>
  <WfDialog
    v-model:open="open"
    :title="title"
    width="min(620px, calc(100vw - 32px))"
    @cancel="onCancel"
    @close="onClose"
  >
    <form :id="`${uid}-form`" class="chain-dialog" novalidate @submit.prevent="onSave">
      <div class="wf-field">
        <label :for="`${uid}-name`" class="wf-field__label">名称</label>
        <input
          :id="`${uid}-name`"
          v-model="form.name"
          type="text"
          class="wf-input"
          autocomplete="off"
          :aria-invalid="nameError ? 'true' : undefined"
          :aria-describedby="`${uid}-name-hint${nameError ? ` ${uid}-name-error` : ''}`"
        />
        <p :id="`${uid}-name-hint`" class="wf-field__hint">不能与节点、组或链重名。</p>
        <p v-if="nameError" :id="`${uid}-name-error`" class="wf-field__error">{{ nameError }}</p>
      </div>
      <div v-if="form.color !== undefined" class="wf-field">
        <span class="wf-field__label">线路颜色</span>
        <p class="wf-field__hint">
          {{ form.markNumber === undefined ? '编号保存后分配，不能改。' : `编号 ${form.markNumber}，不能改。` }}
        </p>
        <ColorPicker v-model="form.color" />
      </div>
      <SwitchRow v-model="form.enabled" title="启用" :description="DISABLE_EFFECT" :help="DISABLE_DETAIL" />

      <section class="chain-dialog__section" :aria-labelledby="`${uid}-hops`">
        <h3 :id="`${uid}-hops`" class="chain-dialog__heading">跳点</h3>
        <p class="wf-secondary chain-dialog__desc">第一跳先连上。之后经前一跳拨号。最后一跳是出口。</p>
        <HopsEditor v-model="form.hops" :self-id="selfId" :error="hopsError" :hop-errors="hopErrors" />
      </section>
    </form>

    <template #footer>
      <div class="chain-dialog__footer">
        <p v-if="save.error.value" class="chain-dialog__status wf-field__error" role="alert">
          保存失败：{{ describeError(save.error.value) }}
        </p>
        <p v-else-if="submitted && blocking > 0" class="chain-dialog__status wf-field__error" role="alert">
          还有 {{ blocking }} 处需要修改，见标红的地方。
        </p>
        <p v-else-if="latestNote" class="chain-dialog__status wf-secondary" role="status">{{ latestNote }}</p>
        <span v-else class="chain-dialog__status wf-muted">{{ dirty ? '有未保存的修改。' : '' }}</span>
        <div class="chain-dialog__buttons">
          <button type="button" class="wf-btn" :disabled="save.busy.value" @click="request()">取消</button>
          <button type="submit" class="wf-btn wf-btn--primary" :form="`${uid}-form`" :disabled="save.busy.value">
            {{ save.busy.value ? '保存中…' : chain ? '保存' : '新增' }}
          </button>
        </div>
      </div>
    </template>
  </WfDialog>
</template>

<style scoped>
.chain-dialog {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-4);
}

.chain-dialog__section {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-3);
  padding-top: var(--wf-space-4);
  border-top: var(--wf-border-width) solid var(--wf-border);
  min-width: 0;
}

.chain-dialog__heading {
  font-size: var(--wf-text-md);
}

.chain-dialog__desc {
  margin-top: calc(-1 * var(--wf-space-2));
  font-size: var(--wf-text-sm);
}

.chain-dialog__footer {
  flex: 1;
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--wf-space-2) var(--wf-space-3);
  min-width: 0;
}

.chain-dialog__status {
  flex: 1 1 16em;
  min-width: 0;
  font-size: var(--wf-text-sm);
  overflow-wrap: anywhere;
}

.chain-dialog__buttons {
  display: flex;
  gap: var(--wf-space-2);
  margin-left: auto;
}
</style>
