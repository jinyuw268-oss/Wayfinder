<!--
  DNS 设置(/settings/dns):代理 / 直连 / 节点专用 DNS 服务器、FakeIP、劫持局域网 DNS 与查询策略、DNS 改写、直连应答放行。
  整页一份草稿,底部保存栏统一保存;直连应答放行要看内核是否具备 direct_answer 能力(跨页读取 kernelStatus)。
  跨页读取透明代理设置(tproxyGet)与目标分流设置(routingGet),事先核对这几条约束(后端保存时同样核对):
  透明代理开着、目标分流用白名单入口时不能关闭 FakeIP,也不能关闭 DNS 劫持;FakeIP 地址段不能与 TUN 网卡地址重叠。
-->
<script setup lang="ts">
import { computed, ref, useId, watch } from 'vue'
import { RouterLink } from 'vue-router'
import { api, type DNSServer, type DNSSettings } from '@/api'
import { useResource } from '@/composables/useResource'
import {
  ConfirmDialog,
  GuideHint,
  ResourceState,
  SaveBar,
  SettingsSection,
  SwitchRow,
  useAction,
  useApplyToasts,
  useDraft,
  useEvents,
  useFieldErrors,
  tunFakeIpOverlaps,
  validateCidrOf,
  whitelistWithoutFakeIp,
  whitelistWithoutHijack,
} from '@/views/shared'
import DirectAnswerPanel from './components/DirectAnswerPanel.vue'
import DnsRewriteList from './components/DnsRewriteList.vue'
import DnsServerList from './components/DnsServerList.vue'
import { rewriteErrors, validateDnsAddress, type DnsListKind } from './components/validators'

useApplyToasts()

const dns = useResource((s) => api.dnsGet(s))
const kernel = useResource((s) => api.kernelStatus(s))
const tproxy = useResource((s) => api.tproxyGet(s))
const routing = useResource((s) => api.routingGet(s))
const reloadSettings = () => {
  void dns.reload()
  void tproxy.reload()
  void routing.reload()
}
useEvents('settings.changed', reloadSettings, { onReconnect: reloadSettings })
useEvents('kernel.state', () => void kernel.reload(), { onReconnect: () => void kernel.reload() })

const draft = useDraft(() => dns.data.value)
const { form } = draft
const uid = useId()

const FORMATS = [
  { code: '223.5.5.5', desc: '普通 UDP。也可写成 IP:端口。' },
  { code: 'tcp://…', desc: '经 TCP 查询' },
  { code: 'tls://…', desc: 'DNS over TLS' },
  { code: 'https://…/dns-query', desc: 'DNS over HTTPS' },
  { code: 'quic://…', desc: 'DNS over QUIC' },
  { code: 'h3://…/dns-query', desc: 'DNS over HTTP/3' },
  { code: 'dhcp://auto', desc: '用上级 DHCP 下发的 DNS。只给直连。auto 可换成网卡名。' },
  { code: 'local', desc: '用路由器自己的 DNS。只给直连。' },
]

const STRATEGIES = [
  { value: 'prefer_ipv4', label: '优先 IPv4' },
  { value: 'prefer_ipv6', label: '优先 IPv6' },
  { value: 'ipv4_only', label: '只用 IPv4' },
  { value: 'ipv6_only', label: '只用 IPv6' },
]

const strategies = computed(() => {
  const current = form.value?.strategy
  if (!current || STRATEGIES.some((s) => s.value === current)) return STRATEGIES
  return [...STRATEGIES, { value: current, label: `${current}（当前值）` }]
})

const kernelStopped = computed(() => {
  const k = kernel.data.value
  return k !== undefined && k.state !== 'running'
})

const listInvalid = (list: DNSServer[] | undefined, min: number, kind: DnsListKind) =>
  (list ?? []).length < min || (list ?? []).some((s) => validateDnsAddress(s.address, kind) !== undefined)

/**
 * 透明代理开着、目标分流用白名单入口时关掉 FakeIP:后端不接受,事先说明并拦下保存。
 * 透明代理或目标分流设置读不到时不判断,以后端为准。
 */
const fakeipRequired = computed(() => {
  const f = form.value
  const tp = tproxy.data.value
  const r = routing.data.value
  return !!f && !!tp && !!r && whitelistWithoutFakeIp(r.entryMode, tp.mode, f.fakeip.enabled)
})

