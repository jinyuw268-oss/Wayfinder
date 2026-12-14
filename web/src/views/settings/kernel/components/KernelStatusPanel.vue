<!--
  内核设置 · 运行状态:状态、版本、进程号、运行时长、开机自启开关、内核能力、透明代理生效状态、最近一次操作与构建方式。
  数据由页面读取(kernelStatus),kernel.state / tproxy.degraded 事件到达时页面会重新读取。
-->
<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { RouterLink } from 'vue-router'
import { RefreshCw } from '@lucide/vue'
import { api, kernelCapabilityValues, type ApiError, type KernelState, type KernelStatus, type TProxyMode } from '@/api'
import type { Resource } from '@/composables/useResource'
import { formatDuration, kernelCapability, kernelState, tproxyMode, type Semantic } from '@/styles/semantic'
import {
  ResourceState,
  SettingsSection,
  SwitchRow,
  describeError,
  formatDateTime,
  formatElapsed,
  formatRelative,
  kernelActionLabel,
  useAction,
  useNow,
} from '@/views/shared'
import CopyHelp from '@/views/shared/CopyHelp.vue'
import { endSentence, withReason } from '@/views/shared/sentence'

const props = defineProps<{
  resource: Resource<KernelStatus>
  /** 事件流断线或报错的原因(此时状态可能不是最新的)。 */
  eventsError?: ApiError
  /** 启停操作进行中,暂不允许切换开机自启。 */
  operating?: boolean
}>()
const emit = defineEmits<{ 'autostart-changed': [status: KernelStatus] }>()

const stateOf = (s: KernelState): Semantic => kernelState[s] ?? { label: s, tone: 'neutral' }
const modeOf = (m: TProxyMode): Semantic => tproxyMode[m] ?? { label: m, tone: 'neutral' }

// 开机自启:请求进行中先显示目标值,失败时回到读到的值;重新读到状态后以读到的为准。
const override = ref<boolean>()

// 运行时长:以读取时刻的 uptimeSec 为起点往后累加,不依赖浏览器与路由器的时钟是否一致。
const now = useNow(1000)
const readAt = ref(Date.now())
watch(
  () => props.resource.data.value,
  () => {
    readAt.value = Date.now()
    override.value = undefined
  },
)

function uptimeOf(s: KernelStatus): string {
  if (s.state !== 'running') return '—'
  const extra = Math.max(0, Math.floor((now.value - readAt.value) / 1000))
  if (s.uptimeSec !== undefined) return formatDuration(s.uptimeSec + extra)
  if (!s.startedAt) return '—'
  const started = new Date(s.startedAt).getTime()
  return Number.isNaN(started) ? '—' : formatDuration(Math.max(0, (now.value - started) / 1000))
}

const autostart = useAction((enabled: boolean) => api.kernelAutostart({ enabled }), {
  success: (status) => (status.autostart ? '已开启开机自启' : '已关闭开机自启'),
  failure: '修改开机自启失败',
})

async function setAutostart(enabled: boolean) {
  override.value = enabled
  const r = await autostart.run(enabled)
  if (r.ok) emit('autostart-changed', r.value)
  else override.value = undefined
}

const missing = computed(() => {
  const caps = new Set(props.resource.data.value?.capabilities ?? [])
  return kernelCapabilityValues.filter((c) => !caps.has(c))
})
</script>

