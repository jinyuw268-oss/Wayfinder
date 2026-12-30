<!--
  内核设置 · 启停与部署:启动 / 停止 / 重启 / 部署内核。结果用 describeKernelOperation 讲清成败、耗时与是否已回退直连;
  启动遇到 409 conflicting_service 时列出需要先停用的服务。一个操作进行中时其余按钮都禁用。
-->
<script setup lang="ts">
import { computed, ref, watch, type Component } from 'vue'
import { Play, RotateCw, Square, Upload, X } from '@lucide/vue'
import {
  api,
  type ApiError,
  type ConflictService,
  type KernelAction,
  type KernelOperation,
  type KernelState,
} from '@/api'
import { showToast } from '@/composables/useToast'
import {
  conflictServices,
  describeError,
  describeKernelOperation,
  describeService,
  kernelActionLabel,
  useAction,
  useConfirm,
  SettingsSection,
  type Outcome,
} from '@/views/shared'

const props = defineProps<{
  /** 当前内核状态;读不到时为空,此时所有操作都可点。 */
  state?: KernelState
}>()
const emit = defineEmits<{ done: [] }>()
/** 有操作在进行(页面据此暂停开机自启开关)。 */
const busy = defineModel<boolean>('busy', { default: false })

interface ActionItem {
  action: KernelAction
  icon: Component
  label: string
  busyLabel: string
  desc: string
}

const items: ActionItem[] = [
  {
    action: 'start',
    icon: Play,
    label: '启动',
    busyLabel: '启动中…',
    desc: '按当前设置启动内核。有其他工具在运行时不会启动。会列出要先停用的服务。',
  },
  {
    action: 'stop',
    icon: Square,
    label: '停止',
    busyLabel: '停止中…',
    desc: '停止内核，并同时关闭开机自启。停止后透明代理不再生效。',
  },
  {
    action: 'restart',
    icon: RotateCw,
    label: '重启',
    busyLabel: '重启中…',
    desc: '按当前设置重新部署。会重新启动内核。',
  },
  {
    action: 'deploy',
    icon: Upload,
    label: '部署',
    busyLabel: '部署中…',
    desc: '按当前设置重新生成配置并应用。应用失败时自动回退直连，设备仍能上网。',
  },
]

const calls: Record<KernelAction, () => Promise<KernelOperation>> = {
  start: () => api.kernelStart(),
  stop: () => api.kernelStop(),
  restart: () => api.kernelRestart(),
  deploy: () => api.kernelDeploy(),
}

const confirm = useConfirm()
const pending = ref<KernelAction>()
const result = ref<{ outcome: Outcome; services?: ConflictService[] }>()

const op = useAction((action: KernelAction) => calls[action](), {
  success: (value) => describeKernelOperation(value),
  failure: false,
})
watch(
  () => op.busy.value,
  (b) => (busy.value = b),
)

function blocked(action: KernelAction): boolean {
  if (action === 'start') return props.state === 'running' || props.state === 'starting'
  if (action === 'stop') return props.state === 'stopped' || props.state === 'stopping'
  return false
}

function failureOutcome(action: KernelAction, err: ApiError, services?: ConflictService[]): Outcome {
  const title = `${kernelActionLabel[action]}失败`
  const reason = services?.length ? err.message : describeError(err)
  return { tone: 'danger', title, lines: [reason], text: `${title}：${reason}` }
}

async function run(action: KernelAction) {
  if (op.busy.value || blocked(action)) return
  if (action === 'stop') {
    const ok = await confirm({
      title: '停止内核',
      message: '停止后透明代理不再生效。局域网流量不经过代理。开机自启也会关闭。确定停止吗？',
      danger: true,
      confirmText: '停止内核',
    })
    if (!ok) return
  }
  pending.value = action
  const r = await op.run(action)
  pending.value = undefined
  if (r.ok) {
    result.value = { outcome: describeKernelOperation(r.value) }
    emit('done')
    return
  }
  if (r.error.code === 'aborted') return
  const services = conflictServices(r.error)
  showToast(`${kernelActionLabel[action]}失败：${describeError(r.error)}`, 'danger', 8000)
  result.value = { outcome: failureOutcome(action, r.error, services), services }
  emit('done')
}

const resultClass = computed(() => {
  const tone = result.value?.outcome.tone
  if (tone === 'danger') return 'wf-banner--danger'
  if (tone === 'warn' || tone === 'alert') return 'wf-banner--warn'
  return tone === 'ok' ? 'ops__result--ok' : ''
})
</script>

<template>
  <SettingsSection title="启停与部署" description="完成后刷新上方状态。" help="最近一次操作也会一起刷新。">
    <div class="wf-card ops">
      <ul class="ops__grid" role="list">
        <li v-for="it in items" :key="it.action" class="ops__item">
          <button
            type="button"
            class="wf-btn ops__btn"
            :class="{ 'wf-btn--primary': it.action === 'deploy', 'wf-btn--danger': it.action === 'stop' }"
            :disabled="op.busy.value || blocked(it.action)"
            :aria-describedby="`kernel-op-desc-${it.action}`"
            @click="run(it.action)"
          >
            <component :is="it.icon" :size="16" aria-hidden="true" />
            {{ pending === it.action ? it.busyLabel : it.label }}
          </button>
          <p :id="`kernel-op-desc-${it.action}`" class="ops__desc wf-secondary">{{ it.desc }}</p>
        </li>
      </ul>

      <div v-if="result" class="wf-banner ops__result" :class="resultClass" role="status">
        <div class="ops__result-body">
          <p class="ops__result-title">{{ result.outcome.title }}</p>
          <p v-for="(line, i) in result.outcome.lines" :key="i" class="ops__break">{{ line }}</p>
          <template v-if="result.services?.length">
            <p>需要先停用下面的服务，再启动内核：</p>
            <ul class="ops__services">
              <li v-for="s in result.services" :key="s.name" class="wf-mono">{{ describeService(s) }}</li>
            </ul>
          </template>
        </div>
        <button
          type="button"
          class="wf-btn wf-btn--ghost wf-btn--icon wf-btn--sm"
          aria-label="关闭操作结果"
          @click="result = undefined"
        >
          <X :size="16" aria-hidden="true" />
        </button>
      </div>
    </div>
  </SettingsSection>
</template>

<style scoped>
.ops {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-4);
}

.ops__grid {
  list-style: none;
  margin: 0;
  padding: 0;
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: var(--wf-space-4);
}

.ops__item {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: var(--wf-space-2);
  min-width: 0;
}

.ops__desc {
  font-size: var(--wf-text-sm);
}

.ops__result {
  align-items: flex-start;
}

.ops__result--ok {
  background: var(--wf-ok-soft);
}

.ops__result-body {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-1);
}

.ops__result-title {
  font-weight: var(--wf-weight-bold);
}

.ops__break {
  word-break: break-word;
}

.ops__services {
  margin: 0;
  padding-left: var(--wf-space-5);
}

/* 桌面四列,平板两列,手机一列。 */
@media (max-width: 1023px) {
  .ops__grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}

@media (max-width: 639px) {
  .ops__grid {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>
