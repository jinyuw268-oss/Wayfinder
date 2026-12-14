<!--
  接入指南(/guide):工作原理、接入设备(单台手动设置 / 主路由 DHCP 整网下发,回退与单点故障)、确认生效、常见问题与坑点。
  静态内容,不调用接口;步骤里的旁路由地址取打开面板用的主机名。文字在 content.ts,与 docs/guide.md 同结构。
  地址带坑点锚点(设置项旁的提示链过来)时滚到那一条,焦点落在它的标题上。
-->
<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { RouterLink, useRoute, type RouteRecordRaw } from 'vue-router'
import { TriangleAlert } from '@lucide/vue'
import PageHeader from '@/components/PageHeader.vue'
import { routes } from '@/router/routes'
import { CopyButton, SegmentedRadio } from '@/views/shared'
import GuideText from './components/GuideText.vue'
import {
  addressText,
  pitfalls,
  platforms,
  platformSteps,
  routerAddress,
  type GuideLinkTarget,
  type PlatformKey,
} from './content'

const route = useRoute()

const pageHost = location.hostname
const address = routerAddress(pageHost)
const addr = addressText(address)
const dhcpOption = (code: number) => `\`${code},${address.exact ? address.text : '<旁路由地址>'}\``

const platform = ref<PlatformKey>('android')
const steps = computed(() => platformSteps[platform.value](addr))

const flatten = (list: RouteRecordRaw[]): RouteRecordRaw[] => list.flatMap((r) => [r, ...flatten(r.children ?? [])])
const titles = new Map(flatten(routes).map((r) => [r.name, r.meta?.title]))
/** 站内页面的名称,取路由表里的标题。 */
const titleOf = (name: GuideLinkTarget) => titles.get(name) ?? name