<template>
  <SettingsSection title="运行状态" description="进程、能力和生效方式。" help="透明代理实际怎么生效，也写在这里。">
    <template #actions>
      <button type="button" class="wf-btn wf-btn--sm" :disabled="resource.loading.value" @click="resource.reload()">
        <RefreshCw :size="14" aria-hidden="true" />
        刷新
      </button>
    </template>
    <ResourceState :resource="resource" loading-label="正在读取内核状态…">
      <template #default="{ data }">
        <div class="status">
          <div v-if="eventsError" class="wf-banner wf-banner--warn" role="status">
            {{ withReason('实时状态推送异常', eventsError.message) }}下面是上次读到的。可点「刷新」。
          </div>

          <div class="wf-card status__summary">
            <dl class="status__facts">
              <div class="status__fact">
                <dt>状态</dt>
                <dd>
                  <span class="wf-tag" :class="`wf-tag--${stateOf(data.state).tone}`">
                    {{ stateOf(data.state).label }}
                  </span>
                </dd>
              </div>
              <div class="status__fact">
                <dt>版本</dt>
                <dd class="wf-mono">{{ data.version || '—' }}</dd>
              </div>
              <div class="status__fact">
                <dt>进程号</dt>
                <dd class="wf-num">{{ data.state === 'running' ? (data.pid ?? '—') : '—' }}</dd>
              </div>
              <div class="status__fact">
                <dt>运行时长</dt>
                <dd class="wf-num">{{ uptimeOf(data) }}</dd>
              </div>
              <div class="status__fact">
                <dt>启动时间</dt>
                <dd class="wf-num">{{ data.state === 'running' ? formatDateTime(data.startedAt) : '—' }}</dd>
              </div>
            </dl>

            <div v-if="data.state === 'failed'" class="wf-banner wf-banner--danger" role="alert">
              <div class="status__text">
                <p class="status__strong">
                  {{ withReason('内核异常', data.error ? describeError(data.error) : '没有给出原因') }}
                </p>
                <p>可以到<RouterLink :to="{ name: 'logs' }">日志</RouterLink>页看详情。然后再部署。</p>
              </div>
            </div>
            <div v-else-if="data.state === 'stopped'" class="wf-banner" role="status">
              内核未运行。透明代理不生效。流量不经代理。测速暂不可用。可在下方启动。
            </div>
            <div v-else-if="data.state !== 'running'" class="wf-banner" role="status">
              内核正在{{ data.state === 'starting' ? '启动' : '停止' }}，状态变化后这里会自动刷新。
            </div>

            <div class="status__divider" />
            <SwitchRow
              :model-value="override ?? data.autostart"
              title="开机自启"
              description="开机后自动启动内核。"
              help="在下方停止内核时，开机自启会一起关闭。"
              :disabled="autostart.busy.value || operating"
              @update:model-value="setAutostart"
            />
          </div>

          <div class="status__grid">
            <section class="wf-card" aria-labelledby="kernel-caps-title">
              <header class="wf-card__header">
                <h3 id="kernel-caps-title" class="wf-card__title">内核能力</h3>
                <span class="wf-spacer" />
                <span
                  v-if="data.capabilities.length || data.state === 'running'"
                  class="wf-tag"
                  :class="missing.length ? 'wf-tag--warn' : 'wf-tag--ok'"
                >
                  {{ missing.length ? `${missing.length} 项不具备` : '全部具备' }}
                </span>
              </header>
              <p v-if="data.state !== 'running' && data.capabilities.length === 0" class="wf-secondary status__note">
                内核未运行。读不到能力。启动后再看。
              </p>
              <ul v-else class="caps" role="list">
                <li v-for="cap in kernelCapabilityValues" :key="cap" class="caps__item">
                  <div class="caps__head">
                    <span class="caps__name" :title="cap">
                      {{ kernelCapability[cap].label }}
                      <CopyHelp
                        :text="
                          data.capabilities.includes(cap)
                            ? kernelCapability[cap].detail
                            : (kernelCapability[cap].detailDegraded ?? kernelCapability[cap].detail)
                        "
                      />
                    </span>
                    <span v-if="data.capabilities.includes(cap)" class="wf-tag wf-tag--ok">具备</span>
                    <span v-else class="wf-tag wf-tag--warn">不具备</span>
                  </div>
                  <p v-if="data.capabilities.includes(cap)" class="caps__desc wf-secondary">
                    {{ kernelCapability[cap].provides }}
                  </p>
                  <p v-else class="caps__desc caps__desc--degraded">
                    {{ kernelCapability[cap].degraded }}
                  </p>
                </li>
              </ul>
            </section>

            <div class="status__col">
              <section class="wf-card" aria-labelledby="kernel-tproxy-title">
                <header class="wf-card__header">
                  <h3 id="kernel-tproxy-title" class="wf-card__title">透明代理生效状态</h3>
                  <span class="wf-spacer" />
                  <span v-if="data.transparentProxy.degraded" class="wf-tag wf-tag--warn">已降级</span>
                </header>
                <dl class="kv">
                  <dt>设置的方式</dt>
                  <dd>
                    <span class="wf-tag" :class="`wf-tag--${modeOf(data.transparentProxy.configured).tone}`">
                      {{ modeOf(data.transparentProxy.configured).label }}
                    </span>
                  </dd>
                  <dt>实际生效</dt>
                  <dd>
                    <span class="wf-tag" :class="`wf-tag--${modeOf(data.transparentProxy.effective).tone}`">
                      {{ modeOf(data.transparentProxy.effective).label }}
                    </span>
                  </dd>
                  <dt>是否降级</dt>
                  <dd>{{ data.transparentProxy.degraded ? '已降级' : '没有降级' }}</dd>
                  <dt>放行位</dt>
                  <dd class="wf-mono">{{ data.transparentProxy.passMark || '—' }}</dd>
                  <template v-if="data.transparentProxy.forceSourceMissing">
                    <dt>强制进入</dt>
                    <dd>
                      <span class="wf-tag wf-tag--warn">缺少</span>
                      走代理或拒绝的终端可能直连。
                    </dd>
                  </template>
                </dl>
                <div
                  v-if="data.transparentProxy.degraded"
                  class="wf-banner wf-banner--warn status__inner"
                  role="status"
                >
                  <div class="status__text">
                    <p class="status__strong">
                      已从 {{ modeOf(data.transparentProxy.configured).label }} 降级为
                      {{ modeOf(data.transparentProxy.effective).label }}
                    </p>
                    <p class="status__break">
                      {{ endSentence(data.transparentProxy.degradedReason || '没有给出降级原因') }}
                    </p>
                  </div>
                </div>
                <p v-else-if="data.state !== 'running'" class="wf-secondary status__note status__inner">
                  内核未运行，透明代理不生效。
                </p>
              </section>

              <section class="wf-card" aria-labelledby="kernel-op-title">
                <header class="wf-card__header">
                  <h3 id="kernel-op-title" class="wf-card__title">最近一次操作</h3>
                  <span class="wf-spacer" />
                  <template v-if="data.lastOperation">
                    <span v-if="data.lastOperation.ok" class="wf-tag wf-tag--ok">成功</span>
                    <span v-else class="wf-tag wf-tag--danger">失败</span>
                  </template>
                </header>
                <template v-if="data.lastOperation">
                  <dl class="kv">
                    <dt>动作</dt>
                    <dd>{{ kernelActionLabel[data.lastOperation.action] ?? data.lastOperation.action }}</dd>
                    <dt>时间</dt>
                    <dd :title="formatDateTime(data.lastOperation.startedAt)">
                      {{ formatRelative(data.lastOperation.startedAt, now) }}
                    </dd>
                    <dt>耗时</dt>
                    <dd class="wf-num">{{ formatElapsed(data.lastOperation.durationMs) }}</dd>
                    <dt>回退直连</dt>
                    <dd>{{ data.lastOperation.fallbackToDirect ? '已自动回退直连' : '没有回退' }}</dd>
                  </dl>
                  <div
                    v-if="data.lastOperation.error"
                    class="wf-banner wf-banner--danger status__inner status__break"
                    role="status"
                  >
                    {{ describeError(data.lastOperation.error) }}
                  </div>
                </template>
                <p v-else class="wf-secondary status__note">还没有操作记录。</p>
              </section>

              <section class="wf-card" aria-labelledby="kernel-build-title">
                <header class="wf-card__header">
                  <h3 id="kernel-build-title" class="wf-card__title">构建方式</h3>
                </header>
                <dl v-if="data.build" class="kv">
                  <dt>Go 版本</dt>
                  <dd class="wf-mono">{{ data.build.goVersion || '—' }}</dd>
                  <dt>CGO</dt>
                  <dd>{{ data.build.cgo ? '开启' : '关闭' }}</dd>
                  <dt>静态链接</dt>
                  <dd>{{ data.build.static ? '是' : '否' }}</dd>
                  <dt>编译标签</dt>
                  <dd>
                    <span v-if="data.build.tags?.length" class="status__tags">
                      <span v-for="tag in data.build.tags" :key="tag" class="wf-tag wf-mono">{{ tag }}</span>
                    </span>
                    <template v-else>—</template>
                  </dd>
                </dl>
                <p v-else class="wf-secondary status__note">读不到构建信息。</p>
              </section>
            </div>
          </div>
        </div>
      </template>
    </ResourceState>
  </SettingsSection>
