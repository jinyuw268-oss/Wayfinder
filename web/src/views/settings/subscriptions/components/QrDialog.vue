<!-- 订阅分享的二维码:三种输出格式可切换,二维码由 uqr 在本地生成 SVG;链接含访问令牌,页面上不显示链接原文,只提供复制。经本机地址打开面板时提醒链接其他设备用不了。 -->
<script setup lang="ts">
import { computed, ref } from 'vue'
import { renderSVG } from 'uqr'
import type { ShareFormat, ShareLinkView } from '@/api'
import WfDialog from '@/components/WfDialog.vue'
import { CopyButton } from '@/views/shared'
import { loopbackPageHost, shareFormatMeta, shareFormatValues, shareUrl } from './share'

const props = defineProps<{ link: ShareLinkView }>()
const emit = defineEmits<{ close: [] }>()

const open = computed({
  get: () => true,
  set: (v: boolean) => {
    if (!v) emit('close')
  },
})

const format = ref<ShareFormat>('uri')
const url = computed(() => shareUrl(props.link.path, format.value))
// SVG 用库缺省的白底黑块,深色主题下也能扫;作为 data: 图片显示,不插入 HTML。
const src = computed(
  () => `data:image/svg+xml;charset=utf-8,${encodeURIComponent(renderSVG(url.value, { ecc: 'M', border: 2 }))}`,
)

/** 经本机地址打开面板时的主机名:二维码与复制的链接用的也是它。 */
const loopbackHost = loopbackPageHost()

const unusable = computed(() => {
  if (props.link.expired) return '这个分享已过期，扫码后取不到内容；修改过期时间后才能再用。'
  if (!props.link.enabled) return '这个分享已停用，扫码后取不到内容；启用后才能用。'
  return ''
})
</script>

<template>
  <WfDialog v-model:open="open" :title="`「${link.name}」的二维码`" width="min(440px, calc(100vw - 32px))">
    <div class="qr">
      <div class="qr__formats" role="group" aria-label="输出格式">
        <button
          v-for="f in shareFormatValues"
          :key="f"
          type="button"
          class="wf-btn wf-btn--sm"
          :class="{ 'qr__format--on': format === f }"
          :aria-pressed="format === f ? 'true' : 'false'"
          @click="format = f"
        >
          {{ shareFormatMeta[f].label }}
        </button>
      </div>
      <p class="wf-field__hint qr__hint">{{ shareFormatMeta[format].hint }}</p>

      <img class="qr__img" :src="src" :alt="`「${link.name}」的分享二维码（${shareFormatMeta[format].label}）`" />

      <p v-if="loopbackHost" class="wf-banner wf-banner--warn qr__note">
        链接按当前打开面板的地址
        {{ loopbackHost }} 生成。这个地址别的设备用不了。用局域网地址打开后再扫。
      </p>
      <p v-if="unusable" class="wf-banner wf-banner--warn qr__note" role="status">{{ unusable }}</p>
      <p class="wf-secondary qr__note">链接含令牌，页面不显示。只发给信任的人。泄露了就换新链接。</p>
    </div>
    <template #footer>
      <CopyButton :text="url" label="复制这个格式的链接" />
      <button type="button" class="wf-btn" @click="open = false">关闭</button>
    </template>
  </WfDialog>
</template>

<style scoped>
.qr {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: var(--wf-space-3);
}

.qr__formats {
  display: flex;
  flex-wrap: wrap;
  justify-content: center;
  gap: var(--wf-space-2);
}

.qr__format--on {
  border-color: var(--wf-accent);
  background: var(--wf-accent-soft);
  color: var(--wf-accent-text);
}

.qr__hint {
  text-align: center;
}

.qr__img {
  display: block;
  width: min(100%, calc(var(--wf-space-10) * 7));
  aspect-ratio: 1;
  border-radius: var(--wf-radius-sm);
}

.qr__note {
  align-self: stretch;
  font-size: var(--wf-text-sm);
}
</style>
