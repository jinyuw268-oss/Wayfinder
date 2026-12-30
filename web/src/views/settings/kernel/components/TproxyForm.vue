<!--
  内核设置 · 透明代理(tproxyGet / Put):接管方式、进内核的端口筛选、屏蔽 QUIC、IPv6,以及默认折叠的 TUN 高级参数。
  页面跨页读取 DNS 设置(FakeIP、DNS 劫持)与目标分流的入口模式传进来:TUN 地址与 FakeIP 地址段重叠时拦下保存;
  目标分流用白名单入口时开启透明代理,而 FakeIP 或 DNS 劫持没开,也拦下保存(后端都同样核对)。
-->
<script setup lang="ts">
import { computed, ref, useId, watch } from 'vue'
import { RouterLink } from 'vue-router'
import { ChevronRight } from '@lucide/vue'
import {
  api,
  portFilterModeValues,
  tProxyModeValues,
  type EntryMode,
  type FakeIP,
  type PortFilterMode,
  type TProxyMode,
  type TProxySettings,
} from '@/api'
import type { Resource } from '@/composables/useResource'
import { tproxyMode } from '@/styles/semantic'
import {
  ChoiceCards,
  GuideHint,
  IntField,
  ResourceState,
  SaveBar,
  SettingsSection,
  SwitchRow,
  useAction,
  tunFakeIpOverlaps,
  useDraft,
  useFieldErrors,
  validatePortList,
  whitelistWithoutFakeIp,
  whitelistWithoutHijack,
} from '@/views/shared'
import { validateIfName, validateIntOrDefault, validateTunAddress } from './validators'

type Errors = Partial<
  Record<'ports' | 'interfaceName' | 'mtu' | 'inet4Address' | 'inet6Address' | 'udpTimeoutSec', string>
>

const props = defineProps<{
  resource: Resource<TProxySettings>
  /** DNS 设置里的 FakeIP(跨页读取);读不到时为空,不做相关核对。 */
  fakeip?: FakeIP
  /** DNS 设置里的 DNS 劫持开关(跨页读取);读不到时为空,不做相关核对。 */
  hijack?: boolean
  /** 目标分流的入口模式(跨页读取);读不到时为空,不做相关提醒。 */
  entryMode?: EntryMode
}>()
const emit = defineEmits<{ saved: [value: TProxySettings] }>()

// 选项按契约里的取值顺序列出;契约加了取值而这里没配文字时 typecheck 会失败。
const MODE_TEXT: Record<TProxyMode, { badge?: string; desc: string }> = {
  auto_redirect: {
    badge: '推荐',
    desc: '内核写入转发规则。开销小。兼容性好。',
  },
  tun: {
    desc: '只经 TUN 网卡接管流量。「自动重定向」用不了时的备选，开销略高。',
  },
  off: {
    desc: '不接管局域网流量，只保留本机入站。共享网络、诊断等仍可使用。',
  },
}
const modeOptions = tProxyModeValues.map((value) => ({ value, ...MODE_TEXT[value], title: tproxyMode[value].label }))

// 端口筛选由内核的路由规则实现(内核不能按端口在入口放行):直连的连接仍经过内核,只是不走代理。
const PORT_MODE_LABEL: Record<PortFilterMode, string> = {
  all: '全部端口都按目标分流',
  whitelist: '只有所列端口按目标分流，其余端口直连',
  blacklist: '所列端口直连，其余端口按目标分流',
}
const PORT_MODES = portFilterModeValues.map((value) => ({ value, label: PORT_MODE_LABEL[value] }))

const STACKS = [
  { value: 'system', label: 'system · 系统协议栈' },
  { value: 'gvisor', label: 'gvisor · 用户态协议栈' },
  { value: 'mixed', label: 'mixed。TCP 用 system。UDP 用 gvisor。' },
]

const draft = useDraft(() => props.resource.data.value)
const { form } = draft
const uid = useId()
const tunOpen = ref(false)

const stacks = computed(() => {
  const current = form.value?.tun.stack
  if (!current || STACKS.some((s) => s.value === current)) return STACKS
  return [...STACKS, { value: current, label: `${current}（当前值）` }]
})

/** TUN 地址与 FakeIP 地址段重叠的说明(两边都写了就核对,与后端一致);FakeIP 设置读不到时不核对。 */
function overlapError(family: 4 | 6): string | undefined {
  const f = form.value
  const o = f && props.fakeip ? tunFakeIpOverlaps(f.tun, props.fakeip).find((x) => x.family === family) : undefined
  return o ? `与 FakeIP 段 ${o.range} 重叠。请换一个段。` : undefined
}