let frame = 0
/** 滚到锚点指的坑点条目,焦点放到它的标题上。 */
function reveal(hash: string) {
  cancelAnimationFrame(frame)
  const id = decodeURIComponent(hash.replace(/^#/, ''))
  if (!id) return
  // 路由的 scrollBehavior 每次导航都先回到顶部(router/index.ts);下一帧再滚,排在它之后。
  frame = requestAnimationFrame(() => {
    const target = document.getElementById(id)
    if (!target) return
    target.scrollIntoView({ block: 'start' })
    target.querySelector<HTMLElement>('h3')?.focus({ preventScroll: true })
  })
}
onMounted(() => reveal(route.hash))
watch(
  () => route.hash,
  (h) => reveal(h),
)
onBeforeUnmount(() => cancelAnimationFrame(frame))
</script>

<template>
  <div class="wf-stack guide">
    <PageHeader title="接入指南" description="设备怎么接入旁路由、怎么确认生效，以及接入与设置上常见的坑。" />

    <section class="wf-card guide__card" aria-labelledby="guide-how">
      <h2 id="guide-how" class="wf-card__title">工作原理</h2>
      <ol class="guide__list">
        <li>
          设备查询域名时，DNS 劫持把查询交给内核：要走代理的域名立即拿到一个
          FakeIP（虚拟地址），直连的域名查出真实地址。
        </li>
        <li>
          连接经过旁路由的透明代理入口：FakeIP
          的连接进内核；拿到真实地址的直连连接，按入口模式进内核直连出去。白名单入口，或开了「直连不进内核」「直连应答放行」时，在入口直接放行。
        </li>
        <li>
          进了内核的连接，命中的终端策略优先；其余按目标分流从上到下第一条命中的条目决定出口，一条都没命中的走兜底出口。
        </li>
      </ol>
      <p class="wf-secondary">
        所以网关和 DNS 两样都要交给旁路由：只改网关，DNS 查询发给主路由，拿不到 FakeIP；只改 DNS，拿到 FakeIP
        的连接却发给主路由，要走代理的网站都打不开。
      </p>
    </section>

    <section class="wf-card guide__card" aria-labelledby="guide-connect">
      <h2 id="guide-connect" class="wf-card__title">接入设备</h2>
      <div class="guide__address">
        <div class="guide__address-row">
          <span class="guide__address-label">旁路由地址</span>
          <code v-if="address.exact" class="guide__address-value">{{ address.text }}</code>
          <span v-else class="guide__address-value guide__address-value--unknown">{{ address.text }}</span>
          <CopyButton v-if="address.exact" :text="address.text" title="复制旁路由地址" />
        </div>
        <p v-if="address.exact" class="wf-field__hint">
          取自你打开面板用的地址；经端口转发或 VPN 打开面板时，换成旁路由在局域网里的地址。
        </p>
        <p v-else class="wf-field__hint">
          你是用「{{ pageHost }}」打开面板的，它不能当网关填：下面的步骤里请填旁路由在局域网里的 IPv4 地址。
        </p>
      </div>

      <div class="guide__block">
        <h3>开始之前</h3>
        <ul class="guide__list">
          <li>旁路由本身能当网关用：LAN 口是固定地址，网关与 DNS 指向主路由，自己不开 DHCP。</li>
          <li>
            内核在运行，内核设置里透明代理不是「不接管」，DNS 设置里「劫持局域网 DNS」开着；出厂就是这样。
            <span class="guide__links">
              <RouterLink :to="{ name: 'settings-kernel' }">内核设置</RouterLink>
              、
              <RouterLink :to="{ name: 'settings-dns' }">DNS 设置</RouterLink>
            </span>
          </li>
          <li>记下主路由的地址与它原来的 DHCP 设置，出问题时用来回退。</li>
        </ul>
      </div>

      <div class="guide__block">
        <h3>方式一：单台设备手动设置</h3>
        <p>
          把设备的 IP 设置改成手动：IP
          地址填同网段里没人用的地址（长期用最好在主路由上把它保留给这台设备），子网掩码通常是
          <code class="guide__code">255.255.255.0</code>，网关与 DNS 都只填旁路由地址。
        </p>
        <SegmentedRadio v-model="platform" legend="设备的系统" :options="platforms" />
        <ol class="guide__list" aria-live="polite">
          <li v-for="(s, i) in steps" :key="`${platform}-${i}`"><GuideText :text="s" /></li>
        </ol>
      </div>

      <div class="guide__block">
        <h3>方式二：主路由 DHCP 整网下发</h3>
        <ul class="guide__list">
          <li>
            <GuideText
              :text="`OpenWrt 做主路由：「网络 → 接口 → LAN → 编辑 → DHCP 服务器 → 高级设置」的「DHCP 选项」里加 ${dhcpOption(3)}（网关）与 ${dhcpOption(6)}（DNS）。`"
            />
          </li>
          <li>
            其他路由器：在 DHCP 服务器的设置里把「默认网关」「首选 DNS」一类的选项改成旁路由地址（各品牌叫法不同）。
          </li>
          <li>
            主路由改不了下发的网关时，可以关掉它的 DHCP，改由旁路由下发（旁路由 LAN 接口的 DHCP
            服务器取消「忽略此接口」）；代价是旁路由宕机时设备连地址都拿不到。
          </li>
          <li>设备续租后才换上新设置；想马上生效，在设备上断开再连上网络。</li>
        </ul>
      </div>

      <div class="guide__block">
        <h3>先单台、再整网</h3>
        <p>先用方式一接入一台常用的设备，用上一两天、按下面的「确认生效」核对没问题，再整网接入。</p>
      </div>

      <div class="guide__block">
        <h3>回退</h3>
        <ul class="guide__list">
          <li>单台设备：IP 设置与 DNS 都改回自动获取。</li>
          <li>整网：删掉主路由 DHCP 里加的选项（或重新打开主路由的 DHCP），设备断开重连后由主路由上网。</li>
          <li>
            只想暂时不走代理：在内核设置里停止内核（也会关掉开机自启），接入的设备仍经旁路由上网。
            <RouterLink :to="{ name: 'settings-kernel' }">内核设置</RouterLink>
          </li>
        </ul>
      </div>

      <div class="guide__block">
        <h3 class="guide__warn-title"><TriangleAlert :size="16" aria-hidden="true" />单点故障</h3>
        <p>
          旁路由一停（关机、重启、升级、网络配置出错），网关指向它的设备全部断网；内核出问题时有直连兜底，旁路由整机不在时没有。
        </p>
        <ul class="guide__list">
          <li>
            关键设备（NAS、工作电脑、摄像头、智能家居网关等）不接入，网关与 DNS
            留在主路由。主路由能按设备下发地址时，可以只给需要代理的设备下发旁路由地址。
          </li>
          <li>升级、重启或改网络设置挑没人用网的时候，动手前想好回退办法。</li>
          <li>记住主路由的地址：旁路由不通时，把设备改回自动获取就能恢复上网。</li>
        </ul>
      </div>
    </section>

    <section class="wf-card guide__card" aria-labelledby="guide-verify">
      <h2 id="guide-verify" class="wf-card__title">确认生效</h2>
      <ul class="guide__list">
        <li>
          概览的「网络检测」：直连与代理各测一次；检测从路由器上发起，不代表某台设备。
          <RouterLink :to="{ name: 'overview' }">打开概览</RouterLink>
        </li>
        <li>
          规则页：输入要走代理的网站，看命中的条目与出口；「来源终端」填设备的 IP 或 MAC
          时按终端策略推算。「真实路由」会真实访问一次目标。
          <RouterLink :to="{ name: 'rules' }">打开规则页</RouterLink>
        </li>
        <li>
          连接页：按来源搜设备的 IP，应能看到它的连接与出口链；一条都没有，多半是网关没指过来、走了
          IPv6，或者在入口被放行了。
          <RouterLink :to="{ name: 'connections' }">打开连接页</RouterLink>
        </li>
        <li>
          在设备上分别打开一个国内、一个国外的「查 IP」网站：国外的应显示节点所在的地区，国内的显示本地宽带的地址。
        </li>
      </ul>
    </section>

    <section class="wf-card guide__card" aria-labelledby="guide-pitfalls">
      <h2 id="guide-pitfalls" class="wf-card__title">常见问题与坑点</h2>
      <nav class="guide__toc" aria-label="坑点目录">
        <RouterLink v-for="p in pitfalls" :key="p.id" :to="{ hash: `#${p.id}` }" class="guide__toc-link">
          {{ p.title }}
        </RouterLink>
      </nav>
      <article
        v-for="p in pitfalls"
        :id="p.id"
        :key="p.id"
        class="guide__block guide__pitfall"
        :aria-labelledby="`${p.id}-title`"
      >
        <h3 :id="`${p.id}-title`" tabindex="-1">{{ p.title }}</h3>
        <p v-for="(t, i) in p.body" :key="i"><GuideText :text="t" /></p>
        <p class="guide__links">
          <span class="wf-muted">相关页面</span>
          <RouterLink v-for="name in p.links" :key="name" :to="{ name }" class="guide__link">
            {{ titleOf(name) }}
          </RouterLink>
        </p>
      </article>
    </section>
  </div>
</template>

<style scoped>
.guide__card {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-3);
}

.guide__block {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-2);
  padding-top: var(--wf-space-4);
  border-top: var(--wf-border-width) solid var(--wf-border);
  min-width: 0;
}