/** 同样的条件下关掉 DNS 劫持:局域网设备的 DNS 查询不进内核、拿不到 FakeIP 地址,后端也不接受。 */
const hijackRequired = computed(() => {
  const f = form.value
  const tp = tproxy.data.value
  const r = routing.data.value
  return !!f && !!tp && !!r && whitelistWithoutHijack(r.entryMode, tp.mode, f.hijack)
})

/** FakeIP 地址段与 TUN 网卡地址重叠的说明(两边都写了就核对,与后端一致);TUN 地址读不到时不核对。 */
function overlapError(family: 4 | 6): string | undefined {
  const f = form.value
  const tun = tproxy.data.value?.tun
  const o = f && tun ? tunFakeIpOverlaps(tun, f.fakeip).find((x) => x.family === family) : undefined
  return o ? `与 TUN 地址 ${o.tun} 重叠。请换一个段。` : undefined
}

const errors = computed(() => {
  const f = form.value
  if (!f) return { lists: false, rewrites: false, inet4: undefined, inet6: undefined }
  const v4 = f.fakeip.inet4Range?.trim() ?? ''
  const v6 = f.fakeip.inet6Range?.trim() ?? ''
  return {
    lists:
      listInvalid(f.proxyServers, 1, 'proxy') ||
      listInvalid(f.directServers, 1, 'direct') ||
      listInvalid(f.nodeServers, 0, 'node'),
    rewrites: rewriteErrors(f.rewrites ?? []).some((e) => e.domain !== undefined || e.addresses !== undefined),
    inet4: v4
      ? (validateCidrOf(v4, 4) ?? overlapError(4))
      : f.fakeip.enabled && (askSave.value || touchedInet4.value)
        ? '开启 FakeIP 时要填 IPv4 段'
        : undefined,
    inet6: v6 ? (validateCidrOf(v6, 6) ?? overlapError(6)) : undefined,
  }
})
const valid = computed(
  () =>
    !errors.value.lists &&
    !errors.value.rewrites &&
    !errors.value.inet4 &&
    !errors.value.inet6 &&
    !fakeipRequired.value &&
    !hijackRequired.value,
)

function setRange(key: 'inet4Range' | 'inet6Range', ev: Event) {
  if (!form.value) return
  if (key === 'inet4Range') touchedInet4.value = true
  const v = (ev.target as HTMLInputElement).value
  form.value.fakeip[key] = v === '' ? undefined : v
}

function normalized(f: DNSSettings): DNSSettings {
  const plain = (list: DNSServer[]) => list.map((s) => ({ address: s.address.trim() }))
  return {
    ...f,
    proxyServers: f.proxyServers.map((s) => ({ ...s, address: s.address.trim() })),
    directServers: plain(f.directServers),
    nodeServers: f.nodeServers ? plain(f.nodeServers) : undefined,
    fakeip: {
      enabled: f.fakeip.enabled,
      inet4Range: f.fakeip.inet4Range?.trim() || undefined,
      inet6Range: f.fakeip.inet6Range?.trim() || undefined,
    },
    rewrites: f.rewrites?.map((r) => ({ ...r, domain: r.domain.trim(), addresses: r.addresses.map((a) => a.trim()) })),
  }
}

const save = useAction((body: DNSSettings) => api.dnsPut(body), {
  success: '已保存 DNS 设置',
  failure: '保存 DNS 设置失败',
})

// 保存失败时后端指出的字段(如 fakeip.inet4Range、proxyServers[1].exit),标到对应的位置;页面一改就不再标。
const fields = useFieldErrors()
const askSave = ref(false)
const touchedInet4 = ref(false)
watch(form, () => fields.clear(), { deep: true })
const inet4Shown = computed(() => errors.value.inet4 ?? fields.at('fakeip.inet4Range'))
const inet6Shown = computed(() => errors.value.inet6 ?? fields.at('fakeip.inet6Range'))

async function onSave() {
  askSave.value = true
  const f = form.value
  if (!f || !valid.value) return
  const r = await save.run(normalized(f))
  if (r.ok) draft.commit(r.value)
  else fields.take(r.error)
}
</script>

