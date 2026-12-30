<script setup lang="ts">
import { onBeforeUnmount, ref, watch } from 'vue'
import { pageVisible } from '@/composables/pageVisible'
import { retryDelayMs } from '@/composables/useResource'
import { gatewayReadFailure, readPassiveGateway, type PassiveGatewaySnapshot } from './passiveGateway'
import { gatewayDisplayMs } from './viewModel'

const props = defineProps<{ deviceId: string; context?: string }>()
const sample = ref<PassiveGatewaySnapshot>()
const reading = ref(false)
const problem = ref('')
const retrySeconds = ref<number>()
let controller: AbortController | undefined
let expiry: ReturnType<typeof setTimeout> | undefined
let retry: ReturnType<typeof setTimeout> | undefined
let countdown: ReturnType<typeof setInterval> | undefined
let notBefore = 0

function forgetSample() {
  if (expiry !== undefined) clearTimeout(expiry)
  expiry = undefined
  sample.value = undefined
}

function stopWaiting() {
  if (retry !== undefined) clearTimeout(retry)
  if (countdown !== undefined) clearInterval(countdown)
  retry = countdown = undefined
  retrySeconds.value = undefined
}

function clear() {
  controller?.abort()
  controller = undefined
  stopWaiting()
  forgetSample()
  reading.value = false
  problem.value = ''
}
watch([() => props.deviceId, () => props.context, pageVisible], clear, { flush: 'sync' })
onBeforeUnmount(clear)

function schedule(owner: AbortController, attempt: number, delay: number) {
  const due = performance.now() + delay
  retrySeconds.value = Math.ceil(delay / 1000)
  countdown = setInterval(() => {
    retrySeconds.value = Math.max(1, Math.ceil((due - performance.now()) / 1000))
  }, 1000)
  retry = setTimeout(() => {
    if (controller !== owner) return
    stopWaiting()
    void read(owner, attempt)
  }, delay)
}

async function read(owner: AbortController, attempt: number) {
  if (controller !== owner || !pageVisible.value) return
  reading.value = true
  problem.value = ''
  try {
    const gateway = await readPassiveGateway(props.deviceId, owner.signal)
    if (controller !== owner) return
    forgetSample()
    const remaining = gatewayDisplayMs(gateway.sampledAt)
    if (!remaining) {
      problem.value = '快照已过期或时间异常。请重新读取。'
      return
    }
    sample.value = gateway
    expiry = setTimeout(() => {
      forgetSample()
      if (!reading.value && !problem.value) problem.value = '快照已过期或时间异常。请重新读取。'
    }, remaining)
  } catch (error) {
    if (controller !== owner) return
    const failure = gatewayReadFailure(error)
    problem.value = failure.message
    if (failure.waitMs === undefined) {
      forgetSample()
      return
    }
    notBefore = performance.now() + failure.waitMs
    schedule(owner, attempt + 1, Math.max(retryDelayMs(attempt), failure.waitMs))
  } finally {
    if (controller === owner) reading.value = false
  }
}

function start() {
  if (!pageVisible.value || reading.value || retrySeconds.value !== undefined) return
  const owner = new AbortController()
  controller = owner
  // 取消重试会释放计时器，但之后再次点读仍须满足服务端的等待要求。
  const remaining = Math.ceil(notBefore - performance.now())
  if (remaining > 0) {
    problem.value = '请等待服务允许再次读取。'
    schedule(owner, 0, remaining)
  } else void read(owner, 0)
}
</script>

<template>
  <section class="wf-card wf-stack">
    <h3>所选设备的网关快照</h3>
    <p class="wf-secondary">默认关闭。仅在本地预览模式读取。</p>
    <button type="button" class="wf-btn" :disabled="reading || retrySeconds !== undefined" @click="start">
      读取网关快照
    </button>
    <p v-if="reading" role="status">正在读取网关记录…</p>
    <p v-else-if="problem" role="status">{{ problem }}</p>
    <p v-if="retrySeconds !== undefined">{{ retrySeconds }} 秒后重试。</p>
    <button
      v-if="reading || retrySeconds !== undefined"
      type="button"
      class="wf-btn"
      @click="clear"
    >
      停止读取
    </button>
    <p v-if="sample && (reading || problem)" class="wf-secondary">上次快照，仅供核对。不代表当前状态。</p>
    <dl v-if="sample">
      <dt>读取时刻</dt>
      <dd>
        <time :datetime="sample.sampledAt">{{ sample.sampledAt }}</time>
      </dd>
      <dt>防火墙记录</dt>
      <dd>{{ sample.guardRecorded ? '最近记录有守卫' : '没有可用记录' }}</dd>
      <template v-if="sample.localProtection">
        <dt>设备状态</dt>
        <dd>{{ sample.localProtection.state === 'paused' ? '已暂停' : '禁止放行' }}</dd>
        <dt>本机防火墙规则</dt>
        <dd>
          {{
            sample.localProtection.firewall === null
              ? '未核实'
              : sample.localProtection.firewall
                ? '已核实阻断规则'
                : '未找到阻断规则'
          }}
        </dd>
        <dt>开机阻断文件</dt>
        <dd>
          {{
            sample.localProtection.boot === null
              ? '未核实'
              : sample.localProtection.boot
                ? '与当前设备配置一致'
                : '没有匹配的设备配置'
          }}
        </dd>
        <dt>上游保护</dt>
        <dd>{{ sample.localProtection.confirmed ? '已手动确认' : '未手动确认' }}</dd>
      </template>
      <dt>网关放行租约</dt>
      <dd>{{ sample.admission === 'lease_recorded' ? '采样时有租约记录' : '没有可用租约记录' }}</dd>
      <dt>实际网络与终端</dt>
      <dd>未测试。不代表当前可以联网。</dd>
    </dl>
  </section>
</template>