.guide__block h3 {
  font-size: var(--wf-text-md);
}

.guide__list {
  margin: 0;
  padding-left: 1.5em;
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-1);
}

.guide__code {
  padding: 0 var(--wf-space-1);
  border-radius: var(--wf-radius-sm);
  background: var(--wf-surface-2);
}

.guide__address {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-1);
  padding: var(--wf-space-3) var(--wf-space-4);
  border-radius: var(--wf-radius-md);
  background: var(--wf-accent-soft);
}

.guide__address-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--wf-space-2) var(--wf-space-3);
}

.guide__address-label {
  font-size: var(--wf-text-sm);
  font-weight: var(--wf-weight-medium);
  color: var(--wf-text-2);
}

.guide__address-value {
  font-size: var(--wf-text-lg);
  font-weight: var(--wf-weight-bold);
}

.guide__address-value--unknown {
  font-size: var(--wf-text-md);
  font-weight: var(--wf-weight-medium);
}

.guide__warn-title {
  display: flex;
  align-items: center;
  gap: var(--wf-space-2);
  color: var(--wf-warn);
}

.guide__toc {
  display: flex;
  flex-wrap: wrap;
  gap: var(--wf-space-1) var(--wf-space-2);
}

.guide__toc-link {
  padding: var(--wf-space-1) var(--wf-space-2);
  border-radius: var(--wf-radius-sm);
  background: var(--wf-surface-2);
  font-size: var(--wf-text-sm);
}

.guide__pitfall {
  scroll-margin-top: var(--wf-space-4);
}

.guide__links {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--wf-space-1) var(--wf-space-3);
  font-size: var(--wf-text-sm);
}
</style>
