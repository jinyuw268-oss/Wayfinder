<!--
  新增 / 编辑节点组的对话框:基本信息、成员(故障转移为页签)、测速参数三个分区。
  保存前校验,错误写在字段下方;保存失败的原因写在对话框底部(对话框打开时轻提示会被遮住)。有未保存的修改时关闭要先确认。
-->
<script setup lang="ts">
import { computed, ref, useId, watch } from 'vue'
import { api, groupTypeValues, type Group, type GroupType } from '@/api'
import WfDialog from '@/components/WfDialog.vue'
import { groupType } from '@/styles/semantic'
import { ChoiceCards, SwitchRow, describeError, useAction, useCloseGuard, useRefCatalog } from '@/views/shared'
import ColorPicker from '@/views/shared/ColorPicker.vue'
import LanesEditor from './LanesEditor.vue'
import MembersEditor from './MembersEditor.vue'
import ProbeFields from './ProbeFields.vue'
import {
  cloneMembers,
  countErrors,
  formToGroup,
  groupToForm,
  hasMembers,
  newLane,
  nextLaneKey,
  groupNameOwner,
  validateGroupForm,
} from './groupForm'

const props = defineProps<{ group?: Group }>()
const emit = defineEmits<{ close: []; saved: [group: Group] }>()

const catalog = useRefCatalog()
const uid = useId()
const selfId = props.group?.id

const form = ref(groupToForm(props.group))
// 按要提交的内容比较:切换类型后又切回来不算修改。
const payload = () => JSON.stringify(formToGroup(form.value, selfId ?? ''))
const initial = payload()
const dirty = computed(() => payload() !== initial)
const submitted = ref(false)
let saved = false

const typeHelp: Record<GroupType, string> = {
  urltest: '内核定时测速，自动使用延迟最低的成员。',
  selector: '在代理页手选成员。不会自动切换。',
  failover: '成员分到多个页签，按优先级使用；当前页签不通时切到下一个。',
}
const typeOptions = groupTypeValues.map((v) => ({ value: v, title: groupType[v], desc: typeHelp[v] }))

// 切换类型时尽量保留已填的成员,并说明有什么不同。
const switchHint: Record<Exclude<GroupType, 'failover'>, string> = {
  urltest: '改为自动择优。内核按测速挑选。不能再手选。',
  selector: '改为手动选择。在代理页选定。不再按测速切换。',
}
const typeNote = ref('')
watch(
  () => form.value.type,
  (to, from) => {
    const f = form.value
    if (to === 'failover') {
      const carried = f.lanes.length === 0 && hasMembers(f.members)
      if (f.lanes.length === 0) f.lanes = [newLane(0, 'auto', carried ? cloneMembers(f.members) : undefined)]
      while (f.lanes.length < 2) f.lanes = [...f.lanes, newLane(nextLaneKey(f.lanes), 'manual')]
      typeNote.value = carried
        ? '原来的成员已放进第 1 个页签。后面的页签是备用。不通时按顺序切换。'
        : '至少两个页签。前面的优先使用。'
      return
    }
    let lanesNote = ''
    if (from === 'failover') {
      const first = f.lanes[0]
      if (!hasMembers(f.members) && first && hasMembers(first.members)) {
        f.members = cloneMembers(first.members)
        lanesNote = '已改用第 1 个页签的成员；这种类型不分页签，保存后其余页签不再保留。'
      } else {
        lanesNote = '这种类型不分页签，保存后页签设置不再保留。'
      }
    }
    typeNote.value = switchHint[to] + lanesNote
  },
)

// 节点、节点组与链式代理都是内核里的出站,名称不能重复;比较方式与后端一致(见 groupNameOwner)。
const taken = computed(() =>
  groupNameOwner(
    catalog.nodes.data.value ?? [],
    catalog.groups.data.value ?? [],
    catalog.chains.data.value ?? [],
    selfId,
  ),
)
const errors = computed(() => validateGroupForm(form.value, submitted.value, taken.value))
const blocking = computed(() => countErrors(validateGroupForm(form.value, true, taken.value)))

// 编辑期间列表重新读取后,这个组有了别处改过的新版本,或已不在列表里。
const latestNote = computed(() => {
  const list = catalog.groups.data.value
  if (!props.group || !list || saved) return ''
  const latest = list.find((g) => g.id === props.group?.id)
  if (!latest) return '这个节点组已不在列表里。保存会失败。'
  return JSON.stringify(latest) !== JSON.stringify(props.group) ? '编辑期间有过修改。保存以当前内容为准。' : ''
})

const save = useAction((body: Group) => (selfId ? api.groupsUpdate(selfId, body) : api.groupsCreate(body)), {
  success: (g) => (selfId ? `已保存节点组「${g.name}」` : `已新增节点组「${g.name}」`),
  failure: false,
})

const { open, onCancel, onClose, request } = useCloseGuard({ dirty, busy: save.busy, close: () => emit('close') })

