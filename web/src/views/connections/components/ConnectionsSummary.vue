<!-- 连接页顶部汇总:连接数(TCP / UDP)、内核本次运行累计的总上传 / 总下载,以及相邻两帧算出的当前速率。 -->
<script setup lang="ts">
import { computed } from 'vue'
import type { ConnectionsSnapshot } from '@/api'
import { formatBytes, formatRate } from '@/styles/semantic'
import type { FrameRates } from '../model'

const props = defineProps<{
  snapshot: ConnectionsSnapshot
  rates: FrameRates
  /** 搜索后显示的条数。 */
  shown: number
}>()

const total = computed(() => props.snapshot.connections.length)
const udp = computed(() => props.snapshot.connections.filter((c) => c.network === 'udp').length)
const tcp = computed(() => props.snapshot.connections.filter((c) => c.network === 'tcp').length)

const rateText = (v?: number) => (v === undefined ? '当前速率 —' : `当前 ${formatRate(v)}`)
</script>

<template>
  <div class="summary">
    <div class="wf-card summary__item">
      <p class="summary__label">连接数</p>
      <p class="summary__value wf-num">{{ total }}</p>
      <p class="summary__sub wf-num">
        TCP {{ tcp }} · UDP {{ udp }}<template v-if="shown !== total"> · 筛选后 {{ shown }}</template>
      </p>
    </div>
    <div class="wf-card summary__item" title="内核本次运行以来的累计上传">
      <p class="summary__label">总上传</p>
      <p class="summary__value wf-num">{{ formatBytes(snapshot.uploadTotalBytes) }}</p>
      <p class="summary__sub wf-num">{{ rateText(rates.totalUp) }}</p>
    </div>
    <div class="wf-card summary__item" title="内核本次运行以来的累计下载">
      <p class="summary__label">总下载</p>
      <p class="summary__value wf-num">{{ formatBytes(snapshot.downloadTotalBytes) }}</p>
      <p class="summary__sub wf-num">{{ rateText(rates.totalDown) }}</p>
    </div>
  </div>
</template>

<style scoped>
.summary {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: var(--wf-space-3);
}

@media (max-width: 699px) {
  .summary {
    grid-template-columns: 1fr;
  }
}

.summary__item {
  display: flex;
  flex-direction: column;
  gap: calc(var(--wf-space-1) / 2);
  min-width: 0;
  padding: var(--wf-space-3) var(--wf-space-4);
}

.summary__label {
  font-size: var(--wf-text-sm);
  color: var(--wf-text-3);
}

.summary__value {
  font-size: var(--wf-text-xl);
  font-weight: var(--wf-weight-bold);
  line-height: var(--wf-leading-tight);
}

.summary__sub {
  font-size: var(--wf-text-xs);
  color: var(--wf-text-2);
}
</style>