const errors = computed<Errors>(() => {
  const f = form.value
  if (!f) return {}
  const t = f.tun
  const inet6 = t.inet6Address?.trim()
  // 范围与写法与后端保存透明代理设置时的检查一致;MTU 与 UDP 超时留空(或 0)用内核默认值。
  return {
    ports: f.portFilter.mode === 'all' ? undefined : validatePortList(f.portFilter.ports ?? ''),
    interfaceName: validateIfName(t.interfaceName),
    mtu: validateIntOrDefault(t.mtu, 1280, 65535),
    inet4Address: validateTunAddress(t.inet4Address, 4) ?? overlapError(4),
    inet6Address: inet6
      ? (validateTunAddress(inet6, 6) ?? overlapError(6))
      : f.ipv6
        ? '开启 IPv6 时要填 IPv6 地址'
        : undefined,
    udpTimeoutSec: validateIntOrDefault(t.udpTimeoutSec, 10, 3600),
  }
})

/**
 * 目标分流用白名单入口时开启透明代理,DNS 设置里还没开启的 FakeIP / DNS 劫持:按域名走代理的网站拿不到 FakeIP 地址,
 * 在入口被放行。后端保存透明代理设置时同样核对(字段 mode),这里事先说明并拦下保存。
 * 入口模式或 DNS 设置读不到时不判断,以后端为准。
 */
const whitelistNeeds = computed(() => {
  const f = form.value
  const entry = props.entryMode
  if (!f || !entry) return ''
  const missing = [
    props.fakeip && whitelistWithoutFakeIp(entry, f.mode, props.fakeip.enabled) ? 'FakeIP' : '',
    props.hijack !== undefined && whitelistWithoutHijack(entry, f.mode, props.hijack) ? 'DNS 劫持' : '',
  ].filter(Boolean)
  return missing.join(' 与 ')
})
const valid = computed(() => !Object.values(errors.value).some(Boolean) && !whitelistNeeds.value)

// 保存失败时后端指出的字段(如 tun.mtu),标到对应的输入框下;本地校验的错误优先,页面一改就不再标。
const fields = useFieldErrors()
watch(form, () => fields.clear(), { deep: true })
const FIELD_PATHS: Record<keyof Errors, string> = {
  ports: 'portFilter.ports',
  interfaceName: 'tun.interfaceName',
  mtu: 'tun.mtu',
  inet4Address: 'tun.inet4Address',
  inet6Address: 'tun.inet6Address',
  udpTimeoutSec: 'tun.udpTimeoutSec',
}
const shown = computed<Errors>(() => {
  const e = errors.value
  const out: Errors = {}
  for (const k of Object.keys(FIELD_PATHS) as (keyof Errors)[]) out[k] = e[k] ?? fields.at(FIELD_PATHS[k])
  return out
})
const tunErrors = computed(() => {
  const e = shown.value
  const listed = [e.interfaceName, e.mtu, e.inet4Address, e.inet6Address, e.udpTimeoutSec].filter(Boolean).length
  return listed || (fields.at('tun') ? 1 : 0)
})

const save = useAction((body: TProxySettings) => api.tproxyPut(body), {
  success: '已保存透明代理设置',
  failure: '保存透明代理设置失败',
})

function normalized(f: TProxySettings): TProxySettings {
  const inet6 = f.tun.inet6Address?.trim()
  return {
    ...f,
    portFilter: { mode: f.portFilter.mode, ports: f.portFilter.ports?.trim() || undefined },
    tun: {
      ...f.tun,
      interfaceName: f.tun.interfaceName.trim(),
      inet4Address: f.tun.inet4Address.trim(),
      inet6Address: inet6 || undefined,
    },
  }
}

async function onSave() {
  const f = form.value
  if (!f) return
  if (!valid.value) {
    if (tunErrors.value) tunOpen.value = true
    return
  }
  const r = await save.run(normalized(f))
  if (!r.ok) {
    // 出错字段在折叠的 TUN 高级参数里时展开它,让用户看到。
    if (fields.take(r.error) && fields.at('tun')) tunOpen.value = true
    return
  }
  draft.commit(r.value)
  emit('saved', r.value)
}

function onToggle(ev: Event) {
  tunOpen.value = (ev.target as HTMLDetailsElement).open
}
</script>

