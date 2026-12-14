<!--
  模拟终端的入网信息(名称、MAC、IP、网关、DNS);旁路由形态下网关与 DNS 已改指本机时给出提示,
  并列出 DHCP 原本下发的网关与 DNS。
-->
<script setup lang="ts">
import { useId } from 'vue'
import { TriangleAlert } from '@lucide/vue'
import type { VirtualClient } from '@/api'

defineProps<{
  client: VirtualClient
  /** 改指之前 DHCP 下发的网关与 DNS(取自附加说明 gateway_repointed 的参数);没有时为空。 */
  dhcp?: { gateway?: string; dns?: string }
}>()

const titleId = useId()
</script>

<template>
  <section class="vclient" :aria-labelledby="titleId">
    <h3 :id="titleId" class="vclient__title">模拟终端</h3>
    <dl class="vclient__facts">
      <div class="vclient__fact">
        <dt>名称</dt>
        <dd>{{ client.name || '—' }}</dd>
      </div>
      <div class="vclient__fact">
        <dt>MAC</dt>
        <dd class="wf-mono">{{ client.mac || '—' }}</dd>
      </div>
      <div class="vclient__fact">
        <dt>IP</dt>
        <dd class="wf-mono">{{ client.ip || '未取得' }}</dd>
      </div>
      <div class="vclient__fact">
        <dt>{{ client.repointed ? '网关（已指到本机）' : '网关' }}</dt>
        <dd class="wf-mono">{{ client.gateway || '—' }}</dd>
      </div>
      <div class="vclient__fact">
        <dt>{{ client.repointed ? 'DNS（已指到本机）' : 'DNS' }}</dt>
        <dd class="wf-mono">{{ client.dns || '—' }}</dd>
      </div>
      <template v-if="client.repointed && dhcp">
        <div class="vclient__fact">
          <dt>DHCP 下发的网关</dt>
          <dd class="wf-mono">{{ dhcp.gateway || '没有下发' }}</dd>
        </div>
        <div class="vclient__fact">
          <dt>DHCP 下发的 DNS</dt>
          <dd class="wf-mono">{{ dhcp.dns || '没有下发' }}</dd>
        </div>
      </template>
    </dl>
    <p v-if="client.repointed" class="wf-banner wf-banner--warn vclient__note" role="note">
      <TriangleAlert :size="16" class="vclient__note-icon" aria-hidden="true" />
      <span>处于旁路由。网关与 DNS 已指到本机。按旁路由配置推算，不是真机实测。</span>
    </p>
  </section>
</template>

<style scoped>
.vclient {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-2);
}

.vclient__title {
  font-size: var(--wf-text-sm);
  color: var(--wf-text-2);
}

.vclient__facts {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(min(100%, 8rem), 1fr));
  gap: var(--wf-space-2) var(--wf-space-4);
  margin: 0;
  padding: var(--wf-space-2) var(--wf-space-3);
  border-radius: var(--wf-radius-md);
  background: var(--wf-surface-2);
  font-size: var(--wf-text-sm);
}

.vclient__fact {
  min-width: 0;
}

.vclient__fact dt {
  color: var(--wf-text-3);
  font-size: var(--wf-text-xs);
}

.vclient__fact dd {
  margin: 0;
  overflow-wrap: anywhere;
}

.vclient__note-icon {
  flex: none;
  margin-top: var(--wf-space-1);
  color: var(--wf-warn);
}
</style>