<template>
  <div class="wf-stack">
    <div v-if="kernelStopped" class="wf-banner" role="status">内核未运行。设置可先保存。启动后才生效。</div>
    <ResourceState :resource="dns" loading-label="正在读取 DNS 设置…">
      <template #default>
        <div v-if="form" class="wf-stack">
          <SettingsSection
            title="DNS 服务器"
            description="按分流交给代理或直连 DNS。"
            help="列表可以上下移动，调整先后。"
          >
            <div class="wf-card">
              <h3 class="dns__formats-title">地址写法</h3>
              <dl class="dns__formats">
                <div v-for="f in FORMATS" :key="f.code" class="dns__format">
                  <dt class="wf-mono">{{ f.code }}</dt>
                  <dd class="wf-secondary">{{ f.desc }}</dd>
                </div>
              </dl>
            </div>

            <SettingsSection
              level="h3"
              title="代理 DNS"
              description="查走代理的域名。"
              help="经出口在远端查。不能填本机或局域网地址。每行选一个出口。不选则经首个自动择优组。与兜底出口无关。没有节点组时直接查。"
            >
              <div class="wf-card">
                <DnsServerList
                  v-model="form.proxyServers"
                  name="代理 DNS"
                  kind="proxy"
                  :min="1"
                  :fields="fields"
                  empty-text="还没有服务器。至少加一个。"
                />
              </div>
            </SettingsSection>

            <SettingsSection level="h3" title="直连 DNS" description="查直连域名，不经代理。">
              <div class="wf-card">
                <DnsServerList
                  v-model="form.directServers"
                  name="直连 DNS"
                  kind="direct"
                  :min="1"
                  :fields="fields"
                  empty-text="还没有服务器。至少加一个。"
                />
              </div>
            </SettingsSection>

            <SettingsSection
              level="h3"
              title="节点专用 DNS"
              description="只查节点域名。应答不按直连放行。"
              help="不混入普通网站和局域网查询。可以留空。"
            >
              <div class="wf-card">
                <DnsServerList
                  v-model="form.nodeServers"
                  name="节点专用 DNS"
                  kind="node"
                  :fields="fields"
                  :empty-as-undefined="dns.data.value?.nodeServers === undefined"
                  empty-text="没有设置节点专用 DNS。"
                />
              </div>
            </SettingsSection>
          </SettingsSection>

          <SettingsSection
            title="FakeIP"
            description="给代理域名一个虚拟地址。"
            help="真正的查询交给出口。连接更快。白名单入口且透明代理开着时必须开。地址段不能和 TUN 重叠。"
          >
            <div class="wf-card dns__card">
              <SwitchRow v-model="form.fakeip.enabled" title="启用 FakeIP" />
              <p v-if="fakeipRequired" class="wf-field__error" role="alert">
                目标分流是白名单入口。透明代理开着时不能关闭 FakeIP。走代理的站会在入口被放行。先到
                <!-- eslint-disable-next-line vue/html-closing-bracket-newline -->
                <RouterLink :to="{ name: 'settings-routing' }">目标分流</RouterLink
                >，把入口改成黑名单。改好之前不能保存。
              </p>
              <p v-else-if="fields.at('fakeip.enabled')" class="wf-field__error" role="alert">
                {{ fields.at('fakeip.enabled') }}
              </p>
              <div class="dns__grid">
                <div class="wf-field">
                  <label :for="`${uid}-v4`" class="wf-field__label">IPv4 段</label>
                  <input
                    :id="`${uid}-v4`"
                    :value="form.fakeip.inet4Range ?? ''"
                    type="text"
                    class="wf-input wf-mono"
                    autocomplete="off"
                    spellcheck="false"
                    placeholder="例如 198.18.0.0/15"
                    :aria-invalid="inet4Shown ? 'true' : undefined"
                    :aria-describedby="`${uid}-v4-hint${inet4Shown ? ` ${uid}-v4-error` : ''}`"
                    @input="setRange('inet4Range', $event)"
                  />
                  <p :id="`${uid}-v4-hint`" class="wf-field__hint">从这个网段分配。别和局域网重叠。</p>
                  <p v-if="inet4Shown" :id="`${uid}-v4-error`" class="wf-field__error">{{ inet4Shown }}</p>
                </div>
                <div class="wf-field">
                  <label :for="`${uid}-v6`" class="wf-field__label">IPv6 段</label>
                  <input
                    :id="`${uid}-v6`"
                    :value="form.fakeip.inet6Range ?? ''"
                    type="text"
                    class="wf-input wf-mono"
                    autocomplete="off"
                    spellcheck="false"
                    placeholder="例如 fc00::/18"
                    :aria-invalid="inet6Shown ? 'true' : undefined"
                    :aria-describedby="`${uid}-v6-hint${inet6Shown ? ` ${uid}-v6-error` : ''}`"
                    @input="setRange('inet6Range', $event)"
                  />
                  <p :id="`${uid}-v6-hint`" class="wf-field__hint">留空则只分配 IPv4 虚拟地址。</p>
                  <p v-if="inet6Shown" :id="`${uid}-v6-error`" class="wf-field__error">{{ inet6Shown }}</p>
                </div>
              </div>
            </div>
          </SettingsSection>

          <SettingsSection title="局域网 DNS 与查询策略">
            <div class="wf-card dns__card">
              <SwitchRow
                v-model="form.hijack"
                title="劫持局域网 DNS"
                description="把设备的 DNS 查询引进内核。白名单模式必须开。"
                help="关掉后查询不进内核。设备改了 DNS 也照样经过。"
              />
              <GuideHint topic="encrypted-dns"> 加密 DNS 劫持不到。它不走 53 端口。FakeIP 对它不起作用。 </GuideHint>
              <p v-if="hijackRequired" class="wf-field__error" role="alert">
                目标分流是白名单入口。透明代理开着时不能关闭 DNS 劫持。查询不进内核。先到
                <!-- eslint-disable-next-line vue/html-closing-bracket-newline -->
                <RouterLink :to="{ name: 'settings-routing' }">目标分流</RouterLink
                >，把入口改成黑名单。改好之前不能保存。
              </p>
              <p v-else-if="fields.at('hijack')" class="wf-field__error" role="alert">{{ fields.at('hijack') }}</p>
              <div class="dns__divider" />
              <div class="wf-field dns__strategy">
                <label :for="`${uid}-strategy`" class="wf-field__label">查询策略</label>
                <select
                  :id="`${uid}-strategy`"
                  v-model="form.strategy"
                  class="wf-select"
                  :aria-invalid="fields.at('strategy') ? 'true' : undefined"
                  :aria-describedby="`${uid}-strategy-hint${fields.at('strategy') ? ` ${uid}-strategy-error` : ''}`"
                >
                  <option v-for="s in strategies" :key="s.value" :value="s.value">{{ s.label }}</option>
                </select>
                <p :id="`${uid}-strategy-hint`" class="wf-field__hint">
                  两种地址都有时先用哪种。选「只用」时，另一种地址会丢弃。
                </p>
                <p v-if="fields.at('strategy')" :id="`${uid}-strategy-error`" class="wf-field__error">
                  {{ fields.at('strategy') }}
                </p>
              </div>
            </div>
          </SettingsSection>

          <SettingsSection
            title="DNS 改写"
            description="直接回答指定的地址。"
            help="不再查上游。从上往下取第一条。可选连同子域名。只对进了内核的查询生效。"
          >
            <div class="wf-card">
              <DnsRewriteList v-model="form.rewrites" :fields="fields" />
            </div>
          </SettingsSection>

          <SettingsSection title="直连应答放行">
            <div class="wf-card">
              <DirectAnswerPanel
                v-model="form.directAnswer"
                :kernel="kernel"
                :saved-enabled="dns.data.value?.directAnswer"
              />
            </div>
          </SettingsSection>

          <SaveBar
            :dirty="draft.dirty.value"
            :saving="save.busy.value"
            :outdated="draft.outdated.value"
            :can-save="valid"
            @save="onSave"
            @reset="draft.reset"
          />
        </div>
      </template>
    </ResourceState>
    <ConfirmDialog />
  </div>
</template>

<style scoped>
.dns__formats-title {
  font-size: var(--wf-text-sm);
  color: var(--wf-text-2);
  margin-bottom: var(--wf-space-3);
}

.dns__formats {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(min(100%, 240px), 1fr));
  gap: var(--wf-space-2) var(--wf-space-5);
  margin: 0;
}

.dns__format {
  display: flex;
  flex-direction: column;
  min-width: 0;
}

.dns__format dt {
  font-size: var(--wf-text-sm);
  font-weight: var(--wf-weight-medium);
}

.dns__format dd {
  margin: 0;
  font-size: var(--wf-text-xs);
}

.dns__card {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-4);
}

.dns__grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(min(100%, 240px), 1fr));
  gap: var(--wf-space-4) var(--wf-space-5);
  align-items: start;
}

.dns__divider {
  border-top: var(--wf-border-width) solid var(--wf-border);
}

.dns__strategy {
  max-width: 360px;
}
</style>