<template>
  <SettingsSection
    title="透明代理"
    description="决定怎样接管设备流量。"
    help="实际生效方式见上方运行状态。降级时会说明原因。"
  >
    <template #actions>
      <span v-if="draft.dirty.value" class="wf-tag wf-tag--warn">有未保存的修改</span>
    </template>
    <ResourceState :resource="resource" loading-label="正在读取透明代理设置…">
      <template #default>
        <form v-if="form" class="wf-card tp" novalidate @submit.prevent="onSave">
          <ChoiceCards
            v-model="form.mode"
            legend="接管方式"
            :options="modeOptions"
            :aria-describedby="whitelistNeeds || fields.at('mode') ? `${uid}-mode-error` : undefined"
          />
          <p v-if="whitelistNeeds" :id="`${uid}-mode-error`" class="wf-field__error" role="alert">
            入口是白名单。开启前先到
            <RouterLink :to="{ name: 'settings-dns' }">DNS 设置</RouterLink>
            打开 {{ whitelistNeeds }}。没开就在入口被放行。也可以到
            <RouterLink :to="{ name: 'settings-routing' }">目标分流</RouterLink>
            把入口改成黑名单。或选「不接管」。改好之前不能保存。
          </p>
          <p v-else-if="fields.at('mode')" :id="`${uid}-mode-error`" class="wf-field__error" role="alert">
            {{ fields.at('mode') }}
          </p>

          <p v-if="form.mode === 'off'" class="wf-banner" role="status">
            不接管时下面的参数不起作用。改回接管后才生效。
          </p>

          <div class="tp__ports">
            <div class="wf-field">
              <label :for="`${uid}-pf`" class="wf-field__label">按端口筛选</label>
              <select
                :id="`${uid}-pf`"
                v-model="form.portFilter.mode"
                class="wf-select"
                :aria-invalid="fields.at('portFilter.mode') ? 'true' : undefined"
                :aria-describedby="`${uid}-pf-hint${fields.at('portFilter.mode') ? ` ${uid}-pf-error` : ''}`"
              >
                <option v-for="p in PORT_MODES" :key="p.value" :value="p.value">{{ p.label }}</option>
              </select>
              <p :id="`${uid}-pf-hint`" class="wf-field__hint">
                直连的连接仍经过内核，只是不走代理。按端口筛选排在分流条目之前。
              </p>
              <p v-if="fields.at('portFilter.mode')" :id="`${uid}-pf-error`" class="wf-field__error">
                {{ fields.at('portFilter.mode') }}
              </p>
            </div>
            <div v-if="form.portFilter.mode !== 'all'" class="wf-field">
              <label :for="`${uid}-ports`" class="wf-field__label">
                {{ form.portFilter.mode === 'whitelist' ? '按目标分流的端口' : '直连的端口' }}
              </label>
              <input
                :id="`${uid}-ports`"
                v-model="form.portFilter.ports"
                type="text"
                class="wf-input wf-mono"
                autocomplete="off"
                spellcheck="false"
                placeholder="例如 80,443,8000-8100"
                :aria-invalid="shown.ports ? 'true' : undefined"
                :aria-describedby="`${uid}-ports-hint${shown.ports ? ` ${uid}-ports-error` : ''}`"
              />
              <p :id="`${uid}-ports-hint`" class="wf-field__hint">单个端口或端口段，用逗号分隔。</p>
              <p v-if="shown.ports" :id="`${uid}-ports-error`" class="wf-field__error">{{ shown.ports }}</p>
            </div>
          </div>

          <div class="tp__switches">
            <SwitchRow
              v-model="form.blockQuic"
              title="屏蔽 QUIC"
              description="拦下 QUIC，改走 TCP。"
              help="浏览器和应用会改用 TCP。分流更稳。"
            />
            <SwitchRow v-model="form.ipv6" title="IPv6" description="同时接管 IPv6 流量；关闭时只接管 IPv4。" />
            <GuideHint topic="ipv6">别的设备下发 IPv6 时可能绕开。这个开关管不到。</GuideHint>
          </div>

          <details class="tp__tun" :open="tunOpen" @toggle="onToggle">
            <summary class="tp__tun-summary">
              <ChevronRight :size="16" aria-hidden="true" class="tp__chevron" />
              <span class="tp__tun-title">TUN 高级参数</span>
              <span v-if="tunErrors" class="wf-tag wf-tag--danger">{{ tunErrors }} 处需要修改</span>
              <span v-else class="wf-muted tp__tun-note">一般不需要修改。</span>
            </summary>
            <div class="tp__tun-body">
              <div class="wf-field">
                <label :for="`${uid}-if`" class="wf-field__label">网卡名</label>
                <input
                  :id="`${uid}-if`"
                  v-model="form.tun.interfaceName"
                  type="text"
                  class="wf-input wf-mono"
                  autocomplete="off"
                  spellcheck="false"
                  :aria-invalid="shown.interfaceName ? 'true' : undefined"
                  :aria-describedby="`${uid}-if-hint${shown.interfaceName ? ` ${uid}-if-error` : ''}`"
                />
                <p :id="`${uid}-if-hint`" class="wf-field__hint">最多 15 个字符。不能和系统网卡同名。</p>
                <p v-if="shown.interfaceName" :id="`${uid}-if-error`" class="wf-field__error">
                  {{ shown.interfaceName }}
                </p>
              </div>
              <IntField
                v-model="form.tun.mtu"
                label="MTU"
                optional
                hint="1280–65535；留空用内核默认值。"
                :error="shown.mtu"
              />
              <div class="wf-field">
                <label :for="`${uid}-stack`" class="wf-field__label">协议栈</label>
                <select
                  :id="`${uid}-stack`"
                  v-model="form.tun.stack"
                  class="wf-select"
                  :aria-invalid="fields.at('tun.stack') ? 'true' : undefined"
                  :aria-describedby="fields.at('tun.stack') ? `${uid}-stack-error` : undefined"
                >
                  <option v-for="s in stacks" :key="s.value" :value="s.value">{{ s.label }}</option>
                </select>
                <p v-if="fields.at('tun.stack')" :id="`${uid}-stack-error`" class="wf-field__error">
                  {{ fields.at('tun.stack') }}
                </p>
              </div>
              <div class="wf-field">
                <label :for="`${uid}-v4`" class="wf-field__label">IPv4 地址</label>
                <input
                  :id="`${uid}-v4`"
                  v-model="form.tun.inet4Address"
                  type="text"
                  class="wf-input wf-mono"
                  autocomplete="off"
                  spellcheck="false"
                  placeholder="例如 172.19.0.1/30"
                  :aria-invalid="shown.inet4Address ? 'true' : undefined"
                  :aria-describedby="`${uid}-v4-hint${shown.inet4Address ? ` ${uid}-v4-error` : ''}`"
                />
                <p :id="`${uid}-v4-hint`" class="wf-field__hint">不能和 FakeIP 段重叠。</p>
                <p v-if="shown.inet4Address" :id="`${uid}-v4-error`" class="wf-field__error">
                  {{ shown.inet4Address }}
                </p>
              </div>
              <div class="wf-field">
                <label :for="`${uid}-v6`" class="wf-field__label">IPv6 地址</label>
                <input
                  :id="`${uid}-v6`"
                  v-model="form.tun.inet6Address"
                  type="text"
                  class="wf-input wf-mono"
                  autocomplete="off"
                  spellcheck="false"
                  placeholder="例如 fdfe:dcba:9876::1/126"
                  :aria-invalid="shown.inet6Address ? 'true' : undefined"
                  :aria-describedby="`${uid}-v6-hint${shown.inet6Address ? ` ${uid}-v6-error` : ''}`"
                />
                <p :id="`${uid}-v6-hint`" class="wf-field__hint">
                  开了 IPv6 才必填。没开可以留空。不能和它的 IPv6 段重叠。
                </p>
                <p v-if="shown.inet6Address" :id="`${uid}-v6-error`" class="wf-field__error">
                  {{ shown.inet6Address }}
                </p>
              </div>
              <IntField
                v-model="form.tun.udpTimeoutSec"
                label="UDP 超时"
                unit="秒"
                optional
                hint="空闲秒数，10 到 3600。留空用默认值。"
                :error="shown.udpTimeoutSec"
              />
              <SwitchRow
                v-model="form.tun.strictRoute"
                class="tp__wide"
                title="严格路由"
                description="不让流量绕开 TUN 网卡，避免泄露。少数环境下可能影响本机访问局域网。"
              />
            </div>
          </details>
        </form>
        <SaveBar
          :dirty="draft.dirty.value"
          :saving="save.busy.value"
          :outdated="draft.outdated.value"
          :can-save="valid"
          @save="onSave"
          @reset="draft.reset"
        />
      </template>
    </ResourceState>
  </SettingsSection>
