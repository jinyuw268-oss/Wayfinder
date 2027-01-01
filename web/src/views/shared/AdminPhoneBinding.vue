<!-- 登录页、首次设密页和远程管理共用。定位码只读当前主机名，不读面板会话或远程授权。 -->
<script setup lang="ts">
import { computed, nextTick, ref } from 'vue'
import { QrCode } from '@lucide/vue'
import { renderSVG } from 'uqr'
import WfDialog from '@/components/WfDialog.vue'
import { adminPhoneLocator } from './adminPhoneLocator'

defineProps<{ primary?: boolean }>()

const trigger = ref<HTMLButtonElement>()
const open = ref(false)
const qr = computed(() => {
  const locator = adminPhoneLocator(location.hostname)
  if (!locator) return
  const svg = renderSVG(locator, { ecc: 'Q', border: 4 })
  return `data:image/svg+xml;charset=utf-8,${encodeURIComponent(svg)}`
})

async function close() {
  open.value = false
  await nextTick()
  trigger.value?.focus({ preventScroll: true })
}
</script>

<template>
  <button
    ref="trigger"
    type="button"
    class="wf-btn"
    :class="primary ? 'wf-btn--primary' : 'binding-trigger'"
    aria-haspopup="dialog"
    @click="open = true"
  >
    <QrCode :size="18" aria-hidden="true" />
    绑定管理手机
  </button>
  <WfDialog v-if="open" :open="open" title="绑定管理手机" @update:open="close">
    <div v-if="qr" class="binding">
      <div class="binding__intro">
        <p>手机连上家中 Wi-Fi。</p>
        <p>在寻路点<strong>「扫码绑定」</strong>。</p>
      </div>
      <img class="binding__code" :src="qr" alt="管理手机定位二维码" />
      <div class="binding__note wf-secondary">
        <p>只含内网地址，随时可扫。</p>
        <p class="binding__phone">也可截取此码，在寻路选图。</p>
        <p>OpenWrt 密码只在 App 输入。</p>
      </div>
    </div>
    <div v-else class="wf-stack">
      <p>当前地址无法生成局域网二维码。</p>
      <p>请先连上家中网络。用旁路由的内网 IPv4 打开面板。再点「绑定管理手机」。</p>
    </div>
  </WfDialog>
</template>

<style scoped>
.binding-trigger {
  background: var(--wf-accent-soft);
  color: var(--wf-accent-text);
}

.binding-trigger:hover:not(:disabled) {
  background: var(--wf-accent);
  color: var(--wf-text-inverse);
}

.binding {
  display: grid;
  justify-items: center;
  gap: var(--wf-space-3);
  text-align: center;
}

.binding__intro {
  font-size: var(--wf-text-section);
}

.binding__intro strong {
  white-space: nowrap;
}

.binding__code {
  display: block;
  width: min(
    100%,
    clamp(calc(var(--wf-space-10) * 4), calc(100vh - var(--wf-space-10) * 7), calc(var(--wf-space-10) * 7))
  );
  aspect-ratio: 1;
}

.binding__phone {
  display: none;
}

@media (max-width: 639px), (pointer: coarse) {
  .binding__phone {
    display: block;
  }
}

/* 矮窗口内二维码与说明并排，给相机保留完整的白边。 */
@media (min-width: 440px) and (max-height: 560px) {
  .binding {
    grid-template-columns: auto minmax(0, 1fr);
    text-align: left;
    justify-items: start;
  }

  .binding__intro {
    align-self: end;
  }

  .binding__code {
    grid-area: 1 / 1 / 3 / 2;
    align-self: center;
    width: clamp(calc(var(--wf-space-10) * 4), calc(100vh - var(--wf-space-10) * 4), calc(var(--wf-space-10) * 5));
  }
}

@media (max-width: 439px) and (max-height: 449px) {
  .binding {
    gap: var(--wf-space-1);
  }

  .binding__phone {
    display: none;
  }
}
</style>