async function onSave() {
  submitted.value = true
  if (blocking.value > 0 || save.busy.value) return
  const r = await save.run(formToGroup(form.value, selfId ?? ''))
  if (!r.ok) return
  saved = true
  emit('saved', r.value)
  emit('close')
}

const title = computed(() => (props.group ? `编辑节点组「${props.group.name}」` : '新增节点组'))
const nameError = computed(() => errors.value.name)
</script>

<template>
  <WfDialog
    v-model:open="open"
    :title="title"
    width="min(760px, calc(100vw - 32px))"
    @cancel="onCancel"
    @close="onClose"
  >
    <form :id="`${uid}-form`" class="group-dialog" novalidate @submit.prevent="onSave">
      <section class="group-dialog__section" :aria-labelledby="`${uid}-basic`">
        <h3 :id="`${uid}-basic`" class="group-dialog__heading">基本信息</h3>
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
        <ChoiceCards v-model="form.type" legend="类型" :options="typeOptions" />
        <p v-if="typeNote" class="wf-banner group-dialog__note" role="status">{{ typeNote }}</p>
        <SwitchRow
          v-model="form.hidden"
          title="不在代理页显示"
          description="代理页不列出。"
          help="分流和终端策略仍可引用。其他节点组也可以引用。"
        />
      </section>

      <section v-if="form.type !== 'failover'" class="group-dialog__section" :aria-labelledby="`${uid}-members`">
        <h3 :id="`${uid}-members`" class="group-dialog__heading">成员</h3>
        <p class="wf-secondary group-dialog__desc">
          {{
            form.type === 'urltest' ? '内核在这些成员里按测速结果自动挑选。' : '可在这些成员之间手选。排第一的是默认。'
          }}
        </p>
        <MembersEditor v-model="form.members" :self-id="selfId" :errors="errors.members" />
      </section>

      <section v-else class="group-dialog__section" :aria-labelledby="`${uid}-lanes`">
        <h3 :id="`${uid}-lanes`" class="group-dialog__heading">故障转移页签</h3>
        <p class="wf-secondary group-dialog__desc">
          顺序就是优先级。先用前面的页签。都不通才切下一个。每页至少一个成员。
        </p>
        <LanesEditor
          v-model="form.lanes"
          :self-id="selfId"
          :error="errors.lanes"
          :members-errors="errors.laneMembers"
        />
      </section>

      <section class="group-dialog__section" :aria-labelledby="`${uid}-probe`">
        <h3 :id="`${uid}-probe`" class="group-dialog__heading">测速参数</h3>
        <p class="wf-secondary group-dialog__desc">只对这个组生效。留空的项沿用「内核设置」里的全局测速设置。</p>
        <ProbeFields v-model="form.probe" :type="form.type" :errors="errors.probe" />
      </section>
    </form>

    <template #footer>
      <div class="group-dialog__footer">
        <p v-if="save.error.value" class="group-dialog__status wf-field__error" role="alert">
          保存失败：{{ describeError(save.error.value) }}
        </p>
        <p v-else-if="submitted && blocking > 0" class="group-dialog__status wf-field__error" role="alert">
          还有 {{ blocking }} 处需要修改，见标红的地方。
        </p>
        <p v-else-if="latestNote" class="group-dialog__status wf-secondary" role="status">{{ latestNote }}</p>
        <span v-else class="group-dialog__status wf-muted">{{ dirty ? '有未保存的修改。' : '' }}</span>
        <div class="group-dialog__buttons">
          <button type="button" class="wf-btn" :disabled="save.busy.value" @click="request()">取消</button>
          <button type="submit" class="wf-btn wf-btn--primary" :form="`${uid}-form`" :disabled="save.busy.value">
            {{ save.busy.value ? '保存中…' : group ? '保存' : '新增' }}
          </button>
        </div>
      </div>
    </template>
  </WfDialog>
</template>

<style scoped>
.group-dialog {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-6);
}

.group-dialog__section {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-4);
  min-width: 0;
}

.group-dialog__section + .group-dialog__section {
  padding-top: var(--wf-space-5);
  border-top: var(--wf-border-width) solid var(--wf-border);
}

.group-dialog__heading {
  font-size: var(--wf-text-md);
}

.group-dialog__desc {
  margin-top: calc(-1 * var(--wf-space-3));
  font-size: var(--wf-text-sm);
}

.group-dialog__note {
  margin: 0;
}

.group-dialog__footer {
  flex: 1;
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--wf-space-2) var(--wf-space-3);
  min-width: 0;
}

.group-dialog__status {
  flex: 1 1 16em;
  min-width: 0;
  font-size: var(--wf-text-sm);
  overflow-wrap: anywhere;
}

.group-dialog__buttons {
  display: flex;
  gap: var(--wf-space-2);
  margin-left: auto;
}
</style>