</template>

<style scoped>
.tp {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-5);
}

.tp__ports {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(min(100%, 260px), 1fr));
  gap: var(--wf-space-4) var(--wf-space-5);
  align-items: start;
}

.tp__switches {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-4);
}

.tp__tun {
  border-top: var(--wf-border-width) solid var(--wf-border);
  padding-top: var(--wf-space-4);
}

.tp__tun-summary {
  display: flex;
  align-items: center;
  gap: var(--wf-space-2);
  cursor: pointer;
  list-style: none;
  border-radius: var(--wf-radius-sm);
}

.tp__tun-summary::-webkit-details-marker {
  display: none;
}

.tp__chevron {
  flex: none;
  color: var(--wf-text-3);
  transition: transform var(--wf-duration-fast) var(--wf-ease);
}

.tp__tun[open] .tp__chevron {
  transform: rotate(90deg);
}

.tp__tun-title {
  font-weight: var(--wf-weight-medium);
}

.tp__tun-note {
  font-size: var(--wf-text-sm);
}

.tp__tun-body {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(min(100%, 220px), 1fr));
  gap: var(--wf-space-4) var(--wf-space-5);
  align-items: start;
  margin-top: var(--wf-space-4);
}

.tp__wide {
  grid-column: 1 / -1;
}
</style>
