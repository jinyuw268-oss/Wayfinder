<!-- 共享网络列表的一行:名称与类型、监听地址与端口、用户数、出口,以及给其他设备的连接地址;右侧是启用开关、编辑与删除。 -->
<script setup lang="ts">
import { computed } from 'vue'
import { Pencil, Trash2, TriangleAlert } from '@lucide/vue'
import type { SharedServer } from '@/api'
import { CopyButton, MemberRefLabel } from '@/views/shared'
import { connectAddress, typeMeta } from './server'

const props = defineProps<{ server: SharedServer; toggling?: boolean; removing?: boolean }>()
const emit = defineEmits<{ toggle: [enabled: boolean]; edit: []; remove: [] }>()

const listenText = computed(() => {
  const l = props.server.listen
  return `${l.includes(':') && !l.startsWith('[') ? `[${l}]` : l}:${props.server.port}`
})
const users = computed(() => props.server.users?.length ?? 0)
const address = computed(() => connectAddress(props.server, location.hostname))
const addressTitle = computed(() =>
  address.value?.exact === false ? '本机地址看不出局域网地址。请换成实际地址。' : undefined,
)
const auth = computed(() => {
  const s = props.server
  if (s.type === 'shadowsocks') return `加密方式 ${s.method || '未设置'}`
  return users.value ? '需要用户名与密码' : '无需认证'
})

// 开关只反映接口返回的状态:先把勾选复原,保存成功后随新数据更新。
function onToggle(ev: Event) {
  const el = ev.target as HTMLInputElement
  const want = el.checked
  el.checked = props.server.enabled
  emit('toggle', want)
}
</script>

<template>
  <div class="srv-item">
    <div class="srv-item__main">
      <div class="srv-item__title">
        <span class="srv-item__name">{{ server.name }}</span>
        <span class="wf-tag wf-tag--info">{{ typeMeta[server.type]?.label ?? server.type }}</span>
        <span v-if="!server.enabled" class="wf-tag">已停用</span>
      </div>
      <p class="srv-item__meta">
        <span>监听</span>
        <span class="wf-mono">{{ listenText }}</span>
        <span>· {{ users ? `${users} 个用户` : '没有用户' }}</span>
        <span class="srv-item__exit">· 出口 <MemberRefLabel :value="server.exit" empty-text="按分流规则" /></span>
      </p>
      <p v-if="address" class="srv-item__connect">
        <span class="wf-secondary">其他设备连接</span>
        <span class="srv-item__addr" :class="{ 'wf-mono': address.exact }" :title="addressTitle">{{
          address.text
        }}</span>
        <CopyButton v-if="address.exact" :text="address.text" :title="`复制「${server.name}」的连接地址`" />
        <span class="wf-secondary">{{ auth }}</span>
      </p>
      <p v-else class="srv-item__connect srv-item__connect--warn">
        <span class="srv-item__icon" aria-hidden="true"><TriangleAlert :size="14" /></span>
        <span>只在本机监听。其他设备连不上。要给其他设备用，改成局域网地址。</span>
      </p>
    </div>
    <div class="srv-item__actions">
      <label class="srv-item__switch">
        <input
          type="checkbox"
          class="wf-switch"
          role="switch"
          :checked="server.enabled"
          :disabled="toggling"
          :aria-label="`启用「${server.name}」`"
          @change="onToggle"
        />
        <span class="wf-secondary" aria-hidden="true">启用</span>
      </label>
      <button type="button" class="wf-btn wf-btn--sm" :aria-label="`编辑「${server.name}」`" @click="emit('edit')">
        <Pencil :size="14" aria-hidden="true" />
        编辑
      </button>
      <button
        type="button"
        class="wf-btn wf-btn--sm wf-btn--danger"
        :disabled="removing"
        :aria-label="`删除「${server.name}」`"
        @click="emit('remove')"
      >
        <Trash2 :size="14" aria-hidden="true" />
        删除
      </button>
    </div>
  </div>
</template>

<style scoped>
.srv-item {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto;
  align-items: start;
  gap: var(--wf-space-3) var(--wf-space-4);
  padding: var(--wf-space-3) 0;
}

.srv-item__main {
  display: flex;
  flex-direction: column;
  gap: var(--wf-space-1);
  min-width: 0;
}

.srv-item__title {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--wf-space-1) var(--wf-space-2);
}

.srv-item__name {
  font-weight: var(--wf-weight-bold);
  overflow-wrap: anywhere;
}

.srv-item__meta {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--wf-space-1);
  font-size: var(--wf-text-sm);
  color: var(--wf-text-2);
}

.srv-item__exit {
  display: inline-flex;
  align-items: center;
  gap: var(--wf-space-1);
  min-width: 0;
  max-width: 100%;
}

.srv-item__connect {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--wf-space-1) var(--wf-space-2);
  font-size: var(--wf-text-sm);
}

.srv-item__addr {
  overflow-wrap: anywhere;
}

.srv-item__connect--warn {
  flex-wrap: nowrap;
  align-items: flex-start;
  color: var(--wf-warn);
}

/* 图标与第一行文字居中对齐:容器高度等于一行文字的行高。 */
.srv-item__icon {
  flex: none;
  display: inline-flex;
  align-items: center;
  height: calc(var(--wf-text-sm) * var(--wf-leading));
}

.srv-item__actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: flex-end;
  gap: var(--wf-space-2);
}

.srv-item__switch {
  display: inline-flex;
  align-items: center;
  gap: var(--wf-space-2);
  margin-right: var(--wf-space-2);
  font-size: var(--wf-text-sm);
  cursor: pointer;
}

@media (max-width: 1023px) {
  .srv-item {
    grid-template-columns: minmax(0, 1fr);
  }

  .srv-item__actions {
    justify-content: flex-start;
  }
}
</style>