</template>

<style scoped>
.status {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-4);
}

.status__summary {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-4);
}

.status__facts {
  display: flex;
  flex-wrap: wrap;
  gap: var(--wf-space-4) var(--wf-space-8);
  margin: 0;
}

.status__fact {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-1);
  min-width: 0;
}

.status__fact dt {
  font-size: var(--wf-text-xs);
  color: var(--wf-text-3);
}

.status__fact dd {
  margin: 0;
  font-weight: var(--wf-weight-medium);
}

.status__divider {
  border-top: var(--wf-border-width) solid var(--wf-border);
}

.status__text {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-1);
  min-width: 0;
}

.status__strong {
  font-weight: var(--wf-weight-medium);
}

.status__break {
  word-break: break-word;
}

.status__note {
  font-size: var(--wf-text-sm);
}

.status__inner {
  margin-top: var(--wf-space-3);
}

.status__tags {
  display: inline-flex;
  flex-wrap: wrap;
  gap: var(--wf-space-1);
}

.status__grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: var(--wf-space-4);
  align-items: start;
}

.status__col {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-4);
  min-width: 0;
}

.caps {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
}

.caps__item {
  display: flex;
  flex-direction: column;
  gap: calc(var(--wf-space-1) / 2);
  padding: var(--wf-space-2) 0;
  border-top: var(--wf-border-width) solid var(--wf-border);
}

.caps__item:first-child {
  border-top: none;
  padding-top: 0;
}

.caps__item:last-child {
  padding-bottom: 0;
}

.caps__head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--wf-space-2);
}

.caps__name {
  display: inline-flex;
  align-items: center;
  gap: var(--wf-space-1);
  font-weight: var(--wf-weight-medium);
}

.caps__desc {
  font-size: var(--wf-text-sm);
}

.caps__desc--degraded {
  color: var(--wf-warn);
}

.kv {
  display: grid;
  grid-template-columns: max-content minmax(0, 1fr);
  gap: var(--wf-space-2) var(--wf-space-4);
  align-items: center;
  margin: 0;
  font-size: var(--wf-text-sm);
}

.kv dt {
  color: var(--wf-text-3);
}

.kv dd {
  margin: 0;
  min-width: 0;
  word-break: break-word;
}

/* 手机上两列卡片改为上下排列;平板最窄时每列约 260px,卡片里的内容仍放得下。 */
@media (max-width: 639px) {
  .status__grid {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>
