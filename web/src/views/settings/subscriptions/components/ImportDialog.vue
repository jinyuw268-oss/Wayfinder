<!-- 本地导入对话框:名称 + 内容(节点链接、订阅文本或配置文件内容,可从本地文件读入),保存为一条本地内容订阅。 -->
<script setup lang="ts">
import { computed, ref, shallowRef, useId } from 'vue'
import { api, type SubscriptionImport, type SubscriptionView } from '@/api'
import WfDialog from '@/components/WfDialog.vue'
import { describeError, useAction, useCloseGuard } from '@/views/shared'
import ContentField from './ContentField.vue'

const emit = defineEmits<{ close: []; saved: [view: SubscriptionView] }>()

const uid = useId()
const name = ref('')
const content = ref('')
const submitted = ref(false)
const saveError = shallowRef<string>()

const dirty = computed(() => name.value.trim() !== '' || content.value.trim() !== '')
const save = useAction((body: SubscriptionImport) => api.subscriptionsImport(body), {
  success: (v) => `已导入「${v.name}」，共 ${v.status.nodeCount} 个节点`,
  failure: false,
})
const saving = save.busy
const { open, onCancel, onClose, request } = useCloseGuard({ dirty, busy: saving, close: () => emit('close') })

const errors = computed(() => ({
  name: name.value.trim() ? undefined : '请填写名称。',
  content: content.value.trim() ? undefined : '请填写或读入要导入的内容。',
}))

/** 从文件读入时,名称还空着就用文件名(去掉扩展名)。 */
function onFile(fileName: string) {
  if (!name.value.trim()) name.value = fileName.replace(/\.[^.]+$/, '')
}

async function onSubmit() {
  if (saving.value) return
  submitted.value = true
  saveError.value = undefined
  if (errors.value.name || errors.value.content) return
  const r = await save.run({ name: name.value.trim(), content: content.value })
  if (r.ok) emit('saved', r.value)
  else saveError.value = describeError(r.error)
}
</script>

<template>
  <WfDialog
    v-model:open="open"
    title="本地导入"
    width="min(640px, calc(100vw - 32px))"
    @cancel="onCancel"
    @close="onClose"
  >
    <form :id="`${uid}-form`" class="import-form" novalidate @submit.prevent="onSubmit">
      <p class="wf-secondary import-form__intro">存成一条本地内容订阅。只保存在路由器上。不会自动更新。</p>
      <div class="wf-field">
        <label :for="`${uid}-name`" class="wf-field__label">名称</label>
        <input
          :id="`${uid}-name`"
          v-model="name"
          class="wf-input"
          autocomplete="off"
          :aria-invalid="submitted && errors.name ? 'true' : undefined"
        />
        <p v-if="submitted && errors.name" class="wf-field__error">{{ errors.name }}</p>
      </div>
      <ContentField
        v-model="content"
        label="内容"
        hint="一行一个节点链接，或整段配置文件内容。"
        :error="submitted ? errors.content : undefined"
        placeholder="例如 trojan:// 开头的节点链接"
        :rows="10"
        @file="onFile"
      />
      <p v-if="saveError" class="wf-banner wf-banner--danger" role="alert">导入失败：{{ saveError }}</p>
    </form>
    <template #footer>
      <button type="button" class="wf-btn" :disabled="saving" @click="request()">取消</button>
      <button type="submit" class="wf-btn wf-btn--primary" :form="`${uid}-form`" :disabled="saving">
        {{ saving ? '导入中…' : '导入' }}
      </button>
    </template>
  </WfDialog>
</template>

<style scoped>
.import-form {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-4);
}

.import-form__intro {
  font-size: var(--wf-text-sm);
}
</style>
